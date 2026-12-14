package statuspage

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/maintenance"
	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// The public history: what ended in the last historyWindow, historyPageSize
// entries per page.
const (
	historyWindow   = 90 * day
	historyPageSize = 20
)

// PublicHistory is one page of a status page's history: its resolved
// incidents and finished maintenance, the latest to end first. Pages is
// how many pages there are, at least 1.
type PublicHistory struct {
	Items []PublicHistoryItem `json:"items"`
	Page  int                 `json:"page"`
	Pages int                 `json:"pages"`
}

// PublicHistoryItem is either a resolved incident or a finished
// maintenance occurrence; the other one is left out.
type PublicHistoryItem struct {
	Incident    *PublicIncident    `json:"incident,omitempty"`
	Maintenance *PublicMaintenance `json:"maintenance,omitempty"`
	// incidentID is the incident's id, to read its timeline; not public.
	incidentID int64
}

// ended is when an item ended, which orders the history.
func (it PublicHistoryItem) ended() time.Time {
	if it.Incident != nil {
		return *it.Incident.ResolvedAt
	}
	return it.Maintenance.EndsAt
}

// started breaks ties between items that ended at once.
func (it PublicHistoryItem) started() time.Time {
	if it.Incident != nil {
		return it.Incident.StartedAt
	}
	return it.Maintenance.StartsAt
}

// serveHistory answers with one page (?page=, from 1) of a published
// page's history. A page past the last one is empty.
func (s *Service) serveHistory(w http.ResponseWriter, r *http.Request) {
	num := 1
	if v := r.URL.Query().Get("page"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			w.Header().Set("Cache-Control", "no-store")
			writeError(w, http.StatusBadRequest, apiError{Error: "page must be a whole number from 1."})
			return
		}
		num = n
	}
	row, ok := s.published(w, r)
	if !ok {
		return
	}
	if !s.unlocked(w, r, row) {
		return
	}
	h, err := s.publicHistory(r.Context(), row, num)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", dataCacheControl(row))
	writeJSON(w, http.StatusOK, map[string]PublicHistory{"history": h})
}

// publicHistory reads page num of a published page's history. Everything
// in the window is read and ordered here: maintenance has no rows to
// page through, its past is worked out from the windows' rules.
func (s *Service) publicHistory(ctx context.Context, row store.StatusPage, num int) (PublicHistory, error) {
	now := s.now()
	since := now.Add(-historyWindow)
	monitors, err := s.q.ListPublicStatusPageMonitors(ctx, row.ID)
	if err != nil {
		return PublicHistory{}, fmt.Errorf("list status page monitors: %w", err)
	}
	onPage := pageMonitorsOf(monitors)
	incidents, affects, err := s.pageIncidents(ctx, row.ID, since)
	if err != nil {
		return PublicHistory{}, err
	}
	windows, err := s.pageWindows(ctx, onPage)
	if err != nil {
		return PublicHistory{}, err
	}

	items := []PublicHistoryItem{}
	for _, inc := range incidents {
		if inc.ResolvedAt == nil {
			continue
		}
		pi := publicIncident(inc, affects[inc.ID], onPage, nil)
		items = append(items, PublicHistoryItem{Incident: &pi, incidentID: inc.ID})
	}
	for _, w := range windows {
		for _, occ := range maintenance.Finished(w.row, since, now) {
			items = append(items, PublicHistoryItem{Maintenance: &PublicMaintenance{
				Title: w.row.Title, Description: w.row.Description,
				StartsAt: occ.StartsAt, EndsAt: occ.EndsAt,
				Monitors: onPage.names(w.monitorIDs),
			}})
		}
	}
	slices.SortStableFunc(items, func(a, b PublicHistoryItem) int {
		if c := b.ended().Compare(a.ended()); c != 0 {
			return c
		}
		return b.started().Compare(a.started())
	})

	h := PublicHistory{Items: []PublicHistoryItem{}, Page: num, Pages: max(1, (len(items)+historyPageSize-1)/historyPageSize)}
	if num <= h.Pages {
		start := (num - 1) * historyPageSize
		h.Items = items[start:min(start+historyPageSize, len(items))]
	}
	// Only the incidents on this page need their timelines.
	var shown []int64
	for _, it := range h.Items {
		if it.Incident != nil {
			shown = append(shown, it.incidentID)
		}
	}
	updates, err := s.publicUpdates(ctx, shown)
	if err != nil {
		return PublicHistory{}, err
	}
	for _, it := range h.Items {
		if it.Incident != nil {
			if u := updates[it.incidentID]; u != nil {
				it.Incident.Updates = u
			}
		}
	}
	return h, nil
}
