package statuspage

import (
	"context"
	"errors"

	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// The config file (internal/configdoc) writes pages through the functions
// here, in its own transaction, so a page it imports is validated exactly
// like one saved in the editor.

// Settings are everything a config file says about a page, apart from its
// layout. AccentColor "" means none. A file holds no secrets, so it says
// whether a page is password-protected but not its passwords;
// PasswordProtected nil keeps a page's protection as it is (off for a new
// page), so a file that doesn't mention it never lifts it.
type Settings struct {
	Slug              string
	Title             string
	Description       string
	Style             string
	AccentColor       string
	Theme             string
	ShowUptime        bool
	ShowResponseTimes bool
	HistoryDays       int
	HeaderHTML        string
	FooterHTML        string
	Published         bool
	Noindex           bool
	CustomCSS         string
	AllowExternal     bool
	PasswordProtected *bool
}

// LayoutGroup is a section of a page, with its monitors in order.
type LayoutGroup struct {
	Name     string
	Monitors []LayoutMonitor
}

// LayoutMonitor is a monitor on a page; DisplayName nil shows its name.
type LayoutMonitor struct {
	MonitorID   int64
	DisplayName *string
	ShowURL     bool
}

// DefaultSettings are the settings of a new page the file says nothing
// more about.
func DefaultSettings() Settings {
	d := defaults()
	return Settings{
		Style: string(d.style), Theme: d.theme, ShowUptime: d.showUptime, ShowResponseTimes: d.showResponseTimes,
		HistoryDays: d.historyDays, Published: d.published, Noindex: d.noindex,
	}
}

func (st Settings) input() input {
	return input{
		Slug: &st.Slug, Title: &st.Title, Description: &st.Description, Style: &st.Style, AccentColor: &st.AccentColor,
		Theme: &st.Theme, ShowUptime: &st.ShowUptime, ShowResponseTimes: &st.ShowResponseTimes,
		HistoryDays: &st.HistoryDays, HeaderHTML: &st.HeaderHTML, FooterHTML: &st.FooterHTML, Published: &st.Published, Noindex: &st.Noindex,
		CustomCSS: &st.CustomCSS, AllowExternal: &st.AllowExternal, PasswordProtected: st.PasswordProtected,
	}
}

// CreateIn stores a new page from st, through q. A validation problem, or a
// slug another page uses, is an error FieldProblems reads.
func (s *Service) CreateIn(ctx context.Context, q *store.Queries, st Settings) (store.StatusPage, error) {
	v := defaults()
	v.apply(st.input())
	return s.createIn(ctx, q, v)
}

// UpdateIn gives the page id the settings st, in q's transaction.
func (s *Service) UpdateIn(ctx context.Context, q *store.Queries, id int64, st Settings) (store.StatusPage, error) {
	return s.updateIn(ctx, q, id, st.input())
}

// ReplaceLayoutIn replaces the layout of the page id with groups, in q's
// transaction. A problem, such as a monitor that doesn't exist, is an error
// FieldProblems reads, keyed like "groups.0.monitors.2.monitor_id".
func (s *Service) ReplaceLayoutIn(ctx context.Context, q *store.Queries, id int64, groups []LayoutGroup) error {
	in := make([]groupInput, len(groups))
	for i, g := range groups {
		in[i] = groupInput{Name: g.Name, Monitors: make([]monitorInput, len(g.Monitors))}
		for j, m := range g.Monitors {
			in[i].Monitors[j] = monitorInput(m)
		}
	}
	if fields := normalize(in); fields != nil {
		return &invalidError{fields: fields}
	}
	_, err := s.replaceLayoutIn(ctx, q, id, in)
	return err
}

// FieldProblems returns the problems per field of a refused write, or nil
// for any other error.
func FieldProblems(err error) map[string]string {
	if e, ok := errors.AsType[*invalidError](err); ok {
		return e.fields
	}
	return nil
}
