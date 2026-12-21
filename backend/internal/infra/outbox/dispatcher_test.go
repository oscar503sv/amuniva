package outbox

import (
	"context"
	"log/slog"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

type busyStore struct {
	claims atomic.Int32
	purges int
}

func (s *busyStore) Claim(context.Context, int32) ([]Claim, error) {
	if s.claims.Add(1) > 16 {
		return nil, nil // Terminate even if the dispatcher forgets the cap.
	}
	return []Claim{{}}, nil
}
func (s *busyStore) Ack(context.Context, Claim) (bool, error)              { return true, nil }
func (s *busyStore) Retry(context.Context, Claim, string) (bool, error)    { return true, nil }
func (s *busyStore) Stats(context.Context) (Stats, error)                  { return Stats{}, nil }
func (s *busyStore) PurgeSessions(context.Context, int32) (int64, error)   { return 0, nil }
func (s *busyStore) PurgeUserTokens(context.Context, int32) (int64, error) { return 0, nil }
func (s *busyStore) PurgeProcessed(context.Context, int32) (int64, error)  { return 0, nil }
func (s *busyStore) PurgeIdempotency(context.Context, int32) (int64, error) {
	s.purges++
	if s.purges == 1 {
		return purgeBatch, nil
	}
	return 0, nil
}

func TestDispatcherBoundsFullBatchesAndPurges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		s := &busyStore{}
		go New(s, nil, slog.New(slog.DiscardHandler), Options{
			PollInterval: time.Minute, LagLogInterval: time.Hour, PurgeInterval: time.Hour,
			HandlerTimeout: time.Second, ShutdownTimeout: time.Second, BatchSize: 10, Concurrency: 1,
		}).Run(ctx)
		synctest.Wait()
		if s.claims.Load() != 8 || s.purges != 2 {
			t.Errorf("claims=%d purges=%d", s.claims.Load(), s.purges)
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		if s.claims.Load() != 16 {
			t.Errorf("claims after second poll = %d", s.claims.Load())
		}
	})
}

func TestDispatcherPurgesIdempotencyBeforeHourlyMaintenance(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		s := &busyStore{}
		s.claims.Store(16)
		go New(s, nil, slog.New(slog.DiscardHandler), Options{
			PollInterval: time.Hour, LagLogInterval: time.Hour, PurgeInterval: time.Hour,
			HandlerTimeout: time.Second, ShutdownTimeout: time.Second, BatchSize: 10, Concurrency: 1,
		}).Run(ctx)
		synctest.Wait()
		time.Sleep(5 * time.Minute)
		synctest.Wait()
		if s.purges != 3 {
			t.Fatalf("idempotency purges after five minutes = %d, want %d", s.purges, 3)
		}
	})
}

type panickingHandler struct{}

func (panickingHandler) Handle(_ context.Context, event Event) error {
	panic(event.Payload)
}

func TestPanicDoesNotChangeRetryClassification(t *testing.T) {
	dispatcher := New(nil, Registry{"test": panickingHandler{}}, slog.New(slog.DiscardHandler), Options{})
	got := dispatcher.handle(t.Context(), Event{Type: "test", Payload: "private@example.test #token=private"})
	if got != "panic:string" {
		t.Fatal("unexpected panic classification")
	}
}

func (s *busyStore) PurgeDueAccount(context.Context) (bool, error)        { return false, nil }
func (s *busyStore) PurgeRetention(context.Context, int32) (int64, error) { return 0, nil }
