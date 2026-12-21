package repository

import (
	"context"
	"crypto/hmac"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/idempotency"
)

type SecurityAttempt struct {
	User           pgtype.UUID
	Operation, Key string
	Fingerprint    []byte
	Status         int16
}

// The user lock serializes the lookup and eventual reservation. Rejected
// passwords must commit throttling without leaving an incomplete reservation.
func (tx Tx) SecurityReplay(ctx context.Context, a SecurityAttempt) (bool, error) {
	r, err := tx.queries.GetIdempotencyRecord(ctx, dbgen.GetIdempotencyRecordParams{ActorUserID: a.User, Operation: a.Operation, IdempotencyKey: a.Key})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	// Reject stale keys even when the worker has not yet deleted the row.
	if r.Expired || !hmac.Equal(r.RequestHash, a.Fingerprint) || r.ResourcePublicID != a.User || r.ResourceType.String != "user" || r.ResponseCode.Int16 != a.Status {
		return false, idempotency.ErrConflict
	}
	return true, nil
}

func (tx Tx) CompleteSecurityAttempt(ctx context.Context, a SecurityAttempt) error {
	id, _, err := idempotency.Reserve(ctx, tx.raw, a.User, a.Operation, "user", a.Key, a.Fingerprint, a.Status)
	if err != nil {
		return err
	}
	return idempotency.Complete(ctx, tx.raw, a.User, "user", id, a.User, a.Status)
}

func (tx Tx) ChangePassword(ctx context.Context, user pgtype.UUID, current int64, hash string) error {
	if err := tx.Rehash(ctx, Account{ID: user}, hash); err != nil {
		return err
	}
	if err := tx.queries.CancelEmailChange(ctx, user); err != nil {
		return err
	}
	if err := tx.secureAccount(ctx, user, current, false); err != nil {
		return err
	}
	if err := tx.enqueueEmail(ctx, user, "identity.password_changed"); err != nil {
		return err
	}
	return tx.Event(ctx, user, "PASSWORD_CHANGED")
}

func (tx Tx) secureAccount(ctx context.Context, user pgtype.UUID, current int64, emailChanged bool) error {
	if err := tx.queries.CancelPendingFactor(ctx, user); err != nil {
		return err
	}
	if err := tx.queries.ClearConsoleChallenge(ctx, user); err != nil {
		return err
	}
	if err := tx.queries.DeleteLoginChallenge(ctx, user); err != nil {
		return err
	}
	if err := tx.queries.InvalidateRecoveryLinks(ctx, dbgen.InvalidateRecoveryLinksParams{UserID: user, IncludeVerification: emailChanged}); err != nil {
		return err
	}
	return tx.RevokeOthers(ctx, user, current, true)
}

func (tx Tx) RequestEmailChange(ctx context.Context, user pgtype.UUID, email string) error {
	count, err := tx.queries.CountEmailChangeAttempts(ctx, user)
	if err != nil || count >= emailRequestHourlyMax {
		return err
	}
	if err := tx.queries.CancelEmailChange(ctx, user); err != nil {
		return err
	}
	return tx.queries.RequestEmailChange(ctx, dbgen.RequestEmailChangeParams{UserID: user, NewEmail: email})
}

// A losing concurrent confirmation consumes its link as well. A savepoint
// recovers from the unique constraint without rolling back token consumption.
func (tx Tx) ConfirmEmailChange(ctx context.Context, user pgtype.UUID, current int64, hash []byte) (bool, error) {
	email, err := tx.queries.ConsumeEmailChange(ctx, dbgen.ConsumeEmailChangeParams{UserID: user, TokenHash: hash})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	prior, err := tx.queries.GetUserByID(ctx, user)
	if err != nil {
		return false, err
	}
	err = pgx.BeginFunc(ctx, tx.raw, func(savepoint pgx.Tx) error {
		_, err := dbgen.New(savepoint).SetVerifiedEmail(ctx, dbgen.SetVerifiedEmailParams{ID: user, Email: email})
		return err
	})
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "users_email_key" {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := tx.secureAccount(ctx, user, current, true); err != nil {
		return false, err
	}
	first, _ := utf8.DecodeRuneInString(email)
	_, domain, _ := strings.Cut(email, "@")
	if err := tx.queries.EnqueueEmailChangeNotice(ctx, dbgen.EnqueueEmailChangeNoticeParams{UserID: user, Recipient: prior.Email, MaskedEmail: string(first) + "***@" + domain, Locale: prior.PreferredLocale}); err != nil {
		return false, err
	}
	return true, tx.Event(ctx, user, "EMAIL_VERIFIED")
}

func (tx Tx) AccountDeletion(ctx context.Context, user pgtype.UUID, apply bool) ([]string, error) {
	last, err := tx.queries.LastConsoleOwner(ctx, user)
	if err != nil {
		return nil, err
	}
	if last.Bool {
		return []string{"DELETION_LAST_OWNER"}, nil
	}
	if apply {
		if err := tx.RevokeAllSessionsForUser(ctx, user); err != nil {
			return nil, err
		}
		if err := tx.queries.CancelEmailChange(ctx, user); err != nil {
			return nil, err
		}
		if err := tx.queries.InvalidateRecoveryLinks(ctx, dbgen.InvalidateRecoveryLinksParams{UserID: user, IncludeVerification: true}); err != nil {
			return nil, err
		}
	}
	blockers, err := tx.queries.AccountDeletion(ctx, dbgen.AccountDeletionParams{UserID: user, ApplyChange: apply})
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "AM185" {
		return []string{"DELETION_LAST_OWNER"}, nil
	}
	if err != nil || !apply || len(blockers) > 0 {
		return blockers, err
	}
	if err := tx.Event(ctx, user, "SESSION_REVOKED"); err != nil {
		return nil, err
	}
	return nil, tx.enqueueEmail(ctx, user, "identity.deletion_requested")
}
