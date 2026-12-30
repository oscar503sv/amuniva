package httpx

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"path"
	"runtime/debug"
	"strings"
	"time"

	"github.com/oscar503sv/amuniva/backend/internal/infra/monitoring"
	"github.com/oscar503sv/amuniva/backend/internal/infra/requestid"
)

func Handler(mux *http.ServeMux, logger *slog.Logger, maxBodyBytes int64) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		ids := r.Header.Values("X-Request-ID")
		var id string
		if len(ids) == 1 && requestid.Valid(ids[0]) {
			id = ids[0]
		} else {
			var random [16]byte
			rand.Read(random[:])
			id = hex.EncodeToString(random[:])
		}
		// Handlers and services read the same validated ID from the context.
		r = r.WithContext(requestid.With(r.Context(), id))
		w.Header().Set("X-Request-ID", id)
		response := &responseWriter{ResponseWriter: w, request: r}
		var panicked bool
		defer func() {
			status := response.status
			if status == 0 {
				status = http.StatusOK
			}
			route := r.Pattern
			if status >= 300 && status < 400 || r.Method == http.MethodConnect {
				route = ""
			}
			if !panicked && !response.expectedFailure && status >= 500 && status <= 599 {
				monitoring.HTTP(r.Context(), route, status)
			}
			// Successful health probes are constant traffic. Failures stay
			// visible so an unhealthy instance is observable.
			if status < http.StatusBadRequest && strings.HasPrefix(route, "GET /health/") {
				return
			}
			logger.Info("http request", "method", logMethod(r.Method), "route", route,
				"status", status, "duration", time.Since(start), "bytes", response.bytes, "request_id", id)
		}()
		defer func() {
			if recovered := recover(); recovered != nil {
				if err, ok := recovered.(error); ok && errors.Is(err, http.ErrAbortHandler) {
					panic(http.ErrAbortHandler)
				}
				panicked = true
				monitoring.HTTP(r.Context(), r.Pattern, 0)
				// A panic value may contain credentials or application data.
				logger.Error("http panic", "request_id", id, "panic_type", fmt.Sprintf("%T", recovered),
					"stack", string(debug.Stack()))
				if response.status != 0 {
					panic(http.ErrAbortHandler)
				}
				clear(w.Header())
				w.Header().Set("X-Request-ID", id)
				writeError(response, http.StatusInternalServerError, "INTERNAL_ERROR", "Error interno.")
			}
		}()

		if limitBody(response, r, maxBodyBytes) {
			mux.ServeHTTP(response, r)
			// Commit through the same writer even when the handler returns silently.
			if response.status == 0 {
				response.WriteHeader(http.StatusOK)
			}
		}
	})
}

func logMethod(method string) string {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch,
		http.MethodDelete, http.MethodOptions, http.MethodConnect, http.MethodTrace:
		return method
	default:
		return "OTHER"
	}
}

// Read a bounded body before dispatch so oversized chunked requests also receive
// 413, even when the selected handler would ignore the body.
func limitBody(w *responseWriter, r *http.Request, maxBytes int64) bool {
	if r.URL.Path == "/api/v1/billing/wompi/webhook" {
		maxBytes = min(maxBytes, 32<<10)
	}
	if r.ContentLength > maxBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "El cuerpo supera el límite permitido.")
		return false
	}
	if r.Body == nil || r.Body == http.NoBody {
		return true
	}
	body := http.MaxBytesReader(w.ResponseWriter, r.Body, maxBytes)
	defer func() { _ = body.Close() }()
	data, err := io.ReadAll(body)
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &tooLarge):
		writeError(w, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "El cuerpo supera el límite permitido.")
	case err != nil:
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "No se pudo leer el cuerpo de la solicitud.")
	default:
		r.Body = io.NopCloser(bytes.NewReader(data))
		return true
	}
	return false
}

type responseWriter struct {
	http.ResponseWriter
	request         *http.Request
	status, bytes   int
	replaced        bool
	expectedFailure bool
}

func (w *responseWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func (w *responseWriter) Flush() {
	_ = w.FlushError()
}

func (w *responseWriter) FlushError() error {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	return http.NewResponseController(w.Unwrap()).Flush()
}

func isAPIPath(p string) bool {
	return p == "/console/api/v1" || strings.HasPrefix(p, "/console/api/v1/") || p == "/api/v1" || strings.HasPrefix(p, "/api/v1/")
}

func (w *responseWriter) WriteHeader(status int) {
	if w.status != 0 {
		return
	}
	// Check both sides of ServeMux's path-cleaning redirects at commit time,
	// after any panic recovery has cleared the original headers.
	if p := w.request.URL.Path; isAPIPath(p) || isAPIPath(path.Clean("/"+p)) {
		w.Header().Set("Cache-Control", "no-store")
	}
	if status >= 100 && status < 200 && status != http.StatusSwitchingProtocols {
		w.ResponseWriter.WriteHeader(status)
		return
	}
	w.status = status
	// ServeMux uses an empty pattern for its own 404/405. It has already set
	// Allow for 405. Handler-generated errors retain their original response.
	if w.request.Pattern == "" {
		switch status {
		case http.StatusNotFound:
			w.bytes = writeError(w.ResponseWriter, status, "NOT_FOUND", "Recurso no encontrado.")
		case http.StatusMethodNotAllowed:
			w.bytes = writeError(w.ResponseWriter, status, "METHOD_NOT_ALLOWED", "Método no permitido.")
		default:
			w.ResponseWriter.WriteHeader(status)
			return
		}
		w.replaced = true
		return
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *responseWriter) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	if w.replaced {
		return len(p), nil
	}
	n, err := w.ResponseWriter.Write(p)
	w.bytes += n
	return n, err
}
