package httpx

import (
	"encoding/json"
	"net/http"
)

func writeError(w http.ResponseWriter, status int, code, message string) int {
	return WriteError(w, status, code, message, struct{}{})
}

// WriteError writes the common API envelope. Details must contain only safe metadata.
func WriteError(w http.ResponseWriter, status int, code, message string, details any) int {
	// Expected retries and failed readiness probes have dedicated signals.
	if response, ok := w.(*responseWriter); ok && response.status == 0 && status == http.StatusServiceUnavailable {
		response.expectedFailure = code == "TRANSIENT_CONFLICT" || code == "NOT_READY"
	}
	if details == nil {
		details = struct{}{}
	}
	h := w.Header()
	// Shared error responses also cover failures outside /api/v1, before a
	// route can set its own policy or after panic recovery cleared headers.
	if h.Get("Cache-Control") == "" {
		h.Set("Cache-Control", "no-store")
	}
	h.Set("Content-Type", "application/json; charset=utf-8")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Del("Content-Length")
	w.WriteHeader(status)
	body, _ := json.Marshal(map[string]any{
		"error": map[string]any{
			"code": code, "message": message, "requestId": h.Get("X-Request-ID"),
			"details": details,
		},
	})
	n, _ := w.Write(append(body, '\n'))
	return n
}
