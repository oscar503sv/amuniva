package transactions

import (
	"errors"
	"testing"

	"github.com/oscar503sv/amuniva/backend/internal/transactions/internal/repository"
)

func TestTransferValidation(t *testing.T) {
	const source = "01980000-1234-7000-ab00-000000000000"
	const destination = "01980000-1234-7000-ab00-000000000001"

	input := CreateMovement{
		Type: MovementTransfer, AccountID: source, CounterAccountID: new(string(destination)),
		Amount: "1.25", EffectiveDate: "2026-12-16",
	}
	valid, err := validateCreate(input, 2)
	if err != nil || valid.CounterAccount != ParseID(destination) || valid.Amount != 125 {
		t.Fatalf("valid transfer: %v", err)
	}
	for _, variant := range []struct {
		kind              MovementKind
		counter, category *string
		field             string
	}{
		{MovementTransfer, nil, nil, "counterAccountId"},
		{MovementTransfer, new(string(source)), nil, "counterAccountId"},
		{MovementTransfer, new(string("malformed")), nil, "counterAccountId"},
		{MovementTransfer, new(string(destination)), new(string(source)), "categoryId"},
		{MovementCardPayment, nil, nil, "counterAccountId"},
		{MovementIncome, new(string(destination)), nil, "counterAccountId"},
	} {
		input.Type, input.CounterAccountID, input.CategoryID = variant.kind, variant.counter, variant.category
		if _, err := validateCreate(input, 2); !errors.Is(err, ValidationError(variant.field)) {
			t.Errorf("expected %s validation, got %v", variant.field, err)
		}
	}

	from := repository.PairedAccount{ID: ParseID(source), CurrencyCode: "USD", LedgerClass: "ASSET", Status: "ACTIVE"}
	to := repository.PairedAccount{ID: ParseID(destination), CurrencyCode: "EUR", LedgerClass: "ASSET", Status: "ACTIVE"}
	if err := validateAccountPair(MovementTransfer, from, to); !errors.Is(err, ValidationError("counterAccountId")) {
		t.Fatalf("different currency: %v", err)
	}
}
