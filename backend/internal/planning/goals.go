package planning

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/audit"
	"github.com/oscar503sv/amuniva/backend/internal/financialrules/money"
	"github.com/oscar503sv/amuniva/backend/internal/identity"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/idempotency"
	"github.com/oscar503sv/amuniva/backend/internal/planning/internal/repository"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
)

const (
	goalActive   = "ACTIVE"
	goalArchived = "ARCHIVED"
	goalCurrency = "USD"
	goalExponent = 2
)

var (
	ErrGoalAccountArchived       = errors.New("goal account archived")
	ErrGoalInsufficientAvailable = errors.New("insufficient available balance")
	ErrGoalInsufficientEarmark   = errors.New("insufficient goal earmark")
	ErrGoalHasEarmarks           = errors.New("goal has active earmarks")
	ErrGoalFeatureConflict       = errors.New("goal feature conflict")
	ErrGoalArchived              = errors.New("goal archived")
	ErrGoalProgressNegative      = errors.New("goal progress would become negative")
	ErrGoalProgressOverflow      = errors.New("goal progress would exceed range")
)

type Goals struct {
	db  DB
	now func() time.Time
}

func NewGoals(db DB, now func() time.Time) *Goals {
	return &Goals{db: db, now: now}
}

type GoalEarmark struct {
	AccountID   string `json:"accountId"`
	AccountName string `json:"accountName"`
	Amount      string `json:"amount"`
	Overdrawn   bool   `json:"overdrawn"`
}

type Goal struct {
	Earmarks   []GoalEarmark `json:"earmarks"`
	ID         string        `json:"id"`
	Name       string        `json:"name"`
	Currency   string        `json:"currency"`
	Target     string        `json:"target"`
	Progress   string        `json:"progress"`
	Used       string        `json:"used"`
	Percentage string        `json:"percentage"`
	Featured   bool          `json:"featured"`
	Achieved   bool          `json:"achieved"`
	TargetDate *string       `json:"targetDate"`
	Note       *string       `json:"note"`
	Status     string        `json:"status"`
	CreatedAt  time.Time     `json:"createdAt"`
	UpdatedAt  time.Time     `json:"updatedAt"`
	ArchivedAt *time.Time    `json:"archivedAt"`
}

type CreateGoal struct {
	Name       string  `json:"name"`
	Target     string  `json:"target"`
	TargetDate *string `json:"targetDate"`
	Note       *string `json:"note"`
}

type GoalFields struct {
	Name       Field[string] `json:"name"`
	Target     Field[string] `json:"target"`
	TargetDate Field[string] `json:"targetDate"`
	Note       Field[string] `json:"note"`
	Featured   Field[bool]   `json:"featured"`
	Status     Field[string] `json:"status"`
}

func goal(row repository.Goal, earmarks []GoalEarmark) Goal {
	if earmarks == nil {
		earmarks = []GoalEarmark{}
	}
	achieved := row.ProgressMinor >= row.TargetMinor
	percentage := int64(10000)
	if !achieved {
		// With progress below target, the amount cap also bounds this multiplication.
		percentage = (row.ProgressMinor*10000 + row.TargetMinor/2) / row.TargetMinor
	}
	return Goal{
		Earmarks: earmarks, ID: row.PublicID.String(), Name: row.Name, Currency: goalCurrency,
		Target: money.Format(row.TargetMinor, goalExponent), Progress: money.Format(row.ProgressMinor, goalExponent),
		Used: money.Format(row.UsedMinor, goalExponent), Percentage: money.Format(percentage, 2), Achieved: achieved, Featured: row.Featured, Status: row.Status,
		TargetDate: datePointer(row.TargetDate), Note: goalNote(row.Note),
		CreatedAt: row.CreatedAt.Time.UTC(), UpdatedAt: row.UpdatedAt.Time.UTC(), ArchivedAt: goalTimestamp(row.ArchivedAt),
	}
}

func goalTimestamp(value pgtype.Timestamptz) *time.Time {
	if !value.Valid {
		return nil
	}
	result := value.Time.UTC()
	return &result
}

func goalNote(value pgtype.Text) *string {
	if !value.Valid {
		return nil
	}
	return &value.String
}

func validateGoalName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" || utf8.RuneCountInString(name) > 60 || strings.ContainsFunc(raw, unicode.IsControl) {
		return "", ValidationError("name")
	}
	return name, nil
}

func validateGoalNote(raw *string) (pgtype.Text, error) {
	if raw == nil {
		return pgtype.Text{}, nil
	}
	if utf8.RuneCountInString(*raw) > 280 || strings.ContainsFunc(*raw, unicode.IsControl) {
		return pgtype.Text{}, ValidationError("note")
	}
	return pgtype.Text{String: *raw, Valid: true}, nil
}

func optionalGoalDate(raw *string) (pgtype.Date, error) {
	if raw == nil {
		return pgtype.Date{}, nil
	}
	return parseDate(*raw, "targetDate")
}

func validGoalStatus(status string) bool { return status == goalActive || status == goalArchived }

func sameGoalDate(a, b pgtype.Date) bool {
	if !a.Valid || !b.Valid {
		return a.Valid == b.Valid
	}
	return a.Time.Equal(b.Time)
}

func civilDayInLocation(now time.Time, location *time.Location) time.Time {
	local := now.In(location)
	return time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.UTC)
}

func profileToday(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace, now func() time.Time) (time.Time, error) {
	zone, err := identity.TimeZone(ctx, tx, space.ActorUserID())
	if err != nil {
		return time.Time{}, err
	}
	location, err := time.LoadLocation(zone)
	if err != nil {
		return time.Time{}, err
	}
	return civilDayInLocation(now(), location), nil
}

func validateGoalTargetDate(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace, now func() time.Time, date pgtype.Date) error {
	if !date.Valid {
		return nil
	}
	today, err := profileToday(ctx, tx, space, now)
	if err != nil {
		return err
	}
	if date.Time.Before(today) {
		return ValidationError("targetDate")
	}
	return nil
}

func readGoal(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace, id pgtype.UUID) (repository.Goal, error) {
	if !id.Valid {
		return repository.Goal{}, spaces.ErrSpaceNotFound
	}
	rows, err := repository.New(tx).ReadGoals(ctx, repository.ReadGoals{SpaceID: space.SpaceID(), PublicID: id})
	if err != nil {
		return repository.Goal{}, err
	}
	if len(rows) == 0 {
		return repository.Goal{}, spaces.ErrSpaceNotFound
	}
	return rows[0], nil
}

func lockGoal(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace, id pgtype.UUID) (repository.Goal, error) {
	if _, err := repository.New(tx).LockGoal(ctx, repository.LockGoal{SpaceID: space.SpaceID(), PublicID: id}); err != nil {
		return repository.Goal{}, notFound(err)
	}
	// Read the aggregate in a fresh statement snapshot after obtaining the lock.
	return readGoal(ctx, tx, space, id)
}

func (s *Goals) List(ctx context.Context, space spaces.AuthorizedSpace, status string) ([]Goal, error) {
	if !validGoalStatus(status) {
		return nil, ValidationError("status")
	}
	result := []Goal{}
	err := withOwner(ctx, s.db, space, pgx.RepeatableRead, func(tx pgx.Tx, _ string) error {
		rows, err := repository.New(tx).ReadGoals(ctx, repository.ReadGoals{SpaceID: space.SpaceID(), Status: pgtype.Text{String: status, Valid: true}})
		if err != nil {
			return err
		}
		earmarks, err := readEarmarks(ctx, tx, space)
		if err != nil {
			return err
		}
		for _, row := range rows {
			result = append(result, goal(row, earmarks[row.ID]))
		}
		return nil
	})
	return result, err
}

func (s *Goals) Get(ctx context.Context, space spaces.AuthorizedSpace, id pgtype.UUID) (Goal, error) {
	var result Goal
	err := withOwner(ctx, s.db, space, pgx.RepeatableRead, func(tx pgx.Tx, _ string) error {
		row, err := readGoal(ctx, tx, space, id)
		if err != nil {
			return err
		}
		earmarks, err := readEarmarks(ctx, tx, space)
		result = goal(row, earmarks[row.ID])
		return err
	})
	return result, err
}

func reserveGoalCommand(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace, operation, resource, key string, input any) (int64, pgtype.UUID, error) {
	if operation == "create-goal-contribution" {
		input = struct {
			Space   pgtype.UUID
			Actor   pgtype.UUID
			Command any
		}{space.SpaceID(), space.ActorUserID(), input}
	}
	payload, err := json.Marshal(input)
	if err != nil {
		return 0, pgtype.UUID{}, err
	}
	hash := sha256.Sum256(payload)
	return idempotency.Reserve(ctx, tx, space.ActorUserID(), operation, resource, key, hash[:], 201)
}

func auditGoal(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace, resource audit.ResourceType, id pgtype.UUID, action audit.Action) error {
	return audit.Record(ctx, tx, audit.Event{
		ActorUserID: space.ActorUserID(), SpaceID: space.SpaceID(), ResourceType: resource, ResourceID: id, Action: action,
	})
}

func (s *Goals) Create(ctx context.Context, space spaces.AuthorizedSpace, key string, input CreateGoal) (Goal, error) {
	if !idempotency.ValidKey(key) {
		return Goal{}, ValidationError("Idempotency-Key")
	}
	values := repository.CreateGoal{SpaceID: space.SpaceID()}
	var err error
	if values.Name, err = validateGoalName(input.Name); err != nil {
		return Goal{}, err
	}
	if values.TargetMinor, err = positiveAmount(input.Target, goalExponent, "target"); err != nil {
		return Goal{}, err
	}
	if values.TargetDate, err = optionalGoalDate(input.TargetDate); err != nil {
		return Goal{}, err
	}
	if values.Note, err = validateGoalNote(input.Note); err != nil {
		return Goal{}, err
	}
	var result Goal
	err = withOwner(ctx, s.db, space, pgx.ReadCommitted, func(tx pgx.Tx, currency string) error {
		if currency != goalCurrency {
			return spaces.ErrSpaceNotFound
		}
		resource := string(audit.ResourceGoal)
		reservation, id, err := reserveGoalCommand(ctx, tx, space, "create-goal", resource, key, values)
		if err != nil {
			return err
		}
		if !id.Valid {
			if err := validateGoalTargetDate(ctx, tx, space, s.now, values.TargetDate); err != nil {
				return err
			}
			if err := space.CheckIncrease(ctx, tx, spaces.Goals); err != nil {
				return err
			}
			id, err = repository.New(tx).CreateGoal(ctx, values)
			if err != nil {
				return err
			}
			if err := auditGoal(ctx, tx, space, audit.ResourceGoal, id, audit.ActionGoalCreated); err != nil {
				return err
			}
			if err := idempotency.Complete(ctx, tx, space.ActorUserID(), resource, reservation, id, 201); err != nil {
				return err
			}
		}
		row, err := readGoal(ctx, tx, space, id)
		if err != nil {
			return err
		}
		earmarks, err := readEarmarks(ctx, tx, space)
		result = goal(row, earmarks[row.ID])
		return err
	})
	return result, err
}

func mergeGoalFields(values *repository.UpdateGoal, fields GoalFields) error {
	var err error
	if fields.Name.Present {
		if fields.Name.Value == nil {
			return ValidationError("name")
		}
		if values.Name, err = validateGoalName(*fields.Name.Value); err != nil {
			return err
		}
	}
	if fields.Target.Present {
		if fields.Target.Value == nil {
			return ValidationError("target")
		}
		if values.TargetMinor, err = positiveAmount(*fields.Target.Value, goalExponent, "target"); err != nil {
			return err
		}
	}
	if fields.TargetDate.Present {
		if values.TargetDate, err = optionalGoalDate(fields.TargetDate.Value); err != nil {
			return err
		}
	}
	if fields.Note.Present {
		if values.Note, err = validateGoalNote(fields.Note.Value); err != nil {
			return err
		}
	}
	if fields.Status.Present {
		if fields.Status.Value == nil || !validGoalStatus(*fields.Status.Value) {
			return ValidationError("status")
		}
		values.Status = *fields.Status.Value
	}
	if fields.Featured.Present {
		if fields.Featured.Value == nil {
			return ValidationError("featured")
		}
		values.Featured = *fields.Featured.Value
	}
	if values.Status == goalArchived {
		if fields.Featured.Present && values.Featured {
			return ErrGoalArchived
		}
		values.Featured = false
	}
	return nil
}

func (s *Goals) Update(ctx context.Context, space spaces.AuthorizedSpace, id pgtype.UUID, fields GoalFields) (Goal, error) {
	var result Goal
	err := withOwner(ctx, s.db, space, pgx.ReadCommitted, func(tx pgx.Tx, _ string) error {
		repo := repository.New(tx)
		pin := fields.Featured.Value != nil && *fields.Featured.Value
		if pin {
			// The membership lock is shared. Acquire goal locks in a stable order
			// before locking the target to serialize competing pins.
			if _, err := repo.LockSpaceGoals(ctx, space.SpaceID()); err != nil {
				return err
			}
		}
		row, err := lockGoal(ctx, tx, space, id)
		if err != nil {
			return err
		}
		if !fields.Name.Present && !fields.Target.Present && !fields.TargetDate.Present && !fields.Note.Present && !fields.Status.Present && !fields.Featured.Present {
			return ValidationError("body")
		}
		old := repository.UpdateGoal{SpaceID: space.SpaceID(), PublicID: id, Name: row.Name,
			TargetMinor: row.TargetMinor, TargetDate: row.TargetDate, Note: row.Note, Status: row.Status, Featured: row.Featured}
		values := old
		if err := mergeGoalFields(&values, fields); err != nil {
			return err
		}
		if old.Status != goalActive && values.Status == goalActive {
			if err := space.CheckIncrease(ctx, tx, spaces.Goals); err != nil {
				return err
			}
		}
		earmarks, err := readEarmarks(ctx, tx, space)
		if err != nil {
			return err
		}
		if values.Status == goalArchived && len(earmarks[row.ID]) > 0 {
			return ErrGoalHasEarmarks
		}
		if values == old {
			result = goal(row, earmarks[row.ID])
			return nil
		}
		if !sameGoalDate(values.TargetDate, old.TargetDate) {
			if err := validateGoalTargetDate(ctx, tx, space, s.now, values.TargetDate); err != nil {
				return err
			}
		}
		if values.Featured && !old.Featured {
			previous, err := repo.ClearOtherFeaturedGoal(ctx, repository.ClearOtherFeaturedGoal{
				SpaceID: space.SpaceID(), PublicID: id,
			})
			if err == nil {
				if err := auditGoal(ctx, tx, space, audit.ResourceGoal, previous, audit.ActionGoalUpdated); err != nil {
					return err
				}
			} else if !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
		}
		if err := repo.UpdateGoal(ctx, values); err != nil {
			return err
		}
		if values.Status != old.Status {
			if values.Status == goalArchived {
				old.Featured = false
			}
			action := audit.ActionGoalArchived
			if values.Status == goalActive {
				action = audit.ActionGoalReactivated
			}
			if err := auditGoal(ctx, tx, space, audit.ResourceGoal, id, action); err != nil {
				return err
			}
		}
		old.Status = values.Status
		if values != old {
			if err := auditGoal(ctx, tx, space, audit.ResourceGoal, id, audit.ActionGoalUpdated); err != nil {
				return err
			}
		}
		row, err = readGoal(ctx, tx, space, id)
		if err != nil {
			return err
		}
		result = goal(row, earmarks[row.ID])
		return nil
	})
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "goals_one_featured_per_space_idx" {
		return Goal{}, ErrGoalFeatureConflict
	}
	return result, err
}

func readEarmarks(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace) (map[int64][]GoalEarmark, error) {
	rows, err := repository.New(tx).ListGoalEarmarks(ctx, space.SpaceID())
	if err != nil {
		return nil, err
	}
	result := make(map[int64][]GoalEarmark)
	for _, row := range rows {
		result[row.GoalID] = append(result[row.GoalID], GoalEarmark{
			AccountID: row.AccountID.String(), AccountName: row.AccountName, Amount: money.Format(row.AmountMinor, goalExponent), Overdrawn: row.Overdrawn,
		})
	}
	return result, nil
}
