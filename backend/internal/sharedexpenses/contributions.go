package sharedexpenses

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/oscar503sv/amuniva/backend/internal/sharedexpenses/internal/repository"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
)

type Contribution struct {
	UserID         string  `json:"userId"`
	DisplayName    *string `json:"displayName"`
	AccountDeleted bool    `json:"accountDeleted,omitempty"`
	PaidMinor      string  `json:"paidMinor"`
	AllocatedMinor string  `json:"allocatedMinor"`
	NetMinor       string  `json:"netMinor"`
}

func (s *Service) Contributions(ctx context.Context, scope spaces.AuthorizedSpace) ([]Contribution, error) {
	if scope.Kind() != spaces.KindHousehold {
		return nil, ErrUnavailable
	}
	raw, err := repository.New(s.db).ReadHouseholdContributions(ctx, repository.ReadHouseholdContributionsParams{
		HouseholdID: scope.SpaceID(), ActorID: scope.ActorUserID(),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrUnavailable
	}
	if err != nil {
		return nil, mapDatabaseError(err)
	}
	var contributions []Contribution
	if err := json.Unmarshal(raw, &contributions); err != nil {
		return nil, err
	}
	return contributions, nil
}
