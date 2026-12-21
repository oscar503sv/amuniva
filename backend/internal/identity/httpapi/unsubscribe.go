package httpapi

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/netip"
	"time"

	"github.com/oscar503sv/amuniva/backend/internal/identity"
	"github.com/oscar503sv/amuniva/backend/internal/infra/httpx"
)

// Mail providers POST without a browser session or an Origin header (RFC 8058).
// The scoped signature is the only authority. A scanner GET cannot change state.
func RegisterUnsubscribe(mux httpx.Router, service *identity.Service, key [32]byte, proxies []netip.Prefix, logger *slog.Logger) {
	ips, limit, global := newClientIPResolver(proxies), newIPLimiter(), &globalLimiter{limit: 1000}
	handler := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		now := time.Now()
		retry := limit.attempt(ips.resolve(r), now)
		if retry == 0 {
			retry = global.attempt(now)
		}
		if retry > 0 {
			httpx.WriteRateLimit(w, retry)
			return
		}
		if r.Method != http.MethodPost {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = io.WriteString(w, `<!doctype html><html lang="es"><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>Amuniva · Baja / Unsubscribe</title><main><h1>Amuniva</h1><p>¿Quieres dejar de recibir estos correos?</p><p lang="en">Stop receiving these emails?</p><form method="post"><input type="hidden" name="List-Unsubscribe" value="One-Click"><button>Confirmar baja / Unsubscribe</button></form></main></html>`)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		if !oneClick(r) {
			writeValidation(w, []string{"body"})
			return
		}
		query := r.URL.Query()
		if len(query) == 1 && len(query["token"]) == 1 {
			ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
			defer cancel()
			if err := service.Unsubscribe(ctx, key, query.Get("token")); err != nil {
				writeServiceError(ctx, logger, w, err)
				return
			}
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, "Solicitud recibida. / Request received.")
	}
	mux.HandleFunc("GET /email/unsubscribe", handler)
	mux.HandleFunc("POST /email/unsubscribe", handler)
}

func oneClick(r *http.Request) bool {
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil {
		return false
	}
	switch media {
	case "application/x-www-form-urlencoded":
		if r.ParseForm() != nil {
			return false
		}
		values := r.PostForm["List-Unsubscribe"]
		return len(r.PostForm) == 1 && len(values) == 1 && values[0] == "One-Click"
	case "multipart/form-data":
		reader, err := r.MultipartReader()
		if err != nil {
			return false
		}
		part, err := reader.NextPart()
		if err != nil || part.FormName() != "List-Unsubscribe" || part.FileName() != "" {
			return false
		}
		value, err := io.ReadAll(part)
		if err != nil || string(value) != "One-Click" {
			return false
		}
		_, err = reader.NextPart()
		return errors.Is(err, io.EOF)
	default:
		return false
	}
}
