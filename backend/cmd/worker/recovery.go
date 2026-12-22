package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"encoding/json/jsontext"
	"errors"
	"log/slog"
	"math"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db"
	"github.com/oscar503sv/amuniva/backend/internal/infra/email"
	"github.com/oscar503sv/amuniva/backend/internal/infra/outbox"
)

type userTokenStore interface {
	FactorNotice(context.Context, pgtype.UUID, pgtype.UUID, string) (string, string, int, error)
	EmailChangeNotice(context.Context, pgtype.UUID, pgtype.UUID) (string, string, string, error)
	HouseholdEmail(context.Context, pgtype.UUID, pgtype.UUID) (db.HouseholdEmail, error)
	AccountEmail(context.Context, pgtype.UUID, pgtype.UUID, string) (string, string, error)
	IssueUserToken(context.Context, pgtype.UUID, pgtype.UUID, string, []byte) (string, string, time.Time, bool, error)
	IssueHouseholdInvitation(context.Context, pgtype.UUID, pgtype.UUID, []byte) (string, string, time.Time, string, string, bool, error)
}

type tokenEmailHandler struct {
	footer         email.Footer
	store          userTokenStore
	sender         email.Sender
	logger         *slog.Logger
	key            [32]byte
	origin         string
	allowLocalHTTP bool
	purpose        string
	now            func() time.Time
}

func buildRegistry(store userTokenStore, sender email.Sender, cfg workerConfig, logger *slog.Logger) outbox.Registry {
	verify := tokenEmailHandler{
		footer: cfg.footer, store: store, sender: sender, logger: logger, key: cfg.emailTokenKey,
		origin: cfg.webBaseURL, allowLocalHTTP: cfg.allowLocalHTTP, purpose: "EMAIL_VERIFY", now: time.Now,
	}
	beta := verify
	beta.purpose = "BETA_INVITATION"
	change := verify
	change.purpose = "EMAIL_CHANGE"
	reset := verify
	reset.purpose = "PASSWORD_RESET"
	invitation := householdInvitationEmailHandler{
		footer: cfg.footer, store: store, sender: sender, logger: logger, key: cfg.emailTokenKey,
		origin: cfg.webBaseURL, allowLocalHTTP: cfg.allowLocalHTTP, now: time.Now,
	}
	account := accountHandler{store: store, sender: sender, cfg: cfg, logger: logger}
	return outbox.Registry{
		"beta.invitation.requested":                      beta,
		"identity.email_change.requested":                change,
		"identity.email_changed":                         account,
		"household.membership.notice":                    membershipHandler{store, sender, cfg},
		"identity.welcome":                               account,
		"identity.deletion_requested":                    account,
		"identity.totp_enabled":                          account,
		"identity.totp_disabled":                         account,
		"identity.codes_regenerated":                     account,
		"identity.recovery_used":                         account,
		"identity.password_changed":                      account,
		"identity.data_exported":                         account,
		"identity.email_verification.requested":          verify,
		"identity.password_reset.requested":              reset,
		"household.invitation.requested":                 invitation,
		"household.shared_expense.changed":               sharedExpenseChangeHandler{logger: logger},
		"household.reimbursement.changed":                sharedExpenseChangeHandler{logger: logger},
		"household.shared_expense.gift_changed":          sharedExpenseChangeHandler{logger: logger},
		"household.shared_expense.admin_closure_changed": sharedExpenseChangeHandler{logger: logger},
	}
}

func deriveEmailToken(key [32]byte, purpose, eventID string) string {
	mac := hmac.New(sha256.New, key[:])
	_, _ = mac.Write([]byte("amuniva/user-token/v1|" + purpose + "|" + eventID))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func tokenEventIDs(event outbox.Event) (eventID, userID pgtype.UUID, valid bool) {
	var payload map[string]string
	if event.AggregateType != "user" || !jsontext.Value(event.Payload).IsValid() ||
		json.Unmarshal([]byte(event.Payload), &payload) != nil ||
		len(payload) != 1 || payload["user_id"] != event.AggregateID {
		return eventID, userID, false
	}
	if eventID.Scan(event.EventID) != nil || userID.Scan(payload["user_id"]) != nil {
		return eventID, userID, false
	}
	valid = eventID.Valid && userID.Valid && eventID.String() == event.EventID &&
		userID.String() == payload["user_id"] && eventID.Bytes != [16]byte{} && userID.Bytes != [16]byte{}
	return eventID, userID, valid
}

func (h tokenEmailHandler) Handle(ctx context.Context, event outbox.Event) error {
	eventID, userID, valid := tokenEventIDs(event)
	if h.purpose == "BETA_INVITATION" {
		eventID, userID, valid = invitationEventIDs(event, "beta_invitation")
	}
	if !valid {
		return errors.New("invalid token email event")
	}
	token := deriveEmailToken(h.key, h.purpose, eventID.String())
	hash := sha256.Sum256([]byte(token))
	recipient, locale, expiresAt, shouldSend, err := h.store.IssueUserToken(ctx, eventID, userID, h.purpose, hash[:])
	if err != nil {
		return err
	}
	if !shouldSend {
		h.logger.InfoContext(ctx, "token email skipped", "event_type", event.Type, "event_id", eventID.String(), "reason", "issuance_denied")
		return nil
	}
	remaining := expiresAt.Sub(h.now())
	if remaining <= 0 {
		h.logger.InfoContext(ctx, "token email skipped", "event_type", event.Type, "event_id", eventID.String(), "reason", "token_expired")
		return nil
	}
	minutes := int(math.Ceil(remaining.Minutes()))
	suffix := "?lang=" + locale + "#token=" + token
	action := email.Action{Footer: h.footer, To: recipient, AllowLocalHTTP: h.allowLocalHTTP}
	var message email.Message
	switch h.purpose {
	case "BETA_INVITATION":
		action.ActionURL = h.origin + "/register" + suffix
		message, err = email.Render(email.KindBetaInvitation, email.Locale(locale), email.BetaInvitationData{Action: action, ExpiresInDays: int(math.Ceil(remaining.Hours() / 24))})
	case "EMAIL_CHANGE":
		action.ActionURL = h.origin + "/confirm-email-change" + suffix
		message, err = email.Render(email.KindChangeEmail, email.Locale(locale), email.ChangeEmailData{Action: action, ExpiresInMinutes: minutes})
	case "EMAIL_VERIFY":
		action.ActionURL = h.origin + "/verify-email" + suffix
		message, err = email.Render(email.KindVerifyEmail, email.Locale(locale), email.VerifyEmailData{Action: action, ExpiresInMinutes: minutes})
	case "PASSWORD_RESET":
		action.ActionURL = h.origin + "/reset-password" + suffix
		message, err = email.Render(email.KindResetPassword, email.Locale(locale), email.ResetPasswordData{Action: action, ExpiresInMinutes: minutes})
	}
	if err != nil {
		h.logger.WarnContext(ctx, "token email failed", "event_type", event.Type, "event_id", eventID.String(), "reason", "render_failed")
		return err
	}
	if err := h.sender.Send(ctx, message, eventID.String()); err != nil {
		if email.IsPermanent(err) {
			h.logger.WarnContext(ctx, "token email dropped", "event_type", event.Type, "event_id", eventID.String(), "reason", "send_permanent")
			return nil
		}
		reason := "send_failed"
		if email.IsRetryable(err) {
			reason = "send_retryable"
		}
		h.logger.WarnContext(ctx, "token email failed", "event_type", event.Type, "event_id", eventID.String(), "reason", reason)
		return err
	}
	return nil
}

type accountHandler struct {
	logger *slog.Logger
	store  userTokenStore
	sender email.Sender
	cfg    workerConfig
}

var factorNotices = map[string]email.Kind{
	"identity.deletion_requested": email.KindDeletionRequested,
	"identity.totp_enabled":       email.KindTOTPEnabled,
	"identity.totp_disabled":      email.KindTOTPDisabled,
	"identity.codes_regenerated":  email.KindCodesRegenerated,
	"identity.recovery_used":      email.KindRecoveryUsed,
}

func (h accountHandler) Handle(ctx context.Context, event outbox.Event) error {
	kind, factor := factorNotices[event.Type]
	var remaining int
	id, user, valid := tokenEventIDs(event)
	if !valid || (!factor && event.Type != "identity.data_exported" && event.Type != "identity.welcome" && event.Type != "identity.password_changed" && event.Type != "identity.email_changed") {
		return errors.New("invalid account notice")
	}
	var to, locale, masked string
	var err error
	if factor {
		to, locale, remaining, err = h.store.FactorNotice(ctx, id, user, event.Type)
	} else if event.Type == "identity.email_changed" {
		to, locale, masked, err = h.store.EmailChangeNotice(ctx, id, user)
	} else {
		to, locale, err = h.store.AccountEmail(ctx, id, user, event.Type)
	}
	if err != nil {
		return err
	}
	if to == "" {
		h.logger.WarnContext(ctx, "account email skipped", "event_type", event.Type, "event_id", event.EventID, "reason", "recipient_unavailable")
		return nil
	}
	var msg email.Message
	switch event.Type {
	case "identity.welcome":
		msg, err = email.Render(email.KindWelcome, email.Locale(locale), email.WelcomeData{Action: email.Action{To: to, ActionURL: h.cfg.webBaseURL + "/app?lang=" + locale, AllowLocalHTTP: h.cfg.allowLocalHTTP, Footer: h.cfg.footer}})
	case "identity.email_changed":
		msg, err = email.Render(email.KindEmailChanged, email.Locale(locale), email.EmailChangedData{To: to, MaskedEmail: masked, Footer: h.cfg.footer})
	case "identity.data_exported":
		msg, err = email.Render(email.KindDataExported, email.Locale(locale), email.DataExportedData{To: to, Footer: h.cfg.footer})
	case "identity.password_changed":
		msg, err = email.Render(email.KindPasswordChanged, email.Locale(locale), email.PasswordChangedData{To: to, Footer: h.cfg.footer})
	default:
		msg, err = email.Render(kind, email.Locale(locale), email.FactorNoticeData{To: to, Footer: h.cfg.footer, Remaining: remaining})
	}
	if err != nil {
		h.logger.WarnContext(ctx, "account email failed", "event_type", event.Type, "event_id", event.EventID, "reason", "render_failed")
		return err
	}
	err = h.sender.Send(ctx, msg, event.EventID)
	if email.IsPermanent(err) {
		h.logger.WarnContext(ctx, "account email dropped", "event_type", event.Type, "event_id", event.EventID, "reason", "send_permanent")
		return nil
	}
	return err
}
