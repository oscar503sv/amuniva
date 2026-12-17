package repository

import (
	"context"

	"github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
)

type DB interface {
	dbgen.DBTX
}

type SystemAccount struct {
	ID    int64
	Class string
	Key   string
}

func SystemAccounts(ctx context.Context, db DB, space spaces.AuthorizedSpace) ([]SystemAccount, error) {
	rows, err := dbgen.New(db).ListDefaultSystemLedgerAccounts(ctx, space.SpaceID())
	if err != nil {
		return nil, err
	}
	accounts := make([]SystemAccount, len(rows))
	for i, row := range rows {
		accounts[i] = SystemAccount{ID: row.ID, Class: row.Class, Key: row.SystemKey.String}
	}
	return accounts, nil
}
