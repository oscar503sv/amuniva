package httpapi

import (
	"crypto/sha256"
	"encoding/base64"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/transactions"
)

const (
	legacyCursorVersion = 1
	legacyCursorSize    = 17 // Version byte followed by the movement's 16-byte public ID.
	cursorVersion       = 2
	fingerprintSize     = 16
	cursorSize          = 1 + 16 + fingerprintSize // Version, public ID and filter fingerprint.
)

type decodedCursor struct {
	id          pgtype.UUID
	fingerprint [16]byte
	version     byte
}

func encodeCursor(id pgtype.UUID, fingerprint [16]byte) string {
	var payload [cursorSize]byte
	payload[0] = cursorVersion
	copy(payload[1:17], id.Bytes[:])
	copy(payload[17:], fingerprint[:])
	return base64.RawURLEncoding.EncodeToString(payload[:])
}

func decodeCursor(value string) (decodedCursor, bool) {
	var cursor decodedCursor
	if value == "" || len(value) > 64 {
		return cursor, false
	}
	payload, err := base64.RawURLEncoding.Strict().DecodeString(value)
	if err != nil || len(payload) == 0 {
		return cursor, false
	}
	switch payload[0] {
	case legacyCursorVersion:
		if len(payload) != legacyCursorSize {
			return cursor, false
		}
		cursor.version = legacyCursorVersion
		copy(cursor.id.Bytes[:], payload[1:])
	case cursorVersion:
		if len(payload) != cursorSize {
			return cursor, false
		}
		cursor.version = cursorVersion
		copy(cursor.id.Bytes[:], payload[1:17])
		copy(cursor.fingerprint[:], payload[17:])
	default:
		return cursor, false
	}
	cursor.id.Valid = true
	return cursor, true
}

// filterFingerprint binds a cursor to the normalized filter set. Types are
// treated as a set (sorted), so reordering the same type list keeps cursors
// valid while any added, removed or changed filter produces another digest.
func filterFingerprint(filter transactions.ListFilter) [16]byte {
	var builder strings.Builder
	builder.WriteString("amuniva.transactions.list.filters.v1\n")
	writeField := func(name, value string) {
		builder.WriteString(name)
		builder.WriteByte('=')
		builder.WriteString(value)
		builder.WriteByte('\n')
	}
	account, category := "", ""
	if filter.AccountID.Valid {
		account = filter.AccountID.String()
	}
	if filter.CategoryID.Valid {
		category = filter.CategoryID.String()
	}
	writeField("accountId", account)
	writeField("categoryId", category)
	types := slices.Clone(filter.Types)
	slices.Sort(types)
	writeField("type", strings.Join(types, ","))
	from, to := "", ""
	if filter.From.Valid {
		from = filter.From.Time.Format("2006-01-02")
	}
	if filter.To.Valid {
		to = filter.To.Time.Format("2006-01-02")
	}
	writeField("from", from)
	writeField("to", to)
	sum := sha256.Sum256([]byte(builder.String()))
	var fingerprint [16]byte
	copy(fingerprint[:], sum[:fingerprintSize])
	return fingerprint
}
