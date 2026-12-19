package main

import (
	"context"
	cryptorand "crypto/rand"
	"fmt"
	"log/slog"
	"math/big"
	"time"

	"github.com/oscar503sv/amuniva/backend/internal/infra/db"
)

type ledgerBalanceVerifier interface {
	VerifyLedgerBalances(context.Context, time.Duration) (db.LedgerBalanceCounts, error)
}

type ledgerVerifier struct {
	store        ledgerBalanceVerifier
	logger       *slog.Logger
	interval     time.Duration
	timeout      time.Duration
	initialDelay func() time.Duration
}

const ledgerVerifyMaxInitialDelay = 30 * time.Second

func newLedgerVerifier(
	store ledgerBalanceVerifier, logger *slog.Logger, interval, timeout time.Duration,
) *ledgerVerifier {
	return &ledgerVerifier{
		store: store, logger: logger, interval: interval, timeout: timeout,
		initialDelay: func() time.Duration {
			maxDelay := min(interval, ledgerVerifyMaxInitialDelay)
			if maxDelay <= 0 {
				return 0
			}
			return randomDuration(maxDelay)
		},
	}
}

func randomDuration(maxDelay time.Duration) time.Duration {
	if maxDelay <= 0 {
		return 0
	}
	limit := big.NewInt(int64(maxDelay))
	limit.Add(limit, big.NewInt(1))
	n, err := cryptorand.Int(cryptorand.Reader, limit)
	if err != nil {
		return 0
	}
	return time.Duration(n.Int64())
}

func (v *ledgerVerifier) Run(ctx context.Context) {
	if v.interval <= 0 {
		v.logger.Info("ledger balance verification disabled")
		return
	}
	timer := time.NewTimer(v.initialDelay())
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return
	case <-timer.C:
	}
	v.check(ctx)

	ticker := time.NewTicker(v.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			v.check(ctx)
		}
	}
}

func (v *ledgerVerifier) check(ctx context.Context) {
	queryCtx, cancel := context.WithTimeout(ctx, v.timeout)
	defer cancel()
	started := time.Now()
	counts, err := v.store.VerifyLedgerBalances(queryCtx, v.timeout)
	if err != nil {
		if ctx.Err() == nil {
			v.logger.Error("ledger balance verification failed", "error_type", fmt.Sprintf("%T", err))
		}
		return
	}
	attrs := []any{
		"accounts_checked", counts.AccountsChecked,
		"mismatched_accounts", counts.MismatchedAccounts,
		"missing_balance_rows", counts.MissingBalanceRows,
		"duration", time.Since(started),
	}
	if counts.MismatchedAccounts > 0 || counts.MissingBalanceRows > 0 {
		v.logger.Error("ledger balance verification found divergences", attrs...)
		return
	}
	v.logger.Info("ledger balance verification", attrs...)
}
