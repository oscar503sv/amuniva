package planning

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/audit"
	"github.com/oscar503sv/amuniva/backend/internal/financialrules/money"
	"github.com/oscar503sv/amuniva/backend/internal/financialrules/recurrence"
	"github.com/oscar503sv/amuniva/backend/internal/identity"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/idempotency"
	"github.com/oscar503sv/amuniva/backend/internal/planning/internal/repository"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
)

const (
	horizonDays  = recurrence.HorizonDays
	backfillDays = recurrence.BackfillDays
	pageSize     = 100
)

var ErrObligationPaymentType = errors.New("obligation requires a dedicated payment flow")
var ErrObligationState = errors.New("operation conflicts with obligation or occurrence state")

type Recurrence = recurrence.Recurrence

type Obligation struct {
	ID                 string     `json:"id"`
	Name               string     `json:"name"`
	Currency           string     `json:"currency"`
	ExpectedAmount     string     `json:"expectedAmount"`
	CategoryID         *string    `json:"categoryId"`
	SuggestedAccountID *string    `json:"suggestedAccountId"`
	LoanAccountID      *string    `json:"loanAccountId"`
	CardAccountID      *string    `json:"cardAccountId"`
	Recurrence         Recurrence `json:"recurrence"`
	StartDate          string     `json:"startDate"`
	EndDate            *string    `json:"endDate"`
	Status             string     `json:"status"`
	ReminderDays       *int16     `json:"reminderDays"`
	ReminderEnabled    bool       `json:"reminderEnabled"`
	CreatedAt          time.Time  `json:"createdAt"`
	UpdatedAt          time.Time  `json:"updatedAt"`
}

// Field distinguishes a missing patch member from an explicit null.
type Field[T any] struct {
	Present bool
	Value   *T
}

func (f *Field[T]) UnmarshalJSON(data []byte) error {
	f.Present = true
	return jsonv2.Unmarshal(data, &f.Value, jsonv2.RejectUnknownMembers(true))
}

type ObligationFields struct {
	Name               Field[string]     `json:"name"`
	ExpectedAmount     Field[string]     `json:"expectedAmount"`
	CategoryID         Field[string]     `json:"categoryId"`
	SuggestedAccountID Field[string]     `json:"suggestedAccountId"`
	LoanAccountID      Field[string]     `json:"loanAccountId"`
	CardAccountID      Field[string]     `json:"cardAccountId"`
	Recurrence         Field[Recurrence] `json:"recurrence"`
	StartDate          Field[string]     `json:"startDate"`
	EndDate            Field[string]     `json:"endDate"`
	Status             Field[string]     `json:"status"`
	ReminderDays       Field[int16]      `json:"reminderDays"`
	ReminderEnabled    Field[bool]       `json:"reminderEnabled"`
}

type Obligations struct {
	db  DB
	now func() time.Time
}

func NewObligations(db DB, now func() time.Time) *Obligations {
	return &Obligations{db: db, now: now}
}

func smallInt(value *int16) pgtype.Int2 {
	if value == nil {
		return pgtype.Int2{}
	}
	return pgtype.Int2{Int16: *value, Valid: true}
}

func intPointer(value pgtype.Int2) *int16 {
	if !value.Valid {
		return nil
	}
	return &value.Int16
}

func idPointer(value pgtype.UUID) *string {
	if !value.Valid {
		return nil
	}
	id := value.String()
	return &id
}

func datePointer(value pgtype.Date) *string {
	if !value.Valid {
		return nil
	}
	date := value.Time.Format(time.DateOnly)
	return &date
}

func rule(frequency string, interval int16, day, weekday, month pgtype.Int2) Recurrence {
	return Recurrence{
		Frequency: frequency, Interval: interval,
		DayOfMonth: intPointer(day), DayOfWeek: intPointer(weekday), MonthOfYear: intPointer(month),
	}
}

func parseDate(value, field string) (pgtype.Date, error) {
	date, err := time.Parse(time.DateOnly, value)
	if err != nil || date.Year() < 1900 || date.Format(time.DateOnly) != value {
		return pgtype.Date{}, ValidationError(field)
	}
	return pgtype.Date{Time: date, Valid: true}, nil
}

func obligation(row repository.GetObligationRow, exponent int16) Obligation {
	return Obligation{
		ID: row.PublicID.String(), Name: row.Name, Currency: row.CurrencyCode,
		ExpectedAmount: money.Format(row.ExpectedMinor, int(exponent)), CategoryID: idPointer(row.CategoryPublicID),
		SuggestedAccountID: idPointer(row.SuggestedAccountID), LoanAccountID: idPointer(row.LoanAccountID),
		CardAccountID: idPointer(row.CardAccountID),
		Recurrence:    rule(row.Frequency, row.FrequencyInterval, row.DayOfMonth, row.DayOfWeek, row.MonthOfYear),
		StartDate:     row.StartDate.Time.Format(time.DateOnly), EndDate: datePointer(row.EndDate), Status: row.Status,
		ReminderDays: intPointer(row.ReminderDays), ReminderEnabled: row.ReminderEnabled,
		CreatedAt: row.CreatedAt.Time.UTC(), UpdatedAt: row.UpdatedAt.Time.UTC(),
	}
}

func applyRequired[T any](field Field[T], dest *T, name string) error {
	if !field.Present {
		return nil
	}
	if field.Value == nil {
		return ValidationError(name)
	}
	*dest = *field.Value
	return nil
}

func (f ObligationFields) apply(values *repository.InsertObligationParams, exponent int16) error {
	for _, err := range []error{
		applyRequired(f.Name, &values.Name, "name"),
		applyRequired(f.Status, &values.Status, "status"),
		applyRequired(f.ReminderEnabled, &values.ReminderEnabled, "reminderEnabled"),
	} {
		if err != nil {
			return err
		}
	}
	values.Name = strings.TrimSpace(values.Name)
	if values.Name == "" || utf8.RuneCountInString(values.Name) > 100 || strings.ContainsFunc(values.Name, unicode.IsControl) {
		return ValidationError("name")
	}
	if f.ExpectedAmount.Present {
		if f.ExpectedAmount.Value == nil {
			return ValidationError("expectedAmount")
		}
		amount, err := positiveAmount(*f.ExpectedAmount.Value, exponent, "expectedAmount")
		if err != nil {
			return err
		}
		values.ExpectedMinor = amount
	}
	if values.ExpectedMinor == 0 {
		return ValidationError("expectedAmount")
	}
	if f.Recurrence.Present {
		if f.Recurrence.Value == nil || !f.Recurrence.Value.Valid() {
			return ValidationError("recurrence")
		}
		r := *f.Recurrence.Value
		values.Frequency, values.FrequencyInterval = r.Frequency, r.Interval
		values.DayOfMonth, values.DayOfWeek, values.MonthOfYear = smallInt(r.DayOfMonth), smallInt(r.DayOfWeek), smallInt(r.MonthOfYear)
	}
	if values.Frequency == "" {
		return ValidationError("recurrence")
	}
	if err := f.applyDates(values); err != nil {
		return err
	}
	if f.ReminderDays.Present {
		values.ReminderDays = smallInt(f.ReminderDays.Value)
	}
	if values.ReminderDays.Valid && (values.ReminderDays.Int16 < 0 || values.ReminderDays.Int16 > 30) {
		return ValidationError("reminderDays")
	}
	if values.ReminderEnabled && !values.ReminderDays.Valid {
		return ValidationError("reminderDays")
	}
	switch values.Status {
	case "ACTIVE", "PAUSED", "ARCHIVED":
		return nil
	default:
		return ValidationError("status")
	}
}

func (f ObligationFields) applyDates(values *repository.InsertObligationParams) error {
	var err error
	if f.StartDate.Present && f.StartDate.Value != nil {
		values.StartDate, err = parseDate(*f.StartDate.Value, "startDate")
		if err != nil {
			return err
		}
	}
	if !values.StartDate.Valid || (f.StartDate.Present && f.StartDate.Value == nil) {
		return ValidationError("startDate")
	}
	if f.EndDate.Present {
		values.EndDate = pgtype.Date{}
		if f.EndDate.Value != nil {
			values.EndDate, err = parseDate(*f.EndDate.Value, "endDate")
			if err != nil {
				return err
			}
		}
	}
	if values.EndDate.Valid && values.EndDate.Time.Before(values.StartDate.Time) {
		return ValidationError("endDate")
	}
	return nil
}

func (f ObligationFields) resolveReferences(ctx context.Context, tx pgx.Tx, values *repository.InsertObligationParams) error {
	q := repository.New(tx)
	if f.CategoryID.Present {
		values.CategoryID = pgtype.Int8{}
		if f.CategoryID.Value != nil {
			id, err := q.FindObligationCategory(ctx, repository.FindObligationCategoryParams{
				SpaceID: values.SpaceID, PublicID: ParseID(*f.CategoryID.Value),
			})
			if err != nil {
				return notFound(err)
			}
			values.CategoryID = pgtype.Int8{Int64: id, Valid: true}
		}
	}
	if f.SuggestedAccountID.Present {
		values.SuggestedAccountID = pgtype.UUID{}
		if f.SuggestedAccountID.Value != nil {
			id, err := q.FindObligationAccount(ctx, repository.FindObligationAccountParams{
				SpaceID: values.SpaceID, CurrencyCode: values.CurrencyCode, ID: ParseID(*f.SuggestedAccountID.Value),
			})
			if err != nil {
				return notFound(err)
			}
			values.SuggestedAccountID = id
		}
	}
	if f.LoanAccountID.Present {
		values.LoanAccountID = pgtype.UUID{}
		if f.LoanAccountID.Value != nil {
			id := ParseID(*f.LoanAccountID.Value)
			account, err := q.FindObligationLoanAccount(ctx, repository.FindObligationLoanAccountParams{
				SpaceID: values.SpaceID, AccountID: id,
			})
			if err != nil {
				return notFound(err)
			}
			if (account.Kind != "LOAN" && account.Kind != "INFORMAL_DEBT") || account.Status != "ACTIVE" {
				return ValidationError("loanAccountId")
			}
			values.LoanAccountID = id
		}
	}
	if f.CardAccountID.Present {
		values.CardAccountID = pgtype.UUID{}
		if f.CardAccountID.Value != nil {
			id := ParseID(*f.CardAccountID.Value)
			account, err := q.FindObligationCardAccount(ctx, repository.FindObligationCardAccountParams{
				SpaceID: values.SpaceID, AccountID: id,
			})
			if err != nil {
				return notFound(err)
			}
			if account.Kind != "CREDIT_CARD" || account.Status != "ACTIVE" {
				return ValidationError("cardAccountId")
			}
			values.CardAccountID = id
		}
	}
	if values.LoanAccountID.Valid && values.CardAccountID.Valid {
		return ValidationError("cardAccountId")
	}
	return nil
}

func readObligation(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace, id pgtype.UUID, exponent int16) (Obligation, error) {
	row, err := repository.New(tx).GetObligation(ctx, repository.GetObligationParams{SpaceID: space.SpaceID(), PublicID: id})
	if err != nil {
		return Obligation{}, notFound(err)
	}
	return obligation(row, exponent), nil
}

func (s *Obligations) Get(ctx context.Context, space spaces.AuthorizedSpace, id pgtype.UUID) (Obligation, error) {
	var result Obligation
	err := withOwner(ctx, s.db, space, pgx.ReadCommitted, func(tx pgx.Tx, currency string) error {
		exponent, err := repository.New(tx).GetCurrencyExponent(ctx, currency)
		if err != nil {
			return err
		}
		result, err = readObligation(ctx, tx, space, id, exponent)
		return err
	})
	return result, err
}

type ObligationPage struct {
	Obligations []Obligation `json:"obligations"`
	NextCursor  *string      `json:"nextCursor"`
}

func (s *Obligations) List(ctx context.Context, space spaces.AuthorizedSpace, cursor string) (ObligationPage, error) {
	after := ParseID(cursor)
	if cursor != "" && !after.Valid {
		return ObligationPage{}, ValidationError("cursor")
	}
	result := ObligationPage{Obligations: []Obligation{}}
	err := withOwner(ctx, s.db, space, pgx.ReadCommitted, func(tx pgx.Tx, currency string) error {
		q := repository.New(tx)
		exponent, err := q.GetCurrencyExponent(ctx, currency)
		if err != nil {
			return err
		}
		rows, err := q.ListObligations(ctx, repository.ListObligationsParams{SpaceID: space.SpaceID(), AfterID: after, PageSize: pageSize + 1})
		if err != nil {
			return err
		}
		for _, row := range rows[:min(len(rows), pageSize)] {
			result.Obligations = append(result.Obligations, obligation(repository.GetObligationRow(row), exponent))
		}
		if len(rows) > pageSize {
			result.NextCursor = idPointer(rows[pageSize-1].PublicID)
		}
		return nil
	})
	return result, err
}

func (s *Obligations) today(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace) (time.Time, error) {
	zone, err := identity.TimeZone(ctx, tx, space.ActorUserID())
	if err != nil {
		return time.Time{}, err
	}
	location, err := time.LoadLocation(zone)
	if err != nil {
		return time.Time{}, err
	}
	return recurrence.LocalDate(s.now(), location), nil
}

func (s *Obligations) Create(ctx context.Context, space spaces.AuthorizedSpace, key string, fields ObligationFields) (Obligation, error) {
	var result Obligation
	err := s.idempotent(ctx, space, key, "obligation.create", audit.ResourceObligation, 201,
		func(tx pgx.Tx, currency string) (obligationCommand, error) {
			q := repository.New(tx)
			exponent, err := q.GetCurrencyExponent(ctx, currency)
			if err != nil {
				return obligationCommand{}, err
			}
			values := repository.InsertObligationParams{SpaceID: space.SpaceID(), CurrencyCode: currency, Status: "ACTIVE"}
			if err := fields.apply(&values, exponent); err != nil {
				return obligationCommand{}, err
			}
			if values.Status == "ARCHIVED" {
				return obligationCommand{}, ValidationError("status")
			}
			return obligationCommand{
				request: struct {
					Values                                      repository.InsertObligationParams
					Category, Account, LoanAccount, CardAccount *string
				}{values, fields.CategoryID.Value, fields.SuggestedAccountID.Value, fields.LoanAccountID.Value, fields.CardAccountID.Value},
				run: func() (pgtype.UUID, error) {
					return s.insert(ctx, tx, space, values, fields)
				},
				replay: func(id pgtype.UUID) error {
					result, err = readObligation(ctx, tx, space, id, exponent)
					return err
				},
			}, nil
		})
	return result, err
}

func (s *Obligations) insert(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace, values repository.InsertObligationParams, fields ObligationFields) (pgtype.UUID, error) {
	if err := fields.resolveReferences(ctx, tx, &values); err != nil {
		return pgtype.UUID{}, err
	}
	if values.Status == "ACTIVE" {
		if err := space.CheckIncrease(ctx, tx, spaces.Obligations); err != nil {
			return pgtype.UUID{}, err
		}
	}
	row, err := repository.New(tx).InsertObligation(ctx, values)
	if err != nil {
		return pgtype.UUID{}, err
	}
	if values.Status == "ACTIVE" {
		today, err := s.today(ctx, tx, space)
		if err != nil {
			return pgtype.UUID{}, err
		}
		if err := extendMaterialization(ctx, tx, row.ID, values, pgtype.Date{}, today.AddDate(0, 0, -backfillDays), today.AddDate(0, 0, horizonDays)); err != nil {
			return pgtype.UUID{}, err
		}
	}
	return row.PublicID, recordObligation(ctx, tx, space, row.PublicID, audit.ResourceObligation, audit.ActionObligationCreated)
}

func (s *Obligations) Update(ctx context.Context, space spaces.AuthorizedSpace, id pgtype.UUID, fields ObligationFields) error {
	return withOwner(ctx, s.db, space, pgx.ReadCommitted, func(tx pgx.Tx, currency string) error {
		q := repository.New(tx)
		row, err := q.LockObligation(ctx, repository.LockObligationParams{SpaceID: space.SpaceID(), PublicID: id})
		if err != nil {
			return notFound(err)
		}
		exponent, err := q.GetCurrencyExponent(ctx, currency)
		if err != nil {
			return err
		}
		before := repository.InsertObligationParams{
			SpaceID: space.SpaceID(), CurrencyCode: currency, Name: row.Name, CategoryID: row.CategoryID,
			SuggestedAccountID: row.SuggestedAccountID, LoanAccountID: row.LoanAccountID, CardAccountID: row.CardAccountID, ExpectedMinor: row.ExpectedMinor, Frequency: row.Frequency,
			FrequencyInterval: row.FrequencyInterval, DayOfMonth: row.DayOfMonth, DayOfWeek: row.DayOfWeek, MonthOfYear: row.MonthOfYear,
			StartDate: row.StartDate, EndDate: row.EndDate, Status: row.Status, ReminderDays: row.ReminderDays, ReminderEnabled: row.ReminderEnabled,
		}
		values := before
		if err := fields.apply(&values, exponent); err != nil {
			return err
		}
		if before.Status == "ARCHIVED" {
			if values != before {
				return ErrObligationState
			}
			item, err := readObligation(ctx, tx, space, id, exponent)
			if err != nil {
				return err
			}
			if unchangedReference(fields.CategoryID, item.CategoryID) &&
				unchangedReference(fields.SuggestedAccountID, item.SuggestedAccountID) &&
				unchangedReference(fields.LoanAccountID, item.LoanAccountID) &&
				unchangedReference(fields.CardAccountID, item.CardAccountID) {
				return nil
			}
			return ErrObligationState
		}
		if err := fields.resolveReferences(ctx, tx, &values); err != nil {
			return err
		}
		if before.Status != "ACTIVE" && values.Status == "ACTIVE" {
			if err := space.CheckIncrease(ctx, tx, spaces.Obligations); err != nil {
				return err
			}
		}
		return s.update(ctx, tx, space, id, row.ID, row.MaterializedThrough, before, values)
	})
}

func (s *Obligations) update(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace, id pgtype.UUID, internalID int64, through pgtype.Date, before, values repository.InsertObligationParams) error {
	q := repository.New(tx)
	if before != values {
		err := q.UpdateObligation(ctx, repository.UpdateObligationParams{
			ID: internalID, SpaceID: values.SpaceID, Name: values.Name, CategoryID: values.CategoryID,
			SuggestedAccountID: values.SuggestedAccountID, LoanAccountID: values.LoanAccountID, CardAccountID: values.CardAccountID, ExpectedMinor: values.ExpectedMinor, Frequency: values.Frequency,
			FrequencyInterval: values.FrequencyInterval, DayOfMonth: values.DayOfMonth, DayOfWeek: values.DayOfWeek, MonthOfYear: values.MonthOfYear,
			StartDate: values.StartDate, EndDate: values.EndDate, Status: values.Status,
			ReminderDays: values.ReminderDays, ReminderEnabled: values.ReminderEnabled,
		})
		if err != nil {
			return err
		}
		action := audit.ActionObligationUpdated
		if values.Status == "ARCHIVED" {
			action = audit.ActionObligationArchived
		}
		if err := recordObligation(ctx, tx, space, id, audit.ResourceObligation, action); err != nil {
			return err
		}
	}
	return s.refresh(ctx, tx, space, internalID, through, before, values)
}

func (s *Obligations) refresh(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace, id int64, through pgtype.Date, before, values repository.InsertObligationParams) error {
	today, err := s.today(ctx, tx, space)
	if err != nil {
		return err
	}
	floor, horizon := today.AddDate(0, 0, -backfillDays), today.AddDate(0, 0, horizonDays)
	asOf := pgtype.Date{Time: today, Valid: true}
	beforeToday := pgtype.Date{Time: today.AddDate(0, 0, -1), Valid: true}
	q := repository.New(tx)
	changedRule := scheduleChanged(before, values)
	if changedRule || values.Status == "ARCHIVED" {
		var keep []pgtype.Date
		if changedRule && values.Status == "ACTIVE" && before.Status == "ACTIVE" {
			// Catch up under the old rule before replacing the future projection.
			if err := extendMaterialization(ctx, tx, id, before, through, floor, today); err != nil {
				return err
			}
		}
		if values.Status == "ARCHIVED" {
			keep = []pgtype.Date{}
		} else {
			keep = occurrenceDates(values, today.AddDate(0, 0, 1), horizon)
		}
		if err := q.RemoveObsoleteOccurrences(ctx, repository.RemoveObsoleteOccurrencesParams{
			ObligationID: id, SpaceID: values.SpaceID, Today: asOf, Dates: keep,
		}); err != nil {
			return err
		}
		if changedRule && values.Status != "ARCHIVED" {
			// Past dates are historical. Today is evaluated under the new rule,
			// preserving an existing occurrence through the unique constraint.
			through = beforeToday
			if err := setMaterializedThrough(ctx, tx, id, values.SpaceID, through); err != nil {
				return err
			}
		}
	}
	if values.Status == "ACTIVE" && before.Status != "ACTIVE" && !changedRule {
		// Resuming a paused obligation starts its projection today instead of
		// backfilling dates that elapsed while generation was suspended.
		through = beforeToday
		if err := setMaterializedThrough(ctx, tx, id, values.SpaceID, through); err != nil {
			return err
		}
	}
	if before.ExpectedMinor != values.ExpectedMinor {
		if err := q.RefreshOccurrenceEstimates(ctx, repository.RefreshOccurrenceEstimatesParams{
			ObligationID: id, SpaceID: values.SpaceID, Today: asOf, ExpectedMinor: values.ExpectedMinor,
		}); err != nil {
			return err
		}
	}
	if values.Status == "ACTIVE" {
		return extendMaterialization(ctx, tx, id, values, through, floor, horizon)
	}
	return nil
}

func scheduleChanged(a, b repository.InsertObligationParams) bool {
	return a.Frequency != b.Frequency || a.FrequencyInterval != b.FrequencyInterval ||
		a.DayOfMonth != b.DayOfMonth || a.DayOfWeek != b.DayOfWeek || a.MonthOfYear != b.MonthOfYear ||
		a.StartDate != b.StartDate || a.EndDate != b.EndDate
}

func scheduleFor(v repository.InsertObligationParams) recurrence.Schedule {
	return recurrence.Schedule{Recurrence: rule(v.Frequency, v.FrequencyInterval, v.DayOfMonth, v.DayOfWeek, v.MonthOfYear), Start: v.StartDate.Time, End: v.EndDate.Time}
}

func occurrenceDates(values repository.InsertObligationParams, from, to time.Time) []pgtype.Date {
	dates := scheduleFor(values).Dates(from, to)
	result := make([]pgtype.Date, len(dates))
	for i, date := range dates {
		result[i] = pgtype.Date{Time: date, Valid: true}
	}
	return result
}

func extendMaterialization(ctx context.Context, tx pgx.Tx, id int64, values repository.InsertObligationParams, through pgtype.Date, from, to time.Time) error {
	from, to = scheduleFor(values).Extension(from, to, through.Time)
	if to.Before(from) {
		return nil
	}
	if err := materialize(ctx, tx, id, values, occurrenceDates(values, from, to)); err != nil {
		return err
	}
	return setMaterializedThrough(ctx, tx, id, values.SpaceID, pgtype.Date{Time: to, Valid: true})
}

func setMaterializedThrough(ctx context.Context, tx pgx.Tx, id int64, spaceID pgtype.UUID, through pgtype.Date) error {
	return repository.New(tx).SetObligationMaterializedThrough(ctx, repository.SetObligationMaterializedThroughParams{
		ID: id, SpaceID: spaceID, MaterializedThrough: through,
	})
}

func unchangedReference(field Field[string], current *string) bool {
	if !field.Present {
		return true
	}
	if current == nil || field.Value == nil {
		return current == nil && field.Value == nil
	}
	return *current == *field.Value
}

func materialize(ctx context.Context, tx pgx.Tx, id int64, values repository.InsertObligationParams, dates []pgtype.Date) error {
	if len(dates) == 0 {
		return nil
	}
	return repository.New(tx).MaterializeOccurrences(ctx, repository.MaterializeOccurrencesParams{
		ObligationID: id, SpaceID: values.SpaceID, CurrencyCode: values.CurrencyCode, ExpectedMinor: values.ExpectedMinor, Dates: dates,
	})
}

func recordObligation(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace, id pgtype.UUID, resource audit.ResourceType, action audit.Action) error {
	return audit.Record(ctx, tx, audit.Event{ActorUserID: space.ActorUserID(), SpaceID: space.SpaceID(), ResourceID: id, ResourceType: resource, Action: action})
}

type obligationCommand struct {
	request any
	run     func() (pgtype.UUID, error)
	replay  func(pgtype.UUID) error
}

func (s *Obligations) idempotent(ctx context.Context, space spaces.AuthorizedSpace, key, operation string, resource audit.ResourceType, status int16,
	prepare func(pgx.Tx, string) (obligationCommand, error)) error {
	if !idempotency.ValidKey(key) {
		return ValidationError("Idempotency-Key")
	}
	for {
		err := withOwner(ctx, s.db, space, pgx.ReadCommitted, func(tx pgx.Tx, currency string) error {
			command, err := prepare(tx, currency)
			if err != nil {
				return err
			}
			payload, err := json.Marshal(struct {
				Space   string
				Request any
			}{space.SpaceID().String(), command.request})
			if err != nil {
				return err
			}
			hash := sha256.Sum256(payload)
			reservation, id, err := idempotency.Reserve(ctx, tx, space.ActorUserID(), operation, string(resource), key, hash[:], status)
			if err != nil {
				return err
			}
			if !id.Valid {
				id, err = command.run()
				if err != nil {
					return err
				}
				if err := idempotency.Complete(ctx, tx, space.ActorUserID(), string(resource), reservation, id, status); err != nil {
					return err
				}
			}
			if command.replay != nil {
				return command.replay(id)
			}
			return nil
		})
		if !errors.Is(err, idempotency.ErrPurged) {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
	}
}
