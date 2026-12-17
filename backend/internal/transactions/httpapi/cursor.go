package httpapi

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"

	"github.com/jackc/pgx/v5/pgtype"
)

type cursorCodec [32]byte

func newCursorCodec() cursorCodec {
	var key cursorCodec
	rand.Read(key[:])
	return key
}

func (key cursorCodec) signature(space pgtype.UUID, id []byte) []byte {
	mac := hmac.New(sha256.New, key[:])
	_, _ = mac.Write(space.Bytes[:])
	_, _ = mac.Write(id)
	return mac.Sum(nil)
}

func (key cursorCodec) encode(space, id pgtype.UUID) string {
	return base64.RawURLEncoding.EncodeToString(append(id.Bytes[:], key.signature(space, id.Bytes[:])...))
}

func (key cursorCodec) decode(space pgtype.UUID, value string) (pgtype.UUID, bool) {
	var id pgtype.UUID
	if len(value) != base64.RawURLEncoding.EncodedLen(16+sha256.Size) {
		return id, false
	}
	payload, err := base64.RawURLEncoding.Strict().DecodeString(value)
	if err != nil || len(payload) != 16+sha256.Size || !hmac.Equal(payload[16:], key.signature(space, payload[:16])) {
		return id, false
	}
	copy(id.Bytes[:], payload[:16])
	id.Valid = true
	return id, true
}
