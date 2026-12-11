package events

import (
	"encoding/json"
	"net/http"
)

// apiError is the API error format: {"error": "message"}.
type apiError struct {
	Error string `json:"error"`
}

func writeError(w http.ResponseWriter, status int, e apiError) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(e)
}
