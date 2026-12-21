package identity

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"errors"

	"github.com/oscar503sv/amuniva/backend/internal/identity/internal/password"
	"github.com/oscar503sv/amuniva/backend/internal/identity/internal/repository"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/idempotency"
)

var ErrKeyConflict = idempotency.ErrConflict

func (s *Service) ChangePassword(ctx context.Context, actor Principal, key, current, next string) error {
	return s.ChangePasswordWithCode(ctx, actor, key, current, next, "")
}

func (s *Service) ChangePasswordWithCode(ctx context.Context, actor Principal, key, current, next, code string) error {
	if !validPassword(next, registrationMinRunes) {
		return &ValidationError{Fields: []string{"newPassword"}}
	}
	return s.reauthenticate(ctx, actor, key, current, next, code, "identity.change_password", 204, func(tx repository.Tx) error {
		hash, err := s.passwords.Hash(ctx, next)
		if err != nil {
			return err
		}
		return tx.ChangePassword(ctx, actor.userID, actor.sessionID, hash)
	})
}

func (s *Service) RequestEmailChange(ctx context.Context, actor Principal, key, current, email string) error {
	return s.RequestEmailChangeWithCode(ctx, actor, key, current, email, "")
}

func (s *Service) RequestEmailChangeWithCode(ctx context.Context, actor Principal, key, current, email, code string) error {
	start := s.now()
	email, valid := NormalizeEmail(email)
	if !valid {
		return &ValidationError{Fields: []string{"newEmail"}}
	}
	err := s.reauthenticate(ctx, actor, key, current, email, code, "identity.change_email", 202, func(tx repository.Tx) error {
		return tx.RequestEmailChange(ctx, actor.userID, email)
	})
	if err != nil {
		return err
	}
	return s.wait(ctx, start.Add(s.registerMinDuration).Sub(s.now()))
}

func (s *Service) reauthenticate(ctx context.Context, actor Principal, key, current, next, code, operation string, status int16, change func(repository.Tx) error) error {
	if !idempotency.ValidKey(key) {
		return &ValidationError{Fields: []string{"Idempotency-Key"}}
	}
	if operation != "identity.totp_confirm" && !validPassword(current, 1) {
		return ErrInvalidCredentials
	}
	mac := hmac.New(sha256.New, actor.retryKey[:])
	fields := []string{operation, key, current, next}
	if code != "" {
		fields = append(fields, code)
	}
	if err := json.NewEncoder(mac).Encode(fields); err != nil {
		return err
	}
	attempt := repository.SecurityAttempt{User: actor.userID, Operation: operation, Key: key, Fingerprint: mac.Sum(nil), Status: status}
	rejected := false
	err := s.withLockedSession(ctx, actor, func(tx repository.Tx) error {
		replay, err := tx.SecurityReplay(ctx, attempt)
		// Never replay provisioning secrets or recovery codes.
		if replay && status == 200 {
			return ErrKeyConflict
		}
		if err != nil || replay {
			return err
		}
		ok, err := s.verifyLocked(ctx, tx, actor, operation, current, code)
		if err != nil || !ok {
			rejected = true
			return err
		}
		if err := change(tx); err != nil {
			return err
		}
		return tx.CompleteSecurityAttempt(ctx, attempt)
	})
	if err == nil && rejected {
		return ErrInvalidCredentials
	}
	return err
}

func (s *Service) ConfirmEmailChange(ctx context.Context, actor Principal, token string) error {
	hash, valid := emailTokenHash(token)
	if !valid {
		return ErrInvalidToken
	}
	var changed bool
	err := s.withLockedSession(ctx, actor, func(tx repository.Tx) error {
		var err error
		changed, err = tx.ConfirmEmailChange(ctx, actor.userID, actor.sessionID, hash[:])
		return err
	})
	if err == nil && !changed {
		return ErrInvalidToken
	}
	return err
}

func (s *Service) checkSecurityCredentials(ctx context.Context, tx repository.Tx, actor Principal, account repository.Account, operation, current, code string) (bool, error) {
	if operation != "identity.totp_confirm" {
		hash, err := tx.LockHash(ctx, account)
		if err != nil {
			return false, err
		}
		match, _, err := s.passwords.Verify(ctx, current, hash)
		if errors.Is(err, password.ErrInvalidHash) {
			return false, nil
		}
		if err != nil || !match {
			return false, err
		}
	}
	f, err := tx.Factor(ctx, actor.userID)
	if err != nil {
		return false, err
	}
	if !f.ConfirmedAt.Valid {
		switch operation {
		case "identity.totp_confirm":
			if !f.Fresh || f.EnrollmentSessionID.Int64 != actor.sessionID {
				return false, nil
			}
		case "identity.totp_setup", "identity.change_password", "identity.change_email", "identity.delete_account", "identity.export":
			return true, nil
		default:
			return false, nil
		}
	} else if operation == "identity.totp_setup" || operation == "identity.totp_confirm" {
		return false, nil
	}
	return s.verifyCode(ctx, tx, actor.userID, f, code)
}

// Call under the session lock. A rejection commits the failure counter.
func (s *Service) verifyLocked(ctx context.Context, tx repository.Tx, actor Principal, operation, current, code string) (bool, error) {
	account := repository.Account{ID: actor.userID, Active: true}
	throttle, err := tx.Throttle(ctx, account)
	if err != nil {
		return false, err
	}
	if throttle.Until.After(s.now()) {
		return false, s.reject(ctx, tx, account, current)
	}
	match, err := s.checkSecurityCredentials(ctx, tx, actor, account, operation, current, code)
	if err != nil {
		return false, err
	}
	if !match {
		if err := tx.SaveThrottle(ctx, account, afterFailure(throttle, s.now())); err != nil {
			return false, err
		}
		return false, tx.Event(ctx, actor.userID, "LOGIN_FAILED")
	}
	if throttle != (repository.Throttle{}) {
		if err := tx.SaveThrottle(ctx, account, repository.Throttle{}); err != nil {
			return false, err
		}
	}
	return true, nil
}

type DeletionBlocked struct {
	Blockers []string `json:"blockers"`
}

func (e *DeletionBlocked) Error() string { return "household obligations prevent account deletion" }

func (s *Service) DeletionStatus(ctx context.Context, actor Principal) ([]string, error) {
	var blockers []string
	err := s.withLockedSession(ctx, actor, func(tx repository.Tx) error {
		var err error
		blockers, err = tx.AccountDeletion(ctx, actor.userID, false)
		return err
	})
	return blockers, err
}

func (s *Service) RequestDeletion(ctx context.Context, actor Principal, key, current, confirmation, code string) error {
	if confirmation != "DELETE" {
		return &ValidationError{Fields: []string{"confirmation"}}
	}
	return s.reauthenticate(ctx, actor, key, current, confirmation, code, "identity.delete_account", 202, func(tx repository.Tx) error {
		blockers, err := tx.AccountDeletion(ctx, actor.userID, true)
		if err != nil {
			return err
		}
		// Roll back the entire attempt, including recovery-code consumption and revocations.
		if len(blockers) > 0 {
			return &DeletionBlocked{Blockers: blockers}
		}
		return nil
	})
}
