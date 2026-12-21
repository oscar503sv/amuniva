package main

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db"
)

func TestParseRebuildArgs(t *testing.T) {
	id, dryRun, err := parseRebuildArgs([]string{"--space", "01900000-0000-7000-8000-000000000001", "--dry-run"})
	if err != nil || !id.Valid || id.String() != "01900000-0000-7000-8000-000000000001" || !dryRun {
		t.Fatalf("unexpected parsed args: %v %v %v", id, dryRun, err)
	}
	id, dryRun, err = parseRebuildArgs(nil)
	if err != nil || id.Valid || dryRun {
		t.Fatalf("unexpected empty args: %v %v %v", id, dryRun, err)
	}
	for _, args := range [][]string{
		{"--space", "not-a-uuid"},
		{"--unknown"},
		{"extra"},
	} {
		if _, _, err := parseRebuildArgs(args); err == nil {
			t.Fatalf("expected error for args %v", args)
		}
	}
}

func TestRunIDIsUUIDv7(t *testing.T) {
	first, err := newRunID()
	if err != nil {
		t.Fatal(err)
	}
	second, err := newRunID()
	if err != nil {
		t.Fatal(err)
	}
	if first == second || len(first) != 36 {
		t.Fatalf("unexpected run ids: %q %q", first, second)
	}
	if first[14] != '7' || !strings.ContainsRune("89ab", rune(first[19])) {
		t.Fatalf("run id is not UUIDv7: %q", first)
	}
	id, _, err := parseRebuildArgs([]string{"--space", first})
	if err != nil || !id.Valid {
		t.Fatalf("generated run id is not a UUID: %v", err)
	}
}

func TestRunRebuildSpacesStopsAndReportsFailure(t *testing.T) {
	var ids [3]pgtype.UUID
	for index := range ids {
		if err := ids[index].Scan("01900000-0000-7000-8000-00000000000" + string(rune('1'+index))); err != nil {
			t.Fatal(err)
		}
	}
	const runID = "01900000-0000-7000-8000-0000000000aa"
	var out bytes.Buffer
	calls := 0
	err := runRebuildSpaces(t.Context(), &out, ids[:], true, runID, time.Second,
		func(ctx context.Context, _ pgtype.UUID, dry bool, run string) (db.LedgerRebuildCounts, error) {
			calls++
			if _, ok := ctx.Deadline(); !ok {
				t.Fatal("missing per-space timeout deadline")
			}
			if !dry || run != runID {
				t.Fatalf("unexpected dry/run: %v/%q", dry, run)
			}
			if calls == 1 {
				return db.LedgerRebuildCounts{SpacesProcessed: 1, AccountsChecked: 2}, nil
			}
			return db.LedgerRebuildCounts{}, &db.LedgerRebuildTransientError{SQLState: "55P03"}
		})
	if err == nil || !strings.Contains(err.Error(), "space 2/3") ||
		!strings.Contains(err.Error(), "1 processed") || !strings.Contains(err.Error(), "55P03") {
		t.Fatalf("unexpected error: %v", err)
	}
	if calls != 2 {
		t.Fatalf("expected stop after failed space, got %d calls", calls)
	}
	var result rebuildOutput
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatalf("invalid partial output %q: %v", out.String(), err)
	}
	if result.RunID != runID || result.SpacesProcessed != 1 || result.AccountsChecked != 2 ||
		result.FailedSpaceIndex != 2 || result.SQLState != "55P03" || !result.DryRun {
		t.Fatalf("unexpected partial output: %+v", result)
	}
}

func lookupMap(values map[string]string) lookupEnv {
	return func(key string) (string, bool) {
		value, ok := values[key]
		return value, ok
	}
}

func TestRunOpsRejectsInvalidCommand(t *testing.T) {
	for _, args := range [][]string{nil, {"unknown"}, {"ledger-verify", "extra"}, {"ledger-rebuild", "--bad"}} {
		if err := runOps(args, lookupMap(map[string]string{}), &bytes.Buffer{}); err == nil {
			t.Fatalf("expected error for args %v", args)
		}
	}
}

func TestRunOpsRequiresPasswordFile(t *testing.T) {
	var out bytes.Buffer
	err := runOps([]string{"ledger-verify"}, lookupMap(map[string]string{
		"DB_MIGRATE_URL": "postgres://app_migrator@127.0.0.1:5432/amuniva",
	}), &out)
	if err == nil || !strings.Contains(err.Error(), "DB_MIGRATE_PASSWORD_FILE") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestConsoleRecoveryInput(t *testing.T) {
	const owner = "01900000-0000-7000-8000-000000000001"
	const successor = "01900000-0000-7000-8000-000000000002"
	noDB := func(string) (string, bool) {
		t.Fatal("unexpected database access")
		return "", false
	}
	if runOps([]string{"console-recover", owner, successor}, noDB, &bytes.Buffer{}) == nil {
		t.Fatal("accepted command line identifiers")
	}
	for _, input := range []string{"", owner, owner + "\n" + owner, owner + "\ninvalid", owner + "\n" + successor + "\nextra", "00000000-0000-0000-0000-000000000000\n" + successor} {
		if err := recoverConsole(noDB, strings.NewReader(input)); err == nil {
			t.Fatal("accepted invalid input")
		}
	}
}
