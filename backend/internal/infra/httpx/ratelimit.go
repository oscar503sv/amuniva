package httpx

import (
	"net/http"
	"strconv"
	"time"
)

// WriteRateLimit writes the common 429 envelope with a Retry-After header in
// seconds, rounded up.
func WriteRateLimit(w http.ResponseWriter, retry time.Duration) {
	w.Header().Set("Retry-After", strconv.FormatInt(int64((retry-1)/time.Second+1), 10))
	WriteError(w, http.StatusTooManyRequests, "RATE_LIMITED", "Demasiadas solicitudes.", nil)
}
