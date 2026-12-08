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

// Estas pruebas requieren un PostgreSQL inicializado con infrastructure/docker/postgres/init
// y las variables DB_RUNTIME_URL y DB_MIGRATE_URL (ver .env.example). Se ejecutan con
// `task test:db`; sin variables fallan, no se omiten, para no dar un falso verde.

func connect(t *testing.T, envVar string) *pgx.Conn {
	t.Helper()
	url := os.Getenv(envVar)
	if url == "" {
		t.Fatalf("falta %s: ejecuta `task env:init` y `task db:start`", envVar)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatalf("conexión con %s: %v", envVar, err)
	}
	t.Cleanup(func() { _ = conn.Close(context.Background()) })
	return conn
}

func scalar[T any](t *testing.T, conn *pgx.Conn, sql string) T {
	t.Helper()
	var v T
	if err := conn.QueryRow(context.Background(), sql).Scan(&v); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return v
}

func requireSQLState(t *testing.T, conn *pgx.Conn, sql, wantCode string) {
	t.Helper()
	_, err := conn.Exec(context.Background(), sql)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		t.Fatalf("%q: se esperaba error SQLSTATE %s, se obtuvo %v", sql, wantCode, err)
	}
	if pgErr.Code != wantCode {
		t.Fatalf("%q: SQLSTATE %s, se esperaba %s (%s)", sql, pgErr.Code, wantCode, pgErr.Message)
	}
}

const insufficientPrivilege = "42501"

func TestRuntimeRoleIsLeastPrivilege(t *testing.T) {
	conn := connect(t, "DB_RUNTIME_URL")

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
	requireSQLState(t, conn, "create table amuniva.no_debe_existir (i int)", insufficientPrivilege)
	requireSQLState(t, conn, "create table public.no_debe_existir (i int)", insufficientPrivilege)
	requireSQLState(t, conn, "select * from pg_authid", insufficientPrivilege)

	// No puede asumir el rol dueño.
	requireSQLState(t, conn, "set role amuniva_owner", insufficientPrivilege)
}

func TestMigratorActsAsOwnerAndCreatedObjectsAreNotPublic(t *testing.T) {
	conn := connect(t, "DB_MIGRATE_URL")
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

func TestReadonlyRoleCannotWriteOrCreate(t *testing.T) {
	url := os.Getenv("DB_READONLY_URL")
	if url == "" {
		t.Fatal("falta DB_READONLY_URL: ejecuta `task env:init` y `task db:start`")
	}
	conn := connect(t, "DB_READONLY_URL")

	if got := scalar[string](t, conn, "select current_user"); got != "app_readonly" {
		t.Fatalf("current_user = %q", got)
	}
	requireSQLState(t, conn, "create table amuniva.no_debe_existir (i int)", insufficientPrivilege)
	requireSQLState(t, conn, "set role amuniva_owner", insufficientPrivilege)
	if scalar[bool](t, conn, "select rolsuper or rolcreaterole or rolcreatedb or rolbypassrls from pg_roles where rolname = current_user") {
		t.Fatal("app_readonly no debe tener atributos de administración")
	}
}

func TestPublicHasNoAccessByDefault(t *testing.T) {
	conn := connect(t, "DB_RUNTIME_URL")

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
