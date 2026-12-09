package identity

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"time"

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
