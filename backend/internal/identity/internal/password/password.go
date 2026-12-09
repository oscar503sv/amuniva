package password

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"golang.org/x/crypto/argon2"
)

const (
	MaxBytes = 512
	saltSize = 16
	keySize  = 32
)

type parameters struct {
	memory, iterations uint32
	parallelism        uint8
}

var current = parameters{memory: 47104, iterations: 1, parallelism: 1}
var encoding = base64.RawStdEncoding.Strict()
var ErrInvalidHash = errors.New("invalid password hash")

type Hasher struct {
	slots chan struct{}
}

func New() *Hasher {
	return &Hasher{slots: make(chan struct{}, 4)}
}

func (h *Hasher) derive(ctx context.Context, password string, salt []byte, p parameters) ([]byte, error) {
	select {
	case h.slots <- struct{}{}:
		defer func() { <-h.slots }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	key := argon2.IDKey([]byte(password), salt, p.iterations, p.memory, p.parallelism, keySize)
	return key, ctx.Err()
}

func (h *Hasher) Hash(ctx context.Context, password string) (string, error) {
	var salt [saltSize]byte
	rand.Read(salt[:])
	key, err := h.derive(ctx, password, salt[:], current)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version,
		current.memory, current.iterations, current.parallelism,
		encoding.EncodeToString(salt[:]), encoding.EncodeToString(key)), nil
}

func (h *Hasher) Verify(ctx context.Context, password, phc string) (match, rehash bool, err error) {
	p, salt, expected, err := parse(phc)
	if err != nil {
		return false, false, err
	}
	key, err := h.derive(ctx, password, salt, p)
	if err != nil {
		return false, false, err
	}
	match = subtle.ConstantTimeCompare(key, expected) == 1
	return match, match && p != current, nil
}

func (h *Hasher) Dummy(ctx context.Context, password string) error {
	var salt [saltSize]byte
	_, err := h.derive(ctx, password, salt[:], current)
	return err
}

func parse(phc string) (parameters, []byte, []byte, error) {
	var p parameters
	if len(phc) > 128 {
		return p, nil, nil, ErrInvalidHash
	}
	parts := strings.Split(phc, "$")
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" || parts[2] != "v=19" {
		return p, nil, nil, ErrInvalidHash
	}
	params := strings.Split(parts[3], ",")
	if len(params) != 3 {
		return p, nil, nil, ErrInvalidHash
	}
	memory, mErr := parameter(params[0], "m=")
	iterations, tErr := parameter(params[1], "t=")
	lanes, pErr := parameter(params[2], "p=")
	// Bound resource usage even if a persisted hash is corrupt.
	if mErr != nil || tErr != nil || pErr != nil || lanes < 1 || lanes > 4 ||
		memory < 8*lanes || memory > 64<<10 || iterations < 1 || iterations > 4 {
		return p, nil, nil, ErrInvalidHash
	}
	salt, saltErr := encoding.DecodeString(parts[4])
	key, keyErr := encoding.DecodeString(parts[5])
	if saltErr != nil || keyErr != nil || len(salt) != saltSize || len(key) != keySize ||
		encoding.EncodeToString(salt) != parts[4] || encoding.EncodeToString(key) != parts[5] {
		return p, nil, nil, ErrInvalidHash
	}
	return parameters{memory: uint32(memory), iterations: uint32(iterations), parallelism: uint8(lanes)}, salt, key, nil
}

func parameter(part, prefix string) (uint64, error) {
	value, ok := strings.CutPrefix(part, prefix)
	if !ok {
		return 0, ErrInvalidHash
	}
	return strconv.ParseUint(value, 10, 32)
}
