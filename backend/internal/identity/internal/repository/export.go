package repository

import (
	"context"
	"io"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/audit"
	"github.com/oscar503sv/amuniva/backend/internal/identity/internal/portability"
)

func (tx Tx) ExportRetrySeconds(ctx context.Context, user pgtype.UUID) (int32, error) {
	return tx.queries.ExportRetrySeconds(ctx, user)
}

func (tx Tx) RecordExport(ctx context.Context, user pgtype.UUID) error {
	if err := audit.Record(ctx, tx.raw, audit.Event{ActorUserID: user, Action: audit.ActionDataExported, ResourceType: audit.ResourceUser, ResourceID: user}); err != nil {
		return err
	}
	return tx.enqueueEmail(ctx, user, "identity.data_exported")
}

func Export(ctx context.Context, db DB, user pgtype.UUID, session int64, dst io.Writer) error {
	return pgx.BeginTxFunc(ctx, db, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var space pgtype.UUID
		var zone string
		var now time.Time
		err := tx.QueryRow(ctx, `SELECT s.id,u.time_zone,transaction_timestamp()
 FROM amuniva.users u JOIN amuniva.user_sessions a ON a.user_id=u.id
 JOIN amuniva.spaces s ON s.personal_owner_user_id=u.id AND s.kind='PERSONAL'
 JOIN amuniva.space_memberships m ON m.user_id=u.id AND m.space_id=s.id AND m.status='ACTIVE' AND m.role='OWNER'
 WHERE u.id=$1 AND u.status='ACTIVE' AND a.id=$2 AND a.kind='USER' AND a.revoked_at IS NULL
 AND a.idle_expires_at>statement_timestamp() AND a.absolute_expires_at>statement_timestamp()`, user, session).Scan(&space, &zone, &now)
		if err != nil {
			return err
		}
		return portability.Write(ctx, tx, dst, user, space, zone, now)
	})
}
