package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"syscall"
	"time"
	_ "time/tzdata" // Provide IANA zones in the distroless runtime.

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/oscar503sv/amuniva/backend/internal/billing"
	billinghttp "github.com/oscar503sv/amuniva/backend/internal/billing/httpapi"
	"github.com/oscar503sv/amuniva/backend/internal/identity"
	"github.com/oscar503sv/amuniva/backend/internal/identity/httpapi"
	"github.com/oscar503sv/amuniva/backend/internal/infra/config"
	"github.com/oscar503sv/amuniva/backend/internal/infra/httpx"
	"github.com/oscar503sv/amuniva/backend/internal/infra/monitoring"
	"github.com/oscar503sv/amuniva/backend/internal/infra/wompi"
	"github.com/oscar503sv/amuniva/backend/internal/ledger"
	ledgerhttp "github.com/oscar503sv/amuniva/backend/internal/ledger/httpapi"
	"github.com/oscar503sv/amuniva/backend/internal/planning"
	planninghttp "github.com/oscar503sv/amuniva/backend/internal/planning/httpapi"
	"github.com/oscar503sv/amuniva/backend/internal/platform"
	"github.com/oscar503sv/amuniva/backend/internal/sharedexpenses"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
	spaceshttp "github.com/oscar503sv/amuniva/backend/internal/spaces/httpapi"
	"github.com/oscar503sv/amuniva/backend/internal/transactions"
	transactionshttp "github.com/oscar503sv/amuniva/backend/internal/transactions/httpapi"
)

type databasePool interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
	Ping(context.Context) error
	BeginTx(context.Context, pgx.TxOptions) (pgx.Tx, error)
	Close()
}

func main() {
	if len(os.Args) > 1 {
		if len(os.Args) == 2 && os.Args[1] == "healthcheck" {
			if err := checkHealth(os.LookupEnv); err != nil {
				_, _ = fmt.Fprintln(os.Stderr, "healthcheck:", err)
				os.Exit(1)
			}
			return
		}
		os.Exit(1)
	}
	if err := start(); err != nil {
		slog.Error("api stopped", "error", err)
		os.Exit(1)
	}
}

func start() error {
	cfg, err := config.LoadAPI(os.LookupEnv)
	if err != nil {
		return err
	}
	cfg.UnsubscribeKey, err = config.LoadUnsubscribeKey(os.LookupEnv)
	if err != nil {
		return err
	}
	cfg.TOTPKey, err = config.LoadTOTPKey(os.LookupEnv, cfg.UnsubscribeKey)
	if err != nil {
		return err
	}
	logger := slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: cfg.LogLevel}))
	warnIfUntrustedProxyCIDRsMissing(cfg, logger)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()

	ctx, closeMonitoring, err := monitoring.Start(ctx)
	if err != nil {
		return err
	}
	defer closeMonitoring()

	poolConfig, err := pgxpool.ParseConfig(cfg.DatabaseURL)
	if err != nil || poolConfig.ConnConfig.User != "app_runtime" {
		return errors.New("DB_RUNTIME_URL is not a valid connection URL for app_runtime")
	}
	poolConfig.ConnConfig.ConnectTimeout = cfg.DBConnectTimeout

	if err := run(ctx, cfg, logger, func(ctx context.Context) (databasePool, error) {
		return pgxpool.NewWithConfig(ctx, poolConfig)
	}); err != nil {
		return err
	}
	logger.Info("api stopped")
	return nil
}

func warnIfUntrustedProxyCIDRsMissing(cfg config.API, logger *slog.Logger) {
	if len(cfg.TrustedProxyCIDRs) > 0 || listenAddrIsLoopback(cfg.Addr) {
		return
	}
	logger.Warn("api listening on a non-loopback address without API_TRUSTED_PROXY_CIDRS; client rate limits will share the direct peer address")
}

func listenAddrIsLoopback(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	return ip.WithZone("").Unmap().IsLoopback()
}

func run(ctx context.Context, cfg config.API, logger *slog.Logger, openPool func(context.Context) (databasePool, error)) error {
	connectCtx, cancel := context.WithTimeout(ctx, cfg.DBConnectTimeout)
	defer cancel()
	pool, err := openPool(connectCtx)
	if err != nil {
		return errors.New("could not initialize the database pool from DB_RUNTIME_URL")
	}
	defer pool.Close()
	err = pool.Ping(connectCtx)
	if err == nil && cfg.Billing.Enabled {
		var mismatch bool
		err = pool.QueryRow(connectCtx, "SELECT EXISTS(SELECT FROM amuniva.plus_orders WHERE live=$1)", !cfg.Billing.Live).Scan(&mismatch)
		if err == nil && mismatch {
			return errors.New("WOMPI_MODE does not match the billing database")
		}
	}
	cancel()
	if err != nil {
		return errors.New("database connection check failed for DB_RUNTIME_URL")
	}

	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", cfg.Addr)
	if err != nil {
		return errors.New("could not listen on API_LISTEN_ADDR")
	}

	logger.Info("api listening", "addr", listener.Addr().String())

	requestCtx, cancelRequests := context.WithCancel(context.WithoutCancel(ctx))
	defer cancelRequests()
	server := newServer(cfg, logger, pool)
	server.BaseContext = func(net.Listener) context.Context { return requestCtx }
	return serve(ctx, server, listener, cfg.ShutdownTimeout)
}

func newServer(cfg config.API, logger *slog.Logger, pool databasePool) *http.Server {
	return newServerWithMovementClock(cfg, logger, pool, time.Now)
}

func newServerWithMovementClock(cfg config.API, logger *slog.Logger, pool databasePool, now func() time.Time) *http.Server {
	mux := http.NewServeMux()
	registerRoutes(mux, cfg, logger, pool, now)
	return &http.Server{
		Addr: cfg.Addr, Handler: httpx.Handler(mux, logger, cfg.MaxBodyBytes),
		ReadHeaderTimeout: cfg.ReadHeaderTimeout, ReadTimeout: cfg.ReadTimeout,
		WriteTimeout: cfg.WriteTimeout, IdleTimeout: cfg.IdleTimeout,
		MaxHeaderBytes: 32 << 10,
		// net/http errors may contain request data or raw panic values.
		ErrorLog: log.New(io.Discard, "", 0),
	}
}

// registerRoutes is the single place where HTTP routes are mounted. Every route
// must be registered through the httpx.Router received here (no type assertion
// to *http.ServeMux and no route conditioned on config), so contract tests see
// the exact same patterns as the running server.
func registerRoutes(mux httpx.Router, cfg config.API, logger *slog.Logger, pool databasePool, now func() time.Time) {
	mux.HandleFunc("GET /api/v1/ping", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	sessions := identity.NewWithTOTP(pool, cfg.RegisterMinDuration, cfg.TOTPKey)
	policy := spaces.PlanPolicy{Enforced: cfg.PlanLimitsEnforced}
	httpapi.RegisterConsole(mux, sessions, platform.NewWithPlans(pool, policy), logger, cfg.ConsoleOrigin, cfg.TrustedProxyCIDRs)
	rateLimits := httpapi.NewUserRateLimiters(now)
	billinghttp.Register(mux, billing.Service{DB: pool, Provider: wompi.New(cfg.Billing, cfg.AllowedOrigin), Live: cfg.Billing.Live}, cfg.Billing.Enabled, sessions, logger, cfg.AllowedOrigin, rateLimits)
	httpapi.Register(mux, sessions, logger, httpapi.Options{
		OpenRegistration: cfg.OpenRegistration, EmailSupport: cfg.EmailSupport,
		AllowedOrigin: cfg.AllowedOrigin, RegisterGlobalLimit: cfg.RegisterGlobalLimit,
		TrustedProxies: cfg.TrustedProxyCIDRs, RateLimits: rateLimits,
	})
	httpapi.RegisterSecurity(mux, sessions, logger, httpapi.Options{AllowedOrigin: cfg.AllowedOrigin, TrustedProxies: cfg.TrustedProxyCIDRs, RateLimits: rateLimits})
	httpapi.RegisterProfile(mux, sessions, logger, cfg.AllowedOrigin, cfg.Billing.Enabled, rateLimits)
	httpapi.RegisterUnsubscribe(mux, sessions, cfg.UnsubscribeKey, cfg.TrustedProxyCIDRs, logger)
	httpapi.RegisterRecovery(mux, sessions, logger, cfg.AllowedOrigin,
		cfg.PasswordResetGlobalLimit, cfg.EmailVerificationGlobalLimit, cfg.TrustedProxyCIDRs)
	spaceService := spaces.NewWithPlans(pool, policy)
	spaceshttp.Register(mux, spaceService, sessions, logger)
	households := spaces.NewHouseholdsWithPlans(pool, policy)
	spaceshttp.RegisterHouseholds(mux, households, spaceService, sessions, logger, cfg.AllowedOrigin, rateLimits)
	spaceshttp.RegisterInvitations(mux, households, spaceService, sessions, logger, cfg.AllowedOrigin, rateLimits)
	sharedExpenses := sharedexpenses.New(pool, now)
	spaceshttp.RegisterSharedExpenses(mux, sharedExpenses, spaceService, sessions, logger, cfg.AllowedOrigin, rateLimits)
	spaceshttp.RegisterSharedExpenseGifts(mux, sharedExpenses, spaceService, sessions, logger, cfg.AllowedOrigin, rateLimits)
	spaceshttp.RegisterHouseholdReimbursements(mux, sharedExpenses, spaceService, sessions, logger, cfg.AllowedOrigin, rateLimits)
	spaceshttp.RegisterSharedExpenseRules(mux, sharedExpenses, spaceService, sessions, logger, cfg.AllowedOrigin, rateLimits)
	spaceshttp.RegisterSharedExpenseReads(mux, sharedExpenses, spaceService, sessions, logger)
	spaceshttp.RegisterSharedExpenseInbox(mux, sharedExpenses, sessions, logger)
	spaceshttp.RegisterSharedExpenseActivity(mux, sharedExpenses, spaceService, sessions, logger)
	transactionshttp.RegisterCategories(mux, transactions.NewCategories(pool), spaceService, sessions, logger)
	transactionshttp.RegisterMovements(mux, transactions.NewMovements(pool, now), spaceService, sessions, logger, cfg.AllowedOrigin, now, rateLimits)
	planninghttp.Register(mux, planning.New(pool, now), spaceService, sessions, logger, cfg.AllowedOrigin, rateLimits)
	planninghttp.RegisterObligations(mux, planning.NewObligations(pool, now), spaceService, sessions, logger, cfg.AllowedOrigin, now, rateLimits)
	planninghttp.RegisterGoals(mux, planning.NewGoals(pool, now), spaceService, sessions, logger, cfg.AllowedOrigin, rateLimits)
	ledgerhttp.Register(mux, ledger.NewAccountsWithClock(pool, now), spaceService, sessions, logger, cfg.AllowedOrigin, now, rateLimits)
	httpx.RegisterMonitoringAdmission(mux, cfg.TrustedProxyCIDRs, now)
	httpx.RegisterHealth(mux, logger, pool, httpx.HealthOptions{Timeout: cfg.ReadyTimeout})
}

func serve(ctx context.Context, server *http.Server, listener net.Listener, timeout time.Duration) error {
	result := make(chan error, 1)
	go func() { result <- server.Serve(listener) }()
	select {
	case err := <-result:
		if !errors.Is(err, http.ErrServerClosed) {
			return errors.New("HTTP server stopped unexpectedly")
		}
		return nil
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			_ = server.Close()
			return errors.New("HTTP shutdown did not complete within API_SHUTDOWN_TIMEOUT")
		}
		if err := <-result; !errors.Is(err, http.ErrServerClosed) {
			return errors.New("HTTP server stopped unexpectedly")
		}
		return nil
	}
}
