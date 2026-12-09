package audit

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/infra/requestid"
)

type fakeQuerier struct {
	calls int
	args  []any
}

func (f *fakeQuerier) Exec(_ context.Context, _ string, args ...any) (pgconn.CommandTag, error) {
	f.calls++
	f.args = args
	return pgconn.NewCommandTag("INSERT 0 1"), nil
}

func (f *fakeQuerier) Query(context.Context, string, ...any) (pgx.Rows, error) {
	panic("unexpected Query")
}

func (f *fakeQuerier) QueryRow(context.Context, string, ...any) pgx.Row {
	panic("unexpected QueryRow")
}

func validEvent() Event {
	return Event{
		ActorUserID:  pgtype.UUID{Bytes: [16]byte{1}, Valid: true},
		Action:       ActionProfileDisplayNameChanged,
		ResourceType: ResourceUser,
		ResourceID:   pgtype.UUID{Bytes: [16]byte{1}, Valid: true},
	}
}

func TestRecordRejectsUnsupportedValues(t *testing.T) {
	for _, tt := range []struct {
		name  string
		event func() Event
	}{
		{"acción", func() Event { e := validEvent(); e.Action = "ARBITRARY"; return e }},
		{"recurso", func() Event { e := validEvent(); e.ResourceType = "SPACE"; return e }},
		{"resource_id", func() Event { e := validEvent(); e.ResourceID = pgtype.UUID{}; return e }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			q := &fakeQuerier{}
			if err := Record(t.Context(), q, tt.event()); err == nil {
				t.Fatal("Record aceptó un evento no soportado")
			}
			if q.calls != 0 {
				t.Fatal("Record escribió un evento no soportado")
			}
		})
	}
}

func TestRecordRejectsInvalidRequestIDFromContext(t *testing.T) {
	q := &fakeQuerier{}
	ctx := requestid.With(context.Background(), "unsafe id")
	if err := Record(ctx, q, validEvent()); err == nil {
		t.Fatal("Record aceptó un request_id inválido")
	}
	if q.calls != 0 {
		t.Fatal("Record escribió con un request_id inválido")
	}
}

func TestRecordBuildsInsert(t *testing.T) {
	q := &fakeQuerier{}
	ctx := requestid.With(context.Background(), "audit_123")
	if err := Record(ctx, q, validEvent()); err != nil {
		t.Fatal(err)
	}
	if q.calls != 1 {
		t.Fatalf("Exec calls = %d, want 1", q.calls)
	}
	if len(q.args) != 6 {
		t.Fatalf("args = %d, want 6", len(q.args))
	}
	if got := q.args[1]; got != string(ActionProfileDisplayNameChanged) {
		t.Errorf("action = %v", got)
	}
	if got := q.args[2]; got != string(ResourceUser) {
		t.Errorf("resource type = %v", got)
	}
	requestID, ok := q.args[5].(pgtype.Text)
	if !ok || !requestID.Valid || requestID.String != "audit_123" {
		t.Errorf("request id = %#v", q.args[5])
	}
}
