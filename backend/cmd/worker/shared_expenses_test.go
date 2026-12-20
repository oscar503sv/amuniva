package main

import (
	"log/slog"
	"testing"

	"github.com/oscar503sv/amuniva/backend/internal/infra/outbox"
)

func TestSharedExpenseChangeHandler(t *testing.T) {
	handler := sharedExpenseChangeHandler{logger: slog.New(slog.DiscardHandler)}
	event := outbox.Event{
		AggregateType: "shared_expense", Type: "household.shared_expense.changed",
		AggregateID: "0193d88a-9e4b-7ade-9856-a9c7ba23e6a1",
		EventID:     "0193d88a-9e4b-7ade-9856-a9c7ba23e6a2",
		Payload:     `{"expense_id":"0193d88a-9e4b-7ade-9856-a9c7ba23e6a1","household_id":"0193d88a-9e4b-7ade-9856-a9c7ba23e6a3"}`,
	}
	if err := handler.Handle(t.Context(), event); err != nil {
		t.Fatal(err)
	}
	event.Payload = `{"expense_id":"0193d88a-9e4b-7ade-9856-a9c7ba23e6a1","household_id":"0193d88a-9e4b-7ade-9856-a9c7ba23e6a3","description":"private"}`
	if err := handler.Handle(t.Context(), event); err == nil {
		t.Fatal("expected rejection of extraneous payload field")
	}
}
