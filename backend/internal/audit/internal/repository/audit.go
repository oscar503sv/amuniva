// Package repository escribe los eventos de auditoría mediante sqlc. Es
// privado para que dbgen solo se importe desde internal/audit/internal/**.
package repository

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"
)

// Querier es el subconjunto de pgx que satisface una transacción o un pool.
// Se pasa siempre la transacción del llamador para que el evento confirme o
// revierta junto con el cambio auditado.
type Querier interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}

// Event contiene solo hechos: nunca valores, payloads ni datos del cliente.
type Event struct {
	ActorUserID          pgtype.UUID
	Action               string
	ResourceType         string
	ResourceID           pgtype.UUID
	RelatedTransactionID pgtype.UUID
	SpaceID              pgtype.UUID
	RequestID            string
}

func Record(ctx context.Context, q Querier, event Event) error {
	var requestID pgtype.Text
	if event.RequestID != "" {
		requestID = pgtype.Text{String: event.RequestID, Valid: true}
	}
	return dbgen.New(q).InsertAuditEvent(ctx, dbgen.InsertAuditEventParams{
		ActorUserID:                event.ActorUserID,
		Action:                     event.Action,
		ResourceType:               event.ResourceType,
		ResourceID:                 event.ResourceID,
		RelatedTransactionPublicID: event.RelatedTransactionID,
		SpaceID:                    event.SpaceID,
		RequestID:                  requestID,
	})
}
