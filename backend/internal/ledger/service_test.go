package ledger

import (
	"errors"
	"testing"

	"github.com/oscar503sv/amuniva/backend/internal/spaces"
)

func TestAccountClassValid(t *testing.T) {
	for _, class := range []AccountClass{ClassAsset, ClassLiability, ClassEquity, ClassIncome, ClassExpense} {
		if !class.Valid() {
			t.Errorf("class %q was rejected", class)
		}
	}
	for _, class := range []AccountClass{"", "asset", "ASSET ", "UNKNOWN"} {
		if class.Valid() {
			t.Errorf("invalid class %q was accepted", class)
		}
	}
}

func TestSystemAccountsRejectsMissingAuthorization(t *testing.T) {
	accounts, err := New(nil).SystemAccounts(t.Context(), spaces.AuthorizedSpace{})
	if accounts != nil || !errors.Is(err, spaces.ErrSpaceNotFound) {
		t.Fatalf("missing authorization returned %v, %v", accounts, err)
	}
}
