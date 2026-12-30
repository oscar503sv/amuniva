package repository

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"
)

type Refund = dbgen.ConsoleRefundParams

type PaymentFilter struct {
	Target, Buyer, Cursor pgtype.UUID
	External, State       string
	Live                  *bool
	From, Before          *time.Time
}

type Payment struct {
	ID                      string
	Recorded                time.Time
	Term                    string
	Live                    bool
	Status                  string
	Start, End, Refunded    *time.Time
	Buyer, Review, External *string
	Cents                   *int64
	Reason, Note            *string
	Late                    bool
	Version                 *string
	PaidUntil, GraceUntil   *time.Time
	Gift                    *bool
	GiftUntil               *time.Time
	Account                 *string
	Moved                   *int32
	NextStart               *time.Time
}

func (tx Tx) Payments(ctx context.Context, digest []byte, f PaymentFilter) ([]Payment, error) {
	rows, err := tx.Raw.Query(ctx, `SELECT id::text,recorded,term,live,status,starts,ends,refunded,buyer::text,review,
 external_ref,cents,reason,note,late,version,paid_until,grace_until,gift,gift_until,account,moved,next_start
 FROM amuniva.console_payments($1,$2,$3,nullif($4,''),nullif($5,''),$6,$7,$8,$9)`,
		digest, f.Target, f.Buyer, f.External, f.State, f.Live, f.From, f.Before, f.Cursor)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Payment])
}
