package planning

import (
	"context"
	"encoding/base64"
	"errors"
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
	goalUse        = "USE"
)

var ErrGoalUseReversalRequired = errors.New("goal use must be reversed through its expense")

type CreateGoalContribution struct {
	AccountID string  `json:"accountId"`
	Kind      string  `json:"kind"`
	Amount    string  `json:"amount"`
	Date      string  `json:"contributionDate"`
	Note      *string `json:"note"`
}

type GoalContribution struct {
	AccountID  *string    `json:"accountId"`
	MovementID *string    `json:"movementId"`
	ID         string     `json:"id"`
	Kind       string     `json:"kind"`
	Amount     string     `json:"amount"`
	Date       string     `json:"contributionDate"`
	Note       *string    `json:"note"`
	CreatedAt  time.Time  `json:"createdAt"`
	VoidedAt   *time.Time `json:"voidedAt"`
}

type GoalContributionPage struct {
	Contributions []GoalContribution `json:"contributions"`
	NextCursor    *string            `json:"nextCursor"`
}

func goalContribution(row repository.GoalContribution) GoalContribution {
	var accountID *string
	if row.FinancialAccountID.Valid {
		id := row.FinancialAccountID.String()
		accountID = &id
	}
	var movementID *string
	if row.MovementID.Valid {
		id := row.MovementID.String()
		movementID = &id
	}
	return GoalContribution{MovementID: movementID, AccountID: accountID, ID: row.PublicID.String(), Kind: row.Kind,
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
	values.FinancialAccountID = ParseID(input.AccountID)
	if !values.FinancialAccountID.Valid {
		return values, ValidationError("accountId")
	}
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
		q := repository.New(tx)
		account, err := q.LockUserFinancialAccount(ctx, repository.LockEarmarkAccount{SpaceID: space.SpaceID(), ID: values.FinancialAccountID})
		if err != nil {
			return notFound(err)
		}
		resource := string(audit.ResourceGoalContribution)
		reservation, contributionID, err := reserveGoalCommand(ctx, tx, space, "create-goal-contribution", resource, key, values)
		if err != nil {
			return err
		}
		if !contributionID.Valid {
			if row.Status == goalArchived {
				return ErrGoalArchived
			}
			if err := validateGoalContributionDate(ctx, tx, space, s.now, values.ContributionDate); err != nil {
				return err
			}
			delta := goalDelta(values.Kind, values.AmountMinor)
			if err := validateEarmarkChange(ctx, tx, space.SpaceID(), row.ID, values.FinancialAccountID, account, delta); err != nil {
				return err
			}
			if err := validateGoalDelta(row.ProgressMinor, delta); err != nil {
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
		if contribution.Kind == goalUse {
			return ErrGoalUseReversalRequired
		}
		if row.Status == goalArchived && contribution.FinancialAccountID.Valid {
			return ErrGoalArchived
		}
		if contribution.VoidedAt.Valid {
			return nil
		}
		delta := -goalDelta(contribution.Kind, contribution.AmountMinor)
		if contribution.FinancialAccountID.Valid {
			account, err := q.LockUserFinancialAccount(ctx, repository.LockEarmarkAccount{SpaceID: space.SpaceID(), ID: contribution.FinancialAccountID})
			if err != nil {
				return notFound(err)
			}
			// Archiving requires a zero net earmark. Voiding an original
			// contribution would subtract from zero even after reactivation.
			if account.Status != "ACTIVE" && delta < 0 {
				return ErrGoalInsufficientEarmark
			}
			if err := validateEarmarkChange(ctx, tx, space.SpaceID(), row.ID, contribution.FinancialAccountID, account, delta); err != nil {
				return err
			}
		} else {
			legacy, err := q.GetLegacyGoalProgress(ctx, repository.GetLegacyGoalProgress{SpaceID: space.SpaceID(), GoalID: row.ID})
			if err != nil {
				return err
			}
			if err := validateGoalDelta(legacy, delta); err != nil {
				return err
			}
		}
		if err := validateGoalDelta(row.ProgressMinor, delta); err != nil {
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

func goalCursor(id pgtype.UUID, date pgtype.Date, entry pgtype.UUID) string {
	return base64.RawURLEncoding.EncodeToString([]byte(id.String() + "/" + date.Time.Format(time.DateOnly) + "/" + entry.String()))
}

func goalCursorFilter(raw string, id pgtype.UUID, afterDate *pgtype.Date, afterID *pgtype.UUID) error {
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
	*afterDate, err = parseDate(date, "cursor")
	*afterID = ParseID(contributionID)
	if goalID != id.String() || err != nil || !afterID.Valid {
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
		if err := goalCursorFilter(cursor, id, &filter.AfterDate, &filter.AfterID); err != nil {
			return err
		}
		rows, err := repository.New(tx).ListGoalContributions(ctx, filter)
		if err != nil {
			return err
		}
		if len(rows) > int(pageSize) {
			rows = rows[:pageSize]
			last := rows[len(rows)-1]
			cursor := goalCursor(id, last.ContributionDate, last.PublicID)
			result.NextCursor = &cursor
		}
		for _, contribution := range rows {
			result.Contributions = append(result.Contributions, goalContribution(repository.GoalContribution(contribution)))
		}
		return nil
	})
	return result, err
}

// The account lock is shared with posting and account archival. Read the funds
// in a separate statement so a waiter sees changes committed by the lock holder.
func validateEarmarkChange(ctx context.Context, tx pgx.Tx, spaceID pgtype.UUID, goalID int64, accountID pgtype.UUID, account repository.EarmarkAccount, delta int64) error {
	switch account.Kind {
	case "BANK", "CASH", "OTHER_ASSET":
	default:
		return ValidationError("accountId")
	}
	if account.Status != "ACTIVE" {
		return ErrGoalAccountArchived
	}
	funds, err := repository.New(tx).GetGoalAccountFunds(ctx, repository.GetGoalAccountFunds{
		SpaceID: spaceID, AccountID: accountID, GoalID: goalID, Delta: delta, CheckBalance: delta > 0,
	})
	if err != nil {
		return notFound(err)
	}
	if delta < -funds.GoalMinor {
		return ErrGoalInsufficientEarmark
	}
	if !funds.Fits {
		return ErrGoalInsufficientAvailable
	}
	return nil
}
