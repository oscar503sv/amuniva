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
	aggregate, resourceKey := "shared_expense", "expense_id"
	required := []string{"household_id"}
	switch event.Type {
	case "household.reimbursement.changed":
		aggregate, resourceKey = "household_reimbursement", "reimbursement_id"
	case "household.shared_expense.gift_changed":
		required = append(required, "participant_id")
	}
	required = append(required, resourceKey)
	var ids map[string]string
	if event.AggregateType != aggregate || json.Unmarshal([]byte(event.Payload), &ids) != nil ||
		len(ids) != len(required) || ids[resourceKey] != event.AggregateID {
		return errors.New("invalid shared expense change event")
	}
	values := []string{event.EventID}
	for _, key := range required {
		values = append(values, ids[key])
	}
	for _, value := range values {
		var id pgtype.UUID
		if id.Scan(value) != nil || !id.Valid || id.Bytes == [16]byte{} || id.String() != value {
			return errors.New("invalid shared expense change event identifier")
		}
	}
	h.logger.DebugContext(ctx, "shared expense change processed", "event_id", event.EventID)
	return nil
}
