package ledger

import (
	"errors"
	"strings"
	"testing"
)

func TestValidateExpectedDate(t *testing.T) {
	if date, err := validateExpectedDate("2027-01-15"); err != nil || !date.Valid || date.Time.Format("2006-01-02") != "2027-01-15" {
		t.Fatalf("valid date rejected: %v %v", date, err)
	}
	for _, raw := range []string{"", "2027-02-30", "2027-1-5", "1899-12-31", "10000-01-01", " 2027-01-15"} {
		if _, err := validateExpectedDate(raw); !errors.Is(err, ValidationError("expectedDate")) {
			t.Errorf("validateExpectedDate(%q) = %v", raw, err)
		}
	}
}

func TestNormalizeReceivableNote(t *testing.T) {
	if value, ok := normalizeReceivableNote("  Cafe\u0301  "); !ok || value != "Café" {
		t.Fatalf("normalizeReceivableNote = %q, %v", value, ok)
	}
	for _, raw := range []string{"", "   ", "a\nb", "a\u200Db", strings.Repeat("á", 501), "\xff"} {
		if value, ok := normalizeReceivableNote(raw); ok {
			t.Errorf("normalizeReceivableNote(%q) = %q, accepted", raw, value)
		}
	}
}

func TestValidateReceivableInput(t *testing.T) {
	date := "2027-01-15"
	note := "  Préstamo  "
	input := CreateAccount{
		Name: "Me deben", Type: "RECEIVABLE", OpeningBalance: "40",
		Receivable: &ReceivableInput{
			Debtor: "  Ana ", OriginalAmount: "100", ExpectedDate: &date, Note: &note,
		},
	}
	account, err := validateAccount(input, "USD", 2)
	if err != nil {
		t.Fatal(err)
	}
	if account.Kind != "RECEIVABLE" || account.Class != "ASSET" || account.Opening != 4000 ||
		account.Receivable == nil || account.Receivable.Debtor != "Ana" ||
		account.Receivable.OriginalMinor != 10000 || account.Receivable.ExpectedDate == nil ||
		account.Receivable.ExpectedDate.Time.Format("2006-01-02") != date ||
		account.Receivable.Note == nil || account.Receivable.Note.String != "Préstamo" {
		t.Fatalf("unexpected validated receivable: %+v", account)
	}
	canonical := canonicalReceivable(account, 2)
	if canonical == nil || canonical.Debtor != "Ana" || canonical.OriginalAmount != "100.00" ||
		canonical.ExpectedDate == nil || *canonical.ExpectedDate != date ||
		canonical.Note == nil || *canonical.Note != "Préstamo" || canonical.SourceAccountID != nil {
		t.Fatalf("unexpected canonical receivable: %+v", canonical)
	}

	source := "01980000-1234-7000-ab00-000000000000"
	cases := []struct {
		name  string
		typed string
		field ValidationError
	}{
		{"missing receivable", "RECEIVABLE", "receivable"},
		{"invalid debtor", "RECEIVABLE", "receivable.debtor"},
		{"zero original", "RECEIVABLE", "receivable.originalAmount"},
		{"opening over original", "RECEIVABLE", "openingBalance"},
		{"invalid expected date", "RECEIVABLE", "receivable.expectedDate"},
		{"invalid note", "RECEIVABLE", "receivable.note"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			candidate := input
			candidate.Type = AccountType(tc.typed)
			receivable := *input.Receivable
			candidate.Receivable = &receivable
			switch tc.name {
			case "missing receivable":
				candidate.Receivable = nil
			case "invalid debtor":
				receivable.Debtor = " "
			case "zero original":
				receivable.OriginalAmount = "0"
			case "opening over original":
				candidate.OpeningBalance = "101"
			case "invalid expected date":
				bad := "2027-02-30"
				receivable.ExpectedDate = &bad
			case "invalid note":
				bad := "a\nb"
				receivable.Note = &bad
			}
			if _, err := validateAccount(candidate, "USD", 2); !errors.Is(err, tc.field) {
				t.Errorf("validateAccount error = %v, want %v", err, tc.field)
			}
		})
	}

	withSource := input
	withSource.OpeningBalance = "0"
	receivable := *input.Receivable
	receivable.SourceAccountID = &source
	withSource.Receivable = &receivable
	account, err = validateAccount(withSource, "USD", 2)
	if err != nil || account.SourceAccountID == nil || account.SourceAccountID.String() != source {
		t.Fatalf("source receivable validation: %+v %v", account, err)
	}
	withSource.OpeningBalance = "1"
	if _, err := validateAccount(withSource, "USD", 2); !errors.Is(err, ValidationError("openingBalance")) {
		t.Fatalf("source with opening error = %v", err)
	}
}
