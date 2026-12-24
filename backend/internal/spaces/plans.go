package spaces

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/spaces/internal/repository"
)

type PlanPolicy struct{ Enforced bool }

func (s *Service) PlanLimitsEnforced() bool { return s.policy.Enforced }

type Resource string

const (
	EventBudgets       Resource = "eventBudgets"
	Accounts           Resource = "accounts"
	Goals              Resource = "goals"
	Obligations        Resource = "obligations"
	Members            Resource = "members"
	CurrentPlusVersion          = 1
)

type PlanLimit struct {
	Resource Resource `json:"resource"`
	Limit    int64    `json:"limit"`
}

func (*PlanLimit) Error() string { return "space plan limit reached" }

type Usage struct {
	Resource Resource `json:"resource"`
	Used     int64    `json:"used"`
	Limit    *int64   `json:"limit"`
}

type Plan struct {
	Name     string  `json:"name"`
	Version  int32   `json:"version"`
	Enforced bool    `json:"enforced"`
	Usage    []Usage `json:"usage"`
}

// A missing ceiling means unlimited. Keep historical versions until an
// explicit migration retires their last grant.
func (p PlanPolicy) limits(name string, version int32) (map[Resource]int64, error) {
	if version != 1 || (name != "FREE" && name != "PLUS") {
		return nil, errors.New("unknown space plan")
	}
	if !p.Enforced || name == "PLUS" {
		return map[Resource]int64{Members: MaxActiveHouseholdMembers}, nil
	}
	return map[Resource]int64{EventBudgets: 1, Accounts: 5, Goals: 4, Obligations: 10, Members: 2}, nil
}

func (s *Service) Plan(ctx context.Context, space AuthorizedSpace) (Plan, error) {
	return space.plan(ctx, s.db)
}

func (space AuthorizedSpace) plan(ctx context.Context, db repository.DB) (Plan, error) {
	r, err := repository.New(db).PlanUsage(ctx, repository.PlanUsage{SpaceID: space.SpaceID(), UserID: space.ActorUserID()})
	if errors.Is(err, pgx.ErrNoRows) {
		return Plan{}, ErrSpaceNotFound
	}
	if err != nil {
		return Plan{}, err
	}
	limits, err := space.policy.limits(r.Plan, r.Version)
	if err != nil {
		return Plan{}, err
	}
	result := Plan{Name: r.Plan, Version: r.Version, Enforced: space.policy.Enforced}
	add := func(resource Resource, used int64) {
		u := Usage{Resource: resource, Used: used}
		if max, ok := limits[resource]; ok {
			u.Limit = &max
		}
		result.Usage = append(result.Usage, u)
	}
	if space.IsPersonalOwner() {
		add(Accounts, r.Accounts)
		add(Goals, r.Goals)
		add(Obligations, r.Obligations)
		add(EventBudgets, r.EventBudgets)
	} else if space.Kind() == KindHousehold {
		add(Members, r.Members)
		add(Goals, r.Goals)
		add(EventBudgets, r.EventBudgets)
	} else {
		return Plan{}, ErrSpaceNotFound
	}
	return result, nil
}

// Call after membership revalidation and replay resolution, in the write
// transaction. READ COMMITTED takes a fresh snapshot after the lock wait.
func (space AuthorizedSpace) CheckIncrease(ctx context.Context, tx pgx.Tx, resource Resource) error {
	// Household goal and event writers already hold lock_household, also used by grants.
	homePlan := (resource == Goals || resource == EventBudgets) && space.Kind() == KindHousehold && space.SpaceID().Valid &&
		space.ActorUserID().Valid && (space.Role() == RoleMember || space.Role() == RoleAdmin)
	if !space.IsPersonalOwner() && !homePlan {
		return ErrSpaceNotFound
	}
	if !space.policy.Enforced {
		return nil
	}
	if !homePlan {
		if err := repository.New(tx).LockPersonalPlan(ctx, space.SpaceID()); err != nil {
			return err
		}
	}
	p, err := space.plan(ctx, tx)
	if err != nil {
		return err
	}
	for _, u := range p.Usage {
		if u.Resource == resource {
			if u.Limit != nil && u.Used >= *u.Limit {
				return &PlanLimit{resource, *u.Limit}
			}
			return nil
		}
	}
	return errors.New("unknown plan resource")
}

// CheckMember requires the existing household lock. Invitations include other
// pending reservations. Acceptance counts active members only.
func (p PlanPolicy) CheckMember(ctx context.Context, tx pgx.Tx, id pgtype.UUID, used int64) error {
	if used >= MaxActiveHouseholdMembers {
		return ErrHouseholdFull
	}
	if !p.Enforced {
		return nil
	}
	r, err := repository.New(tx).PlanForSpace(ctx, id)
	if err != nil {
		return err
	}
	limits, err := p.limits(r.Plan, r.Version)
	if err != nil {
		return err
	}
	if used >= limits[Members] {
		return &PlanLimit{Members, limits[Members]}
	}
	return nil
}
