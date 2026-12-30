//go:build integration

package main

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

func TestWorkerStartupRejectsOtherBillingMode(t *testing.T) {
	ctx := t.Context()
	dsn := os.Getenv("DB_TEST_MIGRATE_URL")
	if dsn == "" || os.Getenv("DB_TEST_WORKER_URL") == "" {
		t.Fatal("missing test database configuration")
	}
	owner, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal("test database unavailable")
	}
	defer func() { _ = owner.Close(context.Background()) }()
	// Isolated, anonymized test-mode charge. No outbox events or active buyer.
	var ref string
	err = owner.QueryRow(ctx, `WITH o AS (
 INSERT INTO amuniva.plus_orders(term,amount_minor,live,status,next_check)
 VALUES('MONTH',699,false,'PAID',NULL) RETURNING id
 ) INSERT INTO amuniva.plus_payments(transaction_id,order_id,amount_minor,live,starts_at,ends_at)
 SELECT uuidv7()::text,id,699,false,now(),now()+interval '1 month' FROM o RETURNING order_id::text`).Scan(&ref)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := owner.Exec(context.Background(), `WITH removed AS (DELETE FROM amuniva.plus_payments WHERE order_id=$1) DELETE FROM amuniva.plus_orders WHERE id=$1`, ref); err != nil {
			t.Error(err)
		}
	}()
	values := map[string]string{"DB_WORKER_URL": os.Getenv("DB_TEST_WORKER_URL"), "BILLING_ENABLED": "true", "WOMPI_MODE": "production", "PLAN_LIMITS_ENFORCED": "true", "EMAIL_DRIVER": "log"}
	workerTestEnv(t, values)
	values["WEB_BASE_URL"] = "https://app.example.test"
	// A missing parent stops startup before dispatch even if the check regresses.
	values["WORKER_HEARTBEAT_FILE"] = filepath.Join(t.TempDir(), "missing", "heartbeat")
	for _, k := range []string{"WOMPI_CLIENT_ID_FILE", "WOMPI_SECRET_FILE"} {
		values[k] = filepath.Join(t.TempDir(), "fixture")
		if err := os.WriteFile(values[k], []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for k, v := range values {
		t.Setenv(k, v)
	}
	if err := run(ctx, slog.New(slog.DiscardHandler)); err == nil || !strings.Contains(err.Error(), "WOMPI_MODE incompatible") {
		t.Fatalf("worker did not check payment mode before dispatch: %v", err)
	}
}
