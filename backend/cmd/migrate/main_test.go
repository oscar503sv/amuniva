package main

import (
	"bytes"
	"strings"
	"testing"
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

func TestRunIDIsUUID(t *testing.T) {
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
	id, _, err := parseRebuildArgs([]string{"--space", first})
	if err != nil || !id.Valid {
		t.Fatalf("generated run id is not a UUID: %v", err)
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
