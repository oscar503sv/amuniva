//go:build integration

package db_test

import (
	"slices"
	"testing"

	"github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"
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
	for _, table := range []string{"console_roles", "console_challenges", "console_events", "space_plans", "plus_periods", "plus_effective", "plus_review_counts"} {
		want[grant{grantee: "app_runtime", table: table, privilege: "SELECT"}] = true
	}
	want[grant{grantee: "app_readonly", table: "plus_review_counts", privilege: "SELECT"}] = true
	want[grant{grantee: "app_runtime", table: "console_challenges", privilege: "DELETE"}] = true
	want[grant{grantee: "app_runtime", table: "mfa_recovery_notices", privilege: "INSERT"}] = true
	want[grant{grantee: "app_runtime", table: "mfa_login_challenges", privilege: "SELECT"}] = true
	want[grant{grantee: "app_runtime", table: "email_changes", privilege: "SELECT"}] = true
	want[grant{grantee: "app_runtime", table: "email_changes", privilege: "DELETE"}] = true
	want[grant{grantee: "app_runtime", table: "email_change_notices", privilege: "INSERT"}] = true
	for _, table := range []string{
		"currencies", "user_credentials", "user_sessions", "user_tokens",
		"mfa_totp_factors", "mfa_recovery_codes", "auth_events", "audit_events", "spaces", "households",
		"space_memberships", "space_membership_events", "household_invitations", "loan_details",
		"receivable_details", "goal_use_responses",
	} {
		want[grant{grantee: "app_runtime", table: table, privilege: "SELECT"}] = true
		if table != "currencies" && table != "audit_events" && table != "household_invitations" {
			want[grant{grantee: "app_runtime", table: table, privilege: "INSERT"}] = true
		}
	}
	for _, table := range []string{"ledger_accounts", "financial_accounts"} {
		want[grant{grantee: "app_runtime", table: table, privilege: "SELECT"}] = true
		want[grant{grantee: "app_runtime", table: table, privilege: "INSERT"}] = true
	}
	for _, column := range []string{"financial_account_id", "account_kind", "credit_limit_minor", "statement_day", "due_day", "card_color"} {
		for _, privilege := range []string{"SELECT", "INSERT"} {
			want[grant{grantee: "app_runtime", table: "credit_card_details", column: column, privilege: privilege}] = true
		}
	}
	for _, table := range []string{"legal_acceptances", "household_budgets", "household_categories", "household_budget_allocations", "household_expense_categories", "journal_entries", "journal_postings", "ledger_account_balances", "financial_transactions", "idempotency_records", "transaction_categories", "auth_login_throttles", "loan_payment_details", "receivable_collection_details", "card_installment_plans", "shared_expenses", "shared_expense_replacements", "shared_expense_allocations", "shared_expense_payments", "shared_expense_admin_reversals", "shared_expense_adjustments", "household_split_rule_weights", "goal_earmarks", "household_goal_uses", "household_goal_lots"} {
		want[grant{grantee: "app_runtime", table: table, privilege: "SELECT"}] = true
	}
	for _, table := range []string{"currencies", "spaces", "households", "space_memberships", "space_membership_events"} {
		want[grant{grantee: "app_readonly", table: table, privilege: "SELECT"}] = true
	}
	for _, table := range []string{"user_sessions", "user_tokens", "mfa_login_challenges", "mfa_totp_factors", "mfa_recovery_codes", "event_budgets", "event_budget_movements", "household_event_budgets", "household_event_expenses", "budgets", "budget_allocations", "household_budgets", "household_budget_allocations", "household_expense_categories", "obligation_occurrences"} {
		want[grant{grantee: "app_runtime", table: table, privilege: "DELETE"}] = true
	}
	for table, columns := range map[string][]string{
		"beta_invitations":         {"email", "locale"},
		"users":                    {"id", "email", "email_verified_at", "preferred_locale", "time_zone", "status", "created_at", "updated_at", "display_name", "reminders_enabled"},
		"console_challenges":       {"user_id", "token_hash", "pending_secret"},
		"console_tickets":          {"subject", "priority", "user_id", "household_id"},
		"plus_orders":              {"buyer", "term", "amount_minor", "live"},
		"plan_grants":              {"space_id", "version", "granted_by", "expires_at"},
		"console_ticket_history":   {"ticket_id", "actor_id", "action", "status", "assignee_id", "note"},
		"console_events":           {"actor_id", "target_id", "action", "success", "reason"},
		"mfa_login_challenges":     {"user_id", "token_hash"},
		"email_changes":            {"event_id", "user_id", "new_email"},
		"legal_acceptances":        {"user_id", "text_version", "source"},
		"marketing_consent_events": {"user_id", "granted", "source", "text_version"},
		"budgets":                  {"space_id", "currency_code", "period", "total_limit"},
		"obligation_occurrences":   {"obligation_id", "space_id", "currency_code", "due_date", "expected_minor"},
		"obligations":              {"space_id", "currency_code", "name", "category_id", "suggested_account_id", "loan_account_id", "card_account_id", "expected_minor", "frequency", "frequency_interval", "day_of_month", "day_of_week", "month_of_year", "start_date", "end_date", "status", "reminder_days", "reminder_enabled"},
		"household_event_budgets":  {"space_id", "currency_code", "name", "start_date", "end_date", "target_minor"},
		"event_budgets":            {"space_id", "currency_code", "name", "start_date", "end_date", "target_minor"},
		"household_event_expenses": {"space_id", "budget_id", "expense_id"},
		"event_budget_movements":   {"space_id", "budget_id", "transaction_id"},
		"budget_allocations":       {"budget_id", "space_id", "category_id", "amount"},
		"auth_login_throttles":     {"user_id", "failed_attempts", "lock_level", "locked_until"},
		"transaction_categories":   {"space_id", "kind", "name"},
		"outbox_events":            {"event_type", "aggregate_type", "aggregate_public_id", "payload"},
		"goals":                    {"space_id", "name", "target_minor", "target_date", "note", "space_kind", "creator_id"},
		"household_goal_lots":      {"goal_id", "space_id", "user_id", "personal_id", "account_id", "amount_minor", "contribution_date"},
		"household_goal_uses":      {"expense_id", "lot_id", "space_id", "user_id", "amount_minor", "state"},
		"goal_contributions":       {"goal_id", "space_id", "kind", "amount_minor", "contribution_date", "note", "financial_account_id"},
		"idempotency_records":      {"actor_user_id", "operation", "idempotency_key", "request_hash"},
		"household_invitations":    {"household_space_id", "email", "invited_by_user_id", "expires_at"},
		"audit_events":             {"actor_user_id", "action", "resource_type", "resource_id", "space_id", "request_id", "related_transaction_public_id"},

		"household_budgets":            {"space_id", "period", "total_limit"},
		"household_categories":         {"space_id", "code"},
		"household_budget_allocations": {"budget_id", "space_id", "category_id", "amount"},
		"household_expense_categories": {"expense_id", "space_id", "category_id"},
	} {
		for _, column := range columns {
			want[grant{grantee: "app_runtime", table: table, column: column, privilege: "INSERT"}] = true
		}
	}
	for _, column := range []string{"event_id", "event_type", "aggregate_type", "aggregate_public_id", "created_at"} {
		want[grant{grantee: "app_runtime", table: "outbox_events", column: column, privilege: "SELECT"}] = true
	}
	for table, columns := range map[string][]string{
		"beta_invitations":         {"accepted_at", "accepted_by", "accepted_indirectly", "cancelled_at"},
		"goals":                    {"name", "target_minor", "target_date", "note", "status", "updated_at", "archived_at", "featured"},
		"goal_contributions":       {"voided_at", "voided_by"},
		"household_goal_lots":      {"withdrawn"},
		"budgets":                  {"total_limit", "updated_at"},
		"obligation_occurrences":   {"expected_minor", "amount_adjusted", "status", "financial_transaction_id", "paid_at", "reminder_dismissed_at", "reminder_snoozed_until"},
		"obligations":              {"name", "category_id", "suggested_account_id", "loan_account_id", "card_account_id", "expected_minor", "frequency", "frequency_interval", "day_of_month", "day_of_week", "month_of_year", "start_date", "end_date", "status", "reminder_days", "reminder_enabled", "materialized_through", "updated_at"},
		"loan_details":             {"creditor", "original_minor", "annual_rate_e4", "term_months", "installment_minor", "payment_day", "start_date", "updated_at"},
		"receivable_details":       {"debtor", "original_minor", "expected_date", "note", "updated_at"},
		"household_event_budgets":  {"name", "start_date", "end_date", "target_minor", "status", "version"},
		"event_budgets":            {"name", "start_date", "end_date", "target_minor", "status", "version"},
		"household_event_expenses": {"budget_id"},
		"event_budget_movements":   {"budget_id"},
		"budget_allocations":       {"amount"},
		"auth_login_throttles":     {"failed_attempts", "lock_level", "locked_until", "updated_at"},
		"transaction_categories":   {"name", "active"},
		"idempotency_records":      {"resource_type", "resource_public_id", "response_code"},
		"users":                    {"email", "email_verified_at", "display_name", "preferred_locale", "time_zone", "reminders_enabled", "avatar_icon", "avatar_color", "week_start", "hide_amounts_by_default", "household_emails", "marketing_emails", "status", "updated_at"},
		"user_credentials":         {"password_hash", "updated_at"},
		"user_sessions":            {"last_seen_at", "idle_expires_at", "mfa_verified_at", "revoked_at"},
		"user_tokens":              {"consumed_at"},
		"mfa_totp_factors":         {"confirmed_at", "last_used_step", "disabled_at"},
		"mfa_login_challenges":     {"attempts"},
		"console_challenges":       {"attempts"},
		"console_tickets":          {"status", "closed_at", "assignee_id"},
		"plus_orders":              {"status", "retry_create"},
		"plan_grants":              {"expired", "revoked_at", "revoked_by"},
		"mfa_recovery_codes":       {"used_at"},
		"spaces":                   {"name", "updated_at"},
		"space_memberships":        {"role", "status", "left_at", "updated_at"},
		"household_invitations":    {"status", "responded_at", "updated_at", "registered_at"},
		"ledger_accounts":          {"name", "status"},
		"financial_accounts":       {"name", "status", "include_in_overview", "updated_at"},
		"credit_card_details":      {"credit_limit_minor", "statement_day", "due_day", "card_color"},
		"financial_transactions":   {"category_id", "description"},

		"household_budgets":            {"total_limit", "version", "updated_at"},
		"household_budget_allocations": {"amount"},
		"household_expense_categories": {"category_id"},
	} {
		for _, column := range columns {
			want[grant{grantee: "app_runtime", table: table, column: column, privilege: "UPDATE"}] = true
		}
	}

	for table, columns := range map[string][]string{
		"beta_invitations":         {"id", "email", "locale", "token_hash", "created_at", "expires_at", "accepted_at", "accepted_by", "cancelled_at"},
		"obligation_occurrences":   {"id", "public_id", "obligation_id", "space_id", "currency_code", "due_date", "expected_minor", "amount_adjusted", "status", "financial_transaction_id", "paid_at", "reminder_dismissed_at", "reminder_snoozed_until"},
		"obligations":              {"id", "public_id", "space_id", "currency_code", "name", "category_id", "suggested_account_id", "loan_account_id", "card_account_id", "expected_minor", "frequency", "frequency_interval", "day_of_month", "day_of_week", "month_of_year", "start_date", "end_date", "status", "reminder_days", "reminder_enabled", "materialized_through", "created_at", "updated_at"},
		"users":                    {"id", "email", "email_verified_at", "preferred_locale", "time_zone", "status", "created_at", "updated_at", "display_name", "reminders_enabled", "avatar_icon", "avatar_color", "week_start", "hide_amounts_by_default", "household_emails", "marketing_emails", "deletion_scheduled_at", "purged_at"},
		"goals":                    {"id", "public_id", "space_id", "space_kind", "creator_id", "name", "target_minor", "target_date", "note", "status", "created_at", "updated_at", "archived_at", "featured"},
		"goal_contributions":       {"public_id", "goal_id", "space_id", "kind", "amount_minor", "contribution_date", "note", "created_at", "voided_at", "financial_account_id", "financial_transaction_id"},
		"budgets":                  {"id", "space_id", "currency_code", "period", "total_limit", "created_at", "updated_at"},
		"household_event_budgets":  {"id", "space_id", "currency_code", "name", "start_date", "end_date", "target_minor", "status", "version"},
		"event_budgets":            {"id", "space_id", "currency_code", "name", "start_date", "end_date", "target_minor", "status", "version"},
		"household_event_expenses": {"space_id", "budget_id", "expense_id"},
		"event_budget_movements":   {"space_id", "budget_id", "transaction_id"},
		"budget_allocations":       {"budget_id", "space_id", "category_id", "amount"},
		"console_tickets":          {"id", "subject", "priority", "status", "user_id", "household_id", "assignee_id", "created_at"},
		"plus_orders":              {"id", "buyer", "term", "amount_minor", "currency", "live", "created_at", "expires_at", "status", "link_id", "link_url", "retry_create"},
		"plus_payments":            {"id", "order_id", "recorded_at", "amount_minor", "currency", "review", "starts_at", "ends_at"},
		"plus_refunds":             {"payment_id", "refunded_at"},
		"plan_grants":              {"id", "space_id", "origin", "plan", "version", "starts_at", "expires_at", "revoked_at", "expired"},
		"console_ticket_history":   {"id", "ticket_id", "actor_id", "occurred_at", "action", "status", "assignee_id", "note"},
		"shared_expense_gifts":     {"expense_id", "participant_id", "requires_confirmation", "confirmed_at"},
	} {
		for _, column := range columns {
			want[grant{grantee: "app_runtime", table: table, column: column, privilege: "SELECT"}] = true
		}
	}

	rows, err := conn.Query(t.Context(), `
		WITH table_grants AS (
		    SELECT grantee, table_name, privilege_type, is_grantable
		    FROM information_schema.role_table_grants
		    WHERE table_schema = 'amuniva' AND grantee IN ('app_runtime', 'app_readonly', 'app_worker')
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
		WHERE c.table_schema = 'amuniva' AND c.grantee IN ('app_runtime', 'app_readonly', 'app_worker', 'PUBLIC')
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
		"users", "user_credentials", "user_sessions", "user_tokens", "mfa_recovery_notices", "mfa_login_challenges", "mfa_totp_factors", "email_changes", "email_change_notices",
		"mfa_recovery_codes", "auth_events", "audit_events", "beta_invitations", "household_invitations", "auth_login_throttles",
		"ledger_accounts", "financial_accounts", "credit_card_details",
		"journal_entries", "journal_postings", "ledger_account_balances",
		"financial_transactions", "transaction_categories", "idempotency_records", "outbox_events", "event_budgets", "event_budget_movements", "household_event_budgets", "household_event_expenses", "budgets", "budget_allocations", "household_budgets", "household_budget_allocations", "household_expense_categories", "obligations", "obligation_occurrences", "goals", "goal_contributions", "goal_use_responses", "household_goal_lots", "household_goal_uses",
		"loan_details", "loan_payment_details", "receivable_details", "receivable_collection_details", "card_installment_plans",
		"ledger_balance_repairs", "household_categories", "plus_payments", "plus_orders", "plus_verifications", "plus_refunds", "plus_adjustments", "plus_effective",
	} {
		if scalar[bool](t, readonly, "SELECT has_any_column_privilege(current_user, $1, 'SELECT')", "amuniva."+table) {
			t.Errorf("app_readonly tiene SELECT en %s", table)
		}
	}
	for _, column := range []string{"previous_opening_balance_minor", "new_opening_balance_minor"} {
		if scalar[bool](t, conn, "SELECT has_column_privilege('app_runtime', 'amuniva.audit_events', $1, 'INSERT')", column) {
			t.Errorf("app_runtime puede escribir directamente %s", column)
		}
	}
}

func TestHouseholdInvitationInsertPrivileges(t *testing.T) {
	runtime := connect(t, "DB_TEST_RUNTIME_URL")
	q := dbgen.New(runtime)
	user := createTestUser(t, q)
	household := createTestHousehold(t, runtime, user.ID)
	const insertWithHash = `
		INSERT INTO amuniva.household_invitations (household_space_id, email, invited_by_user_id, token_hash, expires_at)
		VALUES ($1, $2, $3, $4, now() + interval '1 hour')`
	requireRollbackSQLState(t, runtime, insertWithHash, insufficientPrivilege,
		household, user.Email, user.ID, testHash())
	mustExec(t, runtime, `
		INSERT INTO amuniva.household_invitations (household_space_id, email, invited_by_user_id, expires_at)
		VALUES ($1, $2, $3, now() + interval '1 hour')`, household, user.Email, user.ID)
	var defaultsOK bool
	if err := runtime.QueryRow(t.Context(), `
		SELECT id IS NOT NULL AND token_hash IS NULL AND status = 'PENDING'
		       AND created_at IS NOT NULL AND responded_at IS NULL AND updated_at IS NOT NULL
		FROM amuniva.household_invitations
		WHERE household_space_id = $1 AND email = $2`, household, user.Email).Scan(&defaultsOK); err != nil || !defaultsOK {
		t.Fatalf("insert without token_hash did not preserve defaults: %v", err)
	}
}

func TestSchemaRoutineAndSequenceGrants(t *testing.T) {
	conn := connect(t, "DB_TEST_MIGRATE_URL")
	routines := scalar[[]string](t, conn, `
		SELECT array_agg(p.proname::text ORDER BY p.proname)
		FROM pg_proc AS p JOIN pg_namespace AS n ON n.oid = p.pronamespace
		WHERE n.nspname = 'amuniva'`)
	if !slices.Equal(routines, []string{
		"account_deletion", "account_email", "ack_outbox_event", "adjust_financial_account_balance", "apply_household_goal_use", "archive_empty_household", "archive_household_events", "assert_journal_balance", "assert_shared_expense_snapshot", "audit_household_lifecycle", "bootstrap_console", "can_correct_account_opening", "can_gift_shared_expense_part", "change_console_role", "check_household_goal_source", "claim_obligation_schedules", "claim_outbox_events", "command_household_reimbursement", "command_shared_expense", "command_shared_expense_admin_closure", "command_shared_expense_core", "command_shared_expense_gift", "console_health", "console_payments", "console_refund", "correct_financial_account_opening", "create_card_installment_plan", "deactivate_console", "email_change_notice", "erase_beta_invitations", "export_applications", "export_consents", "export_notice", "export_payment_events", "export_reimbursements", "export_settlements", "export_shared_entries", "get_shared_expense_budget_consumption", "guard_adjustment_floor", "guard_closed_participant", "guard_console_retention", "guard_expense_reimbursement_change", "guard_goal_contribution_account", "guard_goal_contribution_void", "guard_goal_use_void", "guard_household_lifecycle_reversal", "guard_plan_grant", "guard_shared_expense_reversal", "guard_ticket_delete", "has_household_reimbursement_relationship", "has_household_reimbursement_role", "household_email", "household_reimbursement_capacity", "household_reimbursement_post", "initialize_ledger_account_balance", "is_personal_shared_expense_entry", "issue_beta_invitation", "issue_email_change", "issue_household_invitation", "issue_user_token",
		"limit_security_retry_retention", "list_personal_shared_expense_activity", "lock_household", "lock_reversed_movement", "mark_account_creation_transaction", "mark_open_journal_entry", "materialize_obligation_occurrences", "mfa_notice",
		"outbox_stats", "plus_confirm", "plus_due", "plus_enqueue", "plus_erase", "plus_external", "plus_link", "plus_mode_ok", "plus_notice", "plus_refund_plan", "plus_request_late", "plus_retry", "post_financial_account_opening", "post_journal_entry", "prevent_event_mutation", "prevent_finalized_timestamp_mutation", "prevent_household_invitation_token_mutation",
		"prevent_idempotency_result_mutation", "prevent_immutable_columns", "prevent_late_journal_posting", "prevent_late_shared_expense_allocation",
		"purge_beta_invitations", "purge_console_data", "purge_due_account", "purge_expired_mfa", "purge_expired_sessions", "purge_expired_user_tokens", "purge_idempotency_records", "purge_plus_orders", "purge_processed_outbox_events", "purge_retention", "purge_tickets", "put_household_split_rule",
		"read_household_pair_balances", "read_household_reimbursements", "read_personal_household_balances", "read_shared_expense_allocation_settlement_actions", "read_shared_expense_funding", "read_shared_expense_movements", "read_shared_expense_refund_split", "read_shared_expense_settlement_actions", "rebuild_ledger_balances", "record_financial_transaction", "record_goal_use", "record_loan_movement", "record_receivable_collection", "recover_console", "register_shared_expense_adjustment", "restore_account", "retry_outbox_event", "reverse_financial_transaction", "reverse_financial_transaction_core", "reverse_journal_entry",
		"shared_expense_has_reimbursement", "shared_expense_post", "shared_expense_post_refund", "shared_expense_reverse", "sync_household_goal_use",
		"unlink_ticket_user", "validate_card_installment_plan", "validate_obligation_card_account", "validate_obligation_loan_account", "verify_ledger_balances", "write_journal_entry",
	}) {
		t.Fatalf("funciones de amuniva: %v", routines)
	}

	for _, routine := range routines {
		runtimeExecutable := slices.Contains([]string{"console_payments", "console_refund", "plus_mode_ok", "plus_confirm", "plus_link", "plus_enqueue"}, routine) || routine == "console_health" || routine == "change_console_role" || slices.Contains([]string{"account_deletion", "export_applications", "export_consents", "export_payment_events", "export_reimbursements", "export_settlements", "export_shared_entries"}, routine) || routine == "read_shared_expense_funding" || routine == "record_goal_use" || routine == "record_financial_transaction" || routine == "reverse_financial_transaction" ||
			routine == "post_financial_account_opening" || routine == "can_correct_account_opening" || routine == "correct_financial_account_opening" ||
			routine == "adjust_financial_account_balance" || routine == "record_loan_movement" ||
			routine == "record_receivable_collection" || routine == "create_card_installment_plan" || routine == "lock_household" || routine == "command_shared_expense" || routine == "put_household_split_rule" || routine == "list_personal_shared_expense_activity" || routine == "is_personal_shared_expense_entry" || routine == "get_shared_expense_budget_consumption" || routine == "read_shared_expense_movements" ||
			routine == "has_household_reimbursement_relationship" || routine == "has_household_reimbursement_role" || routine == "read_household_pair_balances" || routine == "read_household_reimbursements" || routine == "command_household_reimbursement" ||
			routine == "command_shared_expense_admin_closure" || routine == "register_shared_expense_adjustment" || routine == "command_shared_expense_gift" || routine == "archive_empty_household" || routine == "read_personal_household_balances" || routine == "read_shared_expense_settlement_actions" || routine == "read_shared_expense_allocation_settlement_actions" || routine == "read_shared_expense_refund_split"
		workerExecutable := slices.Contains([]string{"plus_external", "plus_mode_ok", "plus_confirm", "plus_link", "plus_due", "plus_notice", "export_notice", "account_email", "email_change_notice", "ack_outbox_event", "claim_obligation_schedules", "claim_outbox_events", "household_email", "materialize_obligation_occurrences", "mfa_notice", "retry_outbox_event",
			"issue_beta_invitation", "issue_email_change", "issue_household_invitation", "issue_user_token", "outbox_stats", "purge_beta_invitations", "purge_console_data", "purge_due_account", "purge_expired_mfa", "purge_expired_sessions", "purge_expired_user_tokens", "purge_idempotency_records", "purge_plus_orders", "purge_processed_outbox_events", "purge_retention", "purge_tickets", "verify_ledger_balances"}, routine)
		migratorExecutable := routine == "bootstrap_console" || routine == "recover_console" || routine == "restore_account" || routine == "verify_ledger_balances" || routine == "rebuild_ledger_balances"
		// The shared-expense reads resolve their optional filters at plan time.
		config := []string{"search_path=pg_catalog, pg_temp"}
		if routine == "get_shared_expense_budget_consumption" || routine == "read_shared_expense_movements" {
			config = append(config, "plan_cache_mode=force_custom_plan")
		}
		if routine == "household_reimbursement_capacity" || routine == "has_household_reimbursement_relationship" {
			config = append(config, "plan_cache_mode=force_custom_plan")
		}
		securityDefiner := routine == "plus_erase" || routine == "apply_household_goal_use" || routine == "sync_household_goal_use" || routine == "erase_beta_invitations" || routine == "bootstrap_console" || routine == "recover_console" || routine == "deactivate_console" || routine == "restore_account" || runtimeExecutable || workerExecutable || routine == "initialize_ledger_account_balance" ||
			routine == "audit_household_lifecycle" || routine == "guard_household_lifecycle_reversal" ||
			routine == "post_journal_entry" || routine == "reverse_journal_entry" || routine == "reverse_financial_transaction_core" || routine == "rebuild_ledger_balances"
		if !scalar[bool](t, conn, `
			SELECT p.proowner = 'amuniva_owner'::regrole
			    AND p.prosecdef = $2
			    AND p.proconfig = $6::text[]
			    AND has_function_privilege('app_runtime', p.oid, 'EXECUTE') = $3
			    AND has_function_privilege('app_worker', p.oid, 'EXECUTE') = $4
			    AND has_function_privilege('app_migrator', p.oid, 'EXECUTE') = $5
                AND NOT has_function_privilege('app_worker', p.oid, 'EXECUTE WITH GRANT OPTION')
                AND NOT has_function_privilege('app_readonly', p.oid, 'EXECUTE')
			    AND NOT has_function_privilege('public', p.oid, 'EXECUTE')
			    AND NOT has_function_privilege('app_runtime', p.oid, 'EXECUTE WITH GRANT OPTION')
			FROM pg_proc AS p JOIN pg_namespace AS n ON n.oid = p.pronamespace
			WHERE n.nspname = 'amuniva' AND p.proname = $1`, routine, securityDefiner, runtimeExecutable, workerExecutable, migratorExecutable, config) {
			t.Errorf("propietario, seguridad, search_path o grants incorrectos: %s", routine)
		}
	}

	for _, role := range []string{"public", "app_runtime", "app_readonly", "app_worker"} {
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
		"INSERT INTO amuniva.financial_transactions DEFAULT VALUES",
		"INSERT INTO amuniva.shared_expenses DEFAULT VALUES",
		"INSERT INTO amuniva.shared_expense_allocations DEFAULT VALUES",
		"INSERT INTO amuniva.shared_expense_payments DEFAULT VALUES",
		"INSERT INTO amuniva.shared_expense_events DEFAULT VALUES",
		"INSERT INTO amuniva.shared_expense_postings DEFAULT VALUES",
		"INSERT INTO amuniva.household_split_rule_weights DEFAULT VALUES",
		"UPDATE amuniva.shared_expenses SET status = 'VOIDED' WHERE false",
		"UPDATE amuniva.shared_expense_allocations SET status = 'CLOSED' WHERE false",
		"SELECT amuniva.post_journal_entry(NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL)",
		"SELECT amuniva.reverse_journal_entry(NULL, NULL, NULL, NULL)",
		"SELECT amuniva.claim_outbox_events(1)",
		"SELECT * FROM amuniva.outbox_events",
		"INSERT INTO amuniva.outbox_events (attempts) VALUES (1)",
		"DELETE FROM amuniva.idempotency_records WHERE false",
		"INSERT INTO amuniva.journal_entries DEFAULT VALUES",
		"UPDATE amuniva.journal_entries SET kind = 'OPENING' WHERE false",
		"DELETE FROM amuniva.journal_entries WHERE false",
		"INSERT INTO amuniva.journal_postings DEFAULT VALUES",
		"UPDATE amuniva.journal_postings SET debit_minor = 1 WHERE false",
		"DELETE FROM amuniva.journal_postings WHERE false",
		"INSERT INTO amuniva.ledger_account_balances DEFAULT VALUES",
		"UPDATE amuniva.ledger_account_balances SET debit_total_minor = 1 WHERE false",
		"DELETE FROM amuniva.ledger_account_balances WHERE false",
		"SELECT * FROM amuniva.verify_ledger_balances()",
		"SELECT * FROM amuniva.claim_obligation_schedules(1, 90, NULL)",
		"SELECT amuniva.materialize_obligation_occurrences(NULL, NULL, ARRAY[]::date[], CURRENT_DATE)",
		"SELECT * FROM amuniva.rebuild_ledger_balances(NULL, true)",
		"SELECT * FROM amuniva.ledger_balance_repairs",
		"INSERT INTO amuniva.ledger_balance_repairs DEFAULT VALUES",
		"UPDATE amuniva.ledger_balance_repairs SET new_debit_total_minor = 1 WHERE false",
		"DELETE FROM amuniva.ledger_balance_repairs WHERE false",
	} {
		requireRollbackSQLState(t, runtime, statement, insufficientPrivilege)
	}
}

func TestWorkerCannotAccessObligationTables(t *testing.T) {
	worker := connect(t, "DB_TEST_WORKER_URL")
	for _, statement := range []string{
		"SELECT * FROM amuniva.obligations",
		"SELECT * FROM amuniva.goals",
		"SELECT * FROM amuniva.goal_contributions",
		"SELECT * FROM amuniva.goal_earmarks",
		"SELECT * FROM amuniva.obligation_occurrences",
		"UPDATE amuniva.obligations SET materialized_through = CURRENT_DATE WHERE false",
		"INSERT INTO amuniva.obligation_occurrences DEFAULT VALUES",
	} {
		requireRollbackSQLState(t, worker, statement, insufficientPrivilege)
	}
}

func TestProtectedJournalRoutines(t *testing.T) {
	for _, role := range []string{"RUNTIME", "WORKER", "READONLY"} {
		t.Run(role, func(t *testing.T) {
			conn := connectRoleCheck(t, role)
			for _, statement := range []string{
				"SELECT amuniva.reverse_journal_entry(NULL, NULL, NULL, NULL)",
				"SELECT amuniva.post_journal_entry(NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL)",
				"SELECT amuniva.write_journal_entry(NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL)",
			} {
				requireRollbackSQLState(t, conn, statement, insufficientPrivilege)
			}
		})
	}
}
