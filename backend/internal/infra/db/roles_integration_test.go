//go:build integration

package db_test

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// La suite de integración usa DB_TEST_* por defecto. db:verify selecciona solo
// las pruebas de roles y activa sus conexiones a desarrollo explícitamente.
func TestPostgresRoles(t *testing.T) {
	t.Run("RuntimeLeastPrivilege", testRuntimeRoleIsLeastPrivilege)
	t.Run("MigratorIsOwner", testMigratorActsAsOwnerAndCreatedObjectsAreNotPublic)
	t.Run("ReadonlyCannotWrite", testReadonlyRoleCannotWriteOrCreate)
	t.Run("WorkerLeastPrivilege", testWorkerRoleIsLeastPrivilege)
	t.Run("PublicHasNoAccess", testPublicHasNoAccessByDefault)
}

func connectRoleCheck(t *testing.T, role string) *pgx.Conn {
	t.Helper()
	prefix := "DB_TEST_"
	if os.Getenv("AMUNIVA_VERIFY_DEV") == "1" {
		prefix = "DB_"
	}
	return connect(t, prefix+role+"_URL")
}

func connect(t *testing.T, envVar string) *pgx.Conn {
	t.Helper()
	url := os.Getenv(envVar)
	if url == "" {
		t.Fatalf("falta %s: consulta .env.example", envVar)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) {
			t.Fatalf("conexión con %s: SQLSTATE %s", envVar, pgErr.Code)
		}
		t.Fatalf("conexión con %s: %T", envVar, err)
	}
	t.Cleanup(func() { _ = conn.Close(context.Background()) })
	return conn
}

func scalar[T any](t *testing.T, conn interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, sql string, args ...any) T {
	t.Helper()
	var v T
	if err := conn.QueryRow(t.Context(), sql, args...).Scan(&v); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return v
}

type sqlExecutor interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}

func requireSQLState(t *testing.T, conn sqlExecutor, sql, wantCode string, args ...any) {
	t.Helper()
	_, err := conn.Exec(t.Context(), sql, args...)
	if got := sqlState(err); got != wantCode {
		t.Fatalf("%q: SQLSTATE %q, se esperaba %s (%v)", sql, got, wantCode, err)
	}
}

func sqlState(err error) string {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code
	}
	return ""
}

func requireRollbackSQLState(t *testing.T, conn *pgx.Conn, sql, wantCode string, args ...any) {
	t.Helper()
	tx, err := conn.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(t.Context()) }()
	requireSQLState(t, tx, sql, wantCode, args...)
}

const insufficientPrivilege = "42501"

func testRuntimeRoleIsLeastPrivilege(t *testing.T) {
	conn := connectRoleCheck(t, "RUNTIME")

	if got := scalar[string](t, conn, "select current_user"); got != "app_runtime" {
		t.Fatalf("current_user = %q", got)
	}
	if got := scalar[string](t, conn, "select current_database()"); got != "amuniva" {
		t.Fatalf("current_database = %q", got)
	}
	if scalar[bool](t, conn, "select rolsuper or rolcreaterole or rolcreatedb or rolbypassrls from pg_roles where rolname = current_user") {
		t.Fatal("app_runtime no debe tener atributos de administración")
	}
	if got := scalar[string](t, conn, "show search_path"); got != "amuniva" {
		t.Fatalf("search_path = %q", got)
	}
	if got := scalar[string](t, conn, "show statement_timeout"); got != "5s" {
		t.Fatalf("statement_timeout = %q", got)
	}
	if got := scalar[string](t, conn, "show lock_timeout"); got != "2s" {
		t.Fatalf("lock_timeout = %q", got)
	}
	if got := scalar[string](t, conn, "show idle_in_transaction_session_timeout"); got != "15s" {
		t.Fatalf("idle_in_transaction_session_timeout = %q", got)
	}

	// Nunca puede crear objetos ni en el schema de la aplicación ni en public.
	requireRollbackSQLState(t, conn, "create table amuniva.no_debe_existir (i int)", insufficientPrivilege)
	requireRollbackSQLState(t, conn, "create table public.no_debe_existir (i int)", insufficientPrivilege)
	requireSQLState(t, conn, "select * from pg_authid", insufficientPrivilege)

	// No puede asumir el rol dueño.
	requireRollbackSQLState(t, conn, "set role amuniva_owner", insufficientPrivilege)
}

func testMigratorActsAsOwnerAndCreatedObjectsAreNotPublic(t *testing.T) {
	conn := connectRoleCheck(t, "MIGRATE")
	ctx := context.Background()

	if got := scalar[string](t, conn, "select session_user"); got != "app_migrator" {
		t.Fatalf("session_user = %q", got)
	}
	if got := scalar[string](t, conn, "select current_user"); got != "amuniva_owner" {
		t.Fatalf("current_user = %q (app_migrator debe actuar como amuniva_owner)", got)
	}
	if scalar[bool](t, conn, "select rolsuper from pg_roles where rolname = session_user") {
		t.Fatal("app_migrator no debe ser superusuario")
	}

	// Todo dentro de una transacción que se revierte: no deja objetos.
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, "create table amuniva.prueba_roles (i int)"); err != nil {
		t.Fatalf("el migrador debe poder crear tablas en amuniva: %v", err)
	}
	if _, err := tx.Exec(ctx, "create function amuniva.prueba_fn() returns int language sql as 'select 1'"); err != nil {
		t.Fatalf("el migrador debe poder crear funciones en amuniva: %v", err)
	}
	var publicCan, runtimeCan, runtimeTable, runtimeCreate, tableOwner bool
	err = tx.QueryRow(ctx, `select
		has_function_privilege('public', 'amuniva.prueba_fn()', 'execute'),
		has_function_privilege('app_runtime', 'amuniva.prueba_fn()', 'execute'),
		has_table_privilege('app_runtime', 'amuniva.prueba_roles', 'select'),
		has_schema_privilege('app_runtime', 'amuniva', 'create'),
		(select tableowner = 'amuniva_owner' from pg_tables where schemaname = 'amuniva' and tablename = 'prueba_roles')`).
		Scan(&publicCan, &runtimeCan, &runtimeTable, &runtimeCreate, &tableOwner)
	if err != nil {
		t.Fatal(err)
	}
	if publicCan || runtimeCan {
		t.Fatalf("una función nueva no debe ser ejecutable por PUBLIC (%v) ni por app_runtime (%v) sin grant explícito", publicCan, runtimeCan)
	}
	if runtimeTable || runtimeCreate {
		t.Fatalf("app_runtime no debe tener acceso implícito a tablas nuevas (%v) ni CREATE en el schema (%v)", runtimeTable, runtimeCreate)
	}
	if !tableOwner {
		t.Fatal("los objetos del migrador deben pertenecer a amuniva_owner")
	}
}

func testReadonlyRoleCannotWriteOrCreate(t *testing.T) {
	conn := connectRoleCheck(t, "READONLY")

	if got := scalar[string](t, conn, "select current_user"); got != "app_readonly" {
		t.Fatalf("current_user = %q", got)
	}
	_ = scalar[int64](t, conn, "select count(*) from amuniva.spaces")
	for _, change := range []string{
		"insert into amuniva.spaces (kind, currency_code, name) values ('HOUSEHOLD', 'USD', 'Prueba')",
		"update amuniva.spaces set name = 'Prueba' where false",
		"delete from amuniva.spaces where false",
	} {
		requireRollbackSQLState(t, conn, change, insufficientPrivilege)
	}
	requireRollbackSQLState(t, conn, "create table amuniva.no_debe_existir (i int)", insufficientPrivilege)
	requireRollbackSQLState(t, conn, "set role amuniva_owner", insufficientPrivilege)
	if scalar[bool](t, conn, "select rolsuper or rolcreaterole or rolcreatedb or rolbypassrls from pg_roles where rolname = current_user") {
		t.Fatal("app_readonly no debe tener atributos de administración")
	}
}

func testPublicHasNoAccessByDefault(t *testing.T) {
	conn := connectRoleCheck(t, "RUNTIME")

	var dbConnect, dbPostgresConnect, publicSchemaUsage, publicSchemaCreate, appSchemaUsage bool
	err := conn.QueryRow(context.Background(), `select
		has_database_privilege('public', 'amuniva', 'connect'),
		has_database_privilege('public', 'postgres', 'connect'),
		has_schema_privilege('public', 'public', 'usage'),
		has_schema_privilege('public', 'public', 'create'),
		has_schema_privilege('public', 'amuniva', 'usage')`).
		Scan(&dbConnect, &dbPostgresConnect, &publicSchemaUsage, &publicSchemaCreate, &appSchemaUsage)
	if err != nil {
		t.Fatal(err)
	}
	if dbConnect || dbPostgresConnect || publicSchemaUsage || publicSchemaCreate || appSchemaUsage {
		t.Fatalf("PUBLIC no debe tener privilegios: connect amuniva=%v connect postgres=%v usage public=%v create public=%v usage amuniva=%v",
			dbConnect, dbPostgresConnect, publicSchemaUsage, publicSchemaCreate, appSchemaUsage)
	}
}

func testWorkerRoleIsLeastPrivilege(t *testing.T) {
	conn := connectRoleCheck(t, "WORKER")
	if got := scalar[string](t, conn, "SELECT current_user"); got != "app_worker" {
		t.Fatalf("current_user = %q", got)
	}
	if scalar[bool](t, conn, `SELECT rolsuper OR rolcreaterole OR rolcreatedb OR rolbypassrls OR rolreplication
		FROM pg_roles WHERE rolname = current_user`) {
		t.Fatal("app_worker no debe tener atributos de administración")
	}
	for query, want := range map[string]string{
		"SHOW search_path": "amuniva", "SHOW statement_timeout": "5s",
		"SHOW lock_timeout": "2s", "SHOW idle_in_transaction_session_timeout": "15s",
	} {
		if got := scalar[string](t, conn, query); got != want {
			t.Errorf("%s = %q, se esperaba %q", query, got, want)
		}
	}
	for _, query := range []string{
		"SET ROLE amuniva_owner",
		"SET ROLE app_runtime",
		"CREATE TABLE amuniva.no_debe_existir (i int)",
		"SELECT * FROM amuniva.users",
		"SELECT * FROM amuniva.financial_accounts",
		"SELECT * FROM amuniva.journal_entries",
		"SELECT * FROM amuniva.financial_transactions",
		"SELECT * FROM amuniva.transaction_categories",
		"SELECT * FROM amuniva.idempotency_records",
		"SELECT * FROM amuniva.outbox_events",
		"UPDATE amuniva.outbox_events SET attempts = 0 WHERE false",
		"SELECT amuniva.record_financial_transaction(NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL)",
	} {
		requireRollbackSQLState(t, conn, query, insufficientPrivilege)
	}
	if got := scalar[int64](t, conn, "SELECT count(*) FROM amuniva.claim_outbox_events(0)"); got != 0 {
		t.Fatalf("lote vacío: %d", got)
	}
}
