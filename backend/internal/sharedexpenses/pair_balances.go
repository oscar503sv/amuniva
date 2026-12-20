package sharedexpenses

import (
	"context"
	"encoding/json"

	"github.com/oscar503sv/amuniva/backend/internal/sharedexpenses/internal/repository"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
)

type PairBalance struct {
	MaxPayableMinor          string `json:"maxPayableMinor"`
	OpenReimbursementCount   int64  `json:"openReimbursementCount"`
	CanRegisterReimbursement bool   `json:"canRegisterReimbursement"`
	CounterpartyID           string `json:"counterpartyId"`
	NetMinor                 string `json:"netMinor"`
}

func (s *Service) PairBalances(ctx context.Context, scope spaces.AuthorizedSpace) ([]PairBalance, error) {
	if scope.Kind() != spaces.KindHousehold {
		return nil, ErrUnavailable
	}
	raw, err := repository.New(s.db).ReadHouseholdPairBalances(ctx, repository.ReadHouseholdPairBalancesParams{
		HouseholdID: scope.SpaceID(), ActorID: scope.ActorUserID(),
	})
	if err != nil {
		return nil, mapDatabaseError(err)
	}
	if raw == nil {
		return nil, ErrUnavailable
	}
	var balances []PairBalance
	if err := json.Unmarshal(raw, &balances); err != nil {
		return nil, err
	}
	return balances, nil
}
