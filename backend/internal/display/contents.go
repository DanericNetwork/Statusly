package display

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// Contents limits.
const (
	MaxGroups          = 50
	MaxMonitors        = 200
	MaxServers         = 100
	MaxGroupNameLength = 100
	MaxDisplayName     = 100
)

// Contents are what a display shows: groups of monitors and servers, each
// in order. Every template gets both; a template shows what it uses, so
// switching templates loses nothing.
type Contents struct {
	Groups  []Group  `json:"groups"`
	Servers []Server `json:"servers"`
}

// Group is a group of monitors on a display, in order. An empty name shows
// them without a heading.
type Group struct {
	Name     string    `json:"name"`
	Monitors []Monitor `json:"monitors"`
}

// Monitor is a monitor on a display. DisplayName, when set,
// replaces the monitor's own name, MonitorName, there.
type Monitor struct {
	MonitorID   int64   `json:"monitor_id"`
	DisplayName *string `json:"display_name"`
	MonitorName string  `json:"monitor_name"`
}

// Server is a server (agent) on a display.
type Server struct {
	AgentID   int64  `json:"agent_id"`
	AgentName string `json:"agent_name"`
}

// contentsInput is the body of PUT /api/displays/{id}/contents: every
// group with its monitors, and every server, in order. It replaces the
// display's contents as a whole, so both lists must be there.
type contentsInput struct {
	Groups  *[]groupInput  `json:"groups"`
	Servers *[]serverInput `json:"servers"`
}

type groupInput struct {
	Name     string         `json:"name"`
	Monitors []monitorInput `json:"monitors"`
}

type monitorInput struct {
	MonitorID   int64   `json:"monitor_id"`
	DisplayName *string `json:"display_name"`
}

type serverInput struct {
	AgentID int64 `json:"agent_id"`
}

// normalize trims the names in groups and returns what is wrong per field,
// or nil. Fields are named by their place, such as
// "groups.0.monitors.2.monitor_id" and "servers.1.agent_id". Whether the
// monitors and servers exist is checked on save.
func normalize(groups []groupInput, servers []serverInput) map[string]string {
	fields := map[string]string{}
	if len(groups) > MaxGroups {
		fields["groups"] = "Use at most " + strconv.Itoa(MaxGroups) + " groups."
	} else {
		normalizeGroups(fields, groups)
	}
	if len(servers) > MaxServers {
		fields["servers"] = "Put at most " + strconv.Itoa(MaxServers) + " servers on a display."
	} else {
		seen := map[int64]bool{}
		for i, sv := range servers {
			at := fmt.Sprintf("servers.%d.agent_id", i)
			switch {
			case sv.AgentID <= 0:
				fields[at] = "Choose a server."
			case seen[sv.AgentID]:
				fields[at] = "This server is already on the display."
			}
			seen[sv.AgentID] = true
		}
	}
	if len(fields) == 0 {
		return nil
	}
	return fields
}

func normalizeGroups(fields map[string]string, groups []groupInput) {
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
				fields[at+"monitor_id"] = "This monitor is already on the display."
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
		fields["groups"] = "Put at most " + strconv.Itoa(MaxMonitors) + " monitors on a display."
	}
}

// replaceContents replaces a display's groups, monitors and servers, in
// one transaction: refused contents leave the old ones as they were. The
// display is locked, so two saves don't interleave, and the monitors and
// agents are kept from being deleted until the save commits. A monitor or
// server that doesn't exist is an *invalidError.
func (s *Service) replaceContents(ctx context.Context, id int64, groups []groupInput, servers []serverInput) (Contents, error) {
	if fields := normalize(groups, servers); fields != nil {
		return Contents{}, &invalidError{fields: fields}
	}
	var contents Contents
	err := s.inTx(ctx, func(q *store.Queries) error {
		if _, err := lock(ctx, q, id); err != nil {
			return err
		}
		fields, err := lockMonitors(ctx, q, groups)
		if err != nil {
			return err
		}
		more, err := lockAgents(ctx, q, servers)
		if err != nil {
			return err
		}
		for k, msg := range more {
			fields[k] = msg
		}
		if len(fields) > 0 {
			return &invalidError{fields: fields}
		}
		if err := writeGroups(ctx, q, id, groups); err != nil {
			return err
		}
		if err := writeServers(ctx, q, id, servers); err != nil {
			return err
		}
		if _, err := q.TouchDisplay(ctx, store.TouchDisplayParams{ID: id, Now: s.now()}); err != nil {
			return err
		}
		if err := notifyChanged(ctx, q, id, 0); err != nil {
			return err
		}
		contents, err = readContents(ctx, q, id)
		return err
	})
	return contents, err
}

func writeGroups(ctx context.Context, q *store.Queries, id int64, groups []groupInput) error {
	if err := q.DeleteDisplayGroups(ctx, id); err != nil {
		return err
	}
	for gi, g := range groups {
		groupID, err := q.CreateDisplayGroup(ctx, store.CreateDisplayGroupParams{
			DisplayID: id, Name: g.Name, Position: int32(gi), //nolint:gosec // at most MaxGroups
		})
		if err != nil {
			return err
		}
		if len(g.Monitors) == 0 {
			continue
		}
		ids := make([]int64, len(g.Monitors))
		names := make([]string, len(g.Monitors))
		for mi, m := range g.Monitors {
			ids[mi] = m.MonitorID
			if m.DisplayName != nil {
				names[mi] = *m.DisplayName
			}
		}
		err = q.AddDisplayMonitors(ctx, store.AddDisplayMonitorsParams{
			GroupID: groupID, DisplayID: id, MonitorIds: ids, DisplayNames: names,
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func writeServers(ctx context.Context, q *store.Queries, id int64, servers []serverInput) error {
	if err := q.DeleteDisplayServers(ctx, id); err != nil {
		return err
	}
	if len(servers) == 0 {
		return nil
	}
	ids := make([]int64, len(servers))
	for i, sv := range servers {
		ids[i] = sv.AgentID
	}
	return q.AddDisplayServers(ctx, store.AddDisplayServersParams{DisplayID: id, AgentIds: ids})
}

// lockMonitors locks the monitors groups name (see the LockMonitors query)
// and returns a field problem for each one that doesn't exist. The map is
// never nil.
func lockMonitors(ctx context.Context, q *store.Queries, groups []groupInput) (map[string]string, error) {
	fields := map[string]string{}
	var ids []int64
	for _, g := range groups {
		for _, m := range g.Monitors {
			ids = append(ids, m.MonitorID)
		}
	}
	if len(ids) == 0 {
		return fields, nil
	}
	exists, err := found(q.LockMonitors(ctx, ids))
	if err != nil {
		return nil, err
	}
	for gi, g := range groups {
		for mi, m := range g.Monitors {
			if !exists[m.MonitorID] {
				fields[fmt.Sprintf("groups.%d.monitors.%d.monitor_id", gi, mi)] = "This monitor doesn't exist."
			}
		}
	}
	return fields, nil
}

// lockAgents is lockMonitors for the servers.
func lockAgents(ctx context.Context, q *store.Queries, servers []serverInput) (map[string]string, error) {
	fields := map[string]string{}
	if len(servers) == 0 {
		return fields, nil
	}
	ids := make([]int64, len(servers))
	for i, sv := range servers {
		ids[i] = sv.AgentID
	}
	exists, err := found(q.LockAgents(ctx, ids))
	if err != nil {
		return nil, err
	}
	for i, sv := range servers {
		if !exists[sv.AgentID] {
			fields[fmt.Sprintf("servers.%d.agent_id", i)] = "This server doesn't exist."
		}
	}
	return fields, nil
}

func found(ids []int64, err error) (map[int64]bool, error) {
	if err != nil {
		return nil, err
	}
	set := make(map[int64]bool, len(ids))
	for _, id := range ids {
		set[id] = true
	}
	return set, nil
}

// readContents returns a display's groups with their monitors, and its
// servers, in order.
func readContents(ctx context.Context, q *store.Queries, id int64) (Contents, error) {
	rows, err := q.ListDisplayGroups(ctx, id)
	if err != nil {
		return Contents{}, err
	}
	groups := []Group{}
	var last int64
	for _, row := range rows {
		if len(groups) == 0 || row.GroupID != last {
			groups = append(groups, Group{Name: row.GroupName, Monitors: []Monitor{}})
			last = row.GroupID
		}
		if row.MonitorID == nil {
			continue
		}
		g := &groups[len(groups)-1]
		g.Monitors = append(g.Monitors, Monitor{
			MonitorID: *row.MonitorID, DisplayName: row.DisplayName, MonitorName: deref(row.MonitorName),
		})
	}
	serverRows, err := q.ListDisplayServers(ctx, id)
	if err != nil {
		return Contents{}, err
	}
	servers := make([]Server, len(serverRows))
	for i, row := range serverRows {
		servers[i] = Server{AgentID: row.AgentID, AgentName: row.AgentName}
	}
	return Contents{Groups: groups, Servers: servers}, nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
