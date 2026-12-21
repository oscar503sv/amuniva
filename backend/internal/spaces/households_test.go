package spaces

import (
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/posting"
)

func TestHouseholdName(t *testing.T) {
	maxName := strings.Repeat("á", 80)
	for _, tc := range []struct{ name, input, want string }{
		{"trim Unicode spaces", "  Casa Ñ　", "Casa Ñ"},
		{"code point limit", maxName, maxName},
		{"blank", "   ", ""},
		{"long", maxName + "á", ""},
		{"control", "Casa\t", ""},
		{"invalid UTF-8", "\xff", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := householdName(tc.input)
			if got != tc.want || (tc.want == "" && !errors.Is(err, InvalidHouseholdField("name"))) || (tc.want != "" && err != nil) {
				t.Fatalf("unexpected validation result: %q, %v", got, err)
			}
		})
	}
}

func TestHouseholdTransientDatabaseErrors(t *testing.T) {
	for _, code := range []string{"40P01", "40001", "55P03"} {
		if err := posting.MapTransientConflict(&pgconn.PgError{Code: code}); !errors.Is(err, ErrHouseholdTransient) {
			t.Errorf("SQLSTATE %s should be transient, got %v", code, err)
		}
	}
	unique := &pgconn.PgError{Code: "23505"}
	if err := posting.MapTransientConflict(unique); !errors.Is(err, unique) {
		t.Fatalf("unexpected mapping for unrelated database error: %v", err)
	}
}
