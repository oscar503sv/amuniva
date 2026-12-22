package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/netip"
	"time"

	"github.com/oscar503sv/amuniva/backend/internal/identity"
	"github.com/oscar503sv/amuniva/backend/internal/infra/httpx"
)

const (
	challengeCookie = "__Host-amuniva_challenge"
	cookieName      = "__Host-amuniva_session"
	maxBodyBytes    = 8 << 10
)

type Service interface {
	Register(context.Context, string, string, string, identity.RegistrationAccess) error
	AcceptLegal(context.Context, identity.Principal, string) error
	LoginReplacingSession(context.Context, string, string, string, string) (identity.Session, error)
	CompleteLogin(context.Context, string, string, string, string, string) (identity.Session, error)
	SessionValidator
	Logout(context.Context, identity.Principal) error
	LogoutAll(context.Context, identity.Principal) error
}

type credentials struct {
	Locale               string
	InvitationToken      string
	Email                string
	Password             string
	AcceptedLegalVersion string
}

type Options struct {
	OpenRegistration    bool
	EmailSupport        string
	AllowedOrigin       string
	RegisterGlobalLimit int
	TrustedProxies      []netip.Prefix
	RateLimits          *UserRateLimiters
}

func Register(mux httpx.Router, service Service, logger *slog.Logger, opts Options) {
	mux.HandleFunc("GET /api/v1/auth/registration", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RawQuery != "" {
			writeValidation(w, []string{"query"})
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(map[string]any{"invitationRequired": !opts.OpenRegistration, "supportEmail": opts.EmailSupport})
	})
	clientIPs := newClientIPResolver(opts.TrustedProxies)
	bind := func(pattern string, global *globalLimiter, action func(context.Context, http.ResponseWriter, *http.Request, credentials) error) {
		limiter := newIPLimiter()
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			now := time.Now()
			retry := limiter.attempt(clientIPs.resolve(r), now)
			if retry == 0 && global != nil {
				retry = global.attempt(now)
			}
			if retry > 0 {
				httpx.WriteRateLimit(w, retry)
				return
			}
			input, ok := readCredentials(w, r, pattern == "POST /api/v1/auth/register")
			if !ok {
				return
			}
			ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
			defer cancel()
			if err := action(ctx, w, r, input); err != nil {
				writeServiceError(ctx, logger, w, err)
			}
		})
		checkOrigin := httpx.RequireSameOrigin(opts.AllowedOrigin, handler)
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			checkOrigin.ServeHTTP(w, r)
		})
	}
	bind("POST /api/v1/auth/register", &globalLimiter{limit: opts.RegisterGlobalLimit}, func(ctx context.Context, w http.ResponseWriter, _ *http.Request, input credentials) error {
		if err := service.Register(ctx, input.Email, input.Password, input.AcceptedLegalVersion, identity.RegistrationAccess{Open: opts.OpenRegistration, Token: input.InvitationToken, Locale: input.Locale}); err != nil {
			return err
		}
		w.WriteHeader(http.StatusAccepted)
		return nil
	})
	bind("POST /api/v1/auth/login", nil, func(ctx context.Context, w http.ResponseWriter, r *http.Request, input credentials) error {
		previous, _ := sessionCookie(r)
		session, err := service.LoginReplacingSession(ctx, input.Email, input.Password, previous, r.UserAgent())
		if err != nil {
			return err
		}
		if session.Challenge != "" {
			setChallenge(w, session.Challenge, 300)
			w.WriteHeader(http.StatusAccepted)
			return nil
		}
		if _, present := uniqueCookie(r, challengeCookie); present {
			setChallenge(w, "", -1)
		}
		setSessionCookie(w, session.Token, session.ExpiresAt, 0)
		w.WriteHeader(http.StatusNoContent)
		return nil
	})
	codeIPs := newIPLimiter()
	verify := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if retry := codeIPs.attempt(clientIPs.resolve(r), time.Now()); retry > 0 {
			httpx.WriteRateLimit(w, retry)
			return
		}
		var email, code string
		fields := map[string]*string{"email": &email, "code": &code}
		decoder := readJSONBody(w, r)
		if decoder == nil {
			return
		}
		if !decodeStringFields(decoder, fields) || len(fields) != 0 {
			writeValidation(w, []string{"body"})
			return
		}
		challenge, _ := uniqueCookie(r, challengeCookie)
		previous, _ := sessionCookie(r)
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		session, err := service.CompleteLogin(ctx, email, challenge, code, previous, r.UserAgent())
		if err != nil {
			writeServiceError(ctx, logger, w, err)
			return
		}
		setChallenge(w, "", -1)
		setSessionCookie(w, session.Token, session.ExpiresAt, 0)
		w.WriteHeader(http.StatusNoContent)
	})
	checkOrigin := httpx.RequireSameOrigin(opts.AllowedOrigin, verify)
	mux.HandleFunc("POST /api/v1/auth/login/verify", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		checkOrigin.ServeHTTP(w, r)
	})
	rateLimits := opts.RateLimits
	if rateLimits == nil {
		rateLimits = NewUserRateLimiters(time.Now)
	}
	registerSessionRoutes(mux, service, logger, opts.AllowedOrigin, rateLimits)
}

func readCredentials(w http.ResponseWriter, r *http.Request, registration bool) (credentials, bool) {
	var input credentials
	decoder := readJSONBody(w, r)
	if decoder == nil {
		return input, false
	}
	fields := map[string]*string{"email": &input.Email, "password": &input.Password}
	if registration {
		fields["acceptedLegalVersion"] = &input.AcceptedLegalVersion
		input.Locale = "es"
		fields["locale"] = &input.Locale
		fields["invitationToken"] = &input.InvitationToken
	}
	valid := decodeStringFields(decoder, fields)
	delete(fields, "invitationToken")
	delete(fields, "locale")
	if !valid || len(fields) != 0 {
		writeValidation(w, []string{"body"})
		return credentials{}, false
	}
	if registration && input.Locale != "es" && input.Locale != "en" {
		writeValidation(w, []string{"locale"})
		return credentials{}, false
	}
	return input, true
}

func readJSONBody(w http.ResponseWriter, r *http.Request) *json.Decoder {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" || len(r.Header.Values("Content-Type")) != 1 {
		writeValidation(w, []string{"contentType"})
		return nil
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		httpx.WriteError(w, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "El cuerpo supera el límite permitido.", nil)
		return nil
	}
	if err != nil || !jsontext.Value(data).IsValid() {
		writeValidation(w, []string{"body"})
		return nil
	}
	return json.NewDecoder(bytes.NewReader(data))
}

func decodeStringFields(decoder *json.Decoder, fields map[string]*string) bool {
	if open, err := decoder.Token(); err != nil || open != json.Delim('{') {
		return false
	}
	for decoder.More() {
		token, err := decoder.Token()
		key, isString := token.(string)
		field, remaining := fields[key]
		if err != nil || !isString || !remaining {
			return false
		}
		var value *string
		if err := decoder.Decode(&value); err != nil || value == nil {
			return false
		}
		*field = *value
		delete(fields, key)
	}
	if closeToken, err := decoder.Token(); err != nil || closeToken != json.Delim('}') {
		return false
	}
	_, err := decoder.Token()
	return err == io.EOF
}

func writeValidation(w http.ResponseWriter, fields []string) {
	httpx.WriteError(w, http.StatusBadRequest, "VALIDATION_FAILED", "Solicitud inválida.",
		map[string][]string{"fields": fields})
}

func writeServiceError(ctx context.Context, logger *slog.Logger, w http.ResponseWriter, err error) {
	var validation *identity.ValidationError
	switch {
	case errors.As(err, &validation):
		writeValidation(w, validation.Fields)
	case errors.Is(err, identity.ErrInvalidToken):
		httpx.WriteError(w, http.StatusBadRequest, "INVALID_TOKEN", "Token no válido.", nil)
	case errors.Is(err, identity.ErrInvalidCredentials):
		httpx.WriteError(w, http.StatusUnauthorized, "INVALID_CREDENTIALS", "Credenciales inválidas.", nil)
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		httpx.WriteError(w, http.StatusServiceUnavailable, "AUTH_UNAVAILABLE", "Autenticación no disponible.", nil)
	default:
		logger.ErrorContext(ctx, "authentication failed", "request_id", w.Header().Get("X-Request-ID"), "error_type", fmt.Sprintf("%T", err))
		httpx.WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Error interno.", nil)
	}
}

func setChallenge(w http.ResponseWriter, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{Name: challengeCookie, Value: value, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: maxAge})
}
