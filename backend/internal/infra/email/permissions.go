package email

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"
)

type Category string

const (
	Transactional    Category = "transactional"
	Security         Category = "security"
	Notification     Category = "notification"
	Marketing        Category = "marketing"
	KindJoined       Kind     = "joined"
	KindLeft         Kind     = "left"
	KindRemoved      Kind     = "removed"
	KindMemberJoined Kind     = "member_joined"
	KindMemberLeft   Kind     = "member_left"
)

func (k Kind) Category() Category {
	switch k {
	case KindPlus, KindChangeEmail, KindVerifyEmail, KindResetPassword, KindBetaInvitation, KindHouseholdInvitation, KindWelcome:
		return Transactional
	case KindDeletionRequested, KindDataExported, KindPasswordChanged, KindEmailChanged, KindTOTPEnabled, KindTOTPDisabled, KindCodesRegenerated, KindRecoveryUsed:
		return Security
	case KindJoined, KindLeft, KindRemoved, KindMemberJoined, KindMemberLeft:
		return Notification
	default:
		return ""
	}
}

type Preferences struct{ Household, Marketing bool }

func (p Preferences) Allows(c Category) bool {
	switch c {
	case Transactional, Security:
		return true
	case Notification:
		return p.Household
	case Marketing:
		return p.Marketing
	default:
		return false
	}
}

// DeliveryHeaders is the final gate shared by every delivery adapter.
// Raw, unclassified messages are never deliverable.
func (m Message) DeliveryHeaders() (map[string]string, error) {
	c := m.kind.Category()
	if !m.preferences.Allows(c) {
		return nil, ErrPermanent
	}
	if c == Transactional || c == Security {
		return nil, nil
	}
	if m.unsubscribeURL == "" || HasHeaderControl(m.unsubscribeURL) || strings.ContainsAny(m.unsubscribeURL, "<>") {
		return nil, ErrPermanent
	}
	return map[string]string{"List-Unsubscribe": "<" + m.unsubscribeURL + ">", "List-Unsubscribe-Post": "List-Unsubscribe=One-Click"}, nil
}

func signature(key [32]byte, payload string) string {
	mac := hmac.New(sha256.New, key[:])
	_, _ = mac.Write([]byte("amuniva/unsubscribe/v1|" + payload))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func UnsubscribeToken(key [32]byte, user pgtype.UUID, c Category) (string, error) {
	if key == [32]byte{} || !user.Valid || user.Bytes == [16]byte{} || (c != Notification && c != Marketing) {
		return "", errors.New("invalid unsubscribe scope")
	}
	payload := string(c) + "." + user.String()
	return payload + "." + signature(key, payload), nil
}

func VerifyUnsubscribe(key [32]byte, token string) (pgtype.UUID, Category, bool) {
	var user pgtype.UUID
	purpose, tail, ok := strings.Cut(token, ".")
	id, _, signed := strings.Cut(tail, ".")
	if !ok || !signed || len(token) > 100 || user.Scan(id) != nil {
		return pgtype.UUID{}, "", false
	}
	c := Category(purpose)
	expected, err := UnsubscribeToken(key, user, c)
	if err != nil || !hmac.Equal([]byte(expected), []byte(token)) {
		return pgtype.UUID{}, "", false
	}
	return user, c, true
}
