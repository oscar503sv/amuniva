package main

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db"
)

type materializerTestStore struct {
	pending func(context.Context, int32) ([]pgtype.UUID, error)
	write   func(context.Context, pgtype.UUID) (db.ObligationMaterializeCounts, error)
}

func (s materializerTestStore) PendingSpaces(ctx context.Context, limit int32) ([]pgtype.UUID, error) {
	return s.pending(ctx, limit)
}

func (s materializerTestStore) MaterializeSpace(ctx context.Context, id pgtype.UUID) (db.ObligationMaterializeCounts, error) {
	return s.write(ctx, id)
}

func TestObligationMaterializerDisabled(t *testing.T) {
	logger := slog.New(slog.DiscardHandler)
	m := newObligationMaterializer(materializerTestStore{}, logger, 0, 50)
	m.initialDelay = func() time.Duration { t.Fatal("disabled scheduler started"); return 0 }
	m.Run(t.Context())
}

func TestObligationMaterializerCancelsWithDispatcher(t *testing.T) {
	logger := slog.New(slog.DiscardHandler)
	started := make(chan struct{})
	store := materializerTestStore{pending: func(ctx context.Context, _ int32) ([]pgtype.UUID, error) {
		close(started)
		<-ctx.Done()
		return nil, ctx.Err()
	}}
	m := newObligationMaterializer(store, logger, time.Hour, 50)
	m.initialDelay = func() time.Duration { return 0 }
	verifier := newLedgerVerifier(nil, logger, 0, time.Second)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		runWorkerLoop(ctx, verifier, func(ctx context.Context) {
			select {
			case <-started:
			case <-ctx.Done():
			}
		}, m.Run)
	}()
	select {
	case <-done:
		select {
		case <-started:
		default:
			t.Fatal("materializer never started")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("in-flight materializer blocked worker shutdown")
	}
}

func TestObligationMaterializerLogsOnlyAggregates(t *testing.T) {
	const private = "private-account-and-amount"
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	first := pgtype.UUID{Bytes: [16]byte{1}, Valid: true}
	second := pgtype.UUID{Bytes: [16]byte{2}, Valid: true}
	third := pgtype.UUID{Bytes: [16]byte{3}, Valid: true}
	calls := 0
	store := materializerTestStore{
		pending: func(_ context.Context, limit int32) ([]pgtype.UUID, error) {
			if limit != 3 {
				t.Fatalf("limit = %d", limit)
			}
			return []pgtype.UUID{first, second, third}, nil
		},
		write: func(_ context.Context, id pgtype.UUID) (db.ObligationMaterializeCounts, error) {
			calls++
			if id == first && calls == 1 {
				return db.ObligationMaterializeCounts{}, &pgconn.PgError{Code: "55P03", Message: private}
			}
			if id == second && calls == 2 {
				return db.ObligationMaterializeCounts{}, &pgconn.PgError{Code: "22023", Detail: private}
			}
			return db.ObligationMaterializeCounts{Obligations: 4, Inserted: 10}, nil
		},
	}
	m := newObligationMaterializer(store, logger, time.Hour, 3)
	m.sweep(t.Context())
	m.sweep(t.Context())
	for _, expected := range []string{`"transient_failures":1`, `"spaces":1`, `"obligations":4`, `"occurrences_inserted":10`, `"spaces":3`, `"occurrences_inserted":30`, `"failure_codes":{"22023":1,"55P03":1}`} {
		if !strings.Contains(logs.String(), expected) {
			t.Errorf("missing aggregate %s", expected)
		}
	}
	if strings.Contains(logs.String(), private) || strings.Contains(logs.String(), first.String()) || strings.Contains(logs.String(), second.String()) || strings.Contains(logs.String(), third.String()) {
		t.Fatal("worker logged private details")
	}
}

func TestObligationMaterializerTimeouts(t *testing.T) {
	for _, tc := range []struct {
		name   string
		err    error
		code   string
		cancel bool
	}{
		{name: "statement timeout", err: &pgconn.PgError{Code: "57014"}, code: "57014"},
		{name: "space deadline", err: context.DeadlineExceeded, code: "deadline"},
		{name: "parent canceled", err: context.DeadlineExceeded, cancel: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var logs bytes.Buffer
			logger := slog.New(slog.NewJSONHandler(&logs, nil))
			calls := 0
			store := materializerTestStore{
				pending: func(context.Context, int32) ([]pgtype.UUID, error) {
					return []pgtype.UUID{{}, {}}, nil
				},
				write: func(context.Context, pgtype.UUID) (db.ObligationMaterializeCounts, error) {
					calls++
					if calls == 1 {
						if tc.cancel {
							cancel()
						}
						return db.ObligationMaterializeCounts{}, tc.err
					}
					return db.ObligationMaterializeCounts{Obligations: 1, Inserted: 2}, nil
				},
			}
			newObligationMaterializer(store, logger, time.Hour, 2).sweep(ctx)
			if tc.cancel {
				if calls != 1 || logs.Len() != 0 {
					t.Fatal("parent cancellation must stop the sweep without counting a failure")
				}
				return
			}
			for _, expected := range []string{
				`"level":"WARN"`, `"transient_failures":1`, `"failures":0`, `"occurrences_inserted":2`,
				`"failure_codes":{"` + tc.code + `":1}`,
			} {
				if calls != 2 || !strings.Contains(logs.String(), expected) {
					t.Errorf("expected remaining space to run and aggregate %s", expected)
				}
			}
		})
	}
}
