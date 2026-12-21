package repository

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"
)

type WebFactor = dbgen.GetWebFactorRow

func (tx Tx) Factor(ctx context.Context, user pgtype.UUID) (WebFactor, error) {
	f, err := tx.queries.GetWebFactor(ctx, user)
	if errors.Is(err, pgx.ErrNoRows) {
		return WebFactor{}, nil
	}
	return f, err
}

func (tx Tx) Enroll(ctx context.Context, user pgtype.UUID, session int64, encrypted []byte, keyID string) error {
	if err := tx.queries.DeleteWebFactor(ctx, user); err != nil {
		return err
	}
	return tx.queries.InsertWebFactor(ctx, dbgen.InsertWebFactorParams{
		UserID: user, EnrollmentSessionID: pgtype.Int8{Int64: session, Valid: true}, SecretCiphertext: encrypted, KeyID: keyID,
	})
}

func (tx Tx) AcceptStep(ctx context.Context, user pgtype.UUID, factor, step int64) (bool, error) {
	n, err := tx.queries.AcceptWebFactor(ctx, dbgen.AcceptWebFactorParams{UserID: user, ID: factor, LastUsedStep: pgtype.Int8{Int64: step, Valid: true}})
	return n == 1, err
}

func (tx Tx) Remaining(ctx context.Context, user pgtype.UUID) (int32, error) {
	return tx.queries.CountRecoveryCodes(ctx, user)
}

func (tx Tx) ConsumeCode(ctx context.Context, user pgtype.UUID, hash []byte) (bool, error) {
	n, err := tx.queries.ConsumeRecoveryCode(ctx, dbgen.ConsumeRecoveryCodeParams{UserID: user, CodeHash: hash})
	if err != nil || n != 1 {
		return false, err
	}
	// Snapshot this batch before the same transaction replaces or deletes it.
	if err := tx.queries.EnqueueRecoveryNotice(ctx, user); err != nil {
		return false, err
	}
	return true, nil
}

func (tx Tx) ReplaceCodes(ctx context.Context, user pgtype.UUID, hashes [][]byte) error {
	if err := tx.queries.DeleteRecoveryCodes(ctx, user); err != nil {
		return err
	}
	for _, hash := range hashes {
		if err := tx.queries.InsertRecoveryCode(ctx, dbgen.InsertRecoveryCodeParams{UserID: user, CodeHash: hash}); err != nil {
			return err
		}
	}
	return nil
}

func (tx Tx) ChangeFactor(ctx context.Context, user pgtype.UUID, session int64, enabled bool) error {
	if err := tx.queries.DeleteLoginChallenge(ctx, user); err != nil {
		return err
	}
	if err := tx.queries.CancelEmailChange(ctx, user); err != nil {
		return err
	}
	if err := tx.RevokeOthers(ctx, user, session, false); err != nil {
		return err
	}
	if !enabled {
		if err := tx.queries.DeleteWebFactor(ctx, user); err != nil {
			return err
		}
		if err := tx.ReplaceCodes(ctx, user, nil); err != nil {
			return err
		}
		if err := tx.Event(ctx, user, "MFA_DISABLED"); err != nil {
			return err
		}
		return tx.enqueueEmail(ctx, user, "identity.totp_disabled")
	}
	if err := tx.Event(ctx, user, "MFA_ENABLED"); err != nil {
		return err
	}
	return tx.enqueueEmail(ctx, user, "identity.totp_enabled")
}

func (tx Tx) CodesRegenerated(ctx context.Context, user pgtype.UUID) error {
	return tx.enqueueEmail(ctx, user, "identity.codes_regenerated")
}

func (tx Tx) Challenge(ctx context.Context, user pgtype.UUID, hash []byte) error {
	if err := tx.queries.DeleteLoginChallenge(ctx, user); err != nil || hash == nil {
		return err
	}
	return tx.queries.InsertLoginChallenge(ctx, dbgen.InsertLoginChallengeParams{UserID: user, TokenHash: hash})
}

func (tx Tx) AttemptChallenge(ctx context.Context, user pgtype.UUID, hash []byte) (bool, error) {
	n, err := tx.queries.AttemptLoginChallenge(ctx, dbgen.AttemptLoginChallengeParams{UserID: user, TokenHash: hash})
	return n == 1, err
}

func (tx Tx) LockChallengeAccount(ctx context.Context, hash []byte, email string) (Account, error) {
	id, err := tx.queries.LockChallengeAccount(ctx, dbgen.LockChallengeAccountParams{TokenHash: hash, Email: email})
	if errors.Is(err, pgx.ErrNoRows) {
		return Account{}, nil
	}
	return Account{ID: id, Active: true}, err
}
