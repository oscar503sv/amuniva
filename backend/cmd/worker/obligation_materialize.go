package main

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db"
)

type obligationMaterializerStore interface {
	PendingSpaces(context.Context, int32) ([]pgtype.UUID, error)
	MaterializeSpace(context.Context, pgtype.UUID) (db.ObligationMaterializeCounts, error)
}

type obligationMaterializer struct {
	store        obligationMaterializerStore
	logger       *slog.Logger
	interval     time.Duration
	batchSize    int32
	initialDelay func() time.Duration
}

func newObligationMaterializer(store obligationMaterializerStore, logger *slog.Logger, interval time.Duration, batchSize int32) *obligationMaterializer {
	return &obligationMaterializer{
		store: store, logger: logger, interval: interval, batchSize: batchSize,
		initialDelay: func() time.Duration { return randomDuration(min(interval, 30*time.Second)) },
	}
}

func (m *obligationMaterializer) Run(ctx context.Context) {
	if m.interval <= 0 {
		return
	}
	runPeriodic(ctx, m.interval, m.initialDelay(), m.sweep)
}

func (m *obligationMaterializer) sweep(ctx context.Context) {
	started := time.Now()
	spaces, err := m.store.PendingSpaces(ctx, m.batchSize)
	if err != nil {
		if ctx.Err() == nil {
			m.logger.Error("obligation materialization discovery failed",
				"failure_codes", map[string]int{materializationFailureCode(err): 1}, "duration", time.Since(started))
		}
		return
	}
	var counts db.ObligationMaterializeCounts
	var processed, transient, failed int
	failureCodes := make(map[string]int)
	for _, space := range spaces {
		if ctx.Err() != nil {
			return
		}
		result, err := m.store.MaterializeSpace(ctx, space)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			code := materializationFailureCode(err)
			failureCodes[code]++
			switch code {
			case "40P01", "40001", "55P03", "57014", "deadline":
				transient++
			default:
				failed++
			}
			continue
		}
		if result.Obligations > 0 {
			processed++
		}
		counts.Obligations += result.Obligations
		counts.Inserted += result.Inserted
	}
	if ctx.Err() != nil {
		return
	}
	level := slog.LevelInfo
	switch {
	case failed > 0:
		level = slog.LevelError
	case transient > 0:
		level = slog.LevelWarn
	}
	m.logger.Log(ctx, level, "obligation materialization sweep",
		"spaces", processed, "obligations", counts.Obligations, "occurrences_inserted", counts.Inserted,
		"transient_failures", transient, "failures", failed, "failure_codes", failureCodes, "duration", time.Since(started))
}

func materializationFailureCode(err error) string {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && len(pgErr.Code) == 5 {
		for _, char := range pgErr.Code {
			if (char < 'A' || char > 'Z') && (char < '0' || char > '9') {
				return "other"
			}
		}
		return pgErr.Code
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "deadline"
	}
	return "other"
}
