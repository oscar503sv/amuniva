package transactions

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/posting"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
)

func TestNormalizeReceivableCollectionInput(t *testing.T) {
	const id = "01980000-1234-7000-ab00-000000000000"
	other := "01980000-1234-7000-ab00-000000000001"
	date := "2026-12-17"
	description := "  Café  "
	input := ReceivableCollectionInput{
		AccountID: id, Principal: "001.2", Interest: "3", CategoryID: &other,
		EffectiveDate: &date, Description: &description,
	}
	if err := normalizeReceivableCollectionInput(&input, 2); err != nil {
		t.Fatal(err)
	}
	if input.Principal != "1.20" || input.Interest != "3.00" ||
		input.CategoryID == nil || *input.CategoryID != other ||
		input.Description == nil || *input.Description != "Café" {
		t.Fatalf("unexpected normalized collection: %+v", input)
	}

	for _, tc := range []struct {
		field string
		apply func(*ReceivableCollectionInput)
	}{
		{"accountId", func(in *ReceivableCollectionInput) { in.AccountID = "bad" }},
		{"principal", func(in *ReceivableCollectionInput) { in.Principal = "" }},
		{"interest", func(in *ReceivableCollectionInput) { in.Interest = "-1" }},
		{"principal", func(in *ReceivableCollectionInput) { in.Principal = "0"; in.Interest = "0" }},
		{"principal", func(in *ReceivableCollectionInput) {
			in.Principal = "1000000000000.00"
			in.Interest = "0.01"
		}},
		{"categoryId", func(in *ReceivableCollectionInput) { bad := "bad"; in.CategoryID = &bad }},
		{"effectiveDate", func(in *ReceivableCollectionInput) { bad := "2026-02-30"; in.EffectiveDate = &bad }},
		{"description", func(in *ReceivableCollectionInput) { bad := " "; in.Description = &bad }},
	} {
		candidate := input
		if candidate.CategoryID != nil {
			value := *candidate.CategoryID
			candidate.CategoryID = &value
		}
		tc.apply(&candidate)
		if err := normalizeReceivableCollectionInput(&candidate, 2); !errors.Is(err, ValidationError(tc.field)) {
			t.Errorf("normalize error = %v, want %v", err, tc.field)
		}
	}
}

func TestNormalizeReceivableLendingInput(t *testing.T) {
	const id = "01980000-1234-7000-ab00-000000000000"
	input := ReceivableLendingInput{AccountID: id, Amount: "002.5"}
	if err := normalizeReceivableLendingInput(&input, 2); err != nil || input.Amount != "2.50" {
		t.Fatalf("normalize lending: %+v %v", input, err)
	}
	for _, tc := range []struct {
		field string
		apply func(*ReceivableLendingInput)
	}{
		{"accountId", func(in *ReceivableLendingInput) { in.AccountID = "bad" }},
		{"amount", func(in *ReceivableLendingInput) { in.Amount = "0" }},
		{"amount", func(in *ReceivableLendingInput) { in.Amount = "-1" }},
		{"amount", func(in *ReceivableLendingInput) { in.Amount = "1000000000000.01" }},
		{"effectiveDate", func(in *ReceivableLendingInput) { bad := "2026-02-30"; in.EffectiveDate = &bad }},
		{"description", func(in *ReceivableLendingInput) { bad := "a\nb"; in.Description = &bad }},
	} {
		candidate := input
		tc.apply(&candidate)
		if err := normalizeReceivableLendingInput(&candidate, 2); !errors.Is(err, ValidationError(tc.field)) {
			t.Errorf("normalize lending error = %v, want %v", err, tc.field)
		}
	}
}

func TestReceivableCollectionErrorMapping(t *testing.T) {
	for code, want := range map[string]error{
		"AM102": ValidationError("principal"),
		"AM109": ValidationError("principal"),
		"AM104": ValidationError("accountId"),
		"AM105": ValidationError("accountId"),
		"AM106": ValidationError("accountId"),
		"AM113": ValidationError("accountId"),
		"AM107": spaces.ErrSpaceNotFound,
		"AM111": ValidationError("effectiveDate"),
		"AM114": ValidationError("categoryId"),
		"AM115": ValidationError("description"),
		"AM117": posting.ErrInsufficientCash,
		"AM122": ErrReceivableOverpayment,
		"40P01": posting.ErrTransientConflict,
		"40001": posting.ErrTransientConflict,
		"55P03": posting.ErrTransientConflict,
	} {
		if err := mapReceivableCollectionError(&pgconn.PgError{Code: code}); !errors.Is(err, want) {
			t.Errorf("%s returned %v, want %v", code, err, want)
		}
	}
}
