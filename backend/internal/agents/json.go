package agents

import (
	"encoding/json"
	"errors"
	"net/http"
)

// maxBody bounds a JSON request body. Every body these routes take is
// small, except a batch of results (maxBatchBody).
const maxBody = 16 << 10

// apiError is the API error format: {"error": "message"}, plus "fields" for
// validation errors per field and "code" for a refusal.
type apiError struct {
	Error  string            `json:"error"`
	Code   string            `json:"code,omitempty"`
	Fields map[string]string `json:"fields,omitempty"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, e apiError) {
	writeJSON(w, status, e)
}

func (s *Service) internalError(w http.ResponseWriter, r *http.Request, err error) {
	s.log.ErrorContext(r.Context(), "agents request failed", "method", r.Method, "path", r.URL.Path, "error", err)
	writeError(w, http.StatusInternalServerError, apiError{Error: "Something went wrong. Try again."})
}

// readJSON decodes the body into v, or answers 400 and returns false.
func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	return readJSONUpTo(w, r, v, maxBody)
}

// readJSONUpTo is readJSON for a body of up to limit bytes.
func readJSONUpTo(w http.ResponseWriter, r *http.Request, v any, limit int64) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	if err := dec.Decode(v); err != nil {
		msg := "The request body is not valid JSON."
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			msg = "The request body is too large."
		}
		writeError(w, http.StatusBadRequest, apiError{Error: msg})
		return false
	}
	return true
}
