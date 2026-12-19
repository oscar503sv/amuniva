package main

import (
	"bytes"
	"context"
	"log/slog"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/oscar503sv/amuniva/backend/internal/infra/db"
)

type fakeLedgerVerifier struct {
	calls   int
	counts  db.LedgerBalanceCounts
	err     error
	called  chan struct{}
	timeout time.Duration
}

func (f *fakeLedgerVerifier) VerifyLedgerBalances(_ context.Context, timeout time.Duration) (db.LedgerBalanceCounts, error) {
	f.calls++
	f.timeout = timeout
	if f.called != nil {
		select {
		case f.called <- struct{}{}:
		default:
		}
	}
	return f.counts, f.err
}

func TestLedgerVerifierDisabled(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	store := &fakeLedgerVerifier{}
	verifier := newLedgerVerifier(store, logger, 0, time.Second)
	verifier.initialDelay = func() time.Duration { return 0 }
	verifier.Run(t.Context())
	if store.calls != 0 {
		t.Fatalf("disabled verifier called store %d times", store.calls)
	}
	if !strings.Contains(logs.String(), `"msg":"ledger balance verification disabled"`) {
		t.Fatal("disabled verifier did not log its state")
	}
}

func TestWorkerLoopStopsWhenDispatcherReturnsEarly(t *testing.T) {
	verifier := newLedgerVerifier(&fakeLedgerVerifier{}, slog.New(slog.DiscardHandler), time.Hour, time.Second)
	verifier.initialDelay = func() time.Duration { return time.Hour }
	dispatched := make(chan struct{}, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		runWorkerLoop(t.Context(), verifier, func(context.Context) {
			dispatched <- struct{}{}
		})
	}()
	select {
	case <-dispatched:
	case <-time.After(time.Second):
		t.Fatal("dispatcher did not start")
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("worker loop blocked after early dispatcher return")
	}
}

func TestLedgerVerifierLogsCounts(t *testing.T) {
	for _, tc := range []struct {
		name    string
		counts  db.LedgerBalanceCounts
		level   string
		message string
	}{
		{
			name:    "consistent",
			counts:  db.LedgerBalanceCounts{AccountsChecked: 42},
			level:   `"level":"INFO"`,
			message: `"msg":"ledger balance verification"`,
		},
		{
			name:    "divergent",
			counts:  db.LedgerBalanceCounts{AccountsChecked: 42, MismatchedAccounts: 1, MissingBalanceRows: 2},
			level:   `"level":"ERROR"`,
			message: `"msg":"ledger balance verification found divergences"`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var logs bytes.Buffer
			logger := slog.New(slog.NewJSONHandler(&logs, nil))
			store := &fakeLedgerVerifier{counts: tc.counts, called: make(chan struct{}, 1)}
			verifier := newLedgerVerifier(store, logger, time.Hour, time.Second)
			verifier.initialDelay = func() time.Duration { return 0 }
			ctx, cancel := context.WithCancel(t.Context())
			done := make(chan struct{})
			go func() {
				defer close(done)
				verifier.Run(ctx)
			}()
			select {
			case <-store.called:
			case <-time.After(5 * time.Second):
				t.Fatal("verifier did not run the first check")
			}
			cancel()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("verifier did not stop")
			}
			if store.calls != 1 || store.timeout != time.Second {
				t.Fatalf("unexpected calls/timeout: %d/%v", store.calls, store.timeout)
			}
			output := logs.String()
			for _, want := range []string{
				tc.level, tc.message,
				`"accounts_checked":` + strconv.FormatInt(tc.counts.AccountsChecked, 10),
				`"mismatched_accounts":` + strconv.FormatInt(tc.counts.MismatchedAccounts, 10),
				`"missing_balance_rows":` + strconv.FormatInt(tc.counts.MissingBalanceRows, 10),
			} {
				if !strings.Contains(output, want) {
					t.Fatalf("log missing %s: %s", want, output)
				}
			}
			for _, forbidden := range []string{"amount", "minor", "description", "email"} {
				if strings.Contains(strings.ToLower(output), forbidden) {
					t.Fatalf("log contains forbidden field %q: %s", forbidden, output)
				}
			}
		})
	}
}
