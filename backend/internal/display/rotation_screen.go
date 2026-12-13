package display

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/events"
	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// What a rotation's screen reads, at /api/public/rotations/{slug} or
// /api/rotation-token/{token}: the rotation, and the data of each of its
// displays in order, each as its own screen would read it (view.go), so a
// public display in a token rotation shows what its public link would.
// A public rotation skips a display that isn't public, should one get in.
//
// Its stream serves all of them at once: each event of a display carries
// "screen", the display's place in screens, beside what the display's own
// stream would send. "notices" comes once for all, and "changed" when the
// rotation or any of its displays changed: the screen reads everything
// again.

// RotationScreen is a rotation's data.
type RotationScreen struct {
	Rotation RotationSettings `json:"rotation"`
	Screens  []RotationShown  `json:"screens"`
}

// RotationSettings are a rotation's settings, as its screen sees them.
type RotationSettings struct {
	Slug          string `json:"slug"`
	Name          string `json:"name"`
	Access        string `json:"access"`
	StopOnProblem bool   `json:"stop_on_problem"`
	// The newest change of the rotation or one of its displays, as hello
	// names it.
	UpdatedAt time.Time `json:"updated_at"`
}

// RotationShown is a display in a rotation's data: how long it shows, and
// its data.
type RotationShown struct {
	Seconds int `json:"seconds"`
	Screen  any `json:"screen"`
}

// openedRotation is a rotation a screen opened, with the displays it
// shows: by its public link (tokenID 0) or with a token.
type openedRotation struct {
	row     store.DisplayRotation
	tokenID int64
	items   []store.ListRotationItemsRow
}

// stamp is the newest change of the rotation or one of its displays.
func (o openedRotation) stamp() time.Time {
	t := o.row.UpdatedAt
	for _, it := range o.items {
		if it.Display.UpdatedAt.After(t) {
			t = it.Display.UpdatedAt
		}
	}
	return t
}

// withItems reads the displays a rotation shows.
func (s *Service) withItems(ctx context.Context, row store.DisplayRotation, tokenID int64) (openedRotation, error) {
	rows, err := s.q.ListRotationItems(ctx, row.ID)
	if err != nil {
		return openedRotation{}, fmt.Errorf("list rotation items: %w", err)
	}
	items := rows[:0]
	for _, r := range rows {
		if row.Access == accessPublic && r.Display.Access != accessPublic {
			continue
		}
		items = append(items, r)
	}
	return openedRotation{row: row, tokenID: tokenID, items: items}, nil
}

// openPublicRotation reads the rotation at slug when its access is
// public. A token rotation is as unknown as a slug no rotation has.
func (s *Service) openPublicRotation(ctx context.Context, slug string) (openedRotation, error) {
	row, err := s.q.GetRotationBySlug(ctx, slug)
	if err != nil {
		return openedRotation{}, notFound(err)
	}
	if row.Access != accessPublic {
		return openedRotation{}, errNotFound
	}
	return s.withItems(ctx, row, 0)
}

// openTokenRotation reads the rotation a token opens.
func (s *Service) openTokenRotation(ctx context.Context, token string) (openedRotation, error) {
	row, tokenID, err := s.rotationByToken(ctx, token)
	if err != nil {
		return openedRotation{}, err
	}
	return s.withItems(ctx, row, tokenID)
}

func (s *Service) servePublicRotation(w http.ResponseWriter, r *http.Request) {
	o, err := s.openPublicRotation(r.Context(), r.PathValue("slug"))
	s.serveRotationScreen(w, r, o, err)
}

func (s *Service) serveTokenRotation(w http.ResponseWriter, r *http.Request) {
	o, err := s.openTokenRotation(r.Context(), r.PathValue("token"))
	if err == nil && !s.allowToken(w, "r"+strconv.FormatInt(o.tokenID, 10)) {
		return
	}
	s.serveRotationScreen(w, r, o, err)
}

// serveRotationScreen answers with an opened rotation's data. HEAD only
// says whether it is there.
func (s *Service) serveRotationScreen(w http.ResponseWriter, r *http.Request, o openedRotation, err error) {
	if err != nil {
		s.writeOpenFailure(w, r, err)
		return
	}
	if r.Method == http.MethodHead {
		w.WriteHeader(http.StatusOK)
		return
	}
	out := RotationScreen{
		Rotation: RotationSettings{
			Slug: o.row.Slug, Name: o.row.Name, Access: o.row.Access, StopOnProblem: o.row.StopOnProblem, UpdatedAt: o.stamp(),
		},
		Screens: make([]RotationShown, len(o.items)),
	}
	for i, it := range o.items {
		data, err := s.screen(r.Context(), it.Display)
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		out.Screens[i] = RotationShown{Seconds: int(it.Seconds), Screen: data}
	}
	w.Header().Set(versionHeader, s.version)
	writeJSON(w, http.StatusOK, out)
}

func (s *Service) servePublicRotationStream(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	s.serveStream(w, r, func(ctx context.Context) (streamTarget, error) {
		o, err := s.openPublicRotation(ctx, slug)
		return s.rotationTarget(o), err
	})
}

func (s *Service) serveTokenRotationStream(w http.ResponseWriter, r *http.Request) {
	token := r.PathValue("token")
	s.serveStream(w, r, func(ctx context.Context) (streamTarget, error) {
		o, err := s.openTokenRotation(ctx, token)
		return s.rotationTarget(o), err
	})
}

// rotationTarget is an opened rotation as a stream serves it.
func (s *Service) rotationTarget(o openedRotation) streamTarget {
	return streamTarget{
		stamp: o.stamp(), logKey: "rotation_id", logID: o.row.ID,
		filter: func(ctx context.Context) (eventFilter, error) {
			f := &rotationFilter{rotationID: o.row.ID, tokenID: o.tokenID, screens: make([]*filter, len(o.items))}
			for i, it := range o.items {
				sf, err := s.newFilter(ctx, opened{row: it.Display})
				if err != nil {
					return nil, err
				}
				f.screens[i] = sf
			}
			return f, nil
		},
	}
}

// rotationFilter is the filter of a rotation's stream: the filters of its
// displays, by their place.
type rotationFilter struct {
	rotationID int64
	tokenID    int64
	screens    []*filter
}

func (f *rotationFilter) events(n events.Notification) ([]streamEvent, bool) {
	if n.Channel == ChangedChannel {
		var c changeNotice
		if json.Unmarshal([]byte(n.Payload), &c) != nil {
			return nil, false
		}
		if c.RotationID != 0 {
			if c.RotationID != f.rotationID || (c.TokenID != 0 && c.TokenID != f.tokenID) {
				return nil, false
			}
			return []streamEvent{{name: "changed", data: []byte("{}")}}, true
		}
	}
	var out []streamEvent
	notices := false
	for i, sf := range f.screens {
		name, data, end := sf.apply(n)
		switch {
		case name == "":
			continue
		case end:
			return []streamEvent{{name: "changed", data: []byte("{}")}}, true
		case name == "notices":
			if !notices {
				out = append(out, streamEvent{name: name, data: data})
				notices = true
			}
		default:
			out = append(out, streamEvent{name: name, data: onScreen(data, i)})
		}
	}
	return out, false
}

// onScreen adds "screen": i to an event's data, a JSON object.
func onScreen(data []byte, i int) []byte {
	head := `{"screen":` + strconv.Itoa(i)
	if len(data) < 2 || string(data) == "{}" {
		return []byte(head + "}")
	}
	return append([]byte(head+","), data[1:]...)
}
