package ledger

import (
	"errors"
	"strings"
	"testing"

	"github.com/oscar503sv/amuniva/backend/internal/skins"
)

func TestNormalizeAccountName(t *testing.T) {
	for _, test := range []struct{ input, want string }{
		{"  Cafe\u0301  ", "Café"},
		{strings.Repeat("界", 60), strings.Repeat("界", 60)},
		{"", ""}, {"  ", ""}, {"a\u200Db", ""}, {"a\u0378", ""}, {"\tCash", ""},
		{strings.Repeat("a", 61), ""}, {"\xff", ""},
	} {
		got, valid := normalizeAccountName(test.input)
		if valid != (test.want != "") || (valid && got != test.want) {
			t.Errorf("normalizeAccountName(%q) = %q, %v", test.input, got, valid)
		}
	}
}

func TestAccountTypeClass(t *testing.T) {
	for kind, class := range map[AccountType]AccountClass{
		"CASH": ClassAsset, "BANK": ClassAsset, "OTHER_ASSET": ClassAsset, "RECEIVABLE": ClassAsset,
		"CREDIT_CARD": ClassLiability, "OTHER_LIABILITY": ClassLiability, "UNKNOWN": "",
	} {
		if got := kind.class(); got != class {
			t.Errorf("%s maps to %s, want %s", kind, got, class)
		}
	}
}

func TestValidCardDay(t *testing.T) {
	if !validCardDay(nil) {
		t.Fatal("nil day should stay valid")
	}
	for _, day := range []int16{1, 28, 29, 30, 31} {
		day := day
		if !validCardDay(&day) {
			t.Errorf("day %d should be valid", day)
		}
	}
	for _, day := range []int16{-1, 0, 32} {
		day := day
		if validCardDay(&day) {
			t.Errorf("day %d should be invalid", day)
		}
	}
}

func TestValidateAccount(t *testing.T) {
	base := CreateAccount{Name: "Cuenta", Type: "CREDIT_CARD", OpeningBalance: "12"}
	first, last, zero, negative, tooHigh := int16(1), int16(31), int16(0), int16(-1), int16(32)
	badLimit := "-1.25"
	for _, test := range []struct {
		card  *CreditCardInput
		kind  AccountType
		field ValidationError
	}{
		{nil, "BANK", ""},
		{&CreditCardInput{}, "BANK", "creditCard"},
		{&CreditCardInput{CreditCardMetadata: CreditCardMetadata{StatementDay: &first, PaymentDueDay: &last}}, "CREDIT_CARD", ""},
		{&CreditCardInput{CreditCardMetadata: CreditCardMetadata{StatementDay: &zero}}, "CREDIT_CARD", "creditCard.statementDay"},
		{&CreditCardInput{CreditCardMetadata: CreditCardMetadata{PaymentDueDay: &negative}}, "CREDIT_CARD", "creditCard.paymentDueDay"},
		{&CreditCardInput{CreditCardMetadata: CreditCardMetadata{PaymentDueDay: &tooHigh}}, "CREDIT_CARD", "creditCard.paymentDueDay"},
		{&CreditCardInput{CreditCardMetadata: CreditCardMetadata{Limit: &badLimit}}, "CREDIT_CARD", "creditCard.limit"},
	} {
		input := base
		input.Type, input.CreditCard = test.kind, test.card
		account, err := validateAccount(input, "USD", 2)
		if test.field != "" {
			if !errors.Is(err, test.field) {
				t.Errorf("validation error = %v, want %v", err, test.field)
			}
		} else if err != nil || account.Opening != 1200 || !account.Overview {
			t.Errorf("valid account was not normalized: %v", err)
		}
	}
}

func TestAccountCardColor(t *testing.T) {
	input := CreateAccount{Name: "Card", Type: "CREDIT_CARD", OpeningBalance: "0"}
	if account, err := validateAccount(input, "USD", 2); err != nil || account.Color != skins.Default {
		t.Fatalf("omitted color = %q, %v", account.Color, err)
	}
	for _, color := range skins.Colors() {
		input.CreditCard = &CreditCardInput{Color: &color}
		if account, err := validateAccount(input, "USD", 2); err != nil || account.Color != color {
			t.Fatalf("create color %q = %q, %v", color, account.Color, err)
		}
		if patch, err := validatePatch(t.Context(), nil, "CREDIT_CARD", "USD", AccountPatch{CardColor: &color}); err != nil || patch.Card.CardColor.String != color {
			t.Fatalf("patch color %q = %v, %v", color, patch.Card.CardColor, err)
		}
	}
	for _, color := range []string{"unknown", "GREEN", ""} {
		input.CreditCard = &CreditCardInput{Color: &color}
		if _, err := validateAccount(input, "USD", 2); !errors.Is(err, ValidationError("creditCard.color")) {
			t.Errorf("create invalid color %q: %v", color, err)
		}
		if _, err := validatePatch(t.Context(), nil, "CREDIT_CARD", "USD", AccountPatch{CardColor: &color}); !errors.Is(err, ValidationError("cardColor")) {
			t.Errorf("patch invalid color %q: %v", color, err)
		}
	}
	color := skins.Default
	input.Type, input.CreditCard = "BANK", &CreditCardInput{Color: &color}
	if _, err := validateAccount(input, "USD", 2); !errors.Is(err, ValidationError("creditCard")) {
		t.Errorf("create non-card with color: %v", err)
	}
	if _, err := validatePatch(t.Context(), nil, "BANK", "USD", AccountPatch{CardColor: &color}); !errors.Is(err, ValidationError("creditCard")) {
		t.Errorf("patch non-card with color: %v", err)
	}
}
