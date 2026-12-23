package identity

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/oscar503sv/amuniva/backend/internal/identity/internal/password"
	"github.com/oscar503sv/amuniva/backend/internal/identity/internal/repository"
	"golang.org/x/text/unicode/norm"
)

var ErrInvalidCredentials = errors.New("invalid credentials")

type ValidationError struct {
	Fields []string
}

func (e *ValidationError) Error() string { return "invalid authentication fields" }

type passwordHasher interface {
	Hash(context.Context, string) (string, error)
	Verify(context.Context, string, string) (bool, bool, error)
	Dummy(context.Context, string) error
}

type Service struct {
	exports             sync.Map // active downloads by user in this API process
	totpKey             [32]byte
	db                  repository.DB
	passwords           passwordHasher
	registerMinDuration time.Duration
	now                 func() time.Time
	wait                func(context.Context, time.Duration) error
}

func New(db repository.DB, registerMinDuration time.Duration) *Service {
	return &Service{
		db: db, passwords: password.New(), registerMinDuration: registerMinDuration,
		now: time.Now, wait: waitDuration,
	}
}

var emailDomainLabel = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)

// NormalizeEmail validates and canonicalizes a user or invitation email using
// the same rules as registration and login.
func NormalizeEmail(email string) (string, bool) {
	if !utf8.ValidString(email) {
		return "", false
	}
	email = strings.TrimSpace(email)
	local, domain, found := strings.Cut(email, "@")
	if !found || local == "" || strings.HasPrefix(local, ".") || strings.HasSuffix(local, ".") ||
		strings.Contains(local, "..") ||
		strings.IndexFunc(local, func(r rune) bool { return unicode.IsSpace(r) || unicode.Is(unicode.C, r) }) != -1 {
		return "", false
	}
	// Check the original domain before Unicode transformations so it must
	// actually be ASCII. Case-folding can otherwise turn some runes into ASCII.
	for _, r := range domain {
		if r > unicode.MaxASCII {
			return "", false
		}
	}
	domain = strings.ToLower(domain)
	if !strings.Contains(domain, ".") {
		return "", false
	}
	for label := range strings.SplitSeq(domain, ".") {
		if !emailDomainLabel.MatchString(label) {
			return "", false
		}
	}
	email = norm.NFC.String(strings.ToLower(local)) + "@" + domain
	return email, utf8.RuneCountInString(email) <= 254
}

func normalizeEmail(email string) (string, bool) { return NormalizeEmail(email) }

const registrationMinRunes = 12

func validPassword(secret string, minRunes int) bool {
	if len(secret) > password.MaxBytes || !utf8.ValidString(secret) {
		return false
	}
	count := utf8.RuneCountInString(secret)
	return count >= minRunes && count <= 128
}

func validate(email, secret string, minRunes int) (string, error) {
	normalized, valid := normalizeEmail(email)
	var fields []string
	if !valid {
		fields = append(fields, "email")
	}
	if !validPassword(secret, minRunes) {
		fields = append(fields, "password")
	}
	if len(fields) != 0 {
		return "", &ValidationError{Fields: fields}
	}
	return normalized, nil
}

// LegalVersion identifies the bilingual terms and privacy policy as a pair.
const LegalVersion = "2026-12-23"

// RegistrationAccess carries the server policy, bearer link and initial profile locale.
// Its zero value denies admission.
type RegistrationAccess struct {
	Open   bool
	Token  string
	Locale string
}

func (s *Service) Register(ctx context.Context, email, secret, acceptedVersion string, access RegistrationAccess) error {
	if acceptedVersion != LegalVersion {
		return &ValidationError{Fields: []string{"acceptedLegalVersion"}}
	}
	switch access.Locale {
	case "":
		access.Locale = "es"
	case "es", "en":
	default:
		return &ValidationError{Fields: []string{"locale"}}
	}
	start := s.now()
	email, err := validate(email, secret, registrationMinRunes)
	if err != nil {
		return err
	}
	hash, err := s.passwords.Hash(ctx, secret)
	if err == nil {
		var random [16]byte
		rand.Read(random[:]) // Go 1.27 fills the buffer or terminates the process.
		throwawayEmail := hex.EncodeToString(random[:]) + "@registration.invalid"
		var proof []byte
		if !access.Open || access.Token != "" {
			digest := sha256.Sum256([]byte(access.Token))
			proof = digest[:]
		}
		err = repository.Register(ctx, s.db, email, throwawayEmail, hash, acceptedVersion, access.Locale, proof, access.Open)
	}
	// Wait after releasing the database connection and Argon2 slot.
	if waitErr := s.wait(ctx, start.Add(s.registerMinDuration).Sub(s.now())); waitErr != nil {
		return waitErr
	}
	return err
}

func waitDuration(ctx context.Context, duration time.Duration) error {
	if duration <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return ctx.Err()
	}
}

func (s *Service) Login(ctx context.Context, email, secret string) (Session, error) {
	return s.LoginReplacingSession(ctx, email, secret, "", "")
}

// LoginReplacingSession revokes a presented session for the same account only after credentials
// have been verified, in the same transaction as issuance.
func (s *Service) LoginReplacingSession(ctx context.Context, email, secret, previousToken, userAgent string) (Session, error) {

	email, err := validate(email, secret, 1)
	if err != nil {
		return Session{}, err
	}
	var session Session
	err = repository.InTx(ctx, s.db, func(tx repository.Tx) error {
		// Serialize attempts against the same account, including the first one
		// before any throttle row exists. Status changes also take this lock.
		account, err := tx.LockAccount(ctx, email)
		if err != nil {
			return err
		}
		throttle, matched, err := s.verifyLoginPassword(ctx, tx, account, secret)
		if err != nil {
			return err
		}
		if !matched {
			return tx.Event(ctx, account.ID, "LOGIN_FAILED")
		}
		factor, err := tx.Factor(ctx, account.ID)
		if err != nil {
			return err
		}
		if factor.ConfirmedAt.Valid {
			var raw [32]byte
			rand.Read(raw[:]) // Go 1.27 fills the buffer or terminates the process.
			hash := sha256.Sum256(raw[:])
			session.Challenge = base64.RawURLEncoding.EncodeToString(raw[:])
			return tx.Challenge(ctx, account.ID, hash[:])
		}
		return s.finishLogin(ctx, tx, account, throttle, previousToken, userAgent, &session)
	})
	if err != nil {
		return Session{}, err
	}
	if session.Token == "" && session.Challenge == "" {
		return Session{}, ErrInvalidCredentials
	}
	return session, nil
}

func (s *Service) reject(ctx context.Context, tx repository.Tx, account repository.Account, secret string) error {
	if err := s.passwords.Dummy(ctx, secret); err != nil {
		return err
	}
	return tx.Event(ctx, account.ID, "LOGIN_FAILED")
}

var lockDurations = [...]time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute, time.Hour}

func afterFailure(throttle repository.Throttle, now time.Time) repository.Throttle {
	throttle.Failures++
	if throttle.Failures == 5 {
		throttle.Failures = 0
		throttle.Level = min(throttle.Level+1, int32(len(lockDurations)))
		throttle.Until = now.Add(lockDurations[throttle.Level-1])
	}
	return throttle
}

func (s *Service) finishLogin(ctx context.Context, tx repository.Tx, account repository.Account, throttle repository.Throttle, previousToken, userAgent string, session *Session) error {
	oldHash, replace := sessionHash(previousToken)
	if throttle != (repository.Throttle{}) {
		if err := tx.SaveThrottle(ctx, account, repository.Throttle{}); err != nil {
			return err
		}
	}
	if replace {
		if err := tx.RevokePreviousUserSession(ctx, account, oldHash[:]); err != nil {
			return err
		}
	}
	var err error
	*session, err = createSession(ctx, tx, account, browserFamily(userAgent), s.now())
	if err != nil {
		return err
	}
	return tx.Event(ctx, account.ID, "LOGIN_SUCCEEDED")
}

func (s *Service) CompleteLogin(ctx context.Context, email, challenge, code, previousToken, userAgent string) (Session, error) {
	hash, valid := sessionHash(challenge)
	email, known := NormalizeEmail(email)
	if !valid || !known {
		return Session{}, ErrInvalidCredentials
	}
	var session Session
	err := repository.InTx(ctx, s.db, func(tx repository.Tx) error {
		account, err := tx.LockChallengeAccount(ctx, hash[:], email)
		if err != nil || !account.Active {
			return err
		}
		throttle, err := tx.Throttle(ctx, account)
		if err != nil || throttle.Until.After(s.now()) {
			return err
		}
		ok, err := tx.AttemptChallenge(ctx, account.ID, hash[:])
		if err != nil || !ok {
			return err
		}
		factor, err := tx.Factor(ctx, account.ID)
		if err != nil || !factor.ConfirmedAt.Valid {
			return err
		}
		match, err := s.verifyCode(ctx, tx, account.ID, factor, code)
		if err != nil {
			return err
		}
		if !match {
			if err := tx.SaveThrottle(ctx, account, afterFailure(throttle, s.now())); err != nil {
				return err
			}
			return tx.Event(ctx, account.ID, "MFA_FAILED")
		}
		if err := tx.Challenge(ctx, account.ID, nil); err != nil {
			return err
		}
		account.MFAVerified = true
		return s.finishLogin(ctx, tx, account, throttle, previousToken, userAgent, &session)
	})
	if err != nil {
		return Session{}, err
	}
	if session.Token == "" {
		return Session{}, ErrInvalidCredentials
	}
	return session, nil
}

// Both realms share the account lock, Argon2 budget and progressive lockout.
// Failed attempts must commit the throttle and the realm-specific audit event.
func (s *Service) verifyLoginPassword(ctx context.Context, tx repository.Tx, account repository.Account, secret string) (repository.Throttle, bool, error) {
	var throttle repository.Throttle
	var err error
	if account.Active {
		throttle, err = tx.Throttle(ctx, account)
		if err != nil {
			return throttle, false, err
		}
	}
	if !account.Active || throttle.Until.After(s.now()) {
		return throttle, false, s.passwords.Dummy(ctx, secret)
	}
	hash, err := tx.LockHash(ctx, account)
	if err != nil {
		return throttle, false, err
	}
	match, rehash, err := s.passwords.Verify(ctx, secret, hash)
	if errors.Is(err, password.ErrInvalidHash) {
		return throttle, false, s.passwords.Dummy(ctx, secret)
	}
	if err != nil {
		return throttle, false, err
	}
	if !match {
		return throttle, false, tx.SaveThrottle(ctx, account, afterFailure(throttle, s.now()))
	}
	if rehash {
		hash, err = s.passwords.Hash(ctx, secret)
		if err == nil {
			err = tx.Rehash(ctx, account, hash)
		}
	}
	return throttle, true, err
}
