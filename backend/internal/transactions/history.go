package transactions

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/financialrules/money"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
	"github.com/oscar503sv/amuniva/backend/internal/transactions/internal/repository"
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

func sharedMovement(row repository.SharedMovementRow) Movement {
	return Movement{
		ID: row.PublicID.String(), Type: row.Kind, AccountID: row.AccountID.String(),
		CategoryID: optionalID(row.CategoryPublicID), Amount: money.Format(row.AmountMinor, 2),
		Currency: "USD", EffectiveDate: row.EffectiveDate.Time.Format(time.DateOnly), Description: &row.Description,
		ReversalOf: optionalID(row.ReversalOf), ReversedBy: optionalID(row.ReversedBy), CreatedAt: row.CreatedAt.Time.UTC(),
		SharedExpense: &SharedExpenseLink{ExpenseID: row.ExpenseID.String(), HouseholdID: row.HouseholdID.String()},
	}
}

func (s *Movements) listHistory(ctx context.Context, tx pgx.Tx, scope spaces.AuthorizedSpace, filter ListFilter, cursor pgtype.UUID, limit int32) ([]Movement, error) {
	var sharedBoundary, sharedBefore pgtype.Date
	var sharedCursor pgtype.UUID
	if cursor.Valid {
		ordinary, err := getMovement(ctx, tx, scope, cursor)
		switch {
		case err == nil:
			sharedBefore = ordinary.EffectiveDate
		case errors.Is(err, spaces.ErrSpaceNotFound):
			share, err := repository.GetSharedMovement(ctx, tx, scope, cursor)
			if errors.Is(err, spaces.ErrSpaceNotFound) {
				return nil, ValidationError("cursor")
			}
			if err != nil {
				return nil, err
			}
			sharedBoundary, sharedBefore, sharedCursor = share.EffectiveDate, share.EffectiveDate, cursor
			cursor = pgtype.UUID{}
		default:
			return nil, err
		}
	}

	filters := repository.MovementFilter(filter)
	ordinary, err := repository.ListMovements(ctx, tx, scope, filters, cursor, sharedBoundary, limit)
	if err != nil {
		return nil, err
	}
	shared, err := repository.ListSharedMovements(ctx, tx, scope, filters, sharedBefore, sharedCursor, limit)
	if err != nil {
		return nil, err
	}
	today, err := s.todayFor(ctx, tx, scope)
	if err != nil {
		return nil, err
	}

	// Keep each source's existing order. Ordinary entries precede shared
	// entries on the same day so a cursor never needs an ID from both tables.
	items := make([]Movement, 0, limit)
	for len(items) < int(limit) && (len(ordinary) != 0 || len(shared) != 0) {
		if len(ordinary) == 0 || (len(shared) != 0 && shared[0].EffectiveDate.Time.After(ordinary[0].EffectiveDate.Time)) {
			items = append(items, sharedMovement(shared[0]))
			shared = shared[1:]
		} else {
			items = append(items, movement(repository.MovementRow(ordinary[0]), today))
			ordinary = ordinary[1:]
		}
	}
	return items, nil
}
