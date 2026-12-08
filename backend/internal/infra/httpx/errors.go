package httpx

import (
	"encoding/json"
	"net/http"
)

func writeError(w http.ResponseWriter, status int, code, message string) int {
	h := w.Header()
	h.Set("Content-Type", "application/json; charset=utf-8")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Del("Content-Length")
	w.WriteHeader(status)
	body, _ := json.Marshal(map[string]any{
		"error": map[string]any{
			"code": code, "message": message, "requestId": h.Get("X-Request-ID"),
			"details": struct{}{},
		},
	})
	n, _ := w.Write(append(body, '\n'))
	return n
}
