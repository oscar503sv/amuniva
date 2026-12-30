//go:build integration

package main

import (
	"crypto/rand"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/oscar503sv/amuniva/backend/internal/identity"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db"
	"github.com/oscar503sv/amuniva/backend/internal/infra/outbox"
)

const deletePath = "/api/v1/me/deletion"
const deleteBody = `{"confirmation":"DELETE","currentPassword":"budget-long-test-passphrase"}`

func deletionAssert(t *testing.T, f budgetFixture, q string, args ...any) {
	t.Helper()
	var ok bool
	if err := f.owner.QueryRow(t.Context(), q, args...).Scan(&ok); err != nil || !ok {
		t.Fatalf("failed invariant %s: %v", q, err)
	}
}

func TestAccountDeletionClosureAndRestoration(t *testing.T) {
	f := newBudgetFixture(t)
	user, other := f.register(), f.register()
	approvePlus(t, f, makePlusOrder(t, f, user, "MONTH"))
	ctx := t.Context()
	var address string
	if err := f.owner.QueryRow(ctx, "SELECT email FROM amuniva.users WHERE id=$1", user.user).Scan(&address); err != nil {
		t.Fatal(err)
	}
	home := createHouseholdFixture(t, f, user, "new", `{"name":"Casa"}`)
	createInvitationFixture(t, f, user, home.ID, "invite", rand.Text()+"@example.test")
	f.check(f.send("GET", deletePath, user.token, "", ""), 200, "")
	f.check(f.send("POST", deletePath, user.token, "bad", `{"confirmation":"DELETE","currentPassword":"wrong"}`), 400, "INVALID_CREDENTIALS")
	f.check(f.send("POST", deletePath, user.token, "target", `{"userId":"other","confirmation":"DELETE","currentPassword":"wrong"}`), 400, "VALIDATION_FAILED")
	f.check(f.send("POST", deletePath, user.token, "", deleteBody), 400, "VALIDATION_FAILED")
	service := identity.New(f.runtime, 0)
	login := make(chan error, 1)
	go func() { _, err := service.Login(ctx, address, "budget-long-test-passphrase"); login <- err }()
	w := f.send("POST", deletePath, user.token, "delete", deleteBody)
	f.check(w, 202, "")
	if err := <-login; err != nil && !errors.Is(err, identity.ErrInvalidCredentials) {
		t.Fatal(err)
	}
	if !strings.Contains(w.Header().Get("Set-Cookie"), "Max-Age=0") {
		t.Fatal("missing cookie revocation")
	}
	f.check(f.send("POST", deletePath, user.token, "delete", deleteBody), 401, "UNAUTHENTICATED")
	f.check(f.send("GET", deletePath, other.token, "", ""), 200, "")
	deletionAssert(t, f, `SELECT status='CLOSED' AND NOT household_emails AND NOT marketing_emails AND NOT reminders_enabled
 AND deletion_scheduled_at BETWEEN now()+interval '719 hours' AND now()+interval '720 hours'
 AND NOT EXISTS(SELECT FROM amuniva.user_sessions WHERE user_id=$1 AND revoked_at IS NULL)
 AND NOT EXISTS(SELECT FROM amuniva.household_invitations WHERE invited_by_user_id=$1 AND status='PENDING')
 AND (SELECT count(*) FROM amuniva.outbox_events WHERE aggregate_public_id=$1 AND event_type='identity.deletion_requested')=1
 FROM amuniva.users WHERE id=$1`, user.user)
	deletionAssert(t, f, "SELECT archived_at IS NOT NULL FROM amuniva.households WHERE space_id=$1", home.ID)
	for _, email := range []string{address, rand.Text() + "@example.test"} {
		f.check(f.send("POST", "/api/v1/auth/login", "", "", fmt.Sprintf(`{"email":%q,"password":"budget-long-test-passphrase"}`, email)), 401, "INVALID_CREDENTIALS")
	}
	deletionAssert(t, f, "SELECT amuniva.restore_account($1,'staff01','OWNER_REQUEST-123')", user.user)
	deletionAssert(t, f, "SELECT plan='PLUS' FROM amuniva.space_plans WHERE space_id=$1", user.space)
	deletionAssert(t, f, "SELECT NOT amuniva.restore_account($1,'staff01','OWNER_REQUEST-123')", user.user)
	deletionAssert(t, f, `SELECT EXISTS(SELECT FROM amuniva.account_deletion_events WHERE user_id=$1 AND operator_id='staff01' AND reason='OWNER_REQUEST-123')
 AND NOT EXISTS(SELECT FROM amuniva.space_memberships WHERE user_id=$1 AND space_kind='HOUSEHOLD' AND status='ACTIVE')`, user.user)
	f.check(f.send("GET", deletePath, user.token, "", ""), 401, "UNAUTHENTICATED")
	if _, err := service.Login(ctx, address, "budget-long-test-passphrase"); err != nil {
		t.Fatal(err)
	}
}

func TestAccountDeletionSettledHistoryAndPurge(t *testing.T) {
	f := newBudgetFixture(t)
	payer, user := f.register(), f.register()
	home := createHouseholdFixture(t, f, payer, "home", `{"name":"Casa"}`)
	addHouseholdFixtureMember(f, home.ID, user.user, "MEMBER")
	base := "/api/v1/spaces/" + home.ID
	name, address := rand.Text(), strings.ToLower(rand.Text())+"@example.test"
	// Another user requested the address before it was assigned to this account.
	f.check(f.send("POST", "/api/v1/me/email-change", payer.token, "change",
		fmt.Sprintf(`{"currentPassword":"budget-long-test-passphrase","newEmail":%q}`, address)), 202, "")
	deletionAssert(t, f, "SELECT EXISTS(SELECT FROM amuniva.email_changes WHERE user_id=$1 AND new_email=$2)", payer.user, address)
	f.exec("UPDATE amuniva.users SET display_name=$2,email=$3,marketing_emails=true,avatar_icon='sun' WHERE id=$1", user.user, name, address)
	pa, ua := f.account(payer, "BANK", "0"), f.account(user, "BANK", "100")
	pc, uc := f.category(payer, "EXPENSE", 0), f.category(user, "EXPENSE", 0)
	privateIDs := seedDeletionHistory(t, f, user, ua, uc)
	body := fmt.Sprintf(`{"payerId":%q,"accountId":%q,"categoryId":%q,"description":"Compra","expenseDate":"2026-11-30","totalMinor":"100","splitMethod":"EQUAL","members":[{"userId":%q},{"userId":%q}]}`, payer.user, pa, pc, payer.user, user.user)
	res := f.send("POST", base+"/shared-expenses", payer.token, "expense", body)
	f.check(res, 201, "")
	expense := base + "/shared-expenses/" + decodeBudgetFixture[struct{ ID string }](t, res).ID
	f.check(f.send("POST", deletePath, user.token, "delete", deleteBody), 409, "DELETION_TASK")
	f.check(f.send("POST", expense+"/commands", user.token, "accept", fmt.Sprintf(`{"action":"ACCEPT","categoryId":%q}`, uc)), 200, "")
	f.check(f.send("POST", deletePath, user.token, "delete", deleteBody), 409, "DELETION_BALANCE")
	payment := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		payment <- f.send("POST", base+"/reimbursements", user.token, "payment", fmt.Sprintf(`{"counterpartyId":%q,"accountId":%q,"amountMinor":"50","effectiveDate":"2026-11-30"}`, payer.user, ua))
	}()
	f.check(f.send("POST", deletePath, user.token, "delete", deleteBody), 409, "DELETION_BALANCE")
	res = <-payment
	f.check(res, 201, "")
	pid := decodeBudgetFixture[struct{ ID string }](t, res).ID
	res = f.send("POST", deletePath, user.token, "delete", deleteBody)
	f.check(res, 409, "DELETION_BALANCE")
	if !strings.Contains(res.Body.String(), "DELETION_PAYMENT") {
		t.Fatal("missing pending payment")
	}
	f.check(f.send("POST", base+"/reimbursements/"+pid+"/commands", payer.token, "confirm", fmt.Sprintf(`{"action":"CONFIRM","counterpartyId":%q,"accountId":%q}`, user.user, pa)), 200, "")
	paidOrder := makePlusOrder(t, f, user, "MONTH")
	approvePlus(t, f, paidOrder)
	if download := f.send("POST", exportPath, user.token, "", proof); download.Code != 200 {
		t.Fatal("export before closure", download.Code)
	}
	f.check(f.send("POST", deletePath, user.token, "delete", deleteBody), 202, "")
	deniedExport := f.send("POST", exportPath, user.token, "", proof)
	if deniedExport.Code != 401 || deniedExport.Header().Get("Content-Disposition") != "" {
		t.Fatal("closed account could export", deniedExport.Code)
	}
	deletionAssert(t, f, `SELECT
 (SELECT count(*) FROM amuniva.audit_events WHERE actor_user_id=$1 AND action='DATA_EXPORTED')=1
 AND (SELECT count(*) FROM amuniva.outbox_events WHERE aggregate_public_id=$1 AND event_type='identity.data_exported')=1`, user.user)
	pool := spaceTestPool(t, "DB_TEST_WORKER_URL")
	worker := db.NewOutboxStore(pool)
	ctx := t.Context()
	var denied *pgconn.PgError
	if _, err := f.runtime.Exec(ctx, "SELECT amuniva.purge_due_account()"); !errors.As(err, &denied) || denied.Code != "42501" {
		t.Fatal("runtime purge grant", err)
	}
	if done, err := worker.PurgeDueAccount(ctx); err != nil || done {
		t.Fatal("early purge", err)
	}
	f.exec("UPDATE amuniva.users SET deletion_scheduled_at=now()-interval '1 day' WHERE id=$1", user.user)
	deletionAssert(t, f, "SELECT NOT amuniva.restore_account($1,'staff01','OWNER_REQUEST-123')", user.user)
	// Simulate an interrupted worker transaction, then resume on a fresh connection.
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var removed string
	if err := tx.QueryRow(ctx, "SELECT amuniva.purge_due_account()").Scan(&removed); err != nil || removed != "PURGED" {
		t.Fatal("staged purge", err)
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	deletionAssert(t, f, "SELECT EXISTS(SELECT FROM amuniva.spaces WHERE id=$1)", user.space)
	for _, expected := range []bool{true, false} {
		if done, err := worker.PurgeDueAccount(ctx); err != nil || done != expected {
			t.Fatal("purge", done, err)
		}
	}
	deletionAssert(t, f, `SELECT buyer IS NULL AND link_url IS NULL AND NOT EXISTS(SELECT FROM amuniva.outbox_events WHERE aggregate_public_id=$1)
 FROM amuniva.plus_orders WHERE id=$1`, paidOrder)
	res = f.send("GET", expense, payer.token, "", "")
	f.check(res, 200, "")
	deletionAssert(t, f, `SELECT email<>$2 AND NOT EXISTS(SELECT FROM amuniva.email_changes WHERE user_id=$1)
 FROM amuniva.users WHERE id=$1`, payer.user, address)
	if !strings.Contains(res.Body.String(), `"accountDeleted":true`) || strings.Contains(res.Body.String(), name) {
		t.Fatal("missing anonymized history")
	}
	deletionAssert(t, f, `SELECT status='CONFIRMED' AND outbound_entry_id IS NULL AND debtor_purged_at IS NOT NULL
 AND (SELECT count(*) FROM amuniva.household_reimbursement_events WHERE reimbursement_id=$1)=2
 FROM amuniva.household_reimbursements WHERE id=$1`, pid)
	deletionAssert(t, f, `SELECT count(*)>0 AND bool_and(balanced) FROM
 (SELECT sum(debit_minor)=sum(credit_minor) balanced FROM amuniva.journal_postings WHERE space_id=$1 GROUP BY journal_entry_id) q`, payer.space)
	deletionAssert(t, f, "SELECT NOT EXISTS(SELECT FROM amuniva.legal_acceptances WHERE user_id=$1) AND EXISTS(SELECT FROM amuniva.legal_acceptances WHERE user_id=$2)", user.user, payer.user)
	scanPurgedData(t, f, user, append(privateIDs, address, name, ua, uc)...)
	if download := f.send("POST", exportPath, payer.token, "", proof); download.Code != 200 {
		t.Fatal("surviving member export", download.Code)
	}
}

func seedDeletionHistory(t *testing.T, f budgetFixture, user budgetUser, bank, category string) []string {
	t.Helper()
	const date = "2026-11-30"
	budget := f.create(user, "budget", `{"period":"2026-11","totalLimit":"20"}`)
	f.check(f.send("PUT", user.path()+"/budgets/"+budget.ID+"/allocations/"+category, user.token, "", `{"amount":"15"}`), 204, "")
	goal, path := createTestGoal(t, f, user, "goal", `{"name":"Private goal","target":"3"}`)
	f.check(f.send("POST", path+"/contributions", user.token, "add", goalContributionBody(bank, "CONTRIBUTION", "1")), 201, "")
	schedule := obligationFixture{budgetFixture: f, user: user}
	obligation := schedule.createWeekly("weekly")
	if len(schedule.occurrences()) == 0 {
		t.Fatal("missing scheduled occurrences")
	}
	card := f.account(user, "CREDIT_CARD", "0")
	movement := f.movement(user, "purchase", "EXPENSE", card, "", category, "5", date)
	event := f.createEvent(user, "purge-event")
	f.check(f.send("PUT", eventPath(user, event.ID)+"/movements/"+movement.ID, user.token, "", ""), 204, "")
	f.check(f.send("POST", user.path()+"/transactions/"+movement.ID+"/reversal", user.token, "reverse", ""), 201, "")
	loan := f.createLoanAccount(user, "loan", loanAccountBody("LOAN", "10", "Banco", "10", `"annualRate":"1","termMonths":12,"paymentDay":15,"startDate":"2026-11-01"`))
	f.check(f.loanPayment(user, loan.ID, "repay", loanPaymentBody(bank, "1", "0", "0", "", date, "")), 201, "")
	receivable := f.createReceivable(user, "receivable", receivableBody("Cuenta", "10", "Persona", "10"))
	f.check(f.receivableCollection(user, receivable.ID, "collect", collectionBody(bank, "1", "0", "", date, "")), 201, "")
	return []string{event.ID, budget.ID, goal.ID, obligation.ID, card, movement.ID, loan.ID, receivable.ID}
}

func scanPurgedData(t *testing.T, f budgetFixture, user budgetUser, markers ...string) {
	t.Helper()
	ctx := t.Context()
	rows, err := f.owner.Query(ctx, `SELECT tablename FROM pg_tables WHERE schemaname='amuniva'`)
	if err != nil {
		t.Fatal(err)
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	for _, table := range names {
		ids := append([]string{user.space}, markers...)
		// Only the anonymous identity and shared facts may retain the public actor ID.
		switch table {
		case "users", "households", "space_memberships", "space_membership_events", "shared_expenses", "shared_expense_allocations", "shared_expense_payments", "shared_expense_events", "household_reimbursements", "household_reimbursement_events", "household_reimbursement_applications", "shared_expense_gifts", "shared_expense_admin_closures", "shared_expense_admin_reversals", "household_split_rule_weights":
		default:
			ids = append(ids, user.user)
		}
		q := "SELECT NOT EXISTS(SELECT FROM " + pgx.Identifier{"amuniva", table}.Sanitize() + " AS r CROSS JOIN unnest($1::text[]) marker WHERE strpos(to_jsonb(r)::text,marker)>0)"
		deletionAssert(t, f, q, ids)
	}
}

func TestAccountDeletionDisabledMembersAndInvitation(t *testing.T) {
	f := newBudgetFixture(t)
	admin := f.register()
	home := createHouseholdFixture(t, f, admin, "home", `{"name":"Casa"}`)
	for _, status := range []string{"SUSPENDED", "CLOSED"} {
		disabled := f.register()
		addHouseholdFixtureMember(f, home.ID, disabled.user, "ADMIN")
		f.exec("UPDATE amuniva.users SET status=$2 WHERE id=$1", disabled.user, status)
	}
	for range 3 {
		addHouseholdFixtureMember(f, home.ID, f.register().user, "MEMBER")
	}
	f.check(f.send("POST", deletePath, admin.token, "delete", deleteBody), 409, "DELETION_LAST_ADMIN")
	members := "/api/v1/spaces/" + home.ID + "/members"
	f.check(f.send("PATCH", members+"/"+admin.user, admin.token, "", `{"role":"MEMBER"}`), 409, "LAST_ADMIN")
	if len(decodeBudgetFixture[[]householdResponse](t, f.send("GET", members, admin.token, "", ""))) != 4 {
		t.Fatal("inactive members counted")
	}
	email := strings.ToLower(rand.Text()) + "@example.test"
	target := verifiedInvitationUser(t, f, email, true)
	invite := createInvitationFixture(t, f, admin, home.ID, "invite", email)
	inviteID := invite["id"].(string)
	result := make(chan int, 1)
	go func() {
		result <- f.send("POST", "/api/v1/household-invitations/"+inviteID+"/accept", target.token, "", "").Code
	}()
	f.check(f.send("POST", deletePath, target.token, "delete", strings.Replace(deleteBody, "budget-", "invitation-", 1)), 202, "")
	switch code := <-result; code {
	case 204, 401, 404:
	default:
		t.Fatal(code)
	}
	deletionAssert(t, f, "SELECT NOT EXISTS(SELECT FROM amuniva.space_memberships WHERE user_id=$1 AND space_kind='HOUSEHOLD' AND status='ACTIVE')", target.user)
}

func TestAccountDeletionSQLCancelsChallenge(t *testing.T) {
	f := newBudgetFixture(t)
	user := f.register()
	f.exec("UPDATE amuniva.user_sessions SET revoked_at=now() WHERE user_id=$1", user.user)
	f.exec("INSERT INTO amuniva.mfa_login_challenges(user_id,token_hash) VALUES ($1,sha256(uuidv7()::text::bytea))", user.user)
	deletionAssert(t, f, "SELECT cardinality(amuniva.account_deletion($1,false))=0", user.user)
	deletionAssert(t, f, "SELECT EXISTS(SELECT FROM amuniva.mfa_login_challenges WHERE user_id=$1)", user.user)
	deletionAssert(t, f, "SELECT cardinality(amuniva.account_deletion($1,true))=0", user.user)
	deletionAssert(t, f, "SELECT NOT EXISTS(SELECT FROM amuniva.mfa_login_challenges WHERE user_id=$1)", user.user)
}

func TestAccountDeletionLargeLedger(t *testing.T) {
	f := newBudgetFixture(t)
	user := f.register()
	bank := f.account(user, "BANK", "0")
	category := f.category(user, "EXPENSE", 0)
	// Keep the standard suite small. The load profile exercises the historical
	// five-second cutoff without asserting a minimum duration on fast hardware.
	batches := 2
	if os.Getenv("AMUNIVA_TEST_LARGE_PURGE") == "1" {
		batches = 80
	}
	for range batches {
		f.exec(`SELECT amuniva.record_financial_transaction(
			$1::uuid,$2::uuid,'EXPENSE',$3::uuid,NULL,$4::uuid,100::bigint,NULL,DATE '2026-11-01')
			FROM generate_series(1,1000)`, user.space, user.user, bank, category)
	}
	deletionAssert(t, f, "SELECT count(*)=$2 FROM amuniva.financial_transactions WHERE space_id=$1 AND kind='EXPENSE'", user.space, batches*1000)
	f.check(f.send("POST", deletePath, user.token, "close", deleteBody), 202, "")
	f.exec("UPDATE amuniva.users SET deletion_scheduled_at=now()-interval '1 day' WHERE id=$1", user.user)
	ctx := t.Context()
	pool := spaceTestPool(t, "DB_TEST_WORKER_URL")
	if batches > 2 {
		// Compare the role default on the same data, rolling back either result.
		tx, err := pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(ctx) }()
		var outcome string
		start := time.Now()
		if err := tx.QueryRow(ctx, "SELECT amuniva.purge_due_account()").Scan(&outcome); err != nil {
			t.Fatal(err)
		}
		t.Logf("default statement_timeout, %d movements: %s in %s", batches*1000, outcome, time.Since(start))
		if err := tx.Rollback(ctx); err != nil {
			t.Fatal(err)
		}
	}
	start := time.Now()
	worker := db.NewOutboxStore(pool)
	if done, err := worker.PurgeDueAccount(ctx); err != nil || !done {
		t.Fatal("large ledger purge", err)
	}
	t.Logf("worker, %d movements: purged in %s", batches*1000, time.Since(start))
	deletionAssert(t, f, "SELECT NOT EXISTS(SELECT FROM amuniva.spaces WHERE id=$1)", user.space)
	if _, err := worker.PurgeRetention(ctx, 1000); err != nil {
		t.Fatal(err)
	}
	var timeout string
	if err := pool.QueryRow(ctx, "SHOW statement_timeout").Scan(&timeout); err != nil || timeout != "5s" {
		t.Fatal("worker timeout leaked", timeout, err)
	}
}

func TestAccountDeletionDefersBlockedAccount(t *testing.T) {
	f := newBudgetFixture(t)
	first, second := f.register(), f.register()
	for _, user := range []budgetUser{first, second} {
		f.check(f.send("POST", deletePath, user.token, "close", deleteBody), 202, "")
	}
	f.exec(`UPDATE amuniva.users SET deletion_scheduled_at=now()-CASE WHEN id=$1 THEN interval '2 days' ELSE interval '1 day' END WHERE id IN ($1,$2)`, first.user, second.user)
	ctx := t.Context()
	worker := db.NewOutboxStore(spaceTestPool(t, "DB_TEST_WORKER_URL"))
	// Hold a conflicting row lock until PostgreSQL reports lock_timeout. The
	// failed account must remain intact and ineligible after releasing the lock.
	tx, err := f.owner.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err = tx.Exec(ctx, "SELECT id FROM amuniva.spaces WHERE id=$1 FOR UPDATE", first.space); err != nil {
		t.Fatal(err)
	}
	if done, err := worker.PurgeDueAccount(ctx); done || !errors.Is(err, outbox.ErrPurgeDeferred) {
		t.Fatal("expected deferral", err)
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	deletionAssert(t, f, `SELECT purge_attempts=1 AND purge_next_attempt_at BETWEEN now()+interval '59 minutes' AND now()+interval '1 hour'
	AND purged_at IS NULL AND EXISTS(SELECT FROM amuniva.user_credentials WHERE user_id=$1)
	FROM amuniva.users WHERE id=$1`, first.user)
	if done, err := worker.PurgeDueAccount(ctx); !done || err != nil {
		t.Fatal("blocked queue", err)
	}
	deletionAssert(t, f, "SELECT purged_at IS NOT NULL FROM amuniva.users WHERE id=$1", second.user)
	if done, err := worker.PurgeDueAccount(ctx); done || err != nil {
		t.Fatal("premature attempt", err)
	}
	f.exec("UPDATE amuniva.users SET purge_next_attempt_at=now()-interval '1 minute' WHERE id=$1", first.user)
	if done, err := worker.PurgeDueAccount(ctx); !done || err != nil {
		t.Fatal("failed to resume", err)
	}
	deletionAssert(t, f, "SELECT purged_at IS NOT NULL AND purge_attempts=0 AND purge_next_attempt_at IS NULL FROM amuniva.users WHERE id=$1", first.user)
}
