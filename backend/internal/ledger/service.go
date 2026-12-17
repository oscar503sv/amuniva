package ledger

import (
	"context"
	"errors"

	"github.com/oscar503sv/amuniva/backend/internal/ledger/internal/repository"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
)

type AccountClass string

const (
	ClassAsset     AccountClass = "ASSET"
	ClassLiability AccountClass = "LIABILITY"
	ClassEquity    AccountClass = "EQUITY"
	ClassIncome    AccountClass = "INCOME"
	ClassExpense   AccountClass = "EXPENSE"
)

func (c AccountClass) Valid() bool {
	switch c {
	case ClassAsset, ClassLiability, ClassEquity, ClassIncome, ClassExpense:
		return true
	default:
		return false
	}
}

type SystemKey string

const (
	KeyOpeningEquity SystemKey = "OPENING_EQUITY"
	KeyIncome        SystemKey = "INCOME"
	KeyExpense       SystemKey = "EXPENSE"
)

type SystemAccount struct {
	ID    int64
	Class AccountClass
	Key   SystemKey
}

type Service struct {
	db repository.DB
}

func New(db repository.DB) *Service {
	return &Service{db: db}
}

// SystemAccounts returns the three default ledger accounts of an authorized personal space.
func (s *Service) SystemAccounts(ctx context.Context, space spaces.AuthorizedSpace) ([]SystemAccount, error) {
	if space.Kind() != spaces.KindPersonal || !space.SpaceID().Valid || !space.ActorUserID().Valid || space.Role() != spaces.RoleOwner {
		return nil, spaces.ErrSpaceNotFound
	}
	rows, err := repository.SystemAccounts(ctx, s.db, space)
	if err != nil {
		return nil, err
	}
	accounts := make([]SystemAccount, len(rows))
	for i, row := range rows {
		class := AccountClass(row.Class)
		if !class.Valid() {
			return nil, errors.New("invalid system ledger account class")
		}
		accounts[i] = SystemAccount{ID: row.ID, Class: class, Key: SystemKey(row.Key)}
	}
	return accounts, nil
}
