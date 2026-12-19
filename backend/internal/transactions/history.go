package transactions

import (
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

// ListFilter narrows the transaction history. Every field is optional and all
// supplied fields are combined with AND. AccountID matches either the primary
// account or the counterpart account, so transfers, card payments and their
// reversals are included for both sides.
type ListFilter struct {
	AccountID  pgtype.UUID
	CategoryID pgtype.UUID
	Types      []string
	From       pgtype.Date
	To         pgtype.Date
}

func (f ListFilter) Empty() bool {
	return !f.AccountID.Valid && !f.CategoryID.Valid && len(f.Types) == 0 && !f.From.Valid && !f.To.Valid
}

// ValidListType reports whether kind is a visible movement type admitted by
// the history filter. Reversal is visible in history even though it cannot be
// created directly through the API.
func ValidListType(kind string) bool {
	switch kind {
	case string(MovementIncome), string(MovementExpense), string(MovementTransfer),
		string(MovementCardPayment), string(MovementBalanceAdjustment),
		string(MovementLoanPayment), string(MovementLoanDisbursement),
		string(MovementReceivableCollection), "REVERSAL":
		return true
	default:
		return false
	}
}

// ParseFilterDate validates a strict civil date YYYY-MM-DD within the range
// supported by the database and the creation API (0001-01-01 to 9999-12-31).
func ParseFilterDate(raw string) (pgtype.Date, bool) {
	var date pgtype.Date
	if len(raw) != len(time.DateOnly) {
		return date, false
	}
	day, err := time.Parse(time.DateOnly, raw)
	if err != nil || day.Format(time.DateOnly) != raw || day.Year() < 1 || day.Year() > 9999 {
		return date, false
	}
	return pgtype.Date{Time: day, Valid: true}, true
}

func (f ListFilter) Validate() error {
	if f.AccountID.Valid && f.AccountID.String() == "" {
		return ValidationError("accountId")
	}
	if f.CategoryID.Valid && f.CategoryID.String() == "" {
		return ValidationError("categoryId")
	}
	seen := make(map[string]struct{}, len(f.Types))
	for _, kind := range f.Types {
		if !ValidListType(kind) {
			return ValidationError("type")
		}
		if _, duplicate := seen[kind]; duplicate {
			return ValidationError("type")
		}
		seen[kind] = struct{}{}
	}
	for _, date := range []struct {
		field string
		value pgtype.Date
	}{{"from", f.From}, {"to", f.To}} {
		if date.value.Valid && (date.value.Time.Year() < 1 || date.value.Time.Year() > 9999) {
			return ValidationError(date.field)
		}
	}
	if f.From.Valid && f.To.Valid && f.From.Time.After(f.To.Time) {
		return ValidationError("from")
	}
	return nil
}
