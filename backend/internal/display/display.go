// Package display owns the wall displays: pages meant to run full screen on
// an office TV or monitor. Each has its own address (slug), a template, how
// a screen gets in, settings that keep a screen healthy over weeks, and
// contents: groups of monitors and a list of servers. It serves the admin
// routes under /api/displays, and the routes a screen opens a display by:
// its public link, or a display token (access.go).
//
// Displays show servers, which only admins manage, so only admins manage
// displays.
package display

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata" // dim schedules name a time zone, which needs the zone database
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DanericNetwork/statusly/backend/internal/events"
	"github.com/DanericNetwork/statusly/backend/internal/ratelimit"
	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// Limits.
const (
	MaxSlugLength = 64
	MaxNameLength = 100
)

// Template is how a display lays out what it shows. The web app has one
// component per template, so adding a template takes a new value here, in
// Templates, and that component; the database only checks that a template
// is set.
type Template string

// The templates.
const (
	// TemplateOverview shows every monitor and server at a glance.
	TemplateOverview Template = "overview"
	// TemplateServerWall shows the servers with their resource use. Those
	// are internal, so only a display that asks for a token may use it.
	TemplateServerWall Template = "server_wall"
	// TemplateIncidentFocus stays calm while all is well and puts what is
	// down front and centre.
	TemplateIncidentFocus Template = "incident_focus"
)

// Templates are the templates a display may use, the default first.
var Templates = []Template{TemplateOverview, TemplateServerWall, TemplateIncidentFocus}

// Access is how a screen gets in: by the display's public link, or with a
// display token.
var Access = []string{"public", "token"}

// Themes are the colour schemes a display may use. A display runs
// unattended on one screen, so there is no "follow the system".
var Themes = []string{"dark", "light"}

// Alerts are how a display draws attention to a monitor that goes down or a
// server that goes offline.
var Alerts = []string{"off", "pulse", "banner"}

// maxAlertRepeat is the longest an alert waits to play again, in minutes.
const maxAlertRepeat = 1440

// Defaults: a new display asks for a token, so it isn't public before it is
// meant to be, is dark, as most office screens look best that way, and
// shifts its pixels to spare the screen.
const (
	defaultAccess = "token"
	defaultTheme  = "dark"
	defaultAlert  = "off"
)

// slugPattern is lower-case letters, digits and hyphens, starting and
// ending with a letter or digit. The migration checks the same.
var slugPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`)

// clockPattern is a time of day as HH:MM, 00:00 to 23:59. The migration
// checks the same.
var clockPattern = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

// reservedSlug is the start of the token links' path, /display/t/{token},
// so no display can have it as its address.
const reservedSlug = "t"

// slugConstraint is the unique constraint on displays.slug.
const slugConstraint = "displays_slug_key"

// Service serves the display routes.
type Service struct {
	pool *pgxpool.Pool
	q    *store.Queries
	log  *slog.Logger
	now  func() time.Time
	// hub and servers are set by UseLive and UseServers.
	hub     *events.Hub
	servers ServerReader
	// version is set by UseVersion.
	version string
	// The limits of the screens' routes (access.go).
	readByIP    *ratelimit.Limiter
	readByToken *ratelimit.Limiter
	streamByIP  *ratelimit.Limiter
}

// New returns a Service backed by pool. logger defaults to slog.Default().
func New(pool *pgxpool.Pool, logger *slog.Logger) *Service {
	if logger == nil {
		logger = slog.Default()
	}
	return &Service{
		pool: pool, q: store.New(pool), log: logger, now: time.Now,
		readByIP:    ratelimit.New(readEveryIP, readBurstIP),
		readByToken: ratelimit.New(readEveryToken, readBurstToken),
		streamByIP:  ratelimit.New(streamEveryIP, streamBurstIP),
	}
}

// DimSchedule is when a display dims its screen: from Start to End, times
// of day as HH:MM in TimeZone. An End before the Start runs past midnight.
type DimSchedule struct {
	Start    string `json:"start"`
	End      string `json:"end"`
	TimeZone string `json:"time_zone"`
}

// Display is a display as the API returns it. DimSchedule is nil when the
// display never dims.
type Display struct {
	ID         int64  `json:"id"`
	Slug       string `json:"slug"`
	Name       string `json:"name"`
	Template   string `json:"template"`
	Access     string `json:"access"`
	Theme      string `json:"theme"`
	LowPower   bool   `json:"low_power"`
	PixelShift bool   `json:"pixel_shift"`
	Alert      string `json:"alert"`
	// AlertRepeatMinutes is how often an alert plays again while its
	// problem lasts; 0 never.
	AlertRepeatMinutes int32        `json:"alert_repeat_minutes"`
	DimSchedule        *DimSchedule `json:"dim_schedule"`
	CreatedAt          time.Time    `json:"created_at"`
	UpdatedAt          time.Time    `json:"updated_at"`
}

func displayFrom(row store.Display) Display {
	return Display{
		ID: row.ID, Slug: row.Slug, Name: row.Name, Template: row.Template, Access: row.Access, Theme: row.Theme,
		LowPower: row.LowPower, PixelShift: row.PixelShift, DimSchedule: scheduleFrom(row),
		Alert: row.Alert, AlertRepeatMinutes: row.AlertRepeatMinutes,
		CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
	}
}

func scheduleFrom(row store.Display) *DimSchedule {
	if row.DimStart == nil || row.DimEnd == nil || row.DimTimeZone == nil {
		return nil
	}
	return &DimSchedule{Start: *row.DimStart, End: *row.DimEnd, TimeZone: *row.DimTimeZone}
}

// optionalSchedule is the dim_schedule of a POST or PATCH body: left out
// (set false), null to turn dimming off, or a schedule.
type optionalSchedule struct {
	set   bool
	value *DimSchedule
}

func (o *optionalSchedule) UnmarshalJSON(b []byte) error {
	o.set = true
	if string(b) == "null" {
		o.value = nil
		return nil
	}
	o.value = &DimSchedule{}
	return json.Unmarshal(b, o.value)
}

// input is a POST or PATCH body. A missing field keeps its current value
// (PATCH) or gets its default (POST).
type input struct {
	Slug               *string          `json:"slug"`
	Name               *string          `json:"name"`
	Template           *string          `json:"template"`
	Access             *string          `json:"access"`
	Theme              *string          `json:"theme"`
	LowPower           *bool            `json:"low_power"`
	PixelShift         *bool            `json:"pixel_shift"`
	Alert              *string          `json:"alert"`
	AlertRepeatMinutes *int32           `json:"alert_repeat_minutes"`
	DimSchedule        optionalSchedule `json:"dim_schedule"`
}

// empty reports whether in changes nothing.
func (in input) empty() bool {
	return in == input{}
}

// values are a display's editable settings. dim is nil when it never dims.
type values struct {
	slug        string
	name        string
	template    Template
	access      string
	theme       string
	lowPower    bool
	pixelShift  bool
	alert       string
	alertRepeat int32
	dim         *DimSchedule
}

func defaults() values {
	return values{template: Templates[0], access: defaultAccess, theme: defaultTheme, pixelShift: true, alert: defaultAlert}
}

func valuesFrom(row store.Display) values {
	return values{
		slug: row.Slug, name: row.Name, template: Template(row.Template), access: row.Access, theme: row.Theme,
		lowPower: row.LowPower, pixelShift: row.PixelShift, dim: scheduleFrom(row),
		alert: row.Alert, alertRepeat: row.AlertRepeatMinutes,
	}
}

// apply copies the fields in sets onto v, trimmed; the slug also in lower
// case.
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
	setString(&v.name, in.Name)
	if in.Template != nil {
		v.template = Template(strings.TrimSpace(*in.Template))
	}
	setString(&v.access, in.Access)
	setString(&v.theme, in.Theme)
	setBool(&v.lowPower, in.LowPower)
	setBool(&v.pixelShift, in.PixelShift)
	setString(&v.alert, in.Alert)
	if in.AlertRepeatMinutes != nil {
		v.alertRepeat = *in.AlertRepeatMinutes
	}
	if in.DimSchedule.set {
		v.dim = nil
		if s := in.DimSchedule.value; s != nil {
			v.dim = &DimSchedule{
				Start: strings.TrimSpace(s.Start), End: strings.TrimSpace(s.End), TimeZone: strings.TrimSpace(s.TimeZone),
			}
		}
	}
}

// validate returns what is wrong with v per field, or nil. A slug another
// display uses is found by the database, on save.
func validate(v values) map[string]string {
	fields := map[string]string{}
	checkSlug(fields, v.slug)
	checkName(fields, v.name)
	if !slices.Contains(Templates, v.template) {
		fields["template"] = "Choose one of: " + join(Templates) + "."
	}
	if v.template == TemplateServerWall && v.access == accessPublic {
		fields["template"] = "The server wall shows internal metrics, so it needs a display with token access."
	}
	if !slices.Contains(Access, v.access) {
		fields["access"] = "Choose one of: " + join(Access) + "."
	}
	if !slices.Contains(Themes, v.theme) {
		fields["theme"] = "Choose one of: " + join(Themes) + "."
	}
	if !slices.Contains(Alerts, v.alert) {
		fields["alert"] = "Choose one of: " + join(Alerts) + "."
	}
	if v.alertRepeat < 0 || v.alertRepeat > maxAlertRepeat {
		fields["alert_repeat_minutes"] = "Use a number of minutes from 0 to " + strconv.Itoa(maxAlertRepeat) + "."
	}
	if v.dim != nil {
		checkSchedule(fields, *v.dim)
	}
	if len(fields) == 0 {
		return nil
	}
	return fields
}

// checkSlug adds what is wrong with a display's or a rotation's slug to
// fields.
func checkSlug(fields map[string]string, slug string) {
	switch {
	case slug == "":
		fields["slug"] = "Enter an address."
	case len(slug) > MaxSlugLength:
		fields["slug"] = "Use at most " + strconv.Itoa(MaxSlugLength) + " characters."
	case !slugPattern.MatchString(slug):
		fields["slug"] = "Use lower-case letters, digits and hyphens, and start and end with a letter or digit."
	case slug == reservedSlug:
		fields["slug"] = "This address is taken by the token links. Use another one."
	}
}

// checkName adds what is wrong with a display's or a rotation's name to
// fields.
func checkName(fields map[string]string, name string) {
	switch n := utf8.RuneCountInString(name); {
	case n == 0:
		fields["name"] = "Enter a name."
	case n > MaxNameLength:
		fields["name"] = "Use at most " + strconv.Itoa(MaxNameLength) + " characters."
	}
}

// checkSchedule adds what is wrong with a dim schedule to fields, as
// "dim_schedule.start" and so on.
func checkSchedule(fields map[string]string, s DimSchedule) {
	const msg = "Use a time such as 22:00."
	if !clockPattern.MatchString(s.Start) {
		fields["dim_schedule.start"] = msg
	}
	switch {
	case !clockPattern.MatchString(s.End):
		fields["dim_schedule.end"] = msg
	case s.End == s.Start:
		fields["dim_schedule.end"] = "End at another time than the start."
	}
	if !validTimeZone(s.TimeZone) {
		fields["dim_schedule.time_zone"] = "Choose a time zone such as Europe/Amsterdam."
	}
}

// validTimeZone reports whether name is a time zone of the zone database.
// "Local" and "" are refused: they mean the server's own zone, which can
// change when the server moves.
func validTimeZone(name string) bool {
	if name == "" || name == "Local" {
		return false
	}
	_, err := time.LoadLocation(name)
	return err == nil
}

// join lists choices for a message: "a, b, c".
func join[T any](choices []T) string {
	parts := make([]string, len(choices))
	for i, c := range choices {
		parts[i] = fmt.Sprint(c)
	}
	return strings.Join(parts, ", ")
}

// errNotFound means the display in the URL doesn't exist.
var errNotFound = errors.New("display: not found")

// invalidError carries validation problems out of a transaction.
type invalidError struct{ fields map[string]string }

func (e *invalidError) Error() string { return "display: invalid" }

// slugTaken turns a clash on the slug's unique constraint into an
// *invalidError; other errors come back as they are.
func slugTaken(err error) error {
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && pgErr.Code == "23505" && pgErr.ConstraintName == slugConstraint {
		return &invalidError{fields: map[string]string{"slug": "Another display uses this address."}}
	}
	return err
}

// inTx runs f in a transaction.
func (s *Service) inTx(ctx context.Context, f func(q *store.Queries) error) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error { return f(s.q.WithTx(tx)) })
}

// lock reads a display and locks it until the transaction ends.
func lock(ctx context.Context, q *store.Queries, id int64) (store.Display, error) {
	row, err := q.GetDisplayForUpdate(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return row, errNotFound
	}
	return row, err
}

// schedule is the stored form of a dim schedule: three NULLs for none.
func schedule(v values) (start, end, zone *string) {
	if v.dim == nil {
		return nil, nil, nil
	}
	return &v.dim.Start, &v.dim.End, &v.dim.TimeZone
}

// create stores a new display. A validation problem, or a slug another
// display uses, is an *invalidError.
func (s *Service) create(ctx context.Context, v values) (store.Display, error) {
	if fields := validate(v); fields != nil {
		return store.Display{}, &invalidError{fields: fields}
	}
	start, end, zone := schedule(v)
	row, err := s.q.CreateDisplay(ctx, store.CreateDisplayParams{
		Slug: v.slug, Name: v.name, Template: string(v.template), Access: v.access, Theme: v.theme,
		LowPower: v.lowPower, PixelShift: v.pixelShift, Alert: v.alert, AlertRepeatMinutes: v.alertRepeat, DimStart: start, DimEnd: end, DimTimeZone: zone, Now: s.now(),
	})
	return row, slugTaken(err)
}

// update applies in to a display. The result is validated as a whole; a
// problem, or a slug another display uses, is an *invalidError.
func (s *Service) update(ctx context.Context, id int64, in input) (store.Display, error) {
	var row store.Display
	err := s.inTx(ctx, func(q *store.Queries) error {
		old, err := lock(ctx, q, id)
		if err != nil {
			return err
		}
		v := valuesFrom(old)
		v.apply(in)
		if fields := validate(v); fields != nil {
			return &invalidError{fields: fields}
		}
		if v.access != accessPublic && old.Access == accessPublic {
			if err := keepPublic(ctx, q, id); err != nil {
				return err
			}
		}
		start, end, zone := schedule(v)
		row, err = q.UpdateDisplay(ctx, store.UpdateDisplayParams{
			ID: id, Slug: v.slug, Name: v.name, Template: string(v.template), Access: v.access, Theme: v.theme,
			LowPower: v.lowPower, PixelShift: v.pixelShift, Alert: v.alert, AlertRepeatMinutes: v.alertRepeat, DimStart: start, DimEnd: end, DimTimeZone: zone, Now: s.now(),
		})
		if err != nil {
			return err
		}
		return notifyChanged(ctx, q, id, 0)
	})
	return row, slugTaken(err)
}

// remove deletes a display with its contents and tokens.
func (s *Service) remove(ctx context.Context, id int64) error {
	return s.inTx(ctx, func(q *store.Queries) error {
		n, err := q.DeleteDisplay(ctx, id)
		if err != nil {
			return err
		}
		if n == 0 {
			return errNotFound
		}
		return notifyChanged(ctx, q, id, 0)
	})
}

// keepPublic refuses to make a display private while a public rotation
// shows it: a public rotation shows only public displays.
func keepPublic(ctx context.Context, q *store.Queries, id int64) error {
	names, err := q.PublicRotationsWithDisplay(ctx, id)
	if err != nil {
		return err
	}
	if len(names) == 0 {
		return nil
	}
	return &invalidError{fields: map[string]string{
		"access": fmt.Sprintf("The public rotation %q shows this display. Take it out of that rotation, or give the rotation token access, first.", names[0]),
	}}
}
