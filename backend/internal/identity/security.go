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
	if !validPassword(next, registrationMinRunes) {
		return &ValidationError{Fields: []string{"newPassword"}}
	}
	return s.reauthenticate(ctx, actor, key, current, next, "identity.change_password", 204, func(tx repository.Tx) error {
		hash, err := s.passwords.Hash(ctx, next)
		if err != nil {
			return err
		}
		return tx.ChangePassword(ctx, actor.userID, actor.sessionID, hash)
	})
}

func (s *Service) RequestEmailChange(ctx context.Context, actor Principal, key, current, email string) error {
	start := s.now()
	email, valid := NormalizeEmail(email)
	if !valid {
		return &ValidationError{Fields: []string{"newEmail"}}
	}
	err := s.reauthenticate(ctx, actor, key, current, email, "identity.change_email", 202, func(tx repository.Tx) error {
		return tx.RequestEmailChange(ctx, actor.userID, email)
	})
	if err != nil {
		return err
	}
	return s.wait(ctx, start.Add(s.registerMinDuration).Sub(s.now()))
}

func (s *Service) reauthenticate(ctx context.Context, actor Principal, key, current, next, operation string, status int16, change func(repository.Tx) error) error {
	if !idempotency.ValidKey(key) {
		return &ValidationError{Fields: []string{"Idempotency-Key"}}
	}
	if !validPassword(current, 1) {
		return ErrInvalidCredentials
	}
	mac := hmac.New(sha256.New, actor.retryKey[:])
	if err := json.NewEncoder(mac).Encode([4]string{operation, key, current, next}); err != nil {
		return err
	}
	attempt := repository.SecurityAttempt{User: actor.userID, Operation: operation, Key: key, Fingerprint: mac.Sum(nil), Status: status}
	rejected := false
	err := s.withLockedSession(ctx, actor, func(tx repository.Tx) error {
		replay, err := tx.SecurityReplay(ctx, attempt)
		if err != nil || replay {
			return err
		}
		account := repository.Account{ID: actor.userID, Active: true}
		throttle, err := tx.Throttle(ctx, account)
		if err != nil {
			return err
		}
		if throttle.Until.After(s.now()) {
			rejected = true
			return s.reject(ctx, tx, account, current)
		}
		hash, err := tx.LockHash(ctx, account)
		if err != nil {
			return err
		}
		match, _, err := s.passwords.Verify(ctx, current, hash)
		if err != nil && !errors.Is(err, password.ErrInvalidHash) {
			return err
		}
		if !match {
			rejected = true
			if err := tx.SaveThrottle(ctx, account, afterFailure(throttle, s.now())); err != nil {
				return err
			}
			return tx.Event(ctx, actor.userID, "LOGIN_FAILED")
		}
		if throttle != (repository.Throttle{}) {
			if err := tx.SaveThrottle(ctx, account, repository.Throttle{}); err != nil {
				return err
			}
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
