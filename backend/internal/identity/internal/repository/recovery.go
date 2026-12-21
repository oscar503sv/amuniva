package repository

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"
)

const (
	verifyRequested              = "identity.email_verification.requested"
	resetRequested               = "identity.password_reset.requested"
	verifyPurpose                = "EMAIL_VERIFY"
	resetPurpose                 = "PASSWORD_RESET"
	emailRequestHourlyMax        = 3
	passwordResetCooldownSeconds = 60
)

var ErrInvalidToken = errors.New("invalid user token")

func (tx Tx) enqueueEmail(ctx context.Context, id pgtype.UUID, event string) error {
	payload, err := json.Marshal(map[string]string{"user_id": id.String()})
	if err != nil {
		return err
	}
	return tx.queries.InsertOutboxEvent(ctx, dbgen.InsertOutboxEventParams{
		EventType: event, AggregateType: "user", AggregatePublicID: id, Payload: payload,
	})
}

// EnqueueVerification runs under the caller's lock on the active, unverified account.
func EnqueueVerification(ctx context.Context, raw pgx.Tx, id pgtype.UUID) (time.Duration, error) {
	tx := Tx{queries: dbgen.New(raw), raw: raw}
	seconds, err := tx.queries.EmailVerificationWait(ctx, dbgen.EmailVerificationWaitParams{UserID: id, HourlyMax: emailRequestHourlyMax})
	if err != nil || seconds > 0 {
		return time.Duration(seconds) * time.Second, err
	}
	if err := tx.enqueueEmail(ctx, id, verifyRequested); err != nil {
		return 0, err
	}
	return 0, tx.Event(ctx, id, "EMAIL_VERIFICATION_REQUESTED")
}

// Public requests never reveal whether a message was queued.
func (tx Tx) enqueueVerification(ctx context.Context, id pgtype.UUID) error {
	_, err := EnqueueVerification(ctx, tx.raw, id)
	return err
}

func lockUnavailable(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "55P03"
}

func RequestVerification(ctx context.Context, db DB, id pgtype.UUID, session int64) error {
	err := InTx(ctx, db, func(tx Tx) error {
		account, err := tx.queries.LockUnverifiedActiveAccountByID(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if _, err := tx.queries.LockCurrentUserSession(ctx, dbgen.LockCurrentUserSessionParams{
			ID: session, UserID: account,
		}); err != nil {
			return err
		}
		return tx.enqueueVerification(ctx, account)
	})
	if lockUnavailable(err) {
		return nil
	}
	return err
}

func RequestVerificationByEmail(ctx context.Context, db DB, email string) error {
	err := InTx(ctx, db, func(tx Tx) error {
		id, err := tx.queries.LockUnverifiedActiveAccountByEmail(ctx, email)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		return tx.enqueueVerification(ctx, id)
	})
	if lockUnavailable(err) {
		return nil
	}
	return err
}

func RequestPasswordReset(ctx context.Context, db DB, email string) error {
	err := InTx(ctx, db, func(tx Tx) error {
		id, err := tx.queries.LockActiveResetAccountByEmail(ctx, email)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		state, err := tx.queries.PasswordResetRequestState(ctx, dbgen.PasswordResetRequestStateParams{
			UserID: id, CooldownSeconds: passwordResetCooldownSeconds,
		})
		if err != nil {
			return err
		}
		if state.CoolingDown || state.RecentCount >= emailRequestHourlyMax {
			return nil
		}
		if err := tx.enqueueEmail(ctx, id, resetRequested); err != nil {
			return err
		}
		return tx.Event(ctx, id, "PASSWORD_RESET_REQUESTED")
	})
	if lockUnavailable(err) {
		return nil
	}
	return err
}

// Lock the account before updating the token. This is the same lock order as
// issuance and serializes a reset with credential checks and session creation.
func (tx Tx) consumeToken(ctx context.Context, hash []byte, purpose string) (pgtype.UUID, error) {
	id, err := tx.queries.LockUserForToken(ctx, dbgen.LockUserForTokenParams{TokenHash: hash, Purpose: purpose})
	if err == nil {
		_, err = tx.queries.ConsumeUserToken(ctx, dbgen.ConsumeUserTokenParams{TokenHash: hash, Purpose: purpose})
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return pgtype.UUID{}, ErrInvalidToken
	}
	return id, err
}

func ConfirmVerification(ctx context.Context, db DB, hash []byte) error {
	return InTx(ctx, db, func(tx Tx) error {
		id, err := tx.consumeToken(ctx, hash, verifyPurpose)
		if err != nil {
			return err
		}
		changed, err := tx.queries.VerifyUserEmail(ctx, id)
		if err != nil || changed == 0 {
			return err
		}
		if err := tx.enqueueEmail(ctx, id, "identity.welcome"); err != nil {
			return err
		}
		return tx.Event(ctx, id, "EMAIL_VERIFIED")
	})
}

func ConfirmPasswordReset(ctx context.Context, db DB, tokenHash []byte, passwordHash string) error {
	return InTx(ctx, db, func(tx Tx) error {
		id, err := tx.consumeToken(ctx, tokenHash, resetPurpose)
		if err != nil {
			return err
		}
		changed, err := tx.queries.ResetPasswordHash(ctx, dbgen.ResetPasswordHashParams{UserID: id, PasswordHash: passwordHash})
		if err != nil {
			return err
		}
		if changed == 0 {
			return ErrInvalidToken
		}
		if err := tx.queries.CancelEmailChange(ctx, id); err != nil {
			return err
		}
		if err := tx.RevokeAllSessionsForUser(ctx, id); err != nil {
			return err
		}
		if err := tx.SaveThrottle(ctx, Account{ID: id}, Throttle{}); err != nil {
			return err
		}
		if err := tx.Event(ctx, id, "SESSION_REVOKED"); err != nil {
			return err
		}
		if err := tx.enqueueEmail(ctx, id, "identity.password_changed"); err != nil {
			return err
		}
		return tx.Event(ctx, id, "PASSWORD_RESET_COMPLETED")
	})
}
