package statuspage

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// Layout limits.
const (
	MaxGroups          = 50
	MaxMonitors        = 200
	MaxGroupNameLength = 100
	MaxDisplayName     = 100
)

// Group is a section of a page as the API returns it: its monitors in
// order. An empty name shows them without a heading.
type Group struct {
	Name     string        `json:"name"`
	Monitors []PageMonitor `json:"monitors"`
}

// PageMonitor is a monitor on a page. DisplayName, when set, replaces the
// monitor's own name, MonitorName, on the page. ShowURL shows the address
// an http monitor checks (see monitor.PublicURL).
type PageMonitor struct {
	MonitorID   int64   `json:"monitor_id"`
	DisplayName *string `json:"display_name"`
	ShowURL     bool    `json:"show_url"`
	MonitorName string  `json:"monitor_name"`
}

// layoutInput is the body of PUT /api/status-pages/{id}/layout: every group
// with its monitors, in order. It replaces the page's layout as a whole.
type layoutInput struct {
	Groups *[]groupInput `json:"groups"`
}

type groupInput struct {
	Name     string         `json:"name"`
	Monitors []monitorInput `json:"monitors"`
}

type monitorInput struct {
	MonitorID   int64   `json:"monitor_id"`
	DisplayName *string `json:"display_name"`
	ShowURL     bool    `json:"show_url"`
}

// normalize trims the names in groups and returns what is wrong per field,
// or nil. Fields are named by their place, such as
// "groups.0.monitors.2.monitor_id". Whether the monitors exist is checked
// on save.
func normalize(groups []groupInput) map[string]string {
	fields := map[string]string{}
	if len(groups) > MaxGroups {
		fields["groups"] = "Use at most " + strconv.Itoa(MaxGroups) + " groups."
		return fields
	}
	total := 0
	seen := map[int64]bool{}
	for gi := range groups {
		g := &groups[gi]
		g.Name = strings.TrimSpace(g.Name)
		if utf8.RuneCountInString(g.Name) > MaxGroupNameLength {
			fields[fmt.Sprintf("groups.%d.name", gi)] = "Use at most " + strconv.Itoa(MaxGroupNameLength) + " characters."
		}
		total += len(g.Monitors)
		for mi := range g.Monitors {
			m := &g.Monitors[mi]
			at := fmt.Sprintf("groups.%d.monitors.%d.", gi, mi)
			switch {
			case m.MonitorID <= 0:
				fields[at+"monitor_id"] = "Choose a monitor."
			case seen[m.MonitorID]:
				fields[at+"monitor_id"] = "This monitor is already on the page."
			}
			seen[m.MonitorID] = true
			if m.DisplayName != nil {
				name := strings.TrimSpace(*m.DisplayName)
				m.DisplayName = &name
				if utf8.RuneCountInString(name) > MaxDisplayName {
					fields[at+"display_name"] = "Use at most " + strconv.Itoa(MaxDisplayName) + " characters."
				}
			}
		}
	}
	if total > MaxMonitors {
		fields["groups"] = "Put at most " + strconv.Itoa(MaxMonitors) + " monitors on a page."
	}
	if len(fields) == 0 {
		return nil
	}
	return fields
}

// replaceLayout replaces a page's groups and monitors with groups, in one
// transaction: a refused layout leaves the old one as it was. The page is
// locked, so two saves don't interleave, and the monitors are kept from
// being deleted until the save commits. A monitor that doesn't exist is an
// *invalidError.
func (s *Service) replaceLayout(ctx context.Context, id int64, groups []groupInput) ([]Group, error) {
	if fields := normalize(groups); fields != nil {
		return nil, &invalidError{fields: fields}
	}
	var layout []Group
	err := s.inTx(ctx, func(q *store.Queries) error {
		var err error
		layout, err = s.replaceLayoutIn(ctx, q, id, groups)
		return err
	})
	return layout, err
}

// replaceLayoutIn is replaceLayout of normalized groups, in q's transaction.
func (s *Service) replaceLayoutIn(ctx context.Context, q *store.Queries, id int64, groups []groupInput) ([]Group, error) {
	var layout []Group
	err := func() error {
		if _, err := lock(ctx, q, id); err != nil {
			return err
		}
		if fields, err := lockMonitors(ctx, q, groups); err != nil || fields != nil {
			if fields != nil {
				return &invalidError{fields: fields}
			}
			return err
		}
		if err := q.DeleteStatusPageGroups(ctx, id); err != nil {
			return err
		}
		for gi, g := range groups {
			groupID, err := q.CreateStatusPageGroup(ctx, store.CreateStatusPageGroupParams{
				StatusPageID: id, Name: g.Name, Position: int32(gi), //nolint:gosec // at most MaxGroups
			})
			if err != nil {
				return err
			}
			if len(g.Monitors) == 0 {
				continue
			}
			ids := make([]int64, len(g.Monitors))
			names := make([]string, len(g.Monitors))
			showURLs := make([]bool, len(g.Monitors))
			for mi, m := range g.Monitors {
				ids[mi] = m.MonitorID
				showURLs[mi] = m.ShowURL
				if m.DisplayName != nil {
					names[mi] = *m.DisplayName
				}
			}
			err = q.AddStatusPageMonitors(ctx, store.AddStatusPageMonitorsParams{
				GroupID: groupID, StatusPageID: id, MonitorIds: ids, DisplayNames: names, ShowUrls: showURLs,
			})
			if err != nil {
				return err
			}
		}
		if _, err := q.TouchStatusPage(ctx, store.TouchStatusPageParams{ID: id, Now: s.now()}); err != nil {
			return err
		}
		var err error
		layout, err = readLayout(ctx, q, id)
		return err
	}()
	return layout, err
}

// lockMonitors locks the monitors groups name (see LockMonitors) and
// returns a field problem for each one that doesn't exist.
func lockMonitors(ctx context.Context, q *store.Queries, groups []groupInput) (map[string]string, error) {
	var ids []int64
	for _, g := range groups {
		for _, m := range g.Monitors {
			ids = append(ids, m.MonitorID)
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	found, err := q.LockMonitors(ctx, ids)
	if err != nil {
		return nil, err
	}
	exists := make(map[int64]bool, len(found))
	for _, id := range found {
		exists[id] = true
	}
	fields := map[string]string{}
	for gi, g := range groups {
		for mi, m := range g.Monitors {
			if !exists[m.MonitorID] {
				fields[fmt.Sprintf("groups.%d.monitors.%d.monitor_id", gi, mi)] = "This monitor doesn't exist."
			}
		}
	}
	if len(fields) == 0 {
		return nil, nil
	}
	return fields, nil
}

// readLayout returns a page's groups with their monitors, in order.
func readLayout(ctx context.Context, q *store.Queries, id int64) ([]Group, error) {
	rows, err := q.ListStatusPageLayout(ctx, id)
	if err != nil {
		return nil, err
	}
	groups := []Group{}
	var last int64
	for _, row := range rows {
		if len(groups) == 0 || row.GroupID != last {
			groups = append(groups, Group{Name: row.GroupName, Monitors: []PageMonitor{}})
			last = row.GroupID
		}
		if row.MonitorID == nil {
			continue
		}
		g := &groups[len(groups)-1]
		g.Monitors = append(g.Monitors, PageMonitor{
			MonitorID: *row.MonitorID, DisplayName: row.DisplayName, ShowURL: row.ShowUrl != nil && *row.ShowUrl,
			MonitorName: deref(row.MonitorName),
		})
	}
	return groups, nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
