package display

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// A rotation is one screen that shows several displays in turn: an
// ordered list of displays, each shown for its own number of seconds. It
// has its own address and access, by the displays' rules: a public
// rotation is opened by its public link at /rotation/{slug} and shows only
// public displays, a token rotation is opened with a token at
// /rotation/t/{token} and may show any. With stop_on_problem on, a screen
// stays on a display that shows a problem until it is resolved.
//
// A screen reads the data of all of a rotation's displays at once and
// keeps it current with one stream, so switching between them opens
// nothing new (rotation_screen.go).

// Rotation limits.
const (
	MaxRotationDisplays = 20
	MinRotationSeconds  = 5
	MaxRotationSeconds  = 3600
)

const rotationSlugConstraint = "display_rotations_slug_key"

// Rotation is a rotation as the admin API shows it. Displays is set when
// listed: how many displays it shows. Items is set when read on its own.
type Rotation struct {
	ID            int64          `json:"id"`
	Slug          string         `json:"slug"`
	Name          string         `json:"name"`
	Access        string         `json:"access"`
	StopOnProblem bool           `json:"stop_on_problem"`
	CreatedAt     time.Time      `json:"created_at"`
	UpdatedAt     time.Time      `json:"updated_at"`
	Displays      *int64         `json:"displays,omitempty"`
	Items         []RotationItem `json:"items,omitempty"`
}

// RotationItem is a display in a rotation, with how long it shows.
type RotationItem struct {
	DisplayID int64 `json:"display_id"`
	Seconds   int   `json:"seconds"`
}

func rotationFrom(row store.DisplayRotation) Rotation {
	return Rotation{
		ID: row.ID, Slug: row.Slug, Name: row.Name, Access: row.Access, StopOnProblem: row.StopOnProblem,
		CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
	}
}

// rotationInput is the body of POST and PATCH /api/display-rotations: a
// field left out keeps its value (PATCH) or gets its default (POST).
// Items, when sent, replace the rotation's displays.
type rotationInput struct {
	Slug          *string         `json:"slug"`
	Name          *string         `json:"name"`
	Access        *string         `json:"access"`
	StopOnProblem *bool           `json:"stop_on_problem"`
	Items         *[]RotationItem `json:"items"`
}

func (in rotationInput) empty() bool {
	return in.Slug == nil && in.Name == nil && in.Access == nil && in.StopOnProblem == nil && in.Items == nil
}

// rotationValues are a rotation's editable settings.
type rotationValues struct {
	slug          string
	name          string
	access        string
	stopOnProblem bool
	items         []RotationItem
}

func rotationDefaults() rotationValues {
	return rotationValues{access: defaultAccess, stopOnProblem: true, items: []RotationItem{}}
}

func (v *rotationValues) apply(in rotationInput) {
	if in.Slug != nil {
		v.slug = strings.ToLower(strings.TrimSpace(*in.Slug))
	}
	if in.Name != nil {
		v.name = strings.TrimSpace(*in.Name)
	}
	if in.Access != nil {
		v.access = strings.TrimSpace(*in.Access)
	}
	if in.StopOnProblem != nil {
		v.stopOnProblem = *in.StopOnProblem
	}
	if in.Items != nil {
		v.items = *in.Items
		if v.items == nil {
			v.items = []RotationItem{}
		}
	}
}

// validateRotation returns what is wrong with v per field, or nil. Which
// displays exist, and whether a public rotation's are public, is checked
// on save, with the displays locked.
func validateRotation(v rotationValues) map[string]string {
	fields := map[string]string{}
	checkSlug(fields, v.slug)
	checkName(fields, v.name)
	if !slices.Contains(Access, v.access) {
		fields["access"] = "Choose one of: " + join(Access) + "."
	}
	if len(v.items) > MaxRotationDisplays {
		fields["items"] = fmt.Sprintf("A rotation shows at most %d displays.", MaxRotationDisplays)
	}
	seen := map[int64]bool{}
	for i, it := range v.items {
		at := "items." + strconv.Itoa(i)
		if seen[it.DisplayID] {
			fields[at+".display_id"] = "This display is in the rotation already."
		}
		seen[it.DisplayID] = true
		if it.Seconds < MinRotationSeconds || it.Seconds > MaxRotationSeconds {
			fields[at+".seconds"] = fmt.Sprintf("Use %d to %d seconds.", MinRotationSeconds, MaxRotationSeconds)
		}
	}
	if len(fields) == 0 {
		return nil
	}
	return fields
}

// checkItems locks a rotation's displays and returns what is wrong with
// them: a display that doesn't exist, or a private one in a public
// rotation.
func checkItems(ctx context.Context, q *store.Queries, v rotationValues) (map[string]string, error) {
	if len(v.items) == 0 {
		return nil, nil
	}
	ids := make([]int64, len(v.items))
	for i, it := range v.items {
		ids[i] = it.DisplayID
	}
	rows, err := q.LockDisplays(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("lock displays: %w", err)
	}
	access := make(map[int64]string, len(rows))
	for _, r := range rows {
		access[r.ID] = r.Access
	}
	fields := map[string]string{}
	for i, it := range v.items {
		at := "items." + strconv.Itoa(i) + ".display_id"
		a, ok := access[it.DisplayID]
		switch {
		case !ok:
			fields[at] = "This display doesn't exist."
		case v.access == accessPublic && a != accessPublic:
			fields[at] = "A public rotation shows only public displays. Give the rotation token access, or take this display out."
		}
	}
	if len(fields) == 0 {
		return nil, nil
	}
	return fields, nil
}

// rotationSlugTaken turns a clash on the slug's unique constraint into an
// *invalidError; other errors come back as they are.
func rotationSlugTaken(err error) error {
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && pgErr.Code == "23505" && pgErr.ConstraintName == rotationSlugConstraint {
		return &invalidError{fields: map[string]string{"slug": "Another rotation uses this address."}}
	}
	return err
}

// lockRotation reads a rotation and locks it until the transaction ends.
func lockRotation(ctx context.Context, q *store.Queries, id int64) (store.DisplayRotation, error) {
	row, err := q.GetRotationForUpdate(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return row, errNotFound
	}
	return row, err
}

// saveRotation validates v and writes it: a new rotation when id is 0.
func (s *Service) saveRotation(ctx context.Context, id int64, in rotationInput, v rotationValues) (Rotation, error) {
	var out Rotation
	err := s.inTx(ctx, func(q *store.Queries) error {
		if id != 0 {
			old, err := lockRotation(ctx, q, id)
			if err != nil {
				return err
			}
			items, err := q.ListRotationItems(ctx, id)
			if err != nil {
				return err
			}
			v = rotationValues{slug: old.Slug, name: old.Name, access: old.Access, stopOnProblem: old.StopOnProblem, items: itemsFrom(items)}
			v.apply(in)
		}
		if fields := validateRotation(v); fields != nil {
			return &invalidError{fields: fields}
		}
		fields, err := checkItems(ctx, q, v)
		if err != nil {
			return err
		}
		if fields != nil {
			return &invalidError{fields: fields}
		}
		var row store.DisplayRotation
		if id == 0 {
			row, err = q.CreateRotation(ctx, store.CreateRotationParams{
				Slug: v.slug, Name: v.name, Access: v.access, StopOnProblem: v.stopOnProblem, Now: s.now(),
			})
		} else {
			row, err = q.UpdateRotation(ctx, store.UpdateRotationParams{
				ID: id, Slug: v.slug, Name: v.name, Access: v.access, StopOnProblem: v.stopOnProblem, Now: s.now(),
			})
		}
		if err != nil {
			return err
		}
		if err := q.DeleteRotationItems(ctx, row.ID); err != nil {
			return err
		}
		ids := make([]int64, len(v.items))
		seconds := make([]int32, len(v.items))
		for i, it := range v.items {
			ids[i], seconds[i] = it.DisplayID, int32(it.Seconds) //nolint:gosec // validated to 5..3600
		}
		if len(ids) > 0 {
			if err := q.AddRotationItems(ctx, store.AddRotationItemsParams{RotationID: row.ID, DisplayIds: ids, Seconds: seconds}); err != nil {
				return err
			}
		}
		out = rotationFrom(row)
		out.Items = v.items
		if id == 0 {
			return nil
		}
		return notifyRotationChanged(ctx, q, id, 0)
	})
	return out, rotationSlugTaken(err)
}

func itemsFrom(rows []store.ListRotationItemsRow) []RotationItem {
	items := make([]RotationItem, len(rows))
	for i, r := range rows {
		items[i] = RotationItem{DisplayID: r.Display.ID, Seconds: int(r.Seconds)}
	}
	return items
}

// removeRotation deletes a rotation with its items and tokens.
func (s *Service) removeRotation(ctx context.Context, id int64) error {
	return s.inTx(ctx, func(q *store.Queries) error {
		n, err := q.DeleteRotation(ctx, id)
		if err != nil {
			return err
		}
		if n == 0 {
			return errNotFound
		}
		return notifyRotationChanged(ctx, q, id, 0)
	})
}

// rotationRoutes are the admin routes of rotations; admin wraps each.
func (s *Service) rotationRoutes(admin func(http.HandlerFunc) http.Handler) map[string]http.Handler {
	return map[string]http.Handler{
		"GET /api/display-rotations":                        admin(s.serveRotations),
		"POST /api/display-rotations":                       admin(s.serveCreateRotation),
		"GET /api/display-rotations/{id}":                   admin(s.serveRotation),
		"PATCH /api/display-rotations/{id}":                 admin(s.serveUpdateRotation),
		"DELETE /api/display-rotations/{id}":                admin(s.serveDeleteRotation),
		"GET /api/display-rotations/{id}/tokens":            admin(s.serveRotationTokens),
		"POST /api/display-rotations/{id}/tokens":           admin(s.serveCreateRotationToken),
		"DELETE /api/display-rotations/{id}/tokens/{token}": admin(s.serveRevokeRotationToken),
	}
}

func (s *Service) serveRotations(w http.ResponseWriter, r *http.Request) {
	rows, err := s.q.ListRotations(r.Context())
	if err != nil {
		s.internalError(w, r, fmt.Errorf("list rotations: %w", err))
		return
	}
	out := make([]Rotation, len(rows))
	for i, row := range rows {
		out[i] = rotationFrom(row.DisplayRotation)
		out[i].Displays = &row.Displays
	}
	writeJSON(w, http.StatusOK, map[string][]Rotation{"rotations": out})
}

// serveCreateRotation stores a new rotation. slug and name are required;
// the rest has defaults.
func (s *Service) serveCreateRotation(w http.ResponseWriter, r *http.Request) {
	var in rotationInput
	if !readJSON(w, r, &in) {
		return
	}
	v := rotationDefaults()
	v.apply(in)
	rot, err := s.saveRotation(r.Context(), 0, in, v)
	if s.writeRotationFailure(w, r, err) {
		return
	}
	writeJSON(w, http.StatusCreated, map[string]Rotation{"rotation": rot})
}

// serveRotation answers with a rotation and its items.
func (s *Service) serveRotation(w http.ResponseWriter, r *http.Request) {
	id, ok := rotationID(w, r)
	if !ok {
		return
	}
	row, err := s.q.GetRotation(r.Context(), id)
	if err != nil {
		s.writeRotationFailure(w, r, notFound(err))
		return
	}
	items, err := s.q.ListRotationItems(r.Context(), id)
	if err != nil {
		s.internalError(w, r, fmt.Errorf("list rotation items: %w", err))
		return
	}
	rot := rotationFrom(row)
	rot.Items = itemsFrom(items)
	writeJSON(w, http.StatusOK, map[string]Rotation{"rotation": rot})
}

// serveUpdateRotation changes the fields that are sent and keeps the rest.
func (s *Service) serveUpdateRotation(w http.ResponseWriter, r *http.Request) {
	id, ok := rotationID(w, r)
	if !ok {
		return
	}
	var in rotationInput
	if !readJSON(w, r, &in) {
		return
	}
	if in.empty() {
		writeError(w, http.StatusBadRequest, apiError{Error: "Send at least one field to change."})
		return
	}
	rot, err := s.saveRotation(r.Context(), id, in, rotationValues{})
	if s.writeRotationFailure(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]Rotation{"rotation": rot})
}

func (s *Service) serveDeleteRotation(w http.ResponseWriter, r *http.Request) {
	id, ok := rotationID(w, r)
	if !ok {
		return
	}
	if s.writeRotationFailure(w, r, s.removeRotation(r.Context(), id)) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// writeRotationFailure answers for err, as writeFailure does for a
// display, and reports whether there was one.
func (s *Service) writeRotationFailure(w http.ResponseWriter, r *http.Request, err error) bool {
	if errors.Is(err, errNotFound) {
		writeRotationNotFound(w)
		return true
	}
	return s.writeFailure(w, r, err)
}

func writeRotationNotFound(w http.ResponseWriter) {
	writeError(w, http.StatusNotFound, apiError{Error: "This rotation doesn't exist."})
}

// rotationID reads the {id} path value, or answers 404 and returns false.
func rotationID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeRotationNotFound(w)
		return 0, false
	}
	return id, true
}
