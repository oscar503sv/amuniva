package planning

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/audit"
	"github.com/oscar503sv/amuniva/backend/internal/financialrules/money"
	"github.com/oscar503sv/amuniva/backend/internal/planning/internal/repository"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
)

const (
	reminderHorizonDays = 30
	reminderPageSize    = 50
	maxReminderSnooze   = 7
)

type Reminder struct {
	OccurrenceID   string `json:"occurrenceId"`
	ObligationID   string `json:"obligationId"`
	ObligationName string `json:"obligationName"`
	DueDate        string `json:"dueDate"`
	ExpectedAmount string `json:"expectedAmount"`
	Currency       string `json:"currency"`
	Overdue        bool   `json:"overdue"`
	DaysUntilDue   int    `json:"daysUntilDue"`
}

type ReminderList struct {
	Reminders []Reminder `json:"reminders"`
	Count     int        `json:"count"`
	Truncated bool       `json:"truncated"`
}

// daysUntilDue compares civil dates stored as UTC midnights. Keeping the
// calculation on calendar days avoids daylight-saving hour shifts.
func daysUntilDue(today, due time.Time) int {
	from := time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, time.UTC)
	to := time.Date(due.Year(), due.Month(), due.Day(), 0, 0, 0, 0, time.UTC)
	return int(to.Sub(from) / (24 * time.Hour))
}

func (s *Obligations) ListReminders(ctx context.Context, space spaces.AuthorizedSpace) (ReminderList, error) {
	result := ReminderList{Reminders: []Reminder{}}
	err := withOwner(ctx, s.db, space, pgx.ReadCommitted, func(tx pgx.Tx, currency string) error {
		q := repository.New(tx)
		enabled, err := q.GetRemindersEnabled(ctx, space.ActorUserID())
		if err != nil {
			return err
		}
		if !enabled {
			return nil
		}
		exponent, err := q.GetCurrencyExponent(ctx, currency)
		if err != nil {
			return err
		}
		today, err := s.today(ctx, tx, space)
		if err != nil {
			return err
		}
		// Reminder lead time is at most 30 days; overdue occurrences are
		// recovered within the same 366-day floor used by materialization.
		if err := materializeActive(ctx, tx, space, currency,
			today.AddDate(0, 0, -backfillDays), today.AddDate(0, 0, reminderHorizonDays)); err != nil {
			return err
		}
		todayParam := pgtype.Date{Time: today, Valid: true}
		total, err := q.CountReminders(ctx, repository.CountRemindersParams{
			SpaceID: space.SpaceID(), Today: todayParam,
		})
		if err != nil {
			return err
		}
		result.Count = int(total)
		if total == 0 {
			return nil
		}
		rows, err := q.ListReminders(ctx, repository.ListRemindersParams{
			SpaceID: space.SpaceID(), Today: todayParam, PageSize: reminderPageSize,
		})
		if err != nil {
			return err
		}
		for _, row := range rows {
			due := row.DueDate.Time
			days := daysUntilDue(today, due)
			result.Reminders = append(result.Reminders, Reminder{
				OccurrenceID: row.OccurrenceID.String(), ObligationID: row.ObligationID.String(),
				ObligationName: row.ObligationName, DueDate: due.Format(time.DateOnly),
				ExpectedAmount: money.Format(row.ExpectedMinor, int(exponent)), Currency: row.CurrencyCode,
				Overdue: days < 0, DaysUntilDue: days,
			})
		}
		result.Truncated = result.Count > len(result.Reminders)
		return nil
	})
	return result, err
}

func lockReminderOccurrence(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace, id pgtype.UUID) (repository.LockReminderOccurrenceRow, error) {
	row, err := repository.New(tx).LockReminderOccurrence(ctx, repository.LockReminderOccurrenceParams{
		ActorID: space.ActorUserID(), SpaceID: space.SpaceID(), PublicID: id,
	})
	if err != nil {
		return row, notFound(err)
	}
	return row, nil
}

func (s *Obligations) DismissReminder(ctx context.Context, space spaces.AuthorizedSpace, id pgtype.UUID) error {
	return withOwner(ctx, s.db, space, pgx.ReadCommitted, func(tx pgx.Tx, _ string) error {
		row, err := lockReminderOccurrence(ctx, tx, space, id)
		if err != nil {
			return err
		}
		changed, err := repository.New(tx).DismissOccurrenceReminder(ctx, repository.DismissOccurrenceReminderParams{
			ID: row.ID, SpaceID: space.SpaceID(),
		})
		if err != nil || changed == 0 {
			return err
		}
		return recordOccurrence(ctx, tx, space, id, pgtype.UUID{}, audit.ActionOccurrenceReminderDismissed)
	})
}

func (s *Obligations) SnoozeReminder(ctx context.Context, space spaces.AuthorizedSpace, id pgtype.UUID, days int) error {
	return withOwner(ctx, s.db, space, pgx.ReadCommitted, func(tx pgx.Tx, _ string) error {
		row, err := lockReminderOccurrence(ctx, tx, space, id)
		if err != nil {
			return err
		}
		if days < 1 || days > maxReminderSnooze {
			return ValidationError("days")
		}
		today, err := s.today(ctx, tx, space)
		if err != nil {
			return err
		}
		until := today.AddDate(0, 0, days)
		due := time.Date(row.DueDate.Time.Year(), row.DueDate.Time.Month(), row.DueDate.Time.Day(), 0, 0, 0, 0, time.UTC)
		if until.After(due) {
			return ValidationError("days")
		}
		// Dismissal is terminal while the occurrence remains pending; reversal
		// reopens it with clean reminder state.
		if row.ReminderDismissedAt.Valid {
			return nil
		}
		if row.ReminderSnoozedUntil.Valid && row.ReminderSnoozedUntil.Time.Format(time.DateOnly) == until.Format(time.DateOnly) {
			return nil
		}
		changed, err := repository.New(tx).SnoozeOccurrenceReminder(ctx, repository.SnoozeOccurrenceReminderParams{
			ID: row.ID, SpaceID: space.SpaceID(), SnoozedUntil: pgtype.Date{Time: until, Valid: true},
		})
		if err != nil || changed == 0 {
			return err
		}
		return recordOccurrence(ctx, tx, space, id, pgtype.UUID{}, audit.ActionOccurrenceReminderSnoozed)
	})
}
