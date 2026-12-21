package identity

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/identity/internal/repository"
)

const consoleKeyID = "console-totp-v1"

var ErrConsoleDenied = errors.New("console access denied")

type ConsoleLogin struct {
	Session
	FactorResult
}

func consoleToken() (string, []byte) {
	var raw [32]byte
	rand.Read(raw[:])
	hash := sha256.Sum256(raw[:])
	return base64.RawURLEncoding.EncodeToString(raw[:]), hash[:]
}

func consoleAAD(user pgtype.UUID) []byte { return []byte(consoleKeyID + "|" + user.String()) }

func (s *Service) startConsole(ctx context.Context, tx repository.Tx, user pgtype.UUID, enroll bool, out *ConsoleLogin) error {
	token, hash := consoleToken()
	var pending []byte
	if enroll {
		aead, err := s.totpCipher()
		if err != nil {
			return err
		}
		var secret [20]byte
		rand.Read(secret[:])
		pending = aead.Seal(nil, nil, secret[:], consoleAAD(user)) //nolint:gosec // GCM prepends its own random nonce.
		out.Secret = base32.StdEncoding.EncodeToString(secret[:])
	}
	out.Challenge = token
	return tx.StartConsole(ctx, user, hash, pending)
}

func (s *Service) BeginConsole(ctx context.Context, email, secret string) (ConsoleLogin, error) {
	email, err := validate(email, secret, 1)
	if err != nil {
		return ConsoleLogin{}, err
	}
	var out ConsoleLogin
	denied := ErrInvalidCredentials
	err = repository.InTx(ctx, s.db, func(tx repository.Tx) error {
		account, err := tx.LockAccount(ctx, email)
		if err != nil {
			return err
		}
		_, ok, err := s.verifyLoginPassword(ctx, tx, account, secret)
		if err != nil {
			return err
		}
		if !ok {
			return tx.ConsoleEvent(ctx, account.ID, "LOGIN", false)
		}
		member, err := tx.ConsoleMember(ctx, account.ID)
		if err != nil {
			return err
		}
		if !member {
			denied = ErrConsoleDenied
			return tx.ConsoleEvent(ctx, account.ID, "LOGIN", false)
		}
		factor, err := tx.ConsoleFactor(ctx, account.ID)
		if err != nil {
			return err
		}
		return s.startConsole(ctx, tx, account.ID, factor.ID == 0, &out)
	})
	if err != nil {
		return ConsoleLogin{}, err
	}
	if out.Challenge == "" {
		return ConsoleLogin{}, denied
	}
	return out, nil
}

func (s *Service) CompleteConsole(ctx context.Context, challenge, code, agent string) (ConsoleLogin, error) {
	hash, valid := sessionHash(challenge)
	var out ConsoleLogin
	err := repository.InTx(ctx, s.db, func(tx repository.Tx) error {
		if !valid {
			return tx.ConsoleEvent(ctx, pgtype.UUID{}, "LOGIN", false)
		}
		account, err := tx.LockConsole(ctx, hash[:])
		if errors.Is(err, pgx.ErrNoRows) {
			return tx.ConsoleEvent(ctx, pgtype.UUID{}, "LOGIN", false)
		}
		if err != nil {
			return err
		}
		user := account.ID
		throttle, err := tx.Throttle(ctx, account)
		if err != nil {
			return err
		}
		if throttle.Until.After(s.now()) {
			return tx.ConsoleEvent(ctx, user, "LOGIN", false)
		}
		pending, err := tx.AttemptConsole(ctx, user, hash[:])
		if errors.Is(err, pgx.ErrNoRows) {
			return tx.ConsoleEvent(ctx, user, "LOGIN", false)
		}
		if err != nil {
			return err
		}
		ok, err := s.verifyConsole(ctx, tx, user, pending, code, &out)
		if err != nil {
			return err
		}
		if !ok {
			if err := tx.SaveThrottle(ctx, account, afterFailure(throttle, s.now())); err != nil {
				return err
			}
			return tx.ConsoleEvent(ctx, user, "LOGIN", false)
		}
		// Recovery authorizes a new enrollment only. A fresh TOTP is still mandatory.
		if out.Challenge != "" {
			return nil
		}
		if err := tx.SaveThrottle(ctx, account, repository.Throttle{}); err != nil {
			return err
		}
		token, digest := consoleToken()
		now := s.now()
		out.Token = token
		out.ExpiresAt = now.Add(4 * time.Hour)
		return tx.IssueConsole(ctx, user, digest, browserFamily(agent), now.Add(15*time.Minute), out.ExpiresAt)
	})
	if err != nil {
		return ConsoleLogin{}, err
	}
	if out.Token == "" && out.Challenge == "" {
		return ConsoleLogin{}, ErrInvalidCredentials
	}
	return out, nil
}

func (s *Service) verifyConsole(ctx context.Context, tx repository.Tx, user pgtype.UUID, pending []byte, code string, out *ConsoleLogin) (bool, error) {
	encrypted := pending
	var id int64
	if pending == nil {
		f, err := tx.ConsoleFactor(ctx, user)
		if err != nil || f.ID == 0 || f.KeyID != consoleKeyID {
			return false, err
		}
		if len(code) == 26 {
			hash := sha256.Sum256([]byte(strings.ToUpper(code)))
			ok, err := tx.ConsumeConsoleCode(ctx, user, hash[:])
			if err != nil || !ok {
				return false, err
			}
			if err := tx.ConsoleEvent(ctx, user, "RECOVERY", true); err != nil {
				return false, err
			}
			return true, s.startConsole(ctx, tx, user, true, out)
		}
		encrypted, id = f.SecretCiphertext, f.ID
	}
	if len(code) != 6 {
		return false, nil
	}
	aead, err := s.totpCipher()
	if err != nil {
		return false, err
	}
	secret, err := aead.Open(nil, nil, encrypted, consoleAAD(user))
	if err != nil {
		return false, err
	}
	step := s.matchStep(secret, code)
	if step == 0 {
		return false, nil
	}
	if pending == nil {
		return tx.AcceptConsoleStep(ctx, user, id, step)
	}
	codes, hashes := generateCodes()
	out.Codes = codes
	return true, tx.EnrollConsole(ctx, user, consoleKeyID, pending, step, hashes)
}
