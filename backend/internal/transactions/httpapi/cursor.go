package httpapi

import (
	"encoding/base64"

	"github.com/jackc/pgx/v5/pgtype"
)

const (
	cursorVersion = 1
	cursorSize    = 17 // Version byte followed by the movement's 16-byte public ID.
)

func encodeCursor(id pgtype.UUID) string {
	var payload [cursorSize]byte
	payload[0] = cursorVersion
	copy(payload[1:], id.Bytes[:])
	return base64.RawURLEncoding.EncodeToString(payload[:])
}

func decodeCursor(value string) (pgtype.UUID, bool) {
	var id pgtype.UUID
	if len(value) != base64.RawURLEncoding.EncodedLen(cursorSize) {
		return id, false
	}
	payload, err := base64.RawURLEncoding.Strict().DecodeString(value)
	if err != nil || len(payload) != cursorSize || payload[0] != cursorVersion {
		return id, false
	}
	copy(id.Bytes[:], payload[1:])
	id.Valid = true
	return id, true
}
