package spaces

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/identity"
)

func TestUnavailableWithoutActor(t *testing.T) {
	service := New(nil)
	principal := identity.Principal{}
	var id pgtype.UUID
	if err := id.Scan("01234567-89ab-7def-8123-456789abcdef"); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Authorize(t.Context(), principal, id); !errors.Is(err, ErrUnavailable) {
		t.Errorf("Authorize returned %v, want ErrUnavailable", err)
	}
	if _, err := service.ListForUser(t.Context(), principal); !errors.Is(err, ErrUnavailable) {
		t.Errorf("ListForUser returned %v, want ErrUnavailable", err)
	}
}
