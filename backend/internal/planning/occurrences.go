package planning

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/audit"
	"github.com/oscar503sv/amuniva/backend/internal/financialrules/money"
	"github.com/oscar503sv/amuniva/backend/internal/planning/internal/repository"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
	"github.com/oscar503sv/amuniva/backend/internal/transactions"
)

type Occurrence struct {
	ID                  string     `json:"id"`
	ObligationID        string     `json:"obligationId"`
	DueDate             string     `json:"dueDate"`
	ExpectedAmount      string     `json:"expectedAmount"`
	Currency            string     `json:"currency"`
	Status              string     `json:"status"`
	TransactionID       *string    `json:"transactionId"`
	PaidAmount          *string    `json:"paidAmount"`
	PaidAt              *time.Time `json:"paidAt"`
	CardAccountID       *string    `json:"cardAccountId"`
	LoanAccountID       *string    `json:"loanAccountId"`
	CardInstallmentsDue *string    `json:"cardInstallmentsDue"`
}

type OccurrencePage struct {
	Occurrences []Occurrence `json:"occurrences"`
	NextCursor  *string      `json:"nextCursor"`
}

func occurrence(row repository.ListOccurrencesRow, exponent int16, cardDue *string) Occurrence {
	item := Occurrence{
		ID: row.PublicID.String(), ObligationID: row.ObligationPublicID.String(), DueDate: row.DueDate.Time.Format(time.DateOnly),
		ExpectedAmount: money.Format(row.ExpectedMinor, int(exponent)), Currency: row.CurrencyCode, Status: row.Status,
		TransactionID: idPointer(row.TransactionPublicID), CardInstallmentsDue: cardDue,
		CardAccountID: idPointer(row.CardAccountID), LoanAccountID: idPointer(row.LoanAccountID),
	}
	if row.PaidMinor.Valid {
		amount := money.Format(row.PaidMinor.Int64, int(exponent))
		paidAt := row.PaidAt.Time.UTC()
		item.PaidAmount, item.PaidAt = &amount, &paidAt
	}
	return item
}

type occurrenceRange struct {
	from, to pgtype.Date
}

func parseOccurrenceRange(from, to, fromField, toField string) (occurrenceRange, error) {
	start, err := parseDate(from, fromField)
	if err != nil {
		return occurrenceRange{}, err
	}
	end, err := parseDate(to, toField)
	if err != nil || end.Time.Before(start.Time) || end.Time.After(start.Time.AddDate(0, 0, 365)) {
		return occurrenceRange{}, ValidationError(toField)
	}
	return occurrenceRange{start, end}, nil
}

func occurrenceFilter(space spaces.AuthorizedSpace, from, to, status, cursor string) (repository.ListOccurrencesParams, error) {
	filter := repository.ListOccurrencesParams{SpaceID: space.SpaceID(), PageSize: pageSize + 1}
	dates, err := parseOccurrenceRange(from, to, "from", "to")
	if err != nil {
		return filter, err
	}
	filter.FromDate, filter.ToDate = dates.from, dates.to
	switch status {
	case "":
	case "PENDING", "PAID", "SKIPPED":
		filter.FilterStatus = pgtype.Text{String: status, Valid: true}
	default:
		return filter, ValidationError("status")
	}
	if cursor != "" {
		date, id, _ := strings.Cut(cursor, "_")
		filter.AfterDate, err = parseDate(date, "cursor")
		filter.AfterID = ParseID(id)
		if err != nil || !filter.AfterID.Valid || date < from || date > to {
			return filter, ValidationError("cursor")
		}
	}
	return filter, nil
}

func (s *Obligations) ListOccurrences(ctx context.Context, space spaces.AuthorizedSpace, from, to, status, cursor string) (OccurrencePage, error) {
	filter, err := occurrenceFilter(space, from, to, status, cursor)
	if err != nil {
		return OccurrencePage{}, err
	}
	result := OccurrencePage{Occurrences: []Occurrence{}}
	err = withOwner(ctx, s.db, space, pgx.ReadCommitted, func(tx pgx.Tx, currency string) error {
		q := repository.New(tx)
		exponent, err := q.GetCurrencyExponent(ctx, currency)
		if err != nil {
			return err
		}
		if err := s.materializeForRanges(ctx, tx, space, currency, occurrenceRange{filter.FromDate, filter.ToDate}); err != nil {
			return err
		}
		rows, err := q.ListOccurrences(ctx, filter)
		if err != nil {
			return err
		}
		shown := rows[:min(len(rows), pageSize)]
		cards := make([]pgtype.UUID, 0, len(shown))
		for _, row := range shown {
			cards = append(cards, row.CardAccountID)
		}
		plans, err := loadCardInstallmentPlans(ctx, tx, space, cards)
		if err != nil {
			return err
		}
		for _, row := range shown {
			due, err := cardInstallmentsDue(plans, row.CardAccountID, row.DueDate.Time, exponent)
			if err != nil {
				return err
			}
			result.Occurrences = append(result.Occurrences, occurrence(row, exponent, due))
		}
		if len(rows) > pageSize {
			last := result.Occurrences[pageSize-1]
			next := last.DueDate + "_" + last.ID
			result.NextCursor = &next
		}
		return nil
	})
	return result, err
}

type PendingCurrencyTotal struct {
	Currency     string `json:"currency"`
	PendingMinor string `json:"pendingMinor"`
	PendingCount int64  `json:"pendingCount"`
}

type OccurrenceSummary struct {
	Month        []PendingCurrencyTotal `json:"month"`
	OverdueCount int64                  `json:"overdueCount"`
}

func (s *Obligations) SummarizeOccurrences(ctx context.Context, space spaces.AuthorizedSpace, monthFrom, monthTo, overdueFrom, overdueTo string) (OccurrenceSummary, error) {
	month, err := parseOccurrenceRange(monthFrom, monthTo, "monthFrom", "monthTo")
	if err != nil {
		return OccurrenceSummary{}, err
	}
	overdue, err := parseOccurrenceRange(overdueFrom, overdueTo, "overdueFrom", "overdueTo")
	if err != nil {
		return OccurrenceSummary{}, err
	}
	result := OccurrenceSummary{Month: []PendingCurrencyTotal{}}
	err = withOwner(ctx, s.db, space, pgx.ReadCommitted, func(tx pgx.Tx, currency string) error {
		if err := s.materializeForRanges(ctx, tx, space, currency, month, overdue); err != nil {
			return err
		}
		rows, err := repository.New(tx).SummarizePendingOccurrences(ctx, repository.SummarizePendingOccurrencesParams{
			SpaceID: space.SpaceID(), MonthFrom: month.from, MonthTo: month.to, OverdueFrom: overdue.from, OverdueTo: overdue.to,
		})
		if err != nil {
			return err
		}
		for _, row := range rows {
			result.OverdueCount += row.OverdueCount
			if row.PendingCount > 0 {
				result.Month = append(result.Month, PendingCurrencyTotal{
					Currency: row.CurrencyCode, PendingMinor: strconv.FormatInt(row.PendingMinor, 10), PendingCount: row.PendingCount,
				})
			}
		}
		return nil
	})
	return result, err
}

// Test each range separately: the gap between disjoint ranges may contain
// the entire window. One intersection suffices to extend all active schedules.
func (s *Obligations) materializeForRanges(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace, currency string, ranges ...occurrenceRange) error {
	today, err := s.today(ctx, tx, space)
	if err != nil {
		return err
	}
	floor, horizon := today.AddDate(0, 0, -backfillDays), today.AddDate(0, 0, horizonDays)
	for _, dates := range ranges {
		if !dates.to.Time.Before(floor) && !dates.from.Time.After(horizon) {
			return materializeActive(ctx, tx, space, currency, floor, horizon)
		}
	}
	return nil
}

func materializeActive(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace, currency string, floor, horizon time.Time) error {
	rows, err := repository.New(tx).LockActiveObligationSchedules(ctx, repository.LockActiveObligationSchedulesParams{
		SpaceID: space.SpaceID(), BackfillFloor: pgtype.Date{Time: floor, Valid: true}, Horizon: pgtype.Date{Time: horizon, Valid: true},
	})
	if err != nil {
		return err
	}
	for _, row := range rows {
		values := repository.InsertObligationParams{
			SpaceID: space.SpaceID(), CurrencyCode: currency, ExpectedMinor: row.ExpectedMinor,
			Frequency: row.Frequency, FrequencyInterval: row.FrequencyInterval, DayOfMonth: row.DayOfMonth,
			DayOfWeek: row.DayOfWeek, MonthOfYear: row.MonthOfYear, StartDate: row.StartDate, EndDate: row.EndDate,
		}
		if err := extendMaterialization(ctx, tx, row.ID, values, row.MaterializedThrough, floor, horizon); err != nil {
			return err
		}
	}
	return nil
}

func (s *Obligations) Link(ctx context.Context, space spaces.AuthorizedSpace, id, movementID pgtype.UUID, key string) error {
	return s.idempotent(ctx, space, key, "obligation_occurrence.link", audit.ResourceObligationOccurrence, 204,
		func(tx pgx.Tx, _ string) (obligationCommand, error) {
			return obligationCommand{
				request: [2]string{id.String(), movementID.String()},
				run: func() (pgtype.UUID, error) {
					obligation, err := repository.New(tx).LockExpenseObligation(ctx, repository.LockExpenseObligationParams{
						SpaceID: space.SpaceID(), PublicID: id,
					})
					if err != nil {
						return id, notFound(err)
					}
					// Reversal follows this same order: movement before occurrence.
					movement, err := transactions.LockObligationPayment(ctx, tx, space, movementID)
					if err != nil {
						return id, err
					}
					if !matchesPayment(obligation.CardAccountID, obligation.LoanAccountID, movement) {
						return id, ErrObligationPaymentType
					}
					row, err := lockOccurrence(ctx, tx, space, id, "PENDING")
					if err != nil {
						return id, err
					}
					return id, payOccurrence(ctx, tx, space, id, row.ID, movement.ID, movementID, audit.ActionOccurrenceLinked)
				},
			}, nil
		})
}

func matchesPayment(card, loan pgtype.UUID, payment transactions.LockedPayment) bool {
	switch {
	case card.Valid:
		return payment.Kind == transactions.MovementCardPayment && payment.CounterAccountID == card
	case loan.Valid:
		return payment.Kind == transactions.MovementLoanPayment && payment.CounterAccountID == loan
	default:
		return payment.Kind == transactions.MovementExpense
	}
}

type ExpensePayment struct {
	AccountID     string  `json:"accountId"`
	CategoryID    *string `json:"categoryId"`
	Amount        string  `json:"amount"`
	EffectiveDate string  `json:"effectiveDate"`
	Description   *string `json:"description"`
}

func (s *Obligations) Pay(ctx context.Context, space spaces.AuthorizedSpace, id pgtype.UUID, key string, input ExpensePayment) error {
	return s.idempotent(ctx, space, key, "obligation_occurrence.pay", audit.ResourceObligationOccurrence, 204,
		func(tx pgx.Tx, currency string) (obligationCommand, error) {
			exponent, err := repository.New(tx).GetCurrencyExponent(ctx, currency)
			if err != nil {
				return obligationCommand{}, err
			}
			amount, err := positiveAmount(input.Amount, exponent, "amount")
			if err != nil {
				return obligationCommand{}, err
			}
			input.Amount = money.Format(amount, int(exponent))
			if input.Description != nil {
				normalized, err := transactions.NormalizeDescription(*input.Description)
				if err != nil {
					return obligationCommand{}, err
				}
				input.Description = &normalized
			}
			return obligationCommand{
				request: struct {
					ID string
					ExpensePayment
				}{id.String(), input},
				run: func() (pgtype.UUID, error) {
					// Match schedule edits' lock order. Keep the payment type stable until commit.
					obligation, err := repository.New(tx).LockExpenseObligation(ctx, repository.LockExpenseObligationParams{
						SpaceID: space.SpaceID(), PublicID: id,
					})
					if err != nil {
						return id, notFound(err)
					}
					if obligation.CardAccountID.Valid || obligation.LoanAccountID.Valid {
						return id, ErrObligationPaymentType
					}
					row, err := lockOccurrence(ctx, tx, space, id, "PENDING")
					if err != nil {
						return id, err
					}
					today, err := s.today(ctx, tx, space)
					if err != nil {
						return id, err
					}
					description := input.Description
					if description == nil {
						// Obligation names reject control runes but may contain
						// non-graphic format runes that descriptions reject; in
						// that case keep the movement description empty.
						if normalized, err := transactions.NormalizeDescription(obligation.Name); err == nil {
							description = &normalized
						}
					}
					// This creates a new movement, so its row is never locked by a concurrent link or reversal.
					movement, movementID, err := transactions.RecordObligationExpense(ctx, tx, space, int(exponent), today.Format(time.DateOnly), transactions.CreateMovement{
						AccountID: input.AccountID, CategoryID: input.CategoryID, Amount: input.Amount, EffectiveDate: input.EffectiveDate,
						Description: description,
					})
					if err != nil {
						return id, err
					}
					return id, payOccurrence(ctx, tx, space, id, row.ID, movement, movementID, audit.ActionOccurrencePaid)
				},
			}, nil
		})
}

func lockOccurrence(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace, id pgtype.UUID, want string) (repository.LockOccurrenceRow, error) {
	row, err := repository.New(tx).LockOccurrence(ctx, repository.LockOccurrenceParams{SpaceID: space.SpaceID(), PublicID: id})
	if err != nil {
		return row, notFound(err)
	}
	if row.Status != want {
		return row, ErrObligationState
	}
	return row, nil
}

func payOccurrence(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace, id pgtype.UUID, row, movement int64, movementID pgtype.UUID, action audit.Action) error {
	err := repository.New(tx).PayOccurrence(ctx, repository.PayOccurrenceParams{
		ID: row, SpaceID: space.SpaceID(), FinancialTransactionID: pgtype.Int8{Int64: movement, Valid: true},
	})
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "obligation_occurrences_financial_transaction_id_key" {
		return ErrObligationState
	}
	if err != nil {
		return err
	}
	return recordOccurrence(ctx, tx, space, id, movementID, action)
}

func (s *Obligations) Unlink(ctx context.Context, space spaces.AuthorizedSpace, id pgtype.UUID) error {
	return s.transition(ctx, space, id, "PAID", "PENDING", audit.ActionOccurrenceUnlinked)
}

func (s *Obligations) Skip(ctx context.Context, space spaces.AuthorizedSpace, id pgtype.UUID) error {
	return s.transition(ctx, space, id, "PENDING", "SKIPPED", audit.ActionOccurrenceSkipped)
}

func (s *Obligations) Unskip(ctx context.Context, space spaces.AuthorizedSpace, id pgtype.UUID) error {
	return s.transition(ctx, space, id, "SKIPPED", "PENDING", audit.ActionOccurrenceUnskipped)
}

func (s *Obligations) transition(ctx context.Context, space spaces.AuthorizedSpace, id pgtype.UUID, from, to string, action audit.Action) error {
	return withOwner(ctx, s.db, space, pgx.ReadCommitted, func(tx pgx.Tx, _ string) error {
		row, err := lockOccurrence(ctx, tx, space, id, from)
		if err != nil {
			return err
		}
		q := repository.New(tx)
		var movementID pgtype.UUID
		if row.FinancialTransactionID.Valid {
			movementID, err = q.GetOccurrenceTransactionPublicID(ctx, repository.GetOccurrenceTransactionPublicIDParams{
				SpaceID: space.SpaceID(), ID: row.FinancialTransactionID.Int64,
			})
			if err != nil {
				return err
			}
		}
		if err := q.ChangeOccurrenceStatus(ctx, repository.ChangeOccurrenceStatusParams{
			ID: row.ID, SpaceID: space.SpaceID(), Status: to,
		}); err != nil {
			return err
		}
		return recordOccurrence(ctx, tx, space, id, movementID, action)
	})
}

func (s *Obligations) AdjustEstimate(ctx context.Context, space spaces.AuthorizedSpace, id pgtype.UUID, amount string) error {
	return withOwner(ctx, s.db, space, pgx.ReadCommitted, func(tx pgx.Tx, currency string) error {
		row, err := lockOccurrence(ctx, tx, space, id, "PENDING")
		if err != nil {
			return err
		}
		q := repository.New(tx)
		exponent, err := q.GetCurrencyExponent(ctx, currency)
		if err != nil {
			return err
		}
		minor, err := positiveAmount(amount, exponent, "expectedAmount")
		if err != nil {
			return err
		}
		if err := q.AdjustOccurrenceAmount(ctx, repository.AdjustOccurrenceAmountParams{
			ID: row.ID, SpaceID: space.SpaceID(), ExpectedMinor: minor,
		}); err != nil {
			return err
		}
		return recordOccurrence(ctx, tx, space, id, pgtype.UUID{}, audit.ActionOccurrenceAmountUpdated)
	})
}

func recordOccurrence(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace, id, movementID pgtype.UUID, action audit.Action) error {
	return audit.Record(ctx, tx, audit.Event{
		ActorUserID: space.ActorUserID(), SpaceID: space.SpaceID(), ResourceType: audit.ResourceObligationOccurrence,
		ResourceID: id, RelatedTransactionID: movementID, Action: action,
	})
}
