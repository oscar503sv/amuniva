// Package outbox dispatches claimed events to idempotent consumers.
package outbox

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"time"

	"github.com/oscar503sv/amuniva/backend/internal/infra/monitoring"
)

// Event carries public identifiers only. Payload is an immutable JSON object of IDs.
type Event struct {
	EventID       string
	Type          string
	AggregateType string
	AggregateID   string
	Payload       string
	Attempts      int32
}

// Handler must honor cancellation and deduplicate effects by EventID.
// External effects require deduplication at their destination.
type Handler interface {
	Handle(context.Context, Event) error
}

type Registry map[string]Handler

type Claim struct {
	Event
	ID    int64
	Token [16]byte
}

type Stats struct {
	PendingCount, OldestPendingAgeSeconds, DeadCount int64
}

// ErrPurgeDeferred means PostgreSQL rolled back one erasure and committed its backoff.
var ErrPurgeDeferred = errors.New("account purge deferred")

type Store interface {
	Claim(context.Context, int32) ([]Claim, error)
	Ack(context.Context, Claim) (bool, error)
	Retry(context.Context, Claim, string) (bool, error)
	Stats(context.Context) (Stats, error)
	PurgeDueAccount(context.Context) (bool, error)
	PurgeRetention(context.Context, int32) (int64, error)
	PurgeSessions(context.Context, int32) (int64, error)
	PurgeUserTokens(context.Context, int32) (int64, error)
	PurgeIdempotency(context.Context, int32) (int64, error)
	PurgeProcessed(context.Context, int32) (int64, error)
}

type Options struct {
	PollInterval, HandlerTimeout, ShutdownTimeout, LagLogInterval, PurgeInterval time.Duration
	BatchSize, Concurrency                                                       int32
	Heartbeat                                                                    func() error
}

type Dispatcher struct {
	store    Store
	registry Registry
	log      *slog.Logger
	opts     Options
}

func New(store Store, registry Registry, logger *slog.Logger, opts Options) *Dispatcher {
	return &Dispatcher{store: store, registry: maps.Clone(registry), log: logger, opts: opts}
}

const (
	dbTimeout         = 5 * time.Second
	privacyTimeout    = 130 * time.Second // allow PostgreSQL to record a 120s timeout and commit
	leaseBudget       = 4*time.Minute + 30*time.Second
	purgeBatch        = 1000
	maxBatchesPerPoll = 8
)

func (d *Dispatcher) Run(ctx context.Context) {
	poll := time.NewTicker(d.opts.PollInterval)
	defer poll.Stop()
	lag := time.NewTicker(d.opts.LagLogInterval)
	defer lag.Stop()
	purge := time.NewTicker(d.opts.PurgeInterval)
	defer purge.Stop()
	// Credential fingerprints expire after an hour. Bound the delay before
	// deletion independently of the less frequent session maintenance.
	retries := time.NewTicker(min(d.opts.PurgeInterval, 5*time.Minute))
	defer retries.Stop()

	d.reportLag(ctx)
	d.purgeIdempotency(ctx)
	d.purge(ctx)
	for ctx.Err() == nil {
		for range maxBatchesPerPoll {
			full, keepRunning := d.batch(ctx, poll.C, lag.C)
			if !keepRunning || ctx.Err() != nil {
				return
			}
			d.heartbeat()
			if !full {
				break
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-lag.C:
			d.reportLag(ctx)
		case <-retries.C:
			d.purgeIdempotency(ctx)
		case <-purge.C:
			d.purge(ctx)
		case <-poll.C:
		}
	}
}

func (d *Dispatcher) batch(ctx context.Context, heartbeat, lag <-chan time.Time) (full, keepRunning bool) {
	// Reserve a handler slot for every claim. The lease starts inside Claim.
	leaseDeadline := time.Now().Add(leaseBudget)
	queryCtx, cancelQuery := context.WithTimeout(ctx, dbTimeout)
	limit := min(d.opts.BatchSize, d.opts.Concurrency)
	claims, err := d.store.Claim(queryCtx, limit)
	cancelQuery()
	if err != nil {
		d.logError(ctx, "outbox claim failed", err)
		return false, true
	}
	if len(claims) == 0 || ctx.Err() != nil {
		return false, true
	}

	started := time.Now()
	work, cancelWork := context.WithDeadline(context.WithoutCancel(ctx), leaseDeadline)
	defer cancelWork()
	results := make(chan string, len(claims))
	for _, claim := range claims {
		go func() { results <- d.process(work, claim) }()
	}

	var processed, retried, failed int
	var shutdown <-chan time.Time
	stopping := ctx.Done()
	for processed+retried+failed < len(claims) {
		select {
		case outcome := <-results:
			switch outcome {
			case "processed":
				processed++
			case "retried":
				retried++
			default:
				failed++
			}
		case <-heartbeat:
			d.heartbeat()
		case <-lag:
			if ctx.Err() == nil {
				d.reportLag(ctx)
			}
		case <-stopping:
			stopping = nil
			lag = nil
			timer := time.NewTimer(d.opts.ShutdownTimeout)
			defer timer.Stop()
			shutdown = timer.C
		case <-work.Done():
			d.log.Error("outbox lease deadline reached", "unfinished", len(claims)-processed-retried-failed)
			return false, false
		case <-shutdown:
			cancelWork()
			d.log.Warn("outbox shutdown deadline reached", "unfinished", len(claims)-processed-retried-failed)
			return false, false
		}
	}
	d.log.Info("outbox batch", "processed", processed, "retried", retried, "failed", failed, "duration", time.Since(started))
	return len(claims) == int(limit), true
}

func (d *Dispatcher) process(ctx context.Context, claim Claim) string {
	started := time.Now()
	handlerCtx, cancelHandler := context.WithTimeout(ctx, d.opts.HandlerTimeout)
	failure := d.handle(handlerCtx, claim.Event)
	if failure == "" && handlerCtx.Err() != nil {
		failure = "handler_timeout"
	}
	cancelHandler()
	if ctx.Err() != nil {
		return "failed"
	}

	queryCtx, cancelQuery := context.WithTimeout(ctx, dbTimeout)
	defer cancelQuery()
	attrs := []any{"event_type", claim.Type, "event_id", claim.EventID, "attempts", claim.Attempts, "duration", time.Since(started)}
	var ok bool
	var err error
	outcome := "processed"
	if failure == "" {
		ok, err = d.store.Ack(queryCtx, claim)
	} else {
		d.log.Warn("outbox handler failed", append(attrs, "error_type", failure)...)
		ok, err = d.store.Retry(queryCtx, claim, failure)
		outcome = "retried"
	}
	if err != nil {
		d.log.Error("outbox settlement failed", append(attrs, "error_type", fmt.Sprintf("%T", err))...)
		return "failed"
	}
	if !ok {
		d.log.Warn("outbox lease lost", attrs...)
		return "failed"
	}
	return outcome
}

func (d *Dispatcher) handle(ctx context.Context, event Event) (failure string) {
	defer func() {
		if value := recover(); value != nil {
			monitoring.WorkerPanic(ctx)
			failure = fmt.Sprintf("panic:%T", value)
		}
	}()
	handler, ok := d.registry[event.Type]
	if !ok {
		return "unknown_event_type"
	}
	if err := handler.Handle(ctx, event); err != nil {
		return fmt.Sprintf("%T", err)
	}
	return ""
}

func (d *Dispatcher) heartbeat() {
	if d.opts.Heartbeat != nil {
		d.logError(context.Background(), "outbox heartbeat failed", d.opts.Heartbeat())
	}
}

func (d *Dispatcher) reportLag(ctx context.Context) {
	queryCtx, cancel := context.WithTimeout(ctx, dbTimeout)
	defer cancel()
	stats, err := d.store.Stats(queryCtx)
	if err != nil {
		d.logError(ctx, "outbox lag query failed", err)
		return
	}
	d.log.Info("outbox lag", "pending_count", stats.PendingCount,
		"oldest_pending_age_seconds", stats.OldestPendingAgeSeconds, "dead_count", stats.DeadCount)
}

func (d *Dispatcher) purge(ctx context.Context) {
	// The worker health check expires at 30s. Keep reporting liveness while
	// the longer, individually time-bounded privacy queries run.
	done := make(chan struct{})
	go func() {
		defer close(done)
		d.purgePrivacy(ctx)
	}()
	pulse := time.NewTicker(10 * time.Second)
	defer pulse.Stop()
	for {
		select {
		case <-pulse.C:
			d.heartbeat()
		case <-done:
			d.heartbeat()
			d.purgeBatches(ctx, "expired sessions", dbTimeout, d.store.PurgeSessions)
			d.purgeBatches(ctx, "expired user tokens", dbTimeout, d.store.PurgeUserTokens)
			d.purgeBatches(ctx, "processed outbox events", dbTimeout, d.store.PurgeProcessed)
			return
		}
	}
}

func (d *Dispatcher) purgePrivacy(ctx context.Context) {
	// Each attempt commits independently and consumes one slot, even on deferral.
	for range d.opts.BatchSize {
		if ctx.Err() != nil {
			return
		}
		queryCtx, cancel := context.WithTimeout(ctx, privacyTimeout)
		removed, err := d.store.PurgeDueAccount(queryCtx)
		cancel()
		if errors.Is(err, ErrPurgeDeferred) {
			d.log.Error("account purge deferred")
			continue
		}
		if err != nil {
			d.logError(ctx, "account purge failed", err)
			break
		}
		if !removed {
			break
		}
	}
	d.purgeBatches(ctx, "retention", privacyTimeout, d.store.PurgeRetention)
}

func (d *Dispatcher) purgeIdempotency(ctx context.Context) {
	d.purgeBatches(ctx, "expired idempotency records", dbTimeout, d.store.PurgeIdempotency)
}

func (d *Dispatcher) purgeBatches(ctx context.Context, name string, timeout time.Duration, purge func(context.Context, int32) (int64, error)) {
	for ctx.Err() == nil {
		queryCtx, cancel := context.WithTimeout(ctx, timeout)
		count, err := purge(queryCtx, purgeBatch)
		cancel()
		if timeout == dbTimeout {
			d.heartbeat()
		}
		if err != nil {
			d.logError(ctx, name+" purge failed", err)
			return
		}
		if count < purgeBatch {
			return
		}
	}
}

func (d *Dispatcher) logError(ctx context.Context, msg string, err error) {
	if err != nil && ctx.Err() == nil {
		d.log.Error(msg, "error_type", fmt.Sprintf("%T", err))
	}
}
