package statuspage

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"strconv"

	"github.com/jackc/pgx/v5"

	"github.com/DanericNetwork/statusly/backend/internal/auth"
	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// imageCSP is the Content-Security-Policy of a served image. An SVG opened
// on its own is a document; this keeps it from running scripts or loading
// anything, should one get past checkSVG.
const imageCSP = "default-src 'none'; style-src 'unsafe-inline'; sandbox"

// Routes returns the /api/status-pages routes, signed in with CSRF on
// writes, and the public routes under /api/public/status.
func (s *Service) Routes(a *auth.Auth) map[string]http.Handler {
	member := func(h func(http.ResponseWriter, *http.Request, auth.User)) http.Handler {
		return a.RequireUser(func(w http.ResponseWriter, r *http.Request, u auth.User) {
			w.Header().Set("Cache-Control", "no-store")
			a.RequireCSRF(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { h(w, r, u) })).ServeHTTP(w, r)
		})
	}
	routes := map[string]http.Handler{
		"GET /api/status-pages":                              member(s.serveList),
		"POST /api/status-pages":                             member(s.serveCreate),
		"GET /api/status-pages/{id}":                         member(s.serveGet),
		"PATCH /api/status-pages/{id}":                       member(s.serveUpdate),
		"DELETE /api/status-pages/{id}":                      member(s.serveDelete),
		"PUT /api/status-pages/{id}/layout":                  member(s.serveLayout),
		"POST /api/status-pages/html-preview":                member(s.serveHTMLPreview),
		"GET /api/status-pages/{id}/passwords":               member(s.servePasswords),
		"POST /api/status-pages/{id}/passwords":              member(s.serveCreatePassword),
		"DELETE /api/status-pages/{id}/passwords/{password}": member(s.serveDeletePassword),
	}
	for _, kind := range []imageKind{kindLogo, kindFavicon} {
		path := "/api/status-pages/{id}/" + string(kind)
		routes["GET "+path] = member(s.serveImage(kind))
		routes["PUT "+path] = member(s.serveSetImage(kind))
		routes["DELETE "+path] = member(s.serveRemoveImage(kind))
	}
	maps.Copy(routes, s.publicRoutes())
	return routes
}

func (s *Service) serveList(w http.ResponseWriter, r *http.Request, _ auth.User) {
	rows, err := s.q.ListStatusPages(r.Context())
	if err != nil {
		s.internalError(w, r, fmt.Errorf("list status pages: %w", err))
		return
	}
	images, err := s.q.ListStatusPageImageInfo(r.Context(), nil)
	if err != nil {
		s.internalError(w, r, fmt.Errorf("list status page images: %w", err))
		return
	}
	pages := make([]Page, len(rows))
	for i, row := range rows {
		pages[i] = pageFrom(row, images)
	}
	writeJSON(w, http.StatusOK, map[string][]Page{"status_pages": pages})
}

// serveCreate stores a new page. slug and title are required; the rest
// has defaults.
func (s *Service) serveCreate(w http.ResponseWriter, r *http.Request, _ auth.User) {
	var in input
	if !readJSON(w, r, &in) {
		return
	}
	v := defaults()
	v.apply(in)
	row, err := s.create(r.Context(), v)
	if s.writeFailure(w, r, err) {
		return
	}
	s.writePage(w, r, http.StatusCreated, row)
}

// serveGet answers with a page and its layout.
func (s *Service) serveGet(w http.ResponseWriter, r *http.Request, _ auth.User) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	row, err := s.q.GetStatusPage(r.Context(), id)
	if err != nil {
		s.writeFailure(w, r, notFound(err))
		return
	}
	page, err := s.page(r, row)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	groups, err := readLayout(r.Context(), s.q, id)
	if err != nil {
		s.internalError(w, r, fmt.Errorf("read layout: %w", err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status_page": page, "groups": groups})
}

// serveUpdate changes the fields that are sent and keeps the rest.
func (s *Service) serveUpdate(w http.ResponseWriter, r *http.Request, _ auth.User) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var in input
	if !readJSON(w, r, &in) {
		return
	}
	if in.empty() {
		writeError(w, http.StatusBadRequest, apiError{Error: "Send at least one field to change."})
		return
	}
	row, err := s.update(r.Context(), id, in)
	if s.writeFailure(w, r, err) {
		return
	}
	s.writePage(w, r, http.StatusOK, row)
}

func (s *Service) serveDelete(w http.ResponseWriter, r *http.Request, _ auth.User) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if s.writeFailure(w, r, s.remove(r.Context(), id)) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// serveLayout replaces a page's layout with the groups sent.
func (s *Service) serveLayout(w http.ResponseWriter, r *http.Request, _ auth.User) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var in layoutInput
	if !readJSON(w, r, &in) {
		return
	}
	if in.Groups == nil {
		writeError(w, http.StatusBadRequest, apiError{Error: "Send the groups, or an empty list for none."})
		return
	}
	groups, err := s.replaceLayout(r.Context(), id, *in.Groups)
	if s.writeFailure(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, map[string][]Group{"groups": groups})
}

// serveImage answers with a page's logo or favicon as stored.
func (s *Service) serveImage(kind imageKind) func(http.ResponseWriter, *http.Request, auth.User) {
	return func(w http.ResponseWriter, r *http.Request, _ auth.User) {
		id, ok := pathID(w, r)
		if !ok {
			return
		}
		img, err := s.image(r.Context(), id, kind)
		if errors.Is(err, errNoImage) {
			writeError(w, http.StatusNotFound, apiError{Error: "This status page has no " + string(kind) + "."})
			return
		}
		if s.writeFailure(w, r, err) {
			return
		}
		writeImage(w, img.ContentType, img.Data)
	}
}

// writeImage answers with an image as stored. An SVG opened on its own is
// a document, so it gets the sandboxing imageCSP.
func writeImage(w http.ResponseWriter, contentType string, data []byte) {
	h := w.Header()
	h.Set("Content-Type", contentType)
	h.Set("Content-Length", strconv.Itoa(len(data)))
	h.Set("Content-Security-Policy", imageCSP)
	h.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

// serveSetImage stores the request body as a page's logo or favicon. Its
// type is read from the file itself.
func (s *Service) serveSetImage(kind imageKind) func(http.ResponseWriter, *http.Request, auth.User) {
	return func(w http.ResponseWriter, r *http.Request, _ auth.User) {
		id, ok := pathID(w, r)
		if !ok {
			return
		}
		data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxImageSize))
		if _, tooLarge := errors.AsType[*http.MaxBytesError](err); tooLarge {
			writeInvalid(w, map[string]string{string(kind): "Use an image of at most 512 KB."})
			return
		}
		if err != nil {
			writeError(w, http.StatusBadRequest, apiError{Error: "The request body could not be read."})
			return
		}
		contentType, problem := imageType(data)
		if problem != "" {
			writeInvalid(w, map[string]string{string(kind): problem})
			return
		}
		row, err := s.setImage(r.Context(), id, kind, contentType, data)
		if s.writeFailure(w, r, err) {
			return
		}
		s.writePage(w, r, http.StatusOK, row)
	}
}

// serveRemoveImage deletes a page's logo or favicon.
func (s *Service) serveRemoveImage(kind imageKind) func(http.ResponseWriter, *http.Request, auth.User) {
	return func(w http.ResponseWriter, r *http.Request, _ auth.User) {
		id, ok := pathID(w, r)
		if !ok {
			return
		}
		row, err := s.removeImage(r.Context(), id, kind)
		if s.writeFailure(w, r, err) {
			return
		}
		s.writePage(w, r, http.StatusOK, row)
	}
}

// page turns a stored page into the API's, with its images.
func (s *Service) page(r *http.Request, row store.StatusPage) (Page, error) {
	images, err := s.q.ListStatusPageImageInfo(r.Context(), &row.ID)
	if err != nil {
		return Page{}, fmt.Errorf("list status page images: %w", err)
	}
	return pageFrom(row, images), nil
}

// writePage answers with one page.
func (s *Service) writePage(w http.ResponseWriter, r *http.Request, status int, row store.StatusPage) {
	page, err := s.page(r, row)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, status, map[string]Page{"status_page": page})
}

func writeInvalid(w http.ResponseWriter, fields map[string]string) {
	writeError(w, http.StatusUnprocessableEntity, apiError{Error: "Check the highlighted fields.", Fields: fields})
}

func writeNotFound(w http.ResponseWriter) {
	writeError(w, http.StatusNotFound, apiError{Error: "This status page doesn't exist."})
}

// notFound turns "no rows" into errNotFound.
func notFound(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return errNotFound
	}
	return err
}

// writeFailure answers for err and reports whether there was one.
func (s *Service) writeFailure(w http.ResponseWriter, r *http.Request, err error) bool {
	if err == nil {
		return false
	}
	switch inv, invalid := errors.AsType[*invalidError](err); {
	case invalid:
		writeInvalid(w, inv.fields)
	case errors.Is(err, errNotFound):
		writeNotFound(w)
	default:
		s.internalError(w, r, err)
	}
	return true
}

// pathID reads the {id} path value, or answers 404 and returns false.
func pathID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeNotFound(w)
		return 0, false
	}
	return id, true
}
