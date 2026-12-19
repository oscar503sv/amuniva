package posting

import (
	"errors"

	"github.com/jackc/pgx/v5/pgconn"
)

var (
	ErrInsufficientCash  = errors.New("insufficient cash")
	ErrTransientConflict = errors.New("transient database conflict")
)

func MapError(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "AM117" {
		return ErrInsufficientCash
	}
	return err
}
