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
	Challenge string
	Token     string
	ExpiresAt time.Time
}

func createSession(ctx context.Context, tx repository.Tx, account repository.Account, browser string, now time.Time) (Session, error) {
	var token [32]byte
	rand.Read(token[:])
	hash := sha256.Sum256(token[:])
	absolute := now.Add(14 * 24 * time.Hour)
	if err := tx.CreateUserSession(ctx, account, hash[:], browser, now.Add(24*time.Hour), absolute); err != nil {
		return Session{}, err
	}
	return Session{Token: base64.RawURLEncoding.EncodeToString(token[:]), ExpiresAt: absolute}, nil
}

var ErrUnauthenticated = errors.New("unauthenticated")

// Principal identifies the actor and session without retaining a credential.
type Principal struct {
	userID          pgtype.UUID
	sessionID       int64
	retryKey        [32]byte
	expiresAt       time.Time
	legalRequired   bool
	preferredLocale string
}

func (p Principal) PreferredLocale() string { return p.preferredLocale }
func (p Principal) LegalRequired() bool     { return p.legalRequired }

func (s *Service) AcceptLegal(ctx context.Context, actor Principal, version string) error {
	if version != LegalVersion {
		return &ValidationError{Fields: []string{"acceptedLegalVersion"}}
	}
	return s.withLockedSession(ctx, actor, func(tx repository.Tx) error {
		return tx.RecordAcceptance(ctx, actor.userID, version, "renewal")
	})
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
	session, err := repository.FindUserSession(ctx, s.db, hash[:], LegalVersion)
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
			session, err = repository.FindUserSession(ctx, s.db, hash[:], LegalVersion)
			if err != nil {
				return Principal{}, sessionError(err)
			}
		}
	}
	// Domain-separated from the stored session hash. Never persist a fast password verifier.
	retryKey := sha256.Sum256([]byte("amuniva/security-retry/v1|" + raw))
	return Principal{
		userID: session.UserID, sessionID: session.ID, expiresAt: session.ExpiresAt,
		preferredLocale: session.PreferredLocale, legalRequired: !session.LegalAccepted, retryKey: retryKey,
	}, nil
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

// An untrusted display hint only. Never retain versions, OS or the raw header.
func browserFamily(ua string) string {
	switch {
	case strings.Contains(ua, "Edg/"), strings.Contains(ua, "EdgA/"), strings.Contains(ua, "EdgiOS/"):
		return "Edge"
	case strings.Contains(ua, "OPR/"):
		return "Opera"
	case strings.Contains(ua, "Firefox/"), strings.Contains(ua, "FxiOS/"):
		return "Firefox"
	case strings.Contains(ua, "Chrome/"), strings.Contains(ua, "CriOS/"):
		return "Chrome"
	case strings.Contains(ua, "Safari/"):
		return "Safari"
	default:
		return "Other"
	}
}

type ActiveSession = repository.ActiveSession

var ErrSessionNotFound = repository.ErrSessionNotFound

func (s *Service) ActiveSessions(ctx context.Context, actor Principal) ([]ActiveSession, error) {
	if !actor.userID.Valid {
		return nil, ErrUnauthenticated
	}
	return repository.ActiveSessions(ctx, s.db, actor.userID, actor.sessionID)
}

func (s *Service) RevokeSession(ctx context.Context, actor Principal, publicID string) error {
	var id pgtype.UUID
	if id.Scan(publicID) != nil || !id.Valid || id.String() != publicID {
		return ErrSessionNotFound
	}
	return s.withLockedSession(ctx, actor, func(tx repository.Tx) error {
		return tx.RevokeByPublicID(ctx, actor.userID, id)
	})
}

func (s *Service) RevokeOthers(ctx context.Context, actor Principal) error {
	return s.withLockedSession(ctx, actor, func(tx repository.Tx) error {
		return tx.RevokeOthers(ctx, actor.userID, actor.sessionID, false)
	})
}

func (s *Service) withLockedSession(ctx context.Context, actor Principal, fn func(repository.Tx) error) error {
	if !actor.userID.Valid {
		return ErrUnauthenticated
	}
	return repository.InTx(ctx, s.db, func(tx repository.Tx) error {
		if err := tx.LockActiveSessionUser(ctx, actor.sessionID, actor.userID); err != nil {
			return sessionError(err)
		}
		return fn(tx)
	})
}

// SessionDigest validates the opaque cookie encoding. The caller must check its realm in PostgreSQL.
func SessionDigest(raw string) ([32]byte, bool) { return sessionHash(raw) }
