package httpapi

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"mime"
	"mime/multipart"
	"net/http"
	"net/netip"
	"net/url"
	"time"

	"github.com/oscar503sv/amuniva/backend/internal/infra/httpx"
)

type unsubscribeService interface {
	Unsubscribe(context.Context, [32]byte, string) error
}

// Mail providers POST without a browser session or an Origin header (RFC 8058).
// The scoped signature is the only authority. A scanner GET cannot change state.
func RegisterUnsubscribe(mux httpx.Router, service unsubscribeService, key [32]byte, proxies []netip.Prefix, logger *slog.Logger) {
	ips, limit := newClientIPResolver(proxies), newIPLimiter()
	// Link scanners must not consume the global quota for actual opt-outs.
	reads, writes := &globalLimiter{limit: 1000}, &globalLimiter{limit: 1000}
	handler := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'")
		now := time.Now()
		retry := limit.attempt(ips.resolve(r), now)
		if retry == 0 {
			global := reads
			if r.Method == http.MethodPost {
				global = writes
			}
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
	// Bound the whole body, including chunked requests and multipart epilogues.
	const maxBytes = 4096
	body, err := io.ReadAll(io.LimitReader(r.Body, maxBytes+1))
	if err != nil || len(body) > maxBytes {
		return false
	}
	media, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil {
		return false
	}
	switch media {
	case "application/x-www-form-urlencoded":
		form, err := url.ParseQuery(string(body))
		values := form["List-Unsubscribe"]
		return err == nil && len(form) == 1 && len(values) == 1 && values[0] == "One-Click"
	case "multipart/form-data":
		if params["boundary"] == "" {
			return false
		}
		reader := multipart.NewReader(bytes.NewReader(body), params["boundary"])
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
