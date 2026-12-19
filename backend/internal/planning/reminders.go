package planning

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/audit"
	"github.com/oscar503sv/amuniva/backend/internal/financialrules/money"
	"github.com/oscar503sv/amuniva/backend/internal/planning/internal/repository"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
)

const (
	DefaultReminderPageSize int32 = 20
	MaxReminderPageSize     int32 = 100

	reminderHorizonDays = 30
	maxReminderSnooze   = 7
)

const (
	reminderCursorVersion      byte = 1
	reminderCursorDateSize          = 10 // YYYY-MM-DD
	reminderCursorPayloadSize       = 1 + 16 + reminderCursorDateSize + reminderCursorDateSize + 16
	reminderCursorChecksumSize      = 16
	reminderCursorSize              = reminderCursorPayloadSize + reminderCursorChecksumSize
)

type Reminder struct {
	OccurrenceID        string  `json:"occurrenceId"`
	ObligationID        string  `json:"obligationId"`
	ObligationName      string  `json:"obligationName"`
	DueDate             string  `json:"dueDate"`
	ExpectedAmount      string  `json:"expectedAmount"`
	Currency            string  `json:"currency"`
	Overdue             bool    `json:"overdue"`
	DaysUntilDue        int     `json:"daysUntilDue"`
	CardInstallmentsDue *string `json:"cardInstallmentsDue"`
}

type ReminderList struct {
	Reminders  []Reminder `json:"reminders"`
	Count      int        `json:"count"`
	NextCursor *string    `json:"nextCursor"`
}

// daysUntilDue compares civil dates stored as UTC midnights. Keeping the
// calculation on calendar days avoids daylight-saving hour shifts.
func daysUntilDue(today, due time.Time) int {
	from := time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, time.UTC)
	to := time.Date(due.Year(), due.Month(), due.Day(), 0, 0, 0, 0, time.UTC)
	return int(to.Sub(from) / (24 * time.Hour))
}

func encodeReminderCursor(spaceID pgtype.UUID, today, due time.Time, id pgtype.UUID) string {
	var payload [reminderCursorPayloadSize]byte
	payload[0] = reminderCursorVersion
	copy(payload[1:17], spaceID.Bytes[:])
	copy(payload[17:17+reminderCursorDateSize], today.Format(time.DateOnly))
	copy(payload[27:27+reminderCursorDateSize], due.Format(time.DateOnly))
	copy(payload[37:53], id.Bytes[:])
	sum := sha256.Sum256(payload[:])
	var encoded [reminderCursorSize]byte
	copy(encoded[:], payload[:])
	copy(encoded[reminderCursorPayloadSize:], sum[:reminderCursorChecksumSize])
	return base64.RawURLEncoding.EncodeToString(encoded[:])
}

// decodeReminderCursor validates the opaque keyset cursor against the
// authorized space and the current civil day. Changing day invalidates the
// cursor so the client restarts from the first page.
func decodeReminderCursor(value string, spaceID pgtype.UUID, today time.Time) (pgtype.Date, pgtype.UUID, bool) {
	var due pgtype.Date
	var id pgtype.UUID
	if value == "" || len(value) > 128 {
		return due, id, false
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(value)
	if err != nil || len(raw) != reminderCursorSize || raw[0] != reminderCursorVersion {
		return due, id, false
	}
	payload := raw[:reminderCursorPayloadSize]
	sum := sha256.Sum256(payload)
	if !bytes.Equal(raw[reminderCursorPayloadSize:], sum[:reminderCursorChecksumSize]) {
		return due, id, false
	}
	if !bytes.Equal(payload[1:17], spaceID.Bytes[:]) {
		return due, id, false
	}
	if string(payload[17:27]) != today.Format(time.DateOnly) {
		return due, id, false
	}
	parsedDue, err := parseDate(string(payload[27:37]), "cursor")
	if err != nil {
		return due, id, false
	}
	copy(id.Bytes[:], payload[37:53])
	if id.Bytes == [16]byte{} {
		return due, id, false
	}
	id.Valid = true
	return parsedDue, id, true
}

func (s *Obligations) ListReminders(ctx context.Context, space spaces.AuthorizedSpace, pageSize int32, cursor string) (ReminderList, error) {
	if pageSize < 1 || pageSize > MaxReminderPageSize {
		return ReminderList{}, ValidationError("pageSize")
	}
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
		var afterDue pgtype.Date
		var afterID pgtype.UUID
		if cursor != "" {
			var valid bool
			afterDue, afterID, valid = decodeReminderCursor(cursor, space.SpaceID(), today)
			if !valid {
				return ValidationError("cursor")
			}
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
			SpaceID: space.SpaceID(), Today: todayParam,
			AfterDue: afterDue, AfterID: afterID, PageSize: pageSize + 1,
		})
		if err != nil {
			return err
		}
		limit := int(pageSize)
		if len(rows) > limit {
			last := rows[limit-1]
			next := encodeReminderCursor(space.SpaceID(), today, last.DueDate.Time, last.OccurrenceID)
			result.NextCursor = &next
			rows = rows[:limit]
		}
		cards := make([]pgtype.UUID, 0, len(rows))
		for _, row := range rows {
			cards = append(cards, row.CardAccountID)
		}
		plans, err := loadCardInstallmentPlans(ctx, tx, space, cards)
		if err != nil {
			return err
		}
		for _, row := range rows {
			due := row.DueDate.Time
			days := daysUntilDue(today, due)
			cardDue, err := cardInstallmentsDue(plans, row.CardAccountID, due, exponent)
			if err != nil {
				return err
			}
			result.Reminders = append(result.Reminders, Reminder{
				OccurrenceID: row.OccurrenceID.String(), ObligationID: row.ObligationID.String(),
				ObligationName: row.ObligationName, DueDate: due.Format(time.DateOnly),
				ExpectedAmount: money.Format(row.ExpectedMinor, int(exponent)), Currency: row.CurrencyCode,
				Overdue: days < 0, DaysUntilDue: days, CardInstallmentsDue: cardDue,
			})
		}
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
