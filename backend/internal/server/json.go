package server

import (
	"encoding/json"
	"net/http"
)

// apiError is the error format every API answer uses: {"error": "message"},
// plus "fields" for validation errors per field and "code" for a
// machine-readable domain refusal such as "limit_reached".
type apiError struct {
	Error  string            `json:"error"`
	Fields map[string]string `json:"fields,omitempty"`
	Code   string            `json:"code,omitempty"`
}

// writeJSON sends v as JSON with the given status.
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	// The status is already sent, so an encode error can't be reported to
	// the client; it only happens when the client has gone away.
	_ = json.NewEncoder(w).Encode(v)
}

// writeError sends an error in the API error format.
func writeError(w http.ResponseWriter, status int, e apiError) {
	writeJSON(w, status, e)
}
