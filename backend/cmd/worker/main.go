package main

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/oscar503sv/amuniva/backend/internal/billing"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db"
	"github.com/oscar503sv/amuniva/backend/internal/infra/email"
	"github.com/oscar503sv/amuniva/backend/internal/infra/email/resend"
	"github.com/oscar503sv/amuniva/backend/internal/infra/monitoring"
	"github.com/oscar503sv/amuniva/backend/internal/infra/outbox"
	"github.com/oscar503sv/amuniva/backend/internal/infra/wompi"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	var err error
	switch {
	case len(os.Args) == 1:
		ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
		err = run(ctx, logger)
		stop()
	case len(os.Args) == 2 && os.Args[1] == "healthcheck":
		err = checkHealth(os.LookupEnv, time.Now())
	default:
		err = errors.New("invalid worker command")
	}
	if err != nil {
		logger.Error("worker stopped", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, logger *slog.Logger) error {
	cfg, err := loadConfig(os.LookupEnv)
	if err != nil {
		return err
	}
	var sender email.Sender = email.LogSender{Logger: logger}
	switch cfg.email.Driver {
	case "resend":
		sender, err = resend.New(cfg.email.From, cfg.email.APIKey)
		if err != nil {
			return err
		}
	case "smtp":
		sender, err = email.NewSMTPSender(cfg.email.SMTPAddr, cfg.email.From, logger)
		if err != nil {
			return err
		}
	}
	logger.Info("email driver configured", "driver", cfg.email.Driver)

	ctx, closeMonitoring, err := monitoring.Start(ctx)
	if err != nil {
		return err
	}
	defer closeMonitoring()

	poolConfig, err := pgxpool.ParseConfig(cfg.databaseURL)
	if err != nil || poolConfig.ConnConfig.User != "app_worker" {
		return errors.New("DB_WORKER_URL is not a valid connection URL for app_worker")
	}
	poolConfig.ConnConfig.ConnectTimeout = 5 * time.Second
	poolConfig.MaxConns = cfg.options.Concurrency + 2
	connectCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	pool, err := pgxpool.NewWithConfig(connectCtx, poolConfig)
	if err != nil {
		return errors.New("could not initialize the database pool from DB_WORKER_URL")
	}
	defer pool.Close()
	if err := pool.Ping(connectCtx); err != nil {
		return errors.New("database connection check failed for DB_WORKER_URL")
	}
	if cfg.billing.Enabled {
		if err = billing.CheckMode(connectCtx, pool, cfg.billing.Live); err != nil {
			return err
		}
	}
	cancel()

	if err := os.WriteFile(cfg.heartbeatFile, nil, 0600); err != nil {
		return errors.New("could not initialize WORKER_HEARTBEAT_FILE")
	}
	cfg.options.Heartbeat = func() error {
		now := time.Now()
		return os.Chtimes(cfg.heartbeatFile, now, now)
	}
	logger.Info("worker started", "shutdown_timeout", cfg.options.ShutdownTimeout.String())
	store := db.NewOutboxStore(pool)
	verifier := newLedgerVerifier(db.NewLedgerBalanceStore(pool), logger, cfg.ledgerVerifyInterval, 15*time.Second)
	materializer := newObligationMaterializer(db.NewObligationMaterializerStore(pool), logger,
		cfg.obligationMaterializeInterval, cfg.obligationMaterializeBatchSize)
	registry := buildRegistry(store, sender, cfg, logger)
	tasks := []func(context.Context){materializer.Run}
	worker := billing.Worker{Paused: !cfg.billing.Enabled, Service: billing.Service{DB: pool, Provider: wompi.New(cfg.billing, cfg.webBaseURL), Live: cfg.billing.Live}, Sender: sender, Footer: cfg.footer, Origin: cfg.webBaseURL, Local: cfg.allowLocalHTTP}
	for _, kind := range []string{"plus.verify", "plus.receipt", "plus.week", "plus.day", "plus.expiry"} {
		registry[kind] = worker
	}
	if cfg.billing.Enabled {
		tasks = append(tasks, func(ctx context.Context) { worker.Run(ctx, logger) })
	}
	runWorkerLoop(ctx, verifier, func(runCtx context.Context) {
		outbox.New(store, registry, logger, cfg.options).Run(runCtx)
	}, tasks...)
	logger.Info("worker stopped")
	return nil
}

// runWorkerLoop cancels background work as soon as the dispatcher returns so
// the process can exit like before, even after an early lease-deadline return.
func runWorkerLoop(ctx context.Context, verifier *ledgerVerifier, dispatch func(context.Context), tasks ...func(context.Context)) {
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	var background sync.WaitGroup
	for _, task := range append(tasks, verifier.Run) {
		background.Go(func() { task(runCtx) })
	}
	dispatch(runCtx)
	cancel()
	background.Wait()
}
