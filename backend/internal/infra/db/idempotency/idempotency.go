package idempotency

import (
	"bytes"
	"context"
	"errors"
	"regexp"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"
)

var keyPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._~-]{0,179}$`)

func ValidKey(key string) bool { return keyPattern.MatchString(key) }

var (
	ErrConflict = errors.New("idempotency key reused")
	ErrPurged   = errors.New("idempotency record purged during replay")
)

func Reserve(ctx context.Context, tx pgx.Tx, actor pgtype.UUID, operation, resource, key string, hash []byte, status int16) (int64, pgtype.UUID, error) {
	q := dbgen.New(tx)
	id, err := q.ReserveIdempotencyRecord(ctx, dbgen.ReserveIdempotencyRecordParams{
		ActorUserID: actor, Operation: operation, IdempotencyKey: key, RequestHash: hash,
	})
	if !errors.Is(err, pgx.ErrNoRows) {
		return id, pgtype.UUID{}, err
	}
	record, err := q.GetIdempotencyRecord(ctx, dbgen.GetIdempotencyRecordParams{
		ActorUserID: actor, Operation: operation, IdempotencyKey: key,
	})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return 0, pgtype.UUID{}, ErrPurged
	case err != nil:
		return 0, pgtype.UUID{}, err
	case !bytes.Equal(record.RequestHash, hash):
		return 0, pgtype.UUID{}, ErrConflict
	case !record.ResourcePublicID.Valid || record.ResourceType.String != resource || record.ResponseCode.Int16 != status:
		return 0, pgtype.UUID{}, errors.New("invalid idempotency replay reference")
	default:
		return record.ID, record.ResourcePublicID, nil
	}
}

func Complete(ctx context.Context, tx pgx.Tx, actor pgtype.UUID, resource string, reservation int64, id pgtype.UUID, status int16) error {
	count, err := dbgen.New(tx).CompleteIdempotencyRecord(ctx, dbgen.CompleteIdempotencyRecordParams{
		ResourceType: pgtype.Text{String: resource, Valid: true}, ResourcePublicID: id,
		ResponseCode: pgtype.Int2{Int16: status, Valid: true}, ID: reservation, ActorUserID: actor,
	})
	if err == nil && count != 1 {
		return errors.New("idempotency reservation missing")
	}
	return err
}
