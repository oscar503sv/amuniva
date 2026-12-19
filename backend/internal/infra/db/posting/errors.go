package posting

import (
	"errors"

	"github.com/jackc/pgx/v5/pgconn"
)

var (
	ErrInsufficientCash      = errors.New("insufficient cash")
	ErrReceivableOverpayment = errors.New("receivable balance insufficient")
	ErrTransientConflict     = errors.New("transient database conflict")
)

func MapError(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "AM117":
			return ErrInsufficientCash
		case "AM122":
			return ErrReceivableOverpayment
		}
	}
	return err
}
