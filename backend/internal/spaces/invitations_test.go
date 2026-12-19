package spaces

import (
	"crypto/sha256"
	"encoding/base64"
	"testing"
	"time"

	"github.com/oscar503sv/amuniva/backend/internal/spaces/internal/repository"
)

func TestInvitationTokenHash(t *testing.T) {
	raw := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	hash, valid := invitationTokenHash(raw)
	want := sha256.Sum256([]byte(raw))
	if !valid || hash != want {
		t.Fatalf("valid token was rejected or hashed incorrectly")
	}
	for _, invalid := range []string{"", "short", raw + "=", raw + "\n", base64.RawURLEncoding.EncodeToString(make([]byte, 31))} {
		if _, valid := invitationTokenHash(invalid); valid {
			t.Fatalf("accepted malformed token %q", invalid)
		}
	}
}

func TestInvitationThrottle(t *testing.T) {
	for _, tc := range []struct {
		name  string
		state repository.HouseholdInvitationSendStateRow
		want  time.Duration
	}{
		{"clear", repository.HouseholdInvitationSendStateRow{RecentCount: 2}, 0},
		{"email cooldown", repository.HouseholdInvitationSendStateRow{RecentCount: 2, EmailRetryAfter: 45}, 45 * time.Second},
		{"hourly limit", repository.HouseholdInvitationSendStateRow{RecentCount: 5, HourlyRetryAfter: 120}, 120 * time.Second},
		{"hourly and email", repository.HouseholdInvitationSendStateRow{RecentCount: 5, EmailRetryAfter: 200, HourlyRetryAfter: 120}, 200 * time.Second},
		{"zero retry after limit", repository.HouseholdInvitationSendStateRow{RecentCount: 5}, time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := invitationThrottle(tc.state); got != tc.want {
				t.Fatalf("throttle = %s, want %s", got, tc.want)
			}
		})
	}
}
