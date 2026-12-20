//go:build integration

package main

import (
	"fmt"
	"testing"
)

func TestSharedExpenseAdministrativeClosure(t *testing.T) {
	f := newBudgetFixture(t)
	admin, member, outsider := f.register(), f.register(), f.register()
	f.exec("UPDATE amuniva.users SET email_verified_at = now() WHERE id = $1", member.user)
	home := createHouseholdFixture(t, f, admin, "admin-close-home", `{"name":"Casa"}`)
	addHouseholdFixtureMember(f, home.ID, member.user, "MEMBER")
	root := "/api/v1/spaces/" + home.ID
	expenses := root + "/shared-expenses"
	pendingBody := fmt.Sprintf(`{"payerId":%q,"description":"Pendiente","expenseDate":"2026-11-30","totalMinor":"100","splitMethod":"EQUAL","members":[{"userId":%q}]}`, member.user, admin.user)
	pendingResponse := f.send("POST", expenses, admin.token, "pending", pendingBody)
	f.check(pendingResponse, 201, "")
	pending := decodeBudgetFixture[struct{ ID string }](t, pendingResponse).ID

	body := fmt.Sprintf(`{"payerId":%q,"accountId":%q,"categoryId":%q,"description":"Anulación","expenseDate":"2026-11-30","totalMinor":"100","splitMethod":"EQUAL","members":[{"userId":%q},{"userId":%q}]}`,
		admin.user, f.account(admin, "BANK", "0"), f.category(admin, "EXPENSE", 0), admin.user, member.user)
	confirmed := f.send("POST", expenses, admin.token, "fund", body)
	f.check(confirmed, 201, "")
	voiding := decodeBudgetFixture[struct{ ID string }](t, confirmed).ID
	send := func(actor budgetUser, expense, key, action string, status int, reason string) {
		t.Helper()
		f.check(f.send("POST", expenses+"/"+expense+"/commands", actor.token, key, fmt.Sprintf(`{"action":%q}`, action)), status, reason)
	}
	accept := fmt.Sprintf(`{"action":"ACCEPT","categoryId":%q}`, f.category(member, "EXPENSE", 0))
	f.check(f.send("POST", expenses+"/"+voiding+"/commands", member.token, "accept", accept), 200, "")
	send(admin, voiding, "void", "VOID", 200, "")
	send(admin, pending, "payer-present", "ADMIN_CLOSE", 409, "SHARED_EXPENSE_STATE_CONFLICT")
	send(admin, voiding, "member-present", "ADMIN_CLOSE", 409, "SHARED_EXPENSE_STATE_CONFLICT")
	send(member, voiding, "not-admin", "ADMIN_CLOSE", 403, "FORBIDDEN")
	send(outsider, voiding, "outsider", "ADMIN_CLOSE", 404, "NOT_FOUND")

	f.check(f.send("DELETE", root+"/membership", member.token, "", ""), 204, "")
	personalJournal := func() int64 {
		t.Helper()
		var count int64
		if err := f.owner.QueryRow(t.Context(), "SELECT count(*) FROM amuniva.journal_entries WHERE space_id = $1", member.space).Scan(&count); err != nil {
			t.Fatal(err)
		}
		return count
	}
	count := personalJournal()
	send(admin, pending, "close-pending", "ADMIN_CLOSE", 200, "")
	send(admin, voiding, "close-voiding", "ADMIN_CLOSE", 200, "")
	send(admin, voiding, "close-voiding", "ADMIN_CLOSE", 200, "")
	if personalJournal() != count {
		t.Fatal("administrative closure wrote in participant's ledger")
	}
	assertHouseholdReconciliation(t, f, home.ID, admin, member)
	send(member, voiding, "inactive-confirm", "CONFIRM_ADMIN_VOID", 404, "NOT_FOUND")

	inbox := f.send("GET", "/api/v1/me/shared-expense-inbox", member.token, "", "")
	f.check(inbox, 200, "")
	items := decodeBudgetFixture[struct {
		Items []struct{ ExpenseID, Action string }
	}](t, inbox).Items
	if len(items) != 1 || items[0].ExpenseID != voiding || items[0].Action != "ADMIN_VOID_CONFIRMATION" {
		t.Fatalf("unexpected administrative reversal tasks: %+v", items)
	}
	personal := "/api/v1/me/shared-expense-inbox/" + home.ID + "/" + voiding + "/confirm-void"
	f.check(f.send("POST", personal, admin.token, "not-holder", ""), 404, "NOT_FOUND")
	f.check(f.send("POST", personal, outsider.token, "outsider", ""), 404, "NOT_FOUND")
	f.check(f.send("POST", personal, member.token, "personal-confirm", ""), 204, "")
	f.check(f.send("POST", personal, member.token, "personal-confirm", ""), 204, "")
	assertLifecycleAudit(t, f, home.ID, pending, "SHARED_EXPENSE_ADMIN_CLOSED", admin.user, "", "")
	assertLifecycleAudit(t, f, home.ID, voiding, "SHARED_EXPENSE_ADMIN_VOID_CONFIRMED", member.user, admin.user, "")
	assertLifecycleAudit(t, f, home.ID, member.user, "HOUSEHOLD_MEMBER_LEFT", member.user, "", "")
	if personalJournal() != count+1 {
		t.Fatal("participant confirmation did not record a unique contra-entry")
	}
	assertHouseholdReconciliation(t, f, home.ID, admin, member)
}
