package identity

import (
	"context"
	"crypto/sha256"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/oscar503sv/amuniva/backend/internal/identity/internal/repository"
)

var ErrInvalidToken = repository.ErrInvalidToken

func (s *Service) ResendVerification(ctx context.Context, actor Principal) error {
	if !actor.userID.Valid {
		return ErrUnauthenticated
	}
	return sessionError(repository.RequestVerification(ctx, s.db, actor.userID, actor.sessionID))
}

func (s *Service) RequestVerificationByEmail(ctx context.Context, email string) error {
	start := s.now()
	email, valid := normalizeEmail(email)
	if !valid {
		return &ValidationError{Fields: []string{"email"}}
	}
	err := repository.RequestVerificationByEmail(ctx, s.db, email)
	if waitErr := s.wait(ctx, start.Add(s.registerMinDuration).Sub(s.now())); waitErr != nil {
		return waitErr
	}
	return err
}

func (s *Service) RequestPasswordReset(ctx context.Context, email string) error {
	start := s.now()
	email, valid := normalizeEmail(email)
	if !valid {
		return &ValidationError{Fields: []string{"email"}}
	}
	err := repository.RequestPasswordReset(ctx, s.db, email)
	if waitErr := s.wait(ctx, start.Add(s.registerMinDuration).Sub(s.now())); waitErr != nil {
		return waitErr
	}
	return err
}

func (s *Service) ConfirmVerification(ctx context.Context, token string) error {
	hash, valid := emailTokenHash(token)
	if !valid {
		return ErrInvalidToken
	}
	return repository.ConfirmVerification(ctx, s.db, hash[:])
}

func (s *Service) ConfirmPasswordReset(ctx context.Context, token, secret string) error {
	if !validPassword(secret, registrationMinRunes) {
		return &ValidationError{Fields: []string{"newPassword"}}
	}
	tokenHash, valid := emailTokenHash(token)
	if !valid {
		return ErrInvalidToken
	}
	passwordHash, err := s.passwords.Hash(ctx, secret)
	if err != nil {
		return err
	}
	return repository.ConfirmPasswordReset(ctx, s.db, tokenHash[:], passwordHash)
}

func emailTokenHash(raw string) ([32]byte, bool) {
	if _, valid := decodeToken(raw); !valid {
		return [32]byte{}, false
	}
	return sha256.Sum256([]byte(raw)), true
}

// EnqueueConsoleVerification shares the outbox, throttle and identity event with
// the app. Platform authorizes the actor and locks the unverified account first.
func EnqueueConsoleVerification(ctx context.Context, tx pgx.Tx, id pgtype.UUID) (time.Duration, error) {
	return repository.EnqueueVerification(ctx, tx, id)
}
