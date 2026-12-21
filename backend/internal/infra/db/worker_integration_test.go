//go:build integration

package db_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"
	"github.com/oscar503sv/amuniva/backend/internal/infra/outbox"
)

type workerHandler func(context.Context, outbox.Event) error

func (h workerHandler) Handle(ctx context.Context, event outbox.Event) error {
	return h(ctx, event)
}

// Restrict dispatch to one fixture. The real worker still settles the leases.
// TestOutboxClaimsRetriesAndRetention exercises the production claim function
// with two simultaneously open transactions.
type fixtureStore struct {
	*db.OutboxStore
	owner     *pgx.Conn
	aggregate pgtype.UUID
}

func (s fixtureStore) Claim(ctx context.Context, limit int32) ([]outbox.Claim, error) {
	rows, err := s.owner.Query(ctx, `WITH pending AS (
		SELECT id FROM amuniva.outbox_events
		WHERE aggregate_public_id=$1 AND processed_at IS NULL AND dead_at IS NULL
		AND available_at<=now() AND (claimed_until IS NULL OR claimed_until<now())
		ORDER BY id LIMIT $2 FOR UPDATE SKIP LOCKED
	)
	UPDATE amuniva.outbox_events e SET claim_token=uuidv7(),claimed_until=now()+interval '5 minutes'
	FROM pending WHERE e.id=pending.id
	RETURNING e.id,e.claim_token,e.event_id::text,e.event_type,e.aggregate_type,
	e.aggregate_public_id::text,e.payload::text,e.attempts`, s.aggregate, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (outbox.Claim, error) {
		var c outbox.Claim
		err := row.Scan(&c.ID, &c.Token, &c.EventID, &c.Type, &c.AggregateType, &c.AggregateID, &c.Payload, &c.Attempts)
		return c, err
	})
}

func startDispatcher(t *testing.T, aggregate pgtype.UUID, handlers outbox.Registry, logger *slog.Logger, drain time.Duration) (context.CancelFunc, <-chan struct{}) {
	t.Helper()
	cfg, err := pgxpool.ParseConfig(os.Getenv("DB_TEST_WORKER_URL"))
	if err != nil {
		t.Fatalf("invalid worker pool config: %T", err)
	}
	cfg.MaxConns = 1
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatalf("cannot open worker pool: %T", err)
	}
	store := fixtureStore{db.NewOutboxStore(pool), connect(t, "DB_TEST_MIGRATE_URL"), aggregate}
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer pool.Close()
		outbox.New(store, handlers, logger, outbox.Options{
			PollInterval: 10 * time.Millisecond, HandlerTimeout: time.Second,
			ShutdownTimeout: drain, LagLogInterval: time.Hour, PurgeInterval: time.Hour,
			BatchSize: 10, Concurrency: 1,
		}).Run(ctx)
	}()
	t.Cleanup(func() {
		stop()
		<-done
	})
	return stop, done
}

func waitWorker(t *testing.T, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for worker")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func workerEvents(t *testing.T) (*pgx.Conn, pgtype.UUID) {
	t.Helper()
	owner := connect(t, "DB_TEST_MIGRATE_URL")
	aggregate := scalar[pgtype.UUID](t, owner, "SELECT uuidv7()")
	t.Cleanup(func() {
		if _, err := owner.Exec(context.Background(), "DELETE FROM amuniva.outbox_events WHERE aggregate_public_id = $1", aggregate); err != nil {
			t.Error(err)
		}
	})
	return owner, aggregate
}

func insertWorkerEvent(t *testing.T, owner *pgx.Conn, aggregate pgtype.UUID, kind string) int64 {
	t.Helper()
	return scalar[int64](t, owner, `
		INSERT INTO amuniva.outbox_events (event_type, aggregate_type, aggregate_public_id, payload)
		VALUES ($1, 'fixture', $2, '{"marker_id":"01900000-1234-7000-8000-123456781234"}') RETURNING id`, kind, aggregate)
}

func TestDispatchersClaimDistinctEvents(t *testing.T) {
	owner, aggregate := workerEvents(t)
	for range 8 {
		insertWorkerEvent(t, owner, aggregate, "fixture")
	}
	var mu sync.Mutex
	counts := make(map[string]int)
	started := make(chan string, 8)
	release := make(chan struct{})
	handler := workerHandler(func(ctx context.Context, event outbox.Event) error {
		mu.Lock()
		counts[event.EventID]++
		mu.Unlock()
		select {
		case started <- event.EventID:
		case <-ctx.Done():
			return ctx.Err()
		}
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})
	logger := slog.New(slog.DiscardHandler)
	stopA, doneA := startDispatcher(t, aggregate, outbox.Registry{"fixture": handler}, logger, time.Second)
	stopB, doneB := startDispatcher(t, aggregate, outbox.Registry{"fixture": handler}, logger, time.Second)
	first, second := receive(t, started), receive(t, started)
	if first == second {
		t.Fatal("both dispatchers handled the same claim concurrently")
	}
	close(release)
	waitWorker(t, func() bool {
		return scalar[int64](t, owner, "SELECT count(*) FROM amuniva.outbox_events WHERE aggregate_public_id = $1 AND processed_at IS NOT NULL", aggregate) == 8
	})
	stopA()
	stopB()
	<-doneA
	<-doneB
	mu.Lock()
	defer mu.Unlock()
	if len(counts) != 8 {
		t.Fatalf("wanted 8 distinct events, got %d", len(counts))
	}
	for _, count := range counts {
		if count != 1 {
			t.Fatal("an event was handled more than once")
		}
	}
}

func receive[T any](t *testing.T, channel <-chan T) T {
	t.Helper()
	select {
	case item := <-channel:
		return item
	case <-time.After(5 * time.Second):
		t.Fatal("timed out receiving worker result")
		var zero T
		return zero
	}
}

func TestDispatcherFailureLogsAndRetry(t *testing.T) {
	foreignOwner, foreign := workerEvents(t)
	mustExec(t, foreignOwner, `INSERT INTO amuniva.outbox_events (event_type,aggregate_type,aggregate_public_id,payload)
	SELECT 'foreign','fixture',$1,'{}' FROM generate_series(1,888)`, foreign)
	owner, aggregate := workerEvents(t)
	for _, kind := range []string{"error", "panic", "unknown"} {
		insertWorkerEvent(t, owner, aggregate, kind)
	}
	const marker = "01900000-1234-7000-8000-123456781234"
	dsn := os.Getenv("DB_TEST_WORKER_URL")
	connCfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("invalid worker config: %T", err)
	}
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	stop, done := startDispatcher(t, aggregate, outbox.Registry{
		"error": workerHandler(func(_ context.Context, event outbox.Event) error {
			return errors.New(event.Payload + dsn)
		}),
		"panic": workerHandler(func(_ context.Context, event outbox.Event) error {
			panic(event.Payload + connCfg.Password)
		}),
	}, logger, time.Second)
	waitWorker(t, func() bool {
		return scalar[int64](t, owner, `
			SELECT count(*) FROM amuniva.outbox_events WHERE aggregate_public_id = $1 AND attempts = 1
			AND available_at > statement_timestamp() + interval '45 seconds' AND claim_token IS NULL
			AND last_error IN ('*errors.errorString', 'panic:string', 'unknown_event_type')`, aggregate) == 3
	})
	stop()
	<-done
	if scalar[int64](t, foreignOwner, `SELECT count(*) FROM amuniva.outbox_events WHERE aggregate_public_id=$1
	AND claim_token IS NULL AND attempts=0 AND last_error IS NULL AND processed_at IS NULL`, foreign) != 888 {
		t.Fatal("dispatcher touched unrelated events")
	}
	output := logs.String()
	for _, forbidden := range []string{marker, dsn, connCfg.Password} {
		if forbidden != "" && strings.Contains(output, forbidden) {
			t.Fatal("worker log contains sensitive data")
		}
	}
	for _, expected := range []string{`"level":"WARN"`, `"error_type":"panic:string"`, `"error_type":"unknown_event_type"`, `"msg":"outbox batch"`} {
		if !strings.Contains(output, expected) {
			t.Fatalf("worker log missing %s", expected)
		}
	}
}

func TestDispatcherShutdown(t *testing.T) {
	for _, drain := range []bool{true, false} {
		name := "cancel at deadline"
		if drain {
			name = "drain in flight"
		}
		t.Run(name, func(t *testing.T) {
			owner, aggregate := workerEvents(t)
			first := insertWorkerEvent(t, owner, aggregate, "fixture")
			next := insertWorkerEvent(t, owner, aggregate, "fixture")
			started, release := make(chan string, 1), make(chan struct{})
			canceled := make(chan struct{}, 1)
			handler := workerHandler(func(ctx context.Context, event outbox.Event) error {
				started <- event.EventID
				select {
				case <-release:
					return nil
				case <-ctx.Done():
					canceled <- struct{}{}
					return ctx.Err()
				}
			})
			timeout := 40 * time.Millisecond
			if drain {
				timeout = time.Second
			}
			stop, done := startDispatcher(t, aggregate, outbox.Registry{"fixture": handler}, slog.New(slog.DiscardHandler), timeout)
			eventID := receive(t, started)
			stop()
			if drain {
				close(release)
			} else {
				receive(t, canceled)
			}
			receive(t, done)
			if !scalar[bool](t, owner, "SELECT (processed_at IS NOT NULL) = $2 AND (claim_token IS NULL) = $2 FROM amuniva.outbox_events WHERE id = $1", first, drain) {
				t.Fatal("unexpected state for in-flight claim")
			}
			if !scalar[bool](t, owner, "SELECT processed_at IS NULL AND claim_token IS NULL FROM amuniva.outbox_events WHERE id = $1", next) {
				t.Fatal("worker claimed another event while stopping")
			}
			if !drain {
				mustExec(t, owner, "UPDATE amuniva.outbox_events SET claimed_until = now() - interval '1 second' WHERE id = $1", first)
				delivered := make(chan string, 2)
				restarted, finished := startDispatcher(t, aggregate, outbox.Registry{"fixture": workerHandler(func(_ context.Context, event outbox.Event) error {
					delivered <- event.EventID
					return nil
				})}, slog.New(slog.DiscardHandler), time.Second)
				if got := receive(t, delivered); got != eventID {
					t.Fatal("the unfinished claim was not redelivered")
				}
				restarted()
				receive(t, finished)
				if !scalar[bool](t, owner, "SELECT processed_at IS NOT NULL FROM amuniva.outbox_events WHERE id = $1", first) {
					t.Fatal("the redelivered claim was not acknowledged")
				}
			}
		})
	}
}

func TestWorkerSessionPurge(t *testing.T) {
	owner, runtime := connect(t, "DB_TEST_MIGRATE_URL"), connect(t, "DB_TEST_RUNTIME_URL")
	worker := connect(t, "DB_TEST_WORKER_URL")
	user := createTestUser(t, dbgen.New(runtime))
	t.Cleanup(func() {
		if _, err := owner.Exec(context.Background(), "DELETE FROM amuniva.users WHERE id = $1", user.ID); err != nil {
			t.Error(err)
		}
	})
	for _, fixture := range []struct {
		idle, absolute int
		revoked        int
	}{
		{-8, 1, 0}, {-10, -9, 0}, {1, 2, -8}, // Expired or revoked beyond grace.
		{1, 2, 0}, {-6, 1, 0}, {1, 2, -6}, // Active or recently ended.
	} {
		mustExec(t, owner, `
			INSERT INTO amuniva.user_sessions (user_id, token_hash, kind, idle_expires_at, absolute_expires_at, revoked_at)
			VALUES ($1, sha256(uuidv7()::text::bytea), 'USER', now() + $2::int * interval '1 day',
			now() + $3::int * interval '1 day', now() + nullif($4::int, 0) * interval '1 day')`,
			user.ID, fixture.idle, fixture.absolute, fixture.revoked)
	}
	for _, want := range []int64{2, 1, 0} {
		count, err := dbgen.New(worker).PurgeExpiredSessions(t.Context(), 2)
		if err != nil || count != want {
			t.Fatalf("purge count = %d, want %d (%T)", count, want, err)
		}
	}
	if count := scalar[int64](t, owner, `
		SELECT count(*) FROM amuniva.user_sessions WHERE user_id = $1
		AND idle_expires_at >= now() - interval '7 days' AND (revoked_at IS NULL OR revoked_at >= now() - interval '7 days')`, user.ID); count != 3 {
		t.Fatal("active or recently ended sessions were not preserved")
	}
	for _, statement := range []string{"SELECT id FROM amuniva.user_sessions", "DELETE FROM amuniva.user_sessions WHERE false"} {
		_, err := worker.Exec(t.Context(), statement)
		requireJournalState(t, err, "42501")
	}
	_, err := dbgen.New(runtime).PurgeExpiredSessions(t.Context(), 2)
	requireJournalState(t, err, "42501")
}

func TestDispatcherPurgesExpiredResponses(t *testing.T) {
	owner, aggregate := workerEvents(t)
	runtime := connect(t, "DB_TEST_RUNTIME_URL")
	p := journalFixture(t, runtime)
	if _, err := dbgen.New(owner).PostJournalEntry(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	insert := func(key string, days int) int64 {
		id := scalar[int64](t, owner, `INSERT INTO amuniva.idempotency_records
			(actor_user_id, operation, idempotency_key, request_hash, resource_type, resource_public_id, response_code, expires_at)
			VALUES ($1, 'goal.use', $2, sha256(uuidv7()::text::bytea), 'GOAL', uuidv7(), 201, now()+$3::int*interval '1 day') RETURNING id`, p.ActorUserID, key, days)
		mustExec(t, owner, "INSERT INTO amuniva.goal_use_responses(reservation_id,response) VALUES ($1,'{}')", id)
		return id
	}
	expired, active := insert("expired", -1), insert("active", 1)
	insertWorkerEvent(t, owner, aggregate, "ready")
	ready := make(chan struct{}, 1)
	stop, done := startDispatcher(t, aggregate, outbox.Registry{"ready": workerHandler(func(context.Context, outbox.Event) error { ready <- struct{}{}; return nil })}, slog.New(slog.DiscardHandler), time.Second)
	receive(t, ready)
	stop()
	receive(t, done)
	for id, want := range map[int64]int64{expired: 0, active: 2} {
		if got := scalar[int64](t, owner, `SELECT (SELECT count(*) FROM amuniva.idempotency_records WHERE id=$1)
			+ (SELECT count(*) FROM amuniva.goal_use_responses WHERE reservation_id=$1)`, id); got != want {
			t.Errorf("reservation and private response count = %d, want %d", got, want)
		}
	}
	assertJournalCounts(t, runtime, p.SpaceID, 1, 2)
	assertJournalConsistency(t, dbgen.New(runtime), p.SpaceID)
}
