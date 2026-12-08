//go:build integration

package db_test

import (
	"slices"
	"testing"
)

type grant struct {
	grantee   string
	table     string
	column    string
	privilege string
	grantable bool
}

// DBT-002: compara los grants de tabla y los grants adicionales por columna.
func TestSchemaGrants(t *testing.T) {
	conn := connect(t, "DB_TEST_MIGRATE_URL")
	want := make(map[grant]bool)
	for _, table := range []string{
		"currencies", "users", "user_credentials", "user_sessions", "user_tokens",
		"mfa_totp_factors", "mfa_recovery_codes", "auth_events", "spaces", "households",
		"space_memberships", "space_membership_events", "household_invitations",
	} {
		want[grant{grantee: "app_runtime", table: table, privilege: "SELECT"}] = true
		if table != "currencies" {
			want[grant{grantee: "app_runtime", table: table, privilege: "INSERT"}] = true
		}
	}
	for _, table := range []string{"ledger_accounts", "financial_accounts", "credit_card_details"} {
		want[grant{grantee: "app_runtime", table: table, privilege: "SELECT"}] = true
		want[grant{grantee: "app_runtime", table: table, privilege: "INSERT"}] = true
	}
	for _, table := range []string{"journal_entries", "journal_postings", "ledger_account_balances"} {
		want[grant{grantee: "app_runtime", table: table, privilege: "SELECT"}] = true
	}
	for _, table := range []string{"currencies", "spaces", "households", "space_memberships", "space_membership_events"} {
		want[grant{grantee: "app_readonly", table: table, privilege: "SELECT"}] = true
	}
	for _, table := range []string{"user_sessions", "user_tokens", "mfa_recovery_codes"} {
		want[grant{grantee: "app_runtime", table: table, privilege: "DELETE"}] = true
	}
	for table, columns := range map[string][]string{
		"users":                 {"email", "email_verified_at", "preferred_locale", "time_zone", "status", "updated_at"},
		"user_credentials":      {"password_hash", "updated_at"},
		"user_sessions":         {"last_seen_at", "idle_expires_at", "mfa_verified_at", "revoked_at"},
		"user_tokens":           {"consumed_at"},
		"mfa_totp_factors":      {"confirmed_at", "last_used_step", "disabled_at"},
		"mfa_recovery_codes":    {"used_at"},
		"spaces":                {"name", "updated_at"},
		"space_memberships":     {"role", "status", "left_at", "updated_at"},
		"household_invitations": {"status", "responded_at", "updated_at"},
		"ledger_accounts":       {"name", "status"},
		"financial_accounts":    {"name", "status", "include_in_overview", "updated_at"},
		"credit_card_details":   {"credit_limit_minor", "statement_day", "due_day"},
	} {
		for _, column := range columns {
			want[grant{grantee: "app_runtime", table: table, column: column, privilege: "UPDATE"}] = true
		}
	}

	rows, err := conn.Query(t.Context(), `
		WITH table_grants AS (
		    SELECT grantee, table_name, privilege_type, is_grantable
		    FROM information_schema.role_table_grants
		    WHERE table_schema = 'amuniva' AND grantee IN ('app_runtime', 'app_readonly')
		    UNION ALL
		    SELECT grantee, table_name, privilege_type, is_grantable
		    FROM information_schema.table_privileges
		    WHERE table_schema = 'amuniva' AND grantee = 'PUBLIC'
		)
		SELECT grantee, table_name, '' AS column_name, privilege_type, is_grantable = 'YES'
		FROM table_grants
		UNION ALL
		SELECT c.grantee, c.table_name, c.column_name, c.privilege_type, c.is_grantable = 'YES'
		FROM information_schema.column_privileges AS c
		WHERE c.table_schema = 'amuniva' AND c.grantee IN ('app_runtime', 'app_readonly', 'PUBLIC')
		  AND NOT EXISTS (
		      SELECT 1 FROM table_grants AS g
		      WHERE g.grantee = c.grantee AND g.table_name = c.table_name AND g.privilege_type = c.privilege_type
		        AND (g.is_grantable = 'YES' OR c.is_grantable = 'NO')
		  )`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var got grant
		if err := rows.Scan(&got.grantee, &got.table, &got.column, &got.privilege, &got.grantable); err != nil {
			t.Fatal(err)
		}
		if !want[got] {
			t.Errorf("grant inesperado: %+v", got)
		}
		delete(want, got)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	for missing := range want {
		t.Errorf("falta grant: %+v", missing)
	}

	readonly := connect(t, "DB_TEST_READONLY_URL")
	for _, table := range []string{
		"users", "user_credentials", "user_sessions", "user_tokens", "mfa_totp_factors",
		"mfa_recovery_codes", "auth_events", "household_invitations",
		"ledger_accounts", "financial_accounts", "credit_card_details",
		"journal_entries", "journal_postings", "ledger_account_balances",
	} {
		if scalar[bool](t, readonly, "SELECT has_any_column_privilege(current_user, $1, 'SELECT')", "amuniva."+table) {
			t.Errorf("app_readonly tiene SELECT en %s", table)
		}
	}
}

func TestSchemaRoutineAndSequenceGrants(t *testing.T) {
	conn := connect(t, "DB_TEST_MIGRATE_URL")
	routines := scalar[[]string](t, conn, `
		SELECT array_agg(p.proname::text ORDER BY p.proname)
		FROM pg_proc AS p JOIN pg_namespace AS n ON n.oid = p.pronamespace
		WHERE n.nspname = 'amuniva'`)
	if !slices.Equal(routines, []string{
		"assert_journal_balance", "initialize_ledger_account_balance", "mark_open_journal_entry",
		"post_journal_entry", "prevent_event_mutation", "prevent_finalized_timestamp_mutation",
		"prevent_immutable_columns", "prevent_late_journal_posting", "reverse_journal_entry", "write_journal_entry",
	}) {
		t.Fatalf("funciones de amuniva: %v", routines)
	}

	for _, routine := range routines {
		runtimeExecutable := routine == "post_journal_entry" || routine == "reverse_journal_entry"
		securityDefiner := runtimeExecutable || routine == "initialize_ledger_account_balance"
		if !scalar[bool](t, conn, `
			SELECT p.proowner = 'amuniva_owner'::regrole
			    AND p.prosecdef = $2
			    AND p.proconfig = ARRAY['search_path=pg_catalog, pg_temp']
			    AND has_function_privilege('app_runtime', p.oid, 'EXECUTE') = $3
			    AND NOT has_function_privilege('app_readonly', p.oid, 'EXECUTE')
			    AND NOT has_function_privilege('public', p.oid, 'EXECUTE')
			    AND NOT has_function_privilege('app_runtime', p.oid, 'EXECUTE WITH GRANT OPTION')
			FROM pg_proc AS p JOIN pg_namespace AS n ON n.oid = p.pronamespace
			WHERE n.nspname = 'amuniva' AND p.proname = $1`, routine, securityDefiner, runtimeExecutable) {
			t.Errorf("propietario, seguridad, search_path o grants incorrectos: %s", routine)
		}
	}

	for _, role := range []string{"public", "app_runtime", "app_readonly"} {
		if got := scalar[int64](t, conn, `
			SELECT count(*)
			FROM pg_sequence AS seq
			JOIN pg_class AS c ON c.oid = seq.seqrelid
			JOIN pg_namespace AS n ON n.oid = c.relnamespace
			WHERE n.nspname = 'amuniva' AND has_sequence_privilege($1, seq.seqrelid, 'USAGE, SELECT, UPDATE')`, role); got != 0 {
			t.Errorf("%s tiene privilegios en %d secuencias", role, got)
		}
	}
}

func TestRuntimeCannotWriteJournalOrBalances(t *testing.T) {
	runtime := connect(t, "DB_TEST_RUNTIME_URL")
	for _, statement := range []string{
		"INSERT INTO amuniva.journal_entries DEFAULT VALUES",
		"UPDATE amuniva.journal_entries SET kind = 'OPENING' WHERE false",
		"DELETE FROM amuniva.journal_entries WHERE false",
		"INSERT INTO amuniva.journal_postings DEFAULT VALUES",
		"UPDATE amuniva.journal_postings SET debit_minor = 1 WHERE false",
		"DELETE FROM amuniva.journal_postings WHERE false",
		"INSERT INTO amuniva.ledger_account_balances DEFAULT VALUES",
		"UPDATE amuniva.ledger_account_balances SET debit_total_minor = 1 WHERE false",
		"DELETE FROM amuniva.ledger_account_balances WHERE false",
	} {
		requireRollbackSQLState(t, runtime, statement, insufficientPrivilege)
	}
}
