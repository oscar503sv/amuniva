package planning

import (
	"context"
	"encoding/base64"
	"math"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/audit"
	"github.com/oscar503sv/amuniva/backend/internal/financialrules/money"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/idempotency"
	"github.com/oscar503sv/amuniva/backend/internal/planning/internal/repository"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
)

const (
	goalDeposit    = "CONTRIBUTION"
	goalWithdrawal = "WITHDRAWAL"
)

type CreateGoalContribution struct {
	Kind   string  `json:"kind"`
	Amount string  `json:"amount"`
	Date   string  `json:"contributionDate"`
	Note   *string `json:"note"`
}

type GoalContribution struct {
	ID        string     `json:"id"`
	Kind      string     `json:"kind"`
	Amount    string     `json:"amount"`
	Date      string     `json:"contributionDate"`
	Note      *string    `json:"note"`
	CreatedAt time.Time  `json:"createdAt"`
	VoidedAt  *time.Time `json:"voidedAt"`
}

type GoalContributionPage struct {
	Contributions []GoalContribution `json:"contributions"`
	NextCursor    *string            `json:"nextCursor"`
}

func goalContribution(row repository.GoalContribution) GoalContribution {
	return GoalContribution{ID: row.PublicID.String(), Kind: row.Kind,
		Amount: money.Format(row.AmountMinor, goalExponent), Date: row.ContributionDate.Time.Format(time.DateOnly),
		Note: goalNote(row.Note), CreatedAt: row.CreatedAt.Time.UTC(), VoidedAt: goalTimestamp(row.VoidedAt)}
}

func validateGoalDelta(progress, delta int64) error {
	if delta < -progress {
		return ErrGoalProgressNegative
	}
	if delta > math.MaxInt64-progress {
		return ErrGoalProgressOverflow
	}
	return nil
}

func goalDelta(kind string, amount int64) int64 {
	if kind == goalWithdrawal {
		return -amount
	}
	return amount
}

func validateGoalContributionDate(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace, now func() time.Time, date pgtype.Date) error {
	today, err := profileToday(ctx, tx, space, now)
	if err != nil {
		return err
	}
	if date.Time.After(today) {
		return ValidationError("contributionDate")
	}
	return nil
}

func contributionValues(input CreateGoalContribution) (repository.CreateGoalContribution, error) {
	var values repository.CreateGoalContribution
	if input.Kind != goalDeposit && input.Kind != goalWithdrawal {
		return values, ValidationError("kind")
	}
	values.Kind = input.Kind
	var err error
	if values.AmountMinor, err = positiveAmount(input.Amount, goalExponent, "amount"); err != nil {
		return values, err
	}
	if values.ContributionDate, err = parseDate(input.Date, "contributionDate"); err != nil {
		return values, err
	}
	values.Note, err = validateGoalNote(input.Note)
	return values, err
}

func (s *Goals) AddContribution(ctx context.Context, space spaces.AuthorizedSpace, id pgtype.UUID, key string, input CreateGoalContribution) (GoalContribution, error) {
	if !idempotency.ValidKey(key) {
		return GoalContribution{}, ValidationError("Idempotency-Key")
	}
	var result GoalContribution
	err := withOwner(ctx, s.db, space, pgx.ReadCommitted, func(tx pgx.Tx, _ string) error {
		row, err := lockGoal(ctx, tx, space, id)
		if err != nil {
			return err
		}
		values, err := contributionValues(input)
		if err != nil {
			return err
		}
		values.GoalID, values.SpaceID = row.ID, space.SpaceID()
		resource := string(audit.ResourceGoalContribution)
		reservation, contributionID, err := reserveGoalCommand(ctx, tx, space, "create-goal-contribution", resource, key, values)
		if err != nil {
			return err
		}
		q := repository.New(tx)
		if !contributionID.Valid {
			if row.Status == goalArchived {
				return ErrGoalArchived
			}
			if err := validateGoalContributionDate(ctx, tx, space, s.now, values.ContributionDate); err != nil {
				return err
			}
			if err := validateGoalDelta(row.ProgressMinor, goalDelta(values.Kind, values.AmountMinor)); err != nil {
				return err
			}
			contributionID, err = q.CreateGoalContribution(ctx, values)
			if err != nil {
				return err
			}
			if err := idempotency.Complete(ctx, tx, space.ActorUserID(), resource, reservation, contributionID, 201); err != nil {
				return err
			}
		}
		contribution, err := q.GetGoalContribution(ctx, repository.GetGoalContribution{GoalID: row.ID, SpaceID: space.SpaceID(), PublicID: contributionID})
		if err == nil {
			result = goalContribution(contribution)
		}
		return notFound(err)
	})
	return result, err
}

func (s *Goals) VoidContribution(ctx context.Context, space spaces.AuthorizedSpace, id, contributionID pgtype.UUID) error {
	return withOwner(ctx, s.db, space, pgx.ReadCommitted, func(tx pgx.Tx, _ string) error {
		row, err := lockGoal(ctx, tx, space, id)
		if err != nil {
			return err
		}
		q := repository.New(tx)
		contribution, err := q.GetGoalContribution(ctx, repository.GetGoalContribution{GoalID: row.ID, SpaceID: space.SpaceID(), PublicID: contributionID})
		if err != nil {
			return notFound(err)
		}
		if row.Status == goalArchived {
			return ErrGoalArchived
		}
		if contribution.VoidedAt.Valid {
			return nil
		}
		if err := validateGoalDelta(row.ProgressMinor, -goalDelta(contribution.Kind, contribution.AmountMinor)); err != nil {
			return err
		}
		if err := q.VoidGoalContribution(ctx, repository.VoidGoalContribution{
			ActorID: space.ActorUserID(), GoalID: row.ID, SpaceID: space.SpaceID(), PublicID: contributionID,
		}); err != nil {
			return err
		}
		return auditGoal(ctx, tx, space, audit.ResourceGoalContribution, contributionID, audit.ActionGoalContributionVoided)
	})
}

func goalCursorFilter(raw string, id pgtype.UUID, filter *repository.ListGoalContributions) error {
	if raw == "" {
		return nil
	}
	if len(raw) > 112 {
		return ValidationError("cursor")
	}
	decoded, err := base64.RawURLEncoding.Strict().DecodeString(raw)
	if err != nil {
		return ValidationError("cursor")
	}
	goalID, rest, _ := strings.Cut(string(decoded), "/")
	date, contributionID, _ := strings.Cut(rest, "/")
	filter.AfterDate, err = parseDate(date, "cursor")
	filter.AfterID = ParseID(contributionID)
	if goalID != id.String() || err != nil || !filter.AfterID.Valid {
		return ValidationError("cursor")
	}
	return nil
}

func (s *Goals) ListContributions(ctx context.Context, space spaces.AuthorizedSpace, id pgtype.UUID, cursor string, pageSize int32) (GoalContributionPage, error) {
	result := GoalContributionPage{Contributions: []GoalContribution{}}
	err := withOwner(ctx, s.db, space, pgx.ReadCommitted, func(tx pgx.Tx, _ string) error {
		row, err := readGoal(ctx, tx, space, id)
		if err != nil {
			return err
		}
		if pageSize < 1 || pageSize > 100 {
			return ValidationError("pageSize")
		}
		filter := repository.ListGoalContributions{GoalID: row.ID, SpaceID: space.SpaceID(), PageLimit: pageSize + 1}
		if err := goalCursorFilter(cursor, id, &filter); err != nil {
			return err
		}
		rows, err := repository.New(tx).ListGoalContributions(ctx, filter)
		if err != nil {
			return err
		}
		if len(rows) > int(pageSize) {
			rows = rows[:pageSize]
			last := rows[len(rows)-1]
			cursor := base64.RawURLEncoding.EncodeToString([]byte(id.String() + "/" + last.ContributionDate.Time.Format(time.DateOnly) + "/" + last.PublicID.String()))
			result.NextCursor = &cursor
		}
		for _, contribution := range rows {
			result.Contributions = append(result.Contributions, goalContribution(repository.GoalContribution(contribution)))
		}
		return nil
	})
	return result, err
}
