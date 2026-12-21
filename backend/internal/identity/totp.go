package identity

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1" //nolint:gosec // RFC 6238 uses HMAC-SHA1 for authenticator interoperability.
	"crypto/sha256"
	"encoding/base32"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/identity/internal/repository"
)

const totpKeyID = "web-totp-v1"

func NewWithTOTP(db repository.DB, duration time.Duration, key [32]byte) *Service {
	s := New(db, duration)
	s.totpKey = key
	return s
}

func (s *Service) totpCipher() (cipher.AEAD, error) {
	if s.totpKey == [32]byte{} {
		return nil, errors.New("missing TOTP key")
	}
	block, err := aes.NewCipher(s.totpKey[:])
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

func factorAAD(user pgtype.UUID, session int64) []byte {
	return fmt.Appendf(nil, "%s|%s|%d", totpKeyID, user.String(), session)
}

func timeCode(secret []byte, step int64) string {
	mac := hmac.New(sha1.New, secret)
	_, _ = mac.Write(binary.BigEndian.AppendUint64(nil, uint64(step))) //nolint:gosec // Unix steps are positive.
	digest := mac.Sum(nil)
	offset := digest[len(digest)-1] & 15
	return fmt.Sprintf("%06d", (binary.BigEndian.Uint32(digest[offset:])&0x7fffffff)%1000000)
}

func (s *Service) verifyCode(ctx context.Context, tx repository.Tx, user pgtype.UUID, f repository.WebFactor, code string) (bool, error) {
	if f.ID == 0 || f.KeyID != totpKeyID {
		return false, nil
	}
	if len(code) != 6 {
		if !f.ConfirmedAt.Valid || len(code) != 26 {
			return false, nil
		}
		hash := sha256.Sum256([]byte(strings.ToUpper(code)))
		return tx.ConsumeCode(ctx, user, hash[:])
	}
	aead, err := s.totpCipher()
	if err != nil {
		return false, err
	}
	if len(f.SecretCiphertext) != 20+aead.Overhead() {
		return false, errors.New("invalid factor length")
	}
	secret, err := aead.Open(nil, nil, f.SecretCiphertext, factorAAD(user, f.EnrollmentSessionID.Int64))
	if err != nil {
		return false, err
	}
	accepted := s.matchStep(secret, code)
	if accepted == 0 || accepted <= f.LastUsedStep.Int64 {
		return false, nil
	}
	return tx.AcceptStep(ctx, user, f.ID, accepted)
}

func (s *Service) matchStep(secret []byte, code string) int64 {
	step := s.now().Unix() / 30
	var accepted int64
	for i := step - 1; i <= step+1; i++ {
		if hmac.Equal([]byte(code), []byte(timeCode(secret, i))) {
			accepted = i
		}
	}
	return accepted
}

type FactorStatus struct {
	Enabled   bool  `json:"enabled"`
	Remaining int32 `json:"remaining"`
}

func (s *Service) FactorStatus(ctx context.Context, actor Principal) (FactorStatus, error) {
	var status FactorStatus
	err := s.withLockedSession(ctx, actor, func(tx repository.Tx) error {
		f, err := tx.Factor(ctx, actor.userID)
		if err != nil || !f.ConfirmedAt.Valid {
			return err
		}
		status.Enabled = true
		status.Remaining, err = tx.Remaining(ctx, actor.userID)
		return err
	})
	return status, err
}

type FactorResult struct {
	Secret string   `json:"secret,omitempty"`
	Codes  []string `json:"codes,omitempty"`
}

func generateCodes() ([]string, [][]byte) {
	codes := make([]string, 10)
	hashes := make([][]byte, len(codes))
	for i := range codes {
		var raw [16]byte
		rand.Read(raw[:]) // Go 1.27 fills the buffer or terminates the process.
		codes[i] = base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(raw[:])
		hash := sha256.Sum256([]byte(codes[i]))
		hashes[i] = hash[:]
	}
	return codes, hashes
}

func (s *Service) ManageFactor(ctx context.Context, actor Principal, action, key, password, code string) (FactorResult, error) {
	var result FactorResult
	var status int16 = 200
	switch action {
	case "setup", "confirm", "regenerate":
	case "disable":
		status = 204
	default:
		return result, ErrInvalidCredentials
	}
	err := s.reauthenticate(ctx, actor, key, password, "", code, "identity.totp_"+action, status, func(tx repository.Tx) error {
		switch action {
		case "setup":
			aead, err := s.totpCipher()
			if err != nil {
				return err
			}
			var secret [20]byte
			rand.Read(secret[:])                                                                  // Go 1.27 fills the buffer or terminates the process.
			encrypted := aead.Seal(nil, nil, secret[:], factorAAD(actor.userID, actor.sessionID)) //nolint:gosec // NewGCMWithRandomNonce requires nil and prepends a fresh nonce.
			result.Secret = base32.StdEncoding.EncodeToString(secret[:])
			return tx.Enroll(ctx, actor.userID, actor.sessionID, encrypted, totpKeyID)
		case "disable":
			return tx.ChangeFactor(ctx, actor.userID, actor.sessionID, false)
		}
		codes, hashes := generateCodes()
		if err := tx.ReplaceCodes(ctx, actor.userID, hashes); err != nil {
			return err
		}
		result.Codes = codes
		if action == "confirm" {
			return tx.ChangeFactor(ctx, actor.userID, actor.sessionID, true)
		}
		return tx.CodesRegenerated(ctx, actor.userID)
	})
	if err != nil {
		return FactorResult{}, err
	}
	return result, nil
}
