package transactions

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/posting"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
)

func TestValidateCreate(t *testing.T) {
	const id = "01980000-1234-7000-ab00-000000000000"
	const today = "2026-12-16"
	description := "  Cafe\u0301  "
	base := CreateMovement{Type: MovementIncome, AccountID: id, Amount: "001.2", EffectiveDate: today, Description: &description, CategoryID: new(string(id))}
	got, err := validateCreate(base, 2)
	if err != nil || got.Amount != 120 || got.Description.String != "Café" || !got.Category.Valid {
		t.Fatalf("invalid canonical movement: %+v %v", got, err)
	}
	for _, tc := range []struct{ field, value string }{
		{"type", "OPENING"}, {"type", "expense"}, {"accountId", strings.ToUpper(id)}, {"categoryId", ""},
		{"amount", "0.00"}, {"amount", "-1"}, {"amount", "+1"}, {"amount", ".1"}, {"amount", "1."},
		{"amount", "1e1"}, {"amount", "1.001"}, {"amount", "1000000000000.01"}, {"amount", " 1"},
		{"effectiveDate", "1969-12-31"}, {"effectiveDate", "2026-2-01"}, {"effectiveDate", "2026-02-29"},
		{"description", " "}, {"description", "a\nb"}, {"description", "a\u200Db"}, {"description", "\u0378"}, {"description", strings.Repeat("ñ", 501)},
	} {
		input := base
		switch tc.field {
		case "type":
			input.Type = MovementKind(tc.value)
		case "accountId":
			input.AccountID = tc.value
		case "categoryId":
			input.CategoryID = &tc.value
		case "amount":
			input.Amount = tc.value
		case "effectiveDate":
			input.EffectiveDate = tc.value
		case "description":
			input.Description = &tc.value
		}
		if _, err := validateCreate(input, 2); !errors.Is(err, ValidationError(tc.field)) {
			t.Errorf("%s=%q returned %v", tc.field, tc.value, err)
		}
	}
	base.Amount, base.EffectiveDate = "1000000000000.00", "1970-01-01"
	if v, err := validateCreate(base, 2); err != nil || v.Amount != 100_000_000_000_000 {
		t.Fatalf("inclusive lower date and upper amount: %v", err)
	}
	base.Type = MovementExpense
	if v, err := validateCreate(base, 2); err != nil || v.Kind != "EXPENSE" {
		t.Fatalf("expense movement (including card purchases): %+v %v", v, err)
	}
}

func TestProfileDateAroundMidnight(t *testing.T) {
	now := time.Date(2026, 12, 17, 0, 1, 0, 0, time.UTC)
	for zone, want := range map[string]string{"America/El_Salvador": "2026-12-16", "Asia/Tokyo": "2026-12-17"} {
		date, err := profileDate(now, zone)
		if err != nil || date != want {
			t.Errorf("%s date = %q, %v", zone, date, err)
		}
		err = validateNotFuture("2026-12-17", date)
		if (err != nil) != (zone == "America/El_Salvador") {
			t.Errorf("unexpected date validation in %s: %v", zone, err)
		}
	}
}

func TestPostingErrorMapping(t *testing.T) {
	for code, want := range map[string]error{
		"AM117": posting.ErrInsufficientCash, "AM122": posting.ErrReceivableOverpayment, "AM108": ErrAlreadyReversed,
		"AM107": spaces.ErrSpaceNotFound, "AM104": ValidationError("accountId"),
		"AM105": ValidationError("accountId"), "AM106": ValidationError("accountId"),
		"AM113": ValidationError("accountId"),
		"AM114": ValidationError("categoryId"), "AM109": ValidationError("amount"),
	} {
		if err := mapPostingError(&pgconn.PgError{Code: code}); !errors.Is(err, want) {
			t.Errorf("%s returned %v, want %v", code, err, want)
		}
	}
}

func TestCanonicalMovementCompatibility(t *testing.T) {
	const account = "01980000-1234-7000-ab00-000000000000"
	const other = "01980000-1234-7000-ab00-000000000001"
	const space = "01980000-1234-7000-ab00-000000000002"
	for _, tc := range []struct {
		kind              MovementKind
		category, counter *string
		requestJSON       string
	}{
		{MovementIncome, new(string(other)), nil, `{"Kind":"INCOME","Account":"` + account + `","Category":"` + other + `","Amount":1000,"Description":"Fixture","Date":"2026-12-16"}`},
		{MovementExpense, new(string(other)), nil, `{"Kind":"EXPENSE","Account":"` + account + `","Category":"` + other + `","Amount":1000,"Description":"Fixture","Date":"2026-12-16"}`},
		{MovementTransfer, nil, new(string(other)), `{"Kind":"TRANSFER","Account":"` + account + `","Category":null,"CounterAccount":"` + other + `","Amount":1000,"Description":"Fixture","Date":"2026-12-16"}`},
		{MovementCardPayment, nil, new(string(other)), `{"Kind":"CARD_PAYMENT","Account":"` + account + `","Category":null,"CounterAccount":"` + other + `","Amount":1000,"Description":"Fixture","Date":"2026-12-16"}`},
	} {
		t.Run(string(tc.kind), func(t *testing.T) {
			current, err := validateCreate(CreateMovement{
				Type: tc.kind, AccountID: account, CategoryID: tc.category, CounterAccountID: tc.counter,
				Amount: "10.00", EffectiveDate: "2026-12-16", Description: new(string("Fixture")),
			}, 2)
			if err != nil {
				t.Fatal(err)
			}
			got, err := json.Marshal(struct {
				Space   string
				Request any
			}{Space: space, Request: current})
			if err != nil {
				t.Fatal(err)
			}
			want := `{"Space":"` + space + `","Request":` + tc.requestJSON + `}`
			if string(got) != want {
				t.Fatalf("canonical JSON changed: got %s, want %s", got, want)
			}
		})
	}
}
