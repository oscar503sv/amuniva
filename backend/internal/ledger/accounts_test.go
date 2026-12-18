package ledger

import (
	"errors"
	"strings"
	"testing"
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
		"CASH": ClassAsset, "BANK": ClassAsset, "OTHER_ASSET": ClassAsset,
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
		card  *CreditCard
		kind  AccountType
		field ValidationError
	}{
		{nil, "BANK", ""},
		{&CreditCard{}, "BANK", "creditCard"},
		{&CreditCard{StatementDay: &first, PaymentDueDay: &last}, "CREDIT_CARD", ""},
		{&CreditCard{StatementDay: &zero}, "CREDIT_CARD", "creditCard.statementDay"},
		{&CreditCard{PaymentDueDay: &negative}, "CREDIT_CARD", "creditCard.paymentDueDay"},
		{&CreditCard{PaymentDueDay: &tooHigh}, "CREDIT_CARD", "creditCard.paymentDueDay"},
		{&CreditCard{Limit: &badLimit}, "CREDIT_CARD", "creditCard.limit"},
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
