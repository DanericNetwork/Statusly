// Package statuspage owns the public status pages: each has its own address
// (slug), looks and a layout of groups that show a selection of monitors.
// It serves the admin routes under /api/status-pages, and a published
// page's public data under /api/public/status.
//
// The instance is shared: every signed-in user sees and changes every
// status page, as with monitors, so the handlers check no ownership.
package statuspage

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DanericNetwork/statusly/backend/internal/crypt"
	"github.com/DanericNetwork/statusly/backend/internal/ratelimit"
	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// Limits and defaults.
const (
	MaxSlugLength        = 64
	MaxTitleLength       = 100
	MaxDescriptionLength = 1000
	DefaultHistoryDays   = 90
)

// Style is how a page lays out its monitors. The web app has one component
// per style, so adding a style takes a new value here, in Styles, and that
// component; the database only checks that a style is set.
type Style string

// The styles.
const (
	StyleBars  Style = "bars"
	StyleList  Style = "list"
	StyleCards Style = "cards"
)

// Styles are the styles a page may use, the default first.
var Styles = []Style{StyleBars, StyleList, StyleCards}

// Themes are the colour schemes a page may use. auto follows the visitor's
// system setting.
var Themes = []string{"light", "dark", "auto"}

// HistoryDays are the lengths of history a page may show.
var HistoryDays = []int{30, 60, 90}

// slugPattern is lower-case letters, digits and hyphens, starting and
// ending with a letter or digit. The migration checks the same.
var slugPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`)

// reservedSlugs are refused as a page's slug: the web app's own top-level
// paths, and names it is likely to need, so a page never hides a page of
// the app wherever status pages end up being served.
var reservedSlugs = map[string]bool{
	"account": true, "admin": true, "api": true, "app": true, "assets": true, "favicon": true,
	"healthz": true, "icons": true, "incidents": true, "login": true, "logout": true, "maintenance": true,
	"manifest": true, "monitors": true, "new": true, "notifications": true, "readyz": true, "reset-password": true, "robots": true,
	"settings": true, "setup": true, "signup": true, "sitemap": true, "static": true, "status": true,
	"status-pages": true, "sw": true, "users": true,
}

// SlugAllowed reports whether slug may be a page's address: its form, its
// length and that it isn't reserved. Whether another page has it is up to
// the database.
func SlugAllowed(slug string) bool {
	return slug != "" && len(slug) <= MaxSlugLength && slugPattern.MatchString(slug) && !reservedSlugs[slug]
}

// accentPattern is a colour as #rrggbb.
var accentPattern = regexp.MustCompile(`^#[0-9a-f]{6}$`)

// slugConstraint is the unique constraint on status_pages.slug.
const slugConstraint = "status_pages_slug_key"

// Service serves the status page routes.
type Service struct {
	pool       *pgxpool.Pool
	q          *store.Queries
	box        *crypt.Box
	log        *slog.Logger
	now        func() time.Time
	secure     func() bool
	publicByIP *ratelimit.Limiter
	unlockByIP *ratelimit.Limiter
}

// New returns a Service backed by pool, keeping page passwords encrypted
// with box. logger defaults to slog.Default().
func New(pool *pgxpool.Pool, box *crypt.Box, logger *slog.Logger) *Service {
	if logger == nil {
		logger = slog.Default()
	}
	return &Service{
		pool: pool, q: store.New(pool), box: box, log: logger.With("area", "statuspage"), now: time.Now,
		secure:     func() bool { return false },
		publicByIP: ratelimit.New(publicEveryIP, publicBurstIP),
		unlockByIP: ratelimit.New(unlockEveryIP, unlockBurstIP),
	}
}

// UseSecure says whether the site runs on https, for the access cookies of
// protected pages: then they are Secure and get the __Host- prefix, as the
// session cookie does.
func (s *Service) UseSecure(secure func() bool) *Service {
	s.secure = secure
	return s
}

// Page is a status page as the API returns it.
type Page struct {
	ID                int64     `json:"id"`
	Slug              string    `json:"slug"`
	Title             string    `json:"title"`
	Description       string    `json:"description"`
	Style             Style     `json:"style"`
	AccentColor       *string   `json:"accent_color"`
	Theme             string    `json:"theme"`
	ShowUptime        bool      `json:"show_uptime"`
	ShowResponseTimes bool      `json:"show_response_times"`
	HistoryDays       int       `json:"history_days"`
	HeaderHTML        string    `json:"header_html"`
	FooterHTML        string    `json:"footer_html"`
	Published         bool      `json:"published"`
	Noindex           bool      `json:"noindex"`
	CustomCSS         string    `json:"custom_css"`
	AllowExternal     bool      `json:"allow_external_resources"`
	PasswordProtected bool      `json:"password_protected"`
	Logo              *Image    `json:"logo"`
	Favicon           *Image    `json:"favicon"`
	CreatedAt         time.Time `json:"created_at"`
	UpdatedAt         time.Time `json:"updated_at"`
}

func pageFrom(row store.StatusPage, images []store.ListStatusPageImageInfoRow) Page {
	p := Page{
		ID:                row.ID,
		Slug:              row.Slug,
		Title:             row.Title,
		Description:       row.Description,
		Style:             Style(row.Style),
		AccentColor:       row.AccentColor,
		Theme:             row.Theme,
		ShowUptime:        row.ShowUptime,
		ShowResponseTimes: row.ShowResponseTimes,
		HistoryDays:       int(row.HistoryDays),
		HeaderHTML:        SanitizeHTML(row.HeaderHtml),
		FooterHTML:        SanitizeHTML(row.FooterHtml),
		Published:         row.Published,
		Noindex:           row.Noindex,
		CustomCSS:         row.CustomCss,
		AllowExternal:     row.AllowExternalResources,
		PasswordProtected: row.PasswordProtected,
		CreatedAt:         row.CreatedAt,
		UpdatedAt:         row.UpdatedAt,
	}
	for _, img := range images {
		if img.StatusPageID != row.ID {
			continue
		}
		info := imageFrom(img)
		switch imageKind(img.Kind) {
		case kindLogo:
			p.Logo = &info
		case kindFavicon:
			p.Favicon = &info
		}
	}
	return p
}

// input is a POST or PATCH body. A missing field keeps its current value
// (PATCH) or gets its default (POST). An empty accent_color removes it, so
// the page uses the theme's colour.
type input struct {
	Slug              *string `json:"slug"`
	Title             *string `json:"title"`
	Description       *string `json:"description"`
	Style             *string `json:"style"`
	AccentColor       *string `json:"accent_color"`
	Theme             *string `json:"theme"`
	ShowUptime        *bool   `json:"show_uptime"`
	ShowResponseTimes *bool   `json:"show_response_times"`
	HistoryDays       *int    `json:"history_days"`
	HeaderHTML        *string `json:"header_html"`
	FooterHTML        *string `json:"footer_html"`
	Published         *bool   `json:"published"`
	Noindex           *bool   `json:"noindex"`
	CustomCSS         *string `json:"custom_css"`
	AllowExternal     *bool   `json:"allow_external_resources"`
	PasswordProtected *bool   `json:"password_protected"`
}

// empty reports whether in changes nothing.
func (in input) empty() bool {
	return in == input{}
}

// values are a page's editable settings. accentColor "" means none.
type values struct {
	slug              string
	title             string
	description       string
	style             Style
	accentColor       string
	theme             string
	showUptime        bool
	showResponseTimes bool
	historyDays       int
	headerHTML        string
	footerHTML        string
	published         bool
	noindex           bool
	customCSS         string
	allowExternal     bool
	passwordProtected bool
}

// defaults are a new page's settings: not published, so it isn't public
// before it is ready, and response times hidden until asked for, as they
// say something about the infrastructure.
func defaults() values {
	return values{style: Styles[0], theme: "auto", showUptime: true, historyDays: DefaultHistoryDays}
}

func valuesFrom(row store.StatusPage) values {
	v := values{
		slug: row.Slug, title: row.Title, description: row.Description, style: Style(row.Style),
		theme: row.Theme, showUptime: row.ShowUptime, showResponseTimes: row.ShowResponseTimes,
		historyDays: int(row.HistoryDays), headerHTML: row.HeaderHtml, footerHTML: row.FooterHtml, published: row.Published, noindex: row.Noindex,
		customCSS: row.CustomCss, allowExternal: row.AllowExternalResources, passwordProtected: row.PasswordProtected,
	}
	if row.AccentColor != nil {
		v.accentColor = *row.AccentColor
	}
	return v
}

// apply copies the fields in sets onto v, trimmed; the slug and the accent
// colour also in lower case.
func (v *values) apply(in input) {
	setString := func(dst *string, src *string) {
		if src != nil {
			*dst = strings.TrimSpace(*src)
		}
	}
	setBool := func(dst *bool, src *bool) {
		if src != nil {
			*dst = *src
		}
	}
	setString(&v.slug, in.Slug)
	v.slug = strings.ToLower(v.slug)
	setString(&v.title, in.Title)
	setString(&v.description, in.Description)
	if in.Style != nil {
		v.style = Style(strings.TrimSpace(*in.Style))
	}
	setString(&v.accentColor, in.AccentColor)
	v.accentColor = strings.ToLower(v.accentColor)
	setString(&v.theme, in.Theme)
	setBool(&v.showUptime, in.ShowUptime)
	setBool(&v.showResponseTimes, in.ShowResponseTimes)
	if in.HistoryDays != nil {
		v.historyDays = *in.HistoryDays
	}
	setString(&v.headerHTML, in.HeaderHTML)
	setString(&v.footerHTML, in.FooterHTML)
	setBool(&v.published, in.Published)
	setBool(&v.noindex, in.Noindex)
	setString(&v.customCSS, in.CustomCSS)
	setBool(&v.allowExternal, in.AllowExternal)
	setBool(&v.passwordProtected, in.PasswordProtected)
}

// validate returns what is wrong with v per field, or nil. A slug another
// page uses is found by the database, on save.
func validate(v values) map[string]string {
	fields := map[string]string{}
	switch {
	case v.slug == "":
		fields["slug"] = "Enter an address."
	case len(v.slug) > MaxSlugLength:
		fields["slug"] = "Use at most " + strconv.Itoa(MaxSlugLength) + " characters."
	case !slugPattern.MatchString(v.slug):
		fields["slug"] = "Use lower-case letters, digits and hyphens, and start and end with a letter or digit."
	case reservedSlugs[v.slug]:
		fields["slug"] = "This address is reserved. Choose another one."
	}
	checkText(fields, "title", v.title, MaxTitleLength, "Enter a title.")
	checkText(fields, "description", v.description, MaxDescriptionLength, "")
	if !slices.Contains(Styles, v.style) {
		fields["style"] = "Choose one of: " + join(Styles) + "."
	}
	if v.accentColor != "" && !accentPattern.MatchString(v.accentColor) {
		fields["accent_color"] = "Use a colour such as #16a34a."
	}
	if !slices.Contains(Themes, v.theme) {
		fields["theme"] = "Choose one of: " + join(Themes) + "."
	}
	if !slices.Contains(HistoryDays, v.historyDays) {
		fields["history_days"] = "Choose one of: " + join(HistoryDays) + " days."
	}
	if msg := checkCSS(v.customCSS); msg != "" {
		fields["custom_css"] = msg
	}
	if msg := checkHTML(v.headerHTML); msg != "" {
		fields["header_html"] = msg
	}
	if msg := checkHTML(v.footerHTML); msg != "" {
		fields["footer_html"] = msg
	}
	if len(fields) == 0 {
		return nil
	}
	return fields
}

// checkText checks a text's length. With required set, an empty text is
// refused with that message.
func checkText(fields map[string]string, field, text string, limit int, required string) {
	switch n := utf8.RuneCountInString(text); {
	case n == 0 && required != "":
		fields[field] = required
	case n > limit:
		fields[field] = "Use at most " + strconv.Itoa(limit) + " characters."
	}
}

// join lists choices for a message: "a, b, c".
func join[T any](choices []T) string {
	parts := make([]string, len(choices))
	for i, c := range choices {
		parts[i] = fmt.Sprint(c)
	}
	return strings.Join(parts, ", ")
}

// errNotFound means the page in the URL doesn't exist.
var errNotFound = errors.New("statuspage: page not found")

// invalidError carries validation problems out of a transaction.
type invalidError struct{ fields map[string]string }

func (e *invalidError) Error() string { return "statuspage: invalid" }

// slugTaken turns a clash on the slug's unique constraint into an
// *invalidError; other errors come back as they are.
func slugTaken(err error) error {
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && pgErr.Code == "23505" && pgErr.ConstraintName == slugConstraint {
		return &invalidError{fields: map[string]string{"slug": "Another status page uses this address."}}
	}
	return err
}

// inTx runs f in a transaction.
func (s *Service) inTx(ctx context.Context, f func(q *store.Queries) error) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error { return f(s.q.WithTx(tx)) })
}

// lock reads a page and locks it until the transaction ends.
func lock(ctx context.Context, q *store.Queries, id int64) (store.StatusPage, error) {
	row, err := q.GetStatusPageForUpdate(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return row, errNotFound
	}
	return row, err
}

// accent is the stored form of an accent colour: NULL for none.
func accent(v values) *string {
	if v.accentColor == "" {
		return nil
	}
	return &v.accentColor
}

// create stores a new page. A validation problem, or a slug another page
// uses, is an *invalidError.
func (s *Service) create(ctx context.Context, v values) (store.StatusPage, error) {
	return s.createIn(ctx, s.q, v)
}

// createIn is create through q, such as in a transaction.
func (s *Service) createIn(ctx context.Context, q *store.Queries, v values) (store.StatusPage, error) {
	if fields := validate(v); fields != nil {
		return store.StatusPage{}, &invalidError{fields: fields}
	}
	row, err := q.CreateStatusPage(ctx, store.CreateStatusPageParams{
		Slug: v.slug, Title: v.title, Description: v.description, Style: string(v.style), AccentColor: accent(v),
		Theme: v.theme, ShowUptime: v.showUptime, ShowResponseTimes: v.showResponseTimes,
		HistoryDays: int32(v.historyDays), HeaderHtml: SanitizeHTML(v.headerHTML), FooterHtml: SanitizeHTML(v.footerHTML), Published: v.published, Noindex: v.noindex, //nolint:gosec // one of HistoryDays
		CustomCss: v.customCSS, AllowExternalResources: v.allowExternal, PasswordProtected: v.passwordProtected, Now: s.now(),
	})
	return row, slugTaken(err)
}

// update applies in to a page. The result is validated as a whole; a
// problem, or a slug another page uses, is an *invalidError.
func (s *Service) update(ctx context.Context, id int64, in input) (store.StatusPage, error) {
	var row store.StatusPage
	err := s.inTx(ctx, func(q *store.Queries) error {
		var err error
		row, err = s.updateIn(ctx, q, id, in)
		return err
	})
	return row, err
}

// updateIn is update in q's transaction.
func (s *Service) updateIn(ctx context.Context, q *store.Queries, id int64, in input) (store.StatusPage, error) {
	var row store.StatusPage
	err := func() error {
		old, err := lock(ctx, q, id)
		if err != nil {
			return err
		}
		v := valuesFrom(old)
		v.apply(in)
		if fields := validate(v); fields != nil {
			return &invalidError{fields: fields}
		}
		row, err = q.UpdateStatusPage(ctx, store.UpdateStatusPageParams{
			ID: id, Slug: v.slug, Title: v.title, Description: v.description, Style: string(v.style), AccentColor: accent(v),
			Theme: v.theme, ShowUptime: v.showUptime, ShowResponseTimes: v.showResponseTimes,
			HistoryDays: int32(v.historyDays), HeaderHtml: SanitizeHTML(v.headerHTML), FooterHtml: SanitizeHTML(v.footerHTML), Published: v.published, Noindex: v.noindex, //nolint:gosec // one of HistoryDays
			CustomCss: v.customCSS, AllowExternalResources: v.allowExternal, PasswordProtected: v.passwordProtected, Now: s.now(),
		})
		return err
	}()
	return row, slugTaken(err)
}

// remove deletes a page with its layout and images.
func (s *Service) remove(ctx context.Context, id int64) error {
	n, err := s.q.DeleteStatusPage(ctx, id)
	if err != nil {
		return err
	}
	if n == 0 {
		return errNotFound
	}
	return nil
}
