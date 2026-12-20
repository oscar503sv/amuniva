//go:build integration

package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/oscar503sv/amuniva/backend/internal/infra/config"
)

func newInstallmentDiagnosticFixture(t *testing.T, now func() time.Time) budgetFixture {
	t.Helper()
	runtimeConfig, err := pgxpool.ParseConfig(os.Getenv("DB_TEST_RUNTIME_URL"))
	if err != nil {
		t.Fatalf("could not parse runtime database config: %T", err)
	}
	logger := slog.New(slog.NewTextHandler(t.Output(), nil))
	runtimeConfig.ConnConfig.Tracer = installmentDBTrace{logger: logger}
	runtime, err := pgxpool.NewWithConfig(t.Context(), runtimeConfig)
	if err != nil {
		t.Fatalf("could not open runtime database: %T", err)
	}
	t.Cleanup(runtime.Close)
	cfg := config.API{MaxBodyBytes: 1 << 20, AllowedOrigin: budgetOrigin}
	return budgetFixture{t: t, owner: spaceTestPool(t, "DB_TEST_MIGRATE_URL"), runtime: runtime,
		handler: newServerWithMovementClock(cfg, logger, runtime, now).Handler}
}

type installmentDBTrace struct{ logger *slog.Logger }
type installmentQueryName struct{}

func (installmentDBTrace) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	if name, ok := strings.CutPrefix(data.SQL, "-- name: "); ok {
		name, _, _ = strings.Cut(name, " ")
		return context.WithValue(ctx, installmentQueryName{}, name)
	}
	return ctx
}

func (tr installmentDBTrace) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryEndData) {
	if data.Err == nil || errors.Is(data.Err, pgx.ErrNoRows) {
		return
	}
	name, _ := ctx.Value(installmentQueryName{}).(string)
	tr.logError(ctx, "query "+name, data.Err)
}

func (installmentDBTrace) TraceAcquireStart(ctx context.Context, _ *pgxpool.Pool, _ pgxpool.TraceAcquireStartData) context.Context {
	return ctx
}

func (tr installmentDBTrace) TraceAcquireEnd(ctx context.Context, pool *pgxpool.Pool, data pgxpool.TraceAcquireEndData) {
	if data.Err != nil {
		tr.logError(ctx, "acquire connection", data.Err,
			slog.Int("pool_total", int(pool.Stat().TotalConns())),
			slog.Int("pool_max", int(pool.Config().MaxConns)))
	}
}

func (tr installmentDBTrace) logError(ctx context.Context, operation string, err error, attrs ...slog.Attr) {
	// Never include raw errors, SQL arguments or connection strings.
	attrs = append(attrs, slog.String("operation", operation), slog.String("error_type", fmt.Sprintf("%T", err)),
		slog.Bool("deadline_exceeded", errors.Is(err, context.DeadlineExceeded)),
		slog.Bool("canceled", errors.Is(err, context.Canceled)))
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		attrs = append(attrs, slog.String("sqlstate", pgErr.Code))
	}
	tr.logger.LogAttrs(ctx, slog.LevelError, "installment fixture database failure", attrs...)
}
