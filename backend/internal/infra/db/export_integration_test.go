//go:build integration

package db_test

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/oscar503sv/amuniva/backend/internal/identity"
)

// Every base table must have a portability decision, including those hidden
// from app_runtime. Views are derived (goal_earmarks is also exported).
func TestExportInventory(t *testing.T) {
	db := connect(t, "DB_TEST_MIGRATE_URL")
	tables := scalar[[]string](t, db, `SELECT array_agg(relname::text ORDER BY relname) FROM pg_class
 WHERE relnamespace='amuniva'::regnamespace AND relkind IN ('r','p')`)
	decisions := map[string]string{
		"exclude internal provider verification references":                   "plus_verifications",
		"own Plus purchases without gateway identifiers":                      "plus_orders plus_payments plus_refunds plus_adjustments",
		"accepted beta invitations without tokens or actors":                  "beta_invitations",
		"personal grants without staff or internal reasons":                   "plan_grants",
		"exclude administrative access, challenges and audit":                 "console_roles console_challenges console_events",
		"exclude internal support cases and staff notes":                      "console_tickets console_ticket_history",
		"exclude restricted deletion audit with operator and case references": "account_deletion_events",
		"exclude transaction-local authorization for immutable row removal":   "retention_scope",
		"profile and consent":                  "users marketing_consent_events legal_acceptances",
		"membership and own weights":           "spaces households space_memberships space_membership_events household_split_rule_weights",
		"personal ledger":                      "ledger_accounts ledger_account_balances journal_entries journal_postings",
		"accounts and transactions":            "financial_accounts financial_transactions credit_card_details card_installment_plans loan_details loan_payment_details receivable_details receivable_collection_details transaction_categories",
		"planning":                             "budgets budget_allocations event_budgets event_budget_movements household_event_budgets household_event_expenses goals goal_contributions household_goal_lots household_goal_uses obligations obligation_occurrences",
		"own shares, payments and adjustments": "shared_expenses shared_expense_allocations shared_expense_adjustments shared_expense_replacements shared_expense_admin_reversals shared_expense_gifts shared_expense_payments shared_expense_postings",
		"settlements":                          "household_reimbursements household_reimbursement_applications household_reimbursement_events",
		"exclude authentication secrets and session security":       "user_credentials user_sessions user_tokens mfa_totp_factors mfa_recovery_codes mfa_login_challenges auth_login_throttles",
		"exclude internal logs, repair history and workflow actors": "audit_events auth_events ledger_balance_repairs shared_expense_admin_closures shared_expense_events",
		"exclude delivery, pending email and replay state":          "email_change_notices email_changes mfa_recovery_notices outbox_events idempotency_records goal_use_responses",
		"exclude other recipients and collective plans":             "household_invitations household_budget_allocations household_budgets household_categories household_expense_categories",
		"exclude infrastructure and currency catalog":               "currencies goose_db_version",
	}
	known := map[string]bool{}
	for _, list := range decisions {
		for _, name := range strings.Fields(list) {
			known[name] = true
		}
	}
	for _, name := range tables {
		if !known[name] {
			t.Errorf("missing export decision for %s", name)
		}
		delete(known, name)
	}
	for name := range known {
		t.Errorf("obsolete export decision for %s", name)
	}
}

type snapshotWriter struct {
	bytes.Buffer
	onStart func()
}

func (w *snapshotWriter) Write(p []byte) (int, error) {
	if w.Len() == 0 {
		w.onStart()
	}
	return w.Buffer.Write(p)
}

func TestExportSnapshot(t *testing.T) {
	ctx := t.Context()
	pool := authPool(t)
	s := identity.New(pool, 0)
	a := newSecurityUser(t, s)
	mustExec(t, pool, "UPDATE amuniva.users SET display_name='Before' WHERE id=$1", a.actor.UserID())
	dst := &snapshotWriter{onStart: func() {
		var limited *identity.ExportLimit
		if err := s.ExportData(ctx, a.actor, authFixture, "", io.Discard); !errors.As(err, &limited) {
			t.Fatal("overlapping download", err)
		}
		mustExec(t, pool, "UPDATE amuniva.users SET display_name='After' WHERE id=$1", a.actor.UserID())
	}}
	if err := s.ExportData(ctx, a.actor, authFixture, "", dst); err != nil {
		t.Fatal(err)
	}
	z, err := zip.NewReader(bytes.NewReader(dst.Bytes()), int64(dst.Len()))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"profile.csv", "data.json"} {
		file, err := z.Open(name)
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(file)
		_ = file.Close()
		if err != nil || !bytes.Contains(b, []byte("Before")) || bytes.Contains(b, []byte("After")) {
			t.Fatal("inconsistent snapshot", name, err)
		}
	}
	if scalar[string](t, pool, "SELECT display_name FROM amuniva.users WHERE id=$1", a.actor.UserID()) != "After" {
		t.Fatal("concurrent update missing")
	}
}

func TestExportSecondFactor(t *testing.T) {
	ctx := t.Context()
	pool := authPool(t)
	s := identity.NewWithTOTP(pool, 0, [32]byte{1})
	a := newSecurityUser(t, s)
	_, codes := enableFactor(t, s, a)
	download := func(code string) error { return s.ExportData(ctx, a.actor, authFixture, code, io.Discard) }
	if !errors.Is(download(""), identity.ErrInvalidCredentials) {
		t.Fatal("missing factor accepted")
	}
	if err := download(codes[0]); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(download(codes[0]), identity.ErrInvalidCredentials) {
		t.Fatal("recovery code replay")
	}
	if scalar[int](t, pool, "SELECT count(*) FROM amuniva.audit_events WHERE actor_user_id=$1 AND action='DATA_EXPORTED'", a.actor.UserID()) != 1 {
		t.Fatal("wrong audit count")
	}
	if scalar[int](t, pool, "SELECT count(*) FROM amuniva.outbox_events WHERE aggregate_public_id=$1 AND event_type='identity.data_exported'", a.actor.UserID()) != 1 {
		t.Fatal("wrong notice count")
	}
}

func TestExportDailyLimit(t *testing.T) {
	pool := authPool(t)
	s := identity.New(pool, 0)
	a := newSecurityUser(t, s)
	owner := connect(t, "DB_TEST_MIGRATE_URL")
	mustExec(t, owner, `INSERT INTO amuniva.audit_events(actor_user_id,resource_id,resource_type,action,occurred_at)
 SELECT $1,$1,'USER','DATA_EXPORTED',statement_timestamp()-interval '2 hours' FROM generate_series(1,10)`, a.actor.UserID())
	var limited *identity.ExportLimit
	if err := s.ExportData(t.Context(), a.actor, authFixture, "", io.Discard); !errors.As(err, &limited) || limited.Retry < 21*time.Hour {
		t.Fatal("missing daily limit", err)
	}
}
