package kuma

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"path/filepath"
	"sort"
	"strings"

	_ "modernc.org/sqlite" // registers the "sqlite" driver
)

// readSQLite reads a kuma.db. Every table is read with SELECT *, so a
// column that one version has and another hasn't is simply absent; the
// file is opened read-only and immutable, so a -wal file next to it is
// never looked for.
func readSQLite(ctx context.Context, path string) (src Source, err error) {
	// The driver is C translated to Go: a broken file may panic in it
	// rather than fail.
	defer func() {
		if r := recover(); r != nil {
			src, err = Source{}, fmt.Errorf("%w: %v", ErrNotKuma, r)
		}
	}()
	abs, err := filepath.Abs(path)
	if err != nil {
		return Source{}, err
	}
	dsn := (&url.URL{Scheme: "file", Path: filepath.ToSlash(abs), RawQuery: "mode=ro&immutable=1"}).String()
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return Source{}, err
	}
	defer func() { _ = db.Close() }()
	db.SetMaxOpenConns(1)

	r := &reader{ctx: ctx, db: db, tables: map[string]bool{}}
	names, err := r.rows(`SELECT name FROM sqlite_master WHERE type = 'table'`)
	if err != nil {
		return Source{}, fmt.Errorf("%w: %w", ErrNotKuma, err)
	}
	for _, n := range names {
		r.tables[str(n, "name")] = true
	}
	if !r.tables["monitor"] || !r.tables["notification"] {
		return Source{}, ErrNotKuma
	}
	src = Source{Format: FormatSQLite, Version: "1.x"}
	// 2.x migrates with knex; 1.x with its own patch files.
	if r.tables["knex_migrations"] {
		src.Version = "2.x"
	}
	if err := r.read(&src); err != nil {
		return Source{}, err
	}
	return src, nil
}

type reader struct {
	ctx    context.Context
	db     *sql.DB
	tables map[string]bool
}

// rows runs a query and returns its rows by column name. A table the
// schema lacks reads as no rows.
func (r *reader) rows(query string) ([]map[string]any, error) {
	rows, err := r.db.QueryContext(r.ctx, query)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	var out []map[string]any
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		row := make(map[string]any, len(cols))
		for i, c := range cols {
			row[c] = vals[i]
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

// table reads a whole table, ordered by its order column, or nothing when
// the schema has no such table.
func (r *reader) table(name, order string) ([]map[string]any, error) {
	if !r.tables[name] {
		return nil, nil
	}
	rows, err := r.rows(`SELECT * FROM "` + name + `" ORDER BY ` + order)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", name, err)
	}
	return rows, nil
}

// links reads a join table as a map from the left id to the right ids.
func (r *reader) links(table, left, right, order string) (map[int64][]int64, error) {
	rows, err := r.table(table, order)
	if err != nil {
		return nil, err
	}
	out := map[int64][]int64{}
	for _, row := range rows {
		out[num(row, left)] = append(out[num(row, left)], num(row, right))
	}
	return out, nil
}

func (r *reader) read(src *Source) error {
	tags, err := r.table("tag", "id")
	if err != nil {
		return err
	}
	tagName := map[int64]string{}
	for _, t := range tags {
		tagName[num(t, "id")] = str(t, "name")
	}
	monitorTags, err := r.table("monitor_tag", "id")
	if err != nil {
		return err
	}
	tagsOf := map[int64][]Tag{}
	for _, mt := range monitorTags {
		if name, ok := tagName[num(mt, "tag_id")]; ok {
			tagsOf[num(mt, "monitor_id")] = append(tagsOf[num(mt, "monitor_id")], Tag{Name: name, Value: str(mt, "value")})
		}
	}
	notificationsOf, err := r.links("monitor_notification", "monitor_id", "notification_id", "notification_id")
	if err != nil {
		return err
	}

	monitors, err := r.table("monitor", "id")
	if err != nil {
		return err
	}
	for _, row := range monitors {
		m := monitorFrom(row)
		m.Tags = tagsOf[m.ID]
		m.Notifications = notificationsOf[m.ID]
		src.Monitors = append(src.Monitors, m)
	}

	notifications, err := r.table("notification", "id")
	if err != nil {
		return err
	}
	for _, row := range notifications {
		src.Notifications = append(src.Notifications, notificationFrom(row, str(row, "config")))
	}

	if err := r.readPages(src); err != nil {
		return err
	}
	return r.readMaintenance(src)
}

func (r *reader) readPages(src *Source) error {
	pages, err := r.table("status_page", "id")
	if err != nil {
		return err
	}
	groups, err := r.table("group", "weight, id")
	if err != nil {
		return err
	}
	inGroup, err := r.links("monitor_group", "group_id", "monitor_id", "weight, id")
	if err != nil {
		return err
	}
	groupsOf := map[int64][]Group{}
	for _, g := range groups {
		page := num(g, "status_page_id")
		groupsOf[page] = append(groupsOf[page], Group{Name: str(g, "name"), Monitors: inGroup[num(g, "id")]})
	}
	for _, row := range pages {
		src.Pages = append(src.Pages, Page{
			Slug:        str(row, "slug"),
			Title:       strings.TrimSpace(str(row, "title")),
			Description: str(row, "description"),
			Theme:       str(row, "theme"),
			Published:   truthy(row["published"]),
			SearchIndex: truthy(row["search_engine_index"]),
			FooterText:  str(row, "footer_text"),
			CustomCSS:   str(row, "custom_css"),
			Analytics:   str(row, "google_analytics_tag_id", "analytics_id") != "",
			Groups:      groupsOf[num(row, "id")],
		})
	}
	return nil
}

func (r *reader) readMaintenance(src *Source) error {
	rows, err := r.table("maintenance", "id")
	if err != nil {
		return err
	}
	monitorsOf, err := r.links("monitor_maintenance", "maintenance_id", "monitor_id", "id")
	if err != nil {
		return err
	}
	for _, row := range rows {
		m := Maintenance{
			ID:          num(row, "id"),
			Title:       strings.TrimSpace(str(row, "title")),
			Description: str(row, "description"),
			Active:      truthy(row["active"]),
			Strategy:    str(row, "strategy"),
			StartDate:   str(row, "start_date"),
			EndDate:     str(row, "end_date"),
			StartTime:   str(row, "start_time"),
			EndTime:     str(row, "end_time"),
			Weekdays:    ints(str(row, "weekdays")),
			DaysOfMonth: ints(str(row, "days_of_month")),
			IntervalDay: num(row, "interval_day"),
			Duration:    num(row, "duration"),
			TimeZone:    str(row, "timezone"),
			Monitors:    monitorsOf[num(row, "id")],
		}
		src.Maintenance = append(src.Maintenance, m)
	}
	return nil
}

// ints reads a JSON list of numbers, such as "[1,4]", leaving out what
// isn't a whole number (Kuma 2.x also allows "lastDay1").
func ints(raw string) []int {
	var list []any
	if json.Unmarshal([]byte(raw), &list) != nil {
		return nil
	}
	var out []int
	for _, v := range list {
		if f, ok := v.(float64); ok && f == float64(int(f)) {
			out = append(out, int(f))
		}
	}
	sort.Ints(out)
	return out
}
