package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/infra/outbox"
)

// sharedExpenseChangeHandler records delivery of an informational change event.
// The inbox and household totals are synchronous reads and need no worker update.
type sharedExpenseChangeHandler struct {
	logger *slog.Logger
}

func (h sharedExpenseChangeHandler) Handle(ctx context.Context, event outbox.Event) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var ids map[string]string
	if event.AggregateType != "shared_expense" || json.Unmarshal([]byte(event.Payload), &ids) != nil ||
		len(ids) != 2 || ids["expense_id"] != event.AggregateID {
		return errors.New("invalid shared expense change event")
	}
	for _, value := range []string{ids["expense_id"], ids["household_id"], event.EventID} {
		var id pgtype.UUID
		if id.Scan(value) != nil || !id.Valid || id.Bytes == [16]byte{} || id.String() != value {
			return errors.New("invalid shared expense change event identifier")
		}
	}
	h.logger.DebugContext(ctx, "shared expense change processed", "event_id", event.EventID)
	return nil
}
