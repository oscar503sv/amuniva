package transactions

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/transactions/internal/repository"
)

func TestInstallmentCursorRoundTripAndBinding(t *testing.T) {
	space := ParseID("01980000-1234-7000-ab00-000000000010")
	card := ParseID("01980000-1234-7000-ab00-000000000011")
	otherCard := ParseID("01980000-1234-7000-ab00-000000000012")
	transaction := ParseID("01980000-1234-7000-ab00-000000000013")
	date := time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC)
	encoded := encodeInstallmentCursor(space, card, date, transaction)
	if len(encoded) > 128 {
		t.Fatalf("cursor too long: %d", len(encoded))
	}
	decoded, ok := decodeInstallmentCursor(encoded, space, card)
	if !ok || decoded != transaction {
		t.Fatalf("cursor round trip = %v, %v", decoded, ok)
	}
	for _, value := range []string{"", "bad", encoded[:len(encoded)-1], encoded + "=",
		encoded[:len(encoded)-1] + "A"} {
		if _, ok := decodeInstallmentCursor(value, space, card); ok {
			t.Fatalf("tampered cursor %q accepted", value)
		}
	}
	if _, ok := decodeInstallmentCursor(encoded, otherCard, card); ok {
		t.Fatal("cursor accepted for another card")
	}
	if _, ok := decodeInstallmentCursor(encoded, space, otherCard); ok {
		t.Fatal("cursor accepted for another identity")
	}
	empty := encodeInstallmentCursor(space, card, date, ParseID("00000000-0000-0000-0000-000000000000"))
	if _, ok := decodeInstallmentCursor(empty, space, card); ok {
		t.Fatal("zero transaction cursor accepted")
	}
}

func TestInstallmentPlanFromMovementRow(t *testing.T) {
	row := repository.MovementRow{
		AmountMinor: 10_000, MinorUnits: 2,
		InstallmentCount:     pgtype.Int2{Int16: 2, Valid: true},
		InstallmentMinor:     pgtype.Int8{Int64: 3_333, Valid: true},
		FirstInstallmentDate: pgtype.Date{Time: time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC), Valid: true},
	}
	plan := installmentPlanFromRow(row, time.Date(2026, 3, 15, 0, 0, 0, 0, time.UTC))
	if plan == nil || plan.Installments != 2 || plan.Installment != "33.33" ||
		plan.FirstInstallmentDate != "2026-01-15" || plan.PaidInstallments != 2 || plan.AnnualRate != nil {
		t.Fatalf("unexpected installment plan: %+v", plan)
	}
	if plan := installmentPlanFromRow(repository.MovementRow{}, time.Now()); plan != nil {
		t.Fatalf("movement without plan returned %+v", plan)
	}
}
