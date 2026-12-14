package configdoc

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/DanericNetwork/statusly/backend/internal/maintenance"
	"github.com/DanericNetwork/statusly/backend/internal/monitor"
	"github.com/DanericNetwork/statusly/backend/internal/notification"
	"github.com/DanericNetwork/statusly/backend/internal/statuspage"
	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// What an import does with an object of the file.
const (
	ActionCreate    = "create"
	ActionUpdate    = "update"
	ActionUnchanged = "unchanged"
	// ActionSkip leaves an object out: it can't be made without a secret
	// the file doesn't hold.
	ActionSkip = "skip"
)

// Kinds of objects, as a Report names them.
const (
	KindMonitor           = "monitor"
	KindStatusPage        = "status_page"
	KindChannel           = "channel"
	KindMaintenanceWindow = "maintenance_window"
)

// Report says what an import did, or would do.
type Report struct {
	// Applied is false for a preview.
	Applied bool           `json:"applied"`
	Items   []Item         `json:"items"`
	Counts  map[string]int `json:"counts"`
	// Secrets are the secrets the file leaves open that the instance
	// doesn't hold either, so they still need values.
	Secrets []OpenSecret `json:"secrets"`
	// Warnings are references the import left out, such as an agent that
	// doesn't exist.
	Warnings []Warning `json:"warnings"`
}

// Item is one object of the file.
type Item struct {
	Kind   string `json:"kind"`
	Ref    string `json:"ref"`
	Name   string `json:"name"`
	Action string `json:"action"`
	// At is where the object is in the file, as a JSON path.
	At string `json:"at"`
	// ID is the object written or matched, 0 for one skipped; ids roll
	// back with a preview, so a Report never shows them.
	ID int64 `json:"-"`
}

// OpenSecret is a secret setting without a value.
type OpenSecret struct {
	Kind string `json:"kind"`
	Ref  string `json:"ref"`
	Name string `json:"name"`
	// Path is the setting in the object's config, such as "password".
	Path string `json:"path"`
	// At is where the value goes in the file, as a JSON path.
	At string `json:"at"`
}

// Warning is something an import leaves out, at a JSON path of the file.
type Warning struct {
	At      string `json:"at"`
	Message string `json:"message"`
}

// InvalidError is a file that can't be imported: what is wrong, keyed by
// the JSON path of each problem, such as "$.monitors[2].interval_seconds".
type InvalidError struct {
	Fields map[string]string
	// Warnings are what the import left out before it found the
	// problems, which may explain them: a monitor whose only agent
	// doesn't exist has nowhere to run.
	Warnings []Warning
}

func (e *InvalidError) Error() string {
	return fmt.Sprintf("configdoc: %d problems in the file", len(e.Fields))
}

// Import writes doc to the instance in one transaction, through the same
// writes as the editors. With apply false, it rolls back: a preview that
// finds what the import would find. A problem with the file, also one
// found while writing, is an *InvalidError, and nothing is written.
func Import(ctx context.Context, d Deps, doc Document, apply bool) (Report, error) {
	tx, err := d.Pool.Begin(ctx)
	if err != nil {
		return Report{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	im := &importer{
		d: d, tx: tx, q: store.New(tx), fields: map[string]string{},
		report: Report{Items: []Item{}, Counts: map[string]int{}, Secrets: []OpenSecret{}, Warnings: []Warning{}},
	}
	if im.c, err = loadCatalog(ctx, im.q); err != nil {
		return Report{}, err
	}
	for _, step := range []func(context.Context, Document) error{im.channels, im.monitors, im.pages, im.windows} {
		if err := step(ctx, doc); err != nil {
			return Report{}, err
		}
	}
	if len(im.fields) > 0 {
		return Report{}, &InvalidError{Fields: im.fields, Warnings: im.report.Warnings}
	}
	if apply {
		if err := tx.Commit(ctx); err != nil {
			return Report{}, err
		}
		im.report.Applied = true
	}
	return im.report, nil
}

type importer struct {
	d      Deps
	tx     pgx.Tx
	q      *store.Queries
	c      *catalog
	report Report
	fields map[string]string
}

func (im *importer) warn(at, msg string) {
	im.report.Warnings = append(im.report.Warnings, Warning{At: at, Message: msg})
}

// errUnchanged rolls back an update that changed nothing, so it doesn't
// touch the object's updated_at either.
var errUnchanged = errors.New("configdoc: unchanged")

// savepoint runs f in a savepoint of the import's transaction, and rolls
// back to it when f fails: a refused write, which may have aborted the
// transaction, leaves it usable for the next object.
func (im *importer) savepoint(ctx context.Context, f func(q *store.Queries) error) error {
	sp, err := im.tx.Begin(ctx)
	if err != nil {
		return err
	}
	if err := f(store.New(sp)); err != nil {
		if rbErr := sp.Rollback(ctx); rbErr != nil {
			return rbErr
		}
		return err
	}
	return sp.Commit(ctx)
}

// object is one object of the file, ready to write.
type object struct {
	kind, ref, name, at string
	// id is the object it matches, or 0 for a new one.
	id int64
	// open are the secrets the file leaves out of the config.
	open []string
	// rename maps the field names of the object's writes to the file's.
	rename map[string]string
	// remap, when set, rewrites a field of the writes first, such as an
	// index into a list the import shortened.
	remap func(field string) string

	create   func(q *store.Queries) (int64, error)
	update   func(q *store.Queries, id int64) error
	state    func(q *store.Queries, id int64) (string, error)
	plain    func(q *store.Queries, id int64) (map[string]string, error)
	problems func(err error) map[string]string
}

// write creates or updates o. It returns the object's id, or 0 when it was
// refused or skipped; a refusal is kept in im.fields.
func (im *importer) write(ctx context.Context, o object) (int64, error) {
	action := ActionCreate
	id := o.id
	var err error
	if id != 0 {
		action = ActionUpdate
		err = im.savepoint(ctx, func(q *store.Queries) error {
			before, err := o.state(q, id)
			if err != nil {
				return err
			}
			if err := o.update(q, id); err != nil {
				return err
			}
			after, err := o.state(q, id)
			if err == nil && after == before {
				return errUnchanged
			}
			return err
		})
		if errors.Is(err, errUnchanged) {
			action, err = ActionUnchanged, nil
		}
	} else {
		err = im.savepoint(ctx, func(q *store.Queries) error {
			var err error
			id, err = o.create(q)
			return err
		})
	}
	if err != nil {
		fields := o.problems(err)
		if fields == nil {
			return 0, err
		}
		if onlyOpenSecrets(fields, o.open) {
			im.item(o, ActionSkip, 0)
			im.openSecrets(o, o.open)
			im.warn(o.at, "Left out until its secrets have values.")
			return 0, nil
		}
		for field, msg := range fields {
			if o.remap != nil {
				field = o.remap(field)
			}
			im.fields[jsonPath(o.at, field, o.rename)] = msg
		}
		return 0, nil
	}
	im.item(o, action, id)
	if len(o.open) > 0 {
		plain, err := o.plain(im.q, id)
		if err != nil {
			return 0, err
		}
		var open []string
		for _, p := range o.open {
			if plain[p] == "" {
				open = append(open, p)
			}
		}
		im.openSecrets(o, open)
	}
	return id, nil
}

func (im *importer) item(o object, action string, id int64) {
	im.report.Items = append(im.report.Items, Item{Kind: o.kind, Ref: o.ref, Name: o.name, Action: action, At: o.at, ID: id})
	im.report.Counts[action]++
}

func (im *importer) openSecrets(o object, paths []string) {
	for _, p := range paths {
		im.report.Secrets = append(im.report.Secrets, OpenSecret{
			Kind: o.kind, Ref: o.ref, Name: o.name, Path: p, At: o.at + ".config." + p,
		})
	}
}

// onlyOpenSecrets reports whether every problem is a secret the file left
// open.
func onlyOpenSecrets(fields map[string]string, open []string) bool {
	if len(open) == 0 {
		return false
	}
	for field := range fields {
		path, ok := strings.CutPrefix(field, "config.")
		if !ok || !slices.Contains(open, path) {
			return false
		}
	}
	return true
}

// jsonPath turns a field of a write, such as "groups.0.monitors.2.monitor_id",
// into a JSON path under at, such as at + ".groups[0].monitors[2].monitor".
// Names outside config are renamed by rename.
func jsonPath(at, field string, rename map[string]string) string {
	if field == "" {
		return at
	}
	var b strings.Builder
	b.WriteString(at)
	inConfig := false
	for i, part := range strings.Split(field, ".") {
		if i == 0 && part == "config" {
			inConfig = true
		}
		if _, err := strconv.Atoi(part); err == nil && !inConfig {
			b.WriteString("[" + part + "]")
			continue
		}
		if r, ok := rename[part]; ok && !inConfig {
			part = r
		}
		b.WriteString("." + part)
	}
	return b.String()
}

// canonical encodes a state for comparing: maps come out sorted.
func canonical(v any) (string, error) {
	out, err := json.Marshal(v)
	return string(out), err
}

// configState is a stored config without its sealed secrets, with the
// secrets in plain, for comparing.
func configState(config json.RawMessage, paths []string, plain func() (map[string]string, error)) (any, error) {
	doc, err := stripSecrets(config, paths, false)
	if err != nil {
		return nil, err
	}
	secrets, err := plain()
	if err != nil {
		return nil, err
	}
	return map[string]any{"config": doc, "secrets": secrets}, nil
}

// channels writes the channels of doc.
func (im *importer) channels(ctx context.Context, doc Document) error {
	for i, ch := range doc.Channels {
		at := fmt.Sprintf("$.channels[%d]", i)
		typ := strings.TrimSpace(ch.Type)
		config, open, fields := im.unwrap(at, ch.Config, im.d.Channels.SecretPaths(typ))
		if fields {
			continue
		}
		st := notification.DefaultSettings()
		st.Name, st.Type, st.Config = ch.Name, ch.Type, config
		setIf(&st.IsDefault, ch.IsDefault)
		setIf(&st.Enabled, ch.Enabled)
		id, err := im.write(ctx, object{
			kind: KindChannel, ref: ch.Ref, name: ch.Name, at: at, id: im.c.channelID[ch.Ref], open: open,
			create: func(q *store.Queries) (int64, error) {
				row, err := im.d.Channels.CreateIn(ctx, q, st)
				return row.ID, err
			},
			update: func(q *store.Queries, id int64) error {
				_, err := im.d.Channels.UpdateIn(ctx, q, id, st)
				return err
			},
			state: func(q *store.Queries, id int64) (string, error) { return im.channelState(ctx, q, id) },
			plain: func(q *store.Queries, id int64) (map[string]string, error) {
				row, err := q.GetNotificationChannel(ctx, id)
				if err != nil {
					return nil, err
				}
				return im.d.Channels.PlainSecrets(row.Type, row.Config)
			},
			problems: notification.FieldProblems,
		})
		if err != nil {
			return err
		}
		if id != 0 {
			im.c.channelID[ch.Ref] = id
		}
	}
	return nil
}

func (im *importer) channelState(ctx context.Context, q *store.Queries, id int64) (string, error) {
	row, err := q.GetNotificationChannel(ctx, id)
	if err != nil {
		return "", err
	}
	config, err := configState(row.Config, im.d.Channels.SecretPaths(row.Type), func() (map[string]string, error) {
		return im.d.Channels.PlainSecrets(row.Type, row.Config)
	})
	if err != nil {
		return "", err
	}
	return canonical([]any{row.Name, row.Type, config, row.IsDefault, row.Enabled})
}

// unwrap reads the config of an object at at; a problem goes to im.fields,
// and fields reports one.
func (im *importer) unwrap(at string, raw json.RawMessage, paths []string) (config json.RawMessage, open []string, fields bool) {
	config, open, problems, err := unwrapSecrets(raw, paths)
	if err != nil {
		im.fields[at+".config"] = err.Error()
		return nil, nil, true
	}
	for path, msg := range problems {
		key := at + ".config"
		if path != "" {
			key += "." + path
		}
		im.fields[key] = msg
	}
	return config, open, problems != nil
}

// agentLocations resolves the agents of an object at at to locations; one
// that doesn't exist is left out with a warning.
func (im *importer) agentLocations(at string, names []string, what string) []string {
	out := []string{}
	for j, name := range names {
		id, ok := im.c.agentByName[strings.ToLower(strings.TrimSpace(name))]
		if !ok {
			im.warn(fmt.Sprintf("%s.agents[%d]", at, j), fmt.Sprintf("No agent is named %q, so %s leaves it out.", name, what))
			continue
		}
		out = append(out, monitor.AgentLocation(id))
	}
	return out
}

// monitors writes the monitors of doc.
func (im *importer) monitors(ctx context.Context, doc Document) error {
	for i, m := range doc.Monitors {
		at := fmt.Sprintf("$.monitors[%d]", i)
		typ := strings.TrimSpace(m.Type)
		config, open, fields := im.unwrap(at, m.Config, im.d.Monitors.SecretPaths(typ))
		if fields {
			continue
		}
		st := monitor.DefaultSettings()
		st.Name, st.Type, st.Config = m.Name, m.Type, config
		setIf(&st.IntervalSeconds, m.IntervalSeconds)
		setIf(&st.TimeoutSeconds, m.TimeoutSeconds)
		setIf(&st.Retries, m.Retries)
		setIf(&st.Paused, m.Paused)
		setIf(&st.Tags, m.Tags)
		setIf(&st.Confirmation, m.Confirmation)
		setIf(&st.PublicURL, m.PublicURL)

		var agents []string
		if m.Agents != nil {
			agents = *m.Agents
		}
		master := len(agents) == 0
		setIf(&master, m.Master)
		st.Locations = im.agentLocations(at, agents, "the monitor")
		if master {
			st.Locations = append([]string{monitor.LocationMaster}, st.Locations...)
		}

		if m.Channels != nil {
			ids := []int64{}
			for j, ref := range *m.Channels {
				id, ok := im.c.channelID[ref]
				if !ok {
					im.warn(fmt.Sprintf("%s.channels[%d]", at, j), fmt.Sprintf("No channel has the ref %q, so the monitor leaves it out.", ref))
					continue
				}
				ids = append(ids, id)
			}
			st.ChannelIDs = &ids
		}

		id, err := im.write(ctx, object{
			kind: KindMonitor, ref: m.Ref, name: m.Name, at: at, id: im.c.monitorID[m.Ref], open: open,
			rename: map[string]string{"channel_ids": "channels", "locations": "agents"},
			create: func(q *store.Queries) (int64, error) {
				row, err := im.d.Monitors.CreateIn(ctx, q, st)
				return row.ID, err
			},
			update: func(q *store.Queries, id int64) error {
				_, err := im.d.Monitors.UpdateIn(ctx, q, id, st)
				return err
			},
			state: func(q *store.Queries, id int64) (string, error) { return im.monitorState(ctx, q, id) },
			plain: func(q *store.Queries, id int64) (map[string]string, error) {
				row, err := q.GetMonitor(ctx, id)
				if err != nil {
					return nil, err
				}
				return im.d.Monitors.PlainSecrets(row.Type, row.Config)
			},
			problems: monitor.FieldProblems,
		})
		if err != nil {
			return err
		}
		if id != 0 {
			im.c.monitorID[m.Ref] = id
		}
	}
	return nil
}

func (im *importer) monitorState(ctx context.Context, q *store.Queries, id int64) (string, error) {
	row, err := q.GetMonitor(ctx, id)
	if err != nil {
		return "", err
	}
	locations, err := q.ListMonitorLocations(ctx, id)
	if err != nil {
		return "", err
	}
	slices.Sort(locations)
	channels, err := q.ListMonitorChannelIDs(ctx, id)
	if err != nil {
		return "", err
	}
	slices.Sort(channels)
	config, err := configState(row.Config, im.d.Monitors.SecretPaths(row.Type), func() (map[string]string, error) {
		return im.d.Monitors.PlainSecrets(row.Type, row.Config)
	})
	if err != nil {
		return "", err
	}
	return canonical([]any{
		row.Name, row.Type, config, row.IntervalSeconds, row.TimeoutSeconds, row.Retries, row.Paused, row.Tags,
		row.Confirmation, row.PublicUrl, locations, channels,
	})
}

// layoutField matches a field of a page's layout write.
var layoutField = regexp.MustCompile(`^groups\.(\d+)\.monitors\.(\d+)\.(.+)$`)

// pages writes the status pages of doc.
func (im *importer) pages(ctx context.Context, doc Document) error {
	for i, p := range doc.StatusPages {
		at := fmt.Sprintf("$.status_pages[%d]", i)
		st := statuspage.DefaultSettings()
		st.Slug, st.Title = p.Ref, p.Title
		setIf(&st.Description, p.Description)
		setIf(&st.Style, p.Style)
		setIf(&st.AccentColor, p.AccentColor)
		setIf(&st.Theme, p.Theme)
		setIf(&st.ShowUptime, p.ShowUptime)
		setIf(&st.ShowResponseTimes, p.ShowResponseTimes)
		setIf(&st.HistoryDays, p.HistoryDays)
		setIf(&st.HeaderHTML, p.HeaderHTML)
		switch {
		case p.FooterHTML != nil:
			st.FooterHTML = *p.FooterHTML
		case p.FooterText != nil:
			st.FooterHTML = statuspage.TextToHTML(*p.FooterText)
		}
		setIf(&st.Published, p.Published)
		setIf(&st.Noindex, p.Noindex)
		setIf(&st.CustomCSS, p.CustomCSS)
		setIf(&st.AllowExternal, p.AllowExternal)
		st.PasswordProtected = p.PasswordProtected

		// The layout without the monitors that don't exist; index maps a
		// monitor's place in it back to its place in the file.
		var groups []statuspage.LayoutGroup
		var index [][]int
		if p.Groups != nil {
			groups = make([]statuspage.LayoutGroup, len(*p.Groups))
			index = make([][]int, len(*p.Groups))
			for gi, g := range *p.Groups {
				groups[gi] = statuspage.LayoutGroup{Name: g.Name, Monitors: []statuspage.LayoutMonitor{}}
				for mi, pm := range g.Monitors {
					id, ok := im.c.monitorID[pm.Monitor]
					if !ok {
						im.warn(fmt.Sprintf("%s.groups[%d].monitors[%d].monitor", at, gi, mi),
							fmt.Sprintf("No monitor has the ref %q, so the page leaves it out.", pm.Monitor))
						continue
					}
					groups[gi].Monitors = append(groups[gi].Monitors, statuspage.LayoutMonitor{
						MonitorID: id, DisplayName: pm.DisplayName, ShowURL: pm.ShowURL,
					})
					index[gi] = append(index[gi], mi)
				}
			}
		}
		layout := func(q *store.Queries, id int64) error {
			if p.Groups == nil {
				return nil
			}
			return im.d.Pages.ReplaceLayoutIn(ctx, q, id, groups)
		}

		_, err := im.write(ctx, object{
			kind: KindStatusPage, ref: p.Ref, name: p.Title, at: at, id: im.c.pageID[strings.ToLower(strings.TrimSpace(p.Ref))],
			rename: map[string]string{"slug": "ref", "monitor_id": "monitor"},
			remap: func(field string) string {
				m := layoutField.FindStringSubmatch(field)
				if m == nil {
					return field
				}
				gi, _ := strconv.Atoi(m[1])
				mi, _ := strconv.Atoi(m[2])
				if gi < len(index) && mi < len(index[gi]) {
					mi = index[gi][mi]
				}
				return fmt.Sprintf("groups.%d.monitors.%d.%s", gi, mi, m[3])
			},
			create: func(q *store.Queries) (int64, error) {
				row, err := im.d.Pages.CreateIn(ctx, q, st)
				if err != nil {
					return 0, err
				}
				return row.ID, layout(q, row.ID)
			},
			update: func(q *store.Queries, id int64) error {
				if _, err := im.d.Pages.UpdateIn(ctx, q, id, st); err != nil {
					return err
				}
				return layout(q, id)
			},
			state:    func(q *store.Queries, id int64) (string, error) { return im.pageState(ctx, q, id) },
			problems: statuspage.FieldProblems,
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func (im *importer) pageState(ctx context.Context, q *store.Queries, id int64) (string, error) {
	row, err := q.GetStatusPage(ctx, id)
	if err != nil {
		return "", err
	}
	layout, err := q.ListStatusPageLayout(ctx, id)
	if err != nil {
		return "", err
	}
	type entry struct {
		Group   string
		Monitor *int64
		Display *string
		ShowURL *bool
	}
	entries := make([]entry, len(layout))
	for i, l := range layout {
		entries[i] = entry{l.GroupName, l.MonitorID, l.DisplayName, l.ShowUrl}
	}
	return canonical([]any{
		row.Slug, row.Title, row.Description, row.Style, row.AccentColor, row.Theme, row.ShowUptime,
		row.ShowResponseTimes, row.HistoryDays, row.HeaderHtml, row.FooterHtml, row.Published, row.Noindex,
		row.CustomCss, row.AllowExternalResources, row.PasswordProtected, entries,
	})
}

// windows writes the maintenance windows of doc.
func (im *importer) windows(ctx context.Context, doc Document) error {
	for i, w := range doc.MaintenanceWindows {
		at := fmt.Sprintf("$.maintenance_windows[%d]", i)
		st := im.d.Windows.DefaultSettings()
		st.Title, st.StartsAt = w.Title, w.StartsAt
		setIf(&st.Description, w.Description)
		setIf(&st.Recurrence, w.Recurrence)
		setIf(&st.DurationMinutes, w.DurationMinutes)
		setIf(&st.Weekdays, w.Weekdays)
		setIf(&st.DayOfMonth, w.DayOfMonth)
		setIf(&st.TimeZone, w.TimeZone)
		setIf(&st.Enabled, w.Enabled)
		setIf(&st.Notify, w.Notify)

		if w.Monitors != nil {
			for j, ref := range *w.Monitors {
				id, ok := im.c.monitorID[ref]
				if !ok {
					im.warn(fmt.Sprintf("%s.monitors[%d]", at, j), fmt.Sprintf("No monitor has the ref %q, so the window leaves it out.", ref))
					continue
				}
				st.MonitorIDs = append(st.MonitorIDs, id)
			}
		}
		if w.Agents != nil {
			st.Locations = im.agentLocations(at, *w.Agents, "the window")
		}
		if w.Master != nil && *w.Master {
			st.Locations = append([]string{monitor.LocationMaster}, st.Locations...)
		}

		_, err := im.write(ctx, object{
			kind: KindMaintenanceWindow, ref: w.Ref, name: w.Title, at: at, id: im.c.windowID[w.Ref],
			rename: map[string]string{"monitor_ids": "monitors", "locations": "agents"},
			create: func(q *store.Queries) (int64, error) {
				row, err := im.d.Windows.CreateIn(ctx, q, st)
				return row.ID, err
			},
			update: func(q *store.Queries, id int64) error {
				_, err := im.d.Windows.UpdateIn(ctx, q, id, st)
				return err
			},
			state:    func(q *store.Queries, id int64) (string, error) { return im.windowState(ctx, q, id) },
			problems: maintenance.FieldProblems,
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func (im *importer) windowState(ctx context.Context, q *store.Queries, id int64) (string, error) {
	row, err := q.GetMaintenanceWindow(ctx, id)
	if err != nil {
		return "", err
	}
	targets, err := q.ListMaintenanceWindowTargets(ctx, id)
	if err != nil {
		return "", err
	}
	var monitors []int64
	var locations []string
	for _, t := range targets {
		if t.MonitorID != nil {
			monitors = append(monitors, *t.MonitorID)
		}
		if t.Location != nil {
			locations = append(locations, *t.Location)
		}
	}
	slices.Sort(monitors)
	slices.SortFunc(locations, cmp.Compare)
	return canonical([]any{
		row.Title, row.Description, row.Recurrence, row.StartsAt, row.DurationMinutes, row.Weekdays, row.DayOfMonth,
		row.TimeZone, row.Enabled, row.Notify, monitors, locations,
	})
}

// setIf sets *dst to *src when the file holds the field.
func setIf[T any](dst *T, src *T) {
	if src != nil {
		*dst = *src
	}
}
