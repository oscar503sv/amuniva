package identity

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/identity/internal/repository"
)

type Session struct {
	Token     string
	ExpiresAt time.Time
}

func createSession(ctx context.Context, tx repository.Tx, account repository.Account, now time.Time) (Session, error) {
	var token [32]byte
	rand.Read(token[:])
	hash := sha256.Sum256(token[:])
	absolute := now.Add(14 * 24 * time.Hour)
	if err := tx.CreateUserSession(ctx, account, hash[:], now.Add(24*time.Hour), absolute); err != nil {
		return Session{}, err
	}
	return Session{Token: base64.RawURLEncoding.EncodeToString(token[:]), ExpiresAt: absolute}, nil
}

var ErrUnauthenticated = errors.New("unauthenticated")

// Principal identifies the actor and session without retaining a credential.
type Principal struct {
	userID    pgtype.UUID
	sessionID int64
	expiresAt time.Time
}

func (p Principal) UserID() string       { return p.userID.String() }
func (p Principal) SessionID() int64     { return p.sessionID }
func (p Principal) ExpiresAt() time.Time { return p.expiresAt }

func sessionHash(raw string) ([32]byte, bool) {
	token, valid := decodeToken(raw)
	if !valid {
		return [32]byte{}, false
	}
	return sha256.Sum256(token[:]), true
}

func decodeToken(raw string) ([32]byte, bool) {
	var token [32]byte
	// Strict base64 still ignores CR/LF. Reject them before decoding.
	if len(raw) != base64.RawURLEncoding.EncodedLen(len(token)) || strings.ContainsAny(raw, "\r\n") {
		return [32]byte{}, false
	}
	n, err := base64.RawURLEncoding.Strict().Decode(token[:], []byte(raw))
	if err != nil || n != len(token) {
		return [32]byte{}, false
	}
	return token, true
}

func (s *Service) ValidateSession(ctx context.Context, raw string) (Principal, error) {
	hash, valid := sessionHash(raw)
	if !valid {
		return Principal{}, ErrUnauthenticated
	}
	session, err := repository.FindUserSession(ctx, s.db, hash[:])
	if err != nil {
		return Principal{}, sessionError(err)
	}
	if session.RefreshDue {
		updated, err := repository.RefreshUserSession(ctx, s.db, session.ID)
		if err != nil {
			return Principal{}, err
		}
		if updated == 0 {
			// A competing request may have refreshed the session, or it may
			// have expired or been revoked since the first lookup.
			session, err = repository.FindUserSession(ctx, s.db, hash[:])
			if err != nil {
				return Principal{}, sessionError(err)
			}
		}
	}
	return Principal{userID: session.UserID, sessionID: session.ID, expiresAt: session.ExpiresAt}, nil
}

func sessionError(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrUnauthenticated
	}
	return err
}

func (s *Service) Logout(ctx context.Context, actor Principal) error {
	if !actor.userID.Valid {
		return ErrUnauthenticated
	}
	return repository.InTx(ctx, s.db, func(tx repository.Tx) error {
		n, err := tx.RevokeUserSession(ctx, actor.sessionID, actor.userID)
		if err != nil || n == 0 {
			return err
		}
		return tx.Event(ctx, actor.userID, "LOGOUT")
	})
}

func (s *Service) LogoutAll(ctx context.Context, actor Principal) error {
	if !actor.userID.Valid {
		return ErrUnauthenticated
	}
	return repository.InTx(ctx, s.db, func(tx repository.Tx) error {
		if err := tx.LockActiveSessionUser(ctx, actor.sessionID, actor.userID); err != nil {
			return sessionError(err)
		}
		if err := tx.RevokeAllSessionsForUser(ctx, actor.userID); err != nil {
			return err
		}
		return tx.Event(ctx, actor.userID, "SESSION_REVOKED")
	})
}
