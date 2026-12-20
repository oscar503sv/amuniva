//go:build integration

package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestSharedExpenseDateUsesRegistrarProfileAndReplays(t *testing.T) {
	f := newBudgetFixture(t)
	registrar, payer := f.register(), f.register()
	home := createHouseholdFixture(t, f, registrar, "create-home", `{"name":"Casa"}`)
	addHouseholdFixtureMember(f, home.ID, payer.user, "MEMBER")
	f.exec("UPDATE amuniva.users SET time_zone = 'UTC' WHERE id = $1", payer.user)

	path := "/api/v1/spaces/" + home.ID + "/shared-expenses"
	body := func(date string) string {
		return fmt.Sprintf(`{"payerId":%q,"description":"Compra","expenseDate":%q,"totalMinor":"100","splitMethod":"EQUAL","members":[{"userId":%q}]}`,
			payer.user, date, registrar.user)
	}
	future := f.send("POST", path, registrar.token, "zone-boundary", body("2026-12-01"))
	f.check(future, 400, "VALIDATION_FAILED")
	details := decodeBudgetFixture[struct {
		Error struct {
			Details struct {
				Fields []string `json:"fields"`
			} `json:"details"`
		} `json:"error"`
	}](t, future)
	if !slices.Equal(details.Error.Details.Fields, []string{"expenseDate"}) {
		t.Fatalf("unexpected validation fields %v", details.Error.Details.Fields)
	}
	f.check(f.send("POST", path, registrar.token, "today", body("2026-11-30")), 201, "")
	f.check(f.send("POST", path, registrar.token, "yesterday", body("2026-11-29")), 201, "")

	f.exec("UPDATE amuniva.users SET time_zone = 'UTC' WHERE id = $1", registrar.user)
	created := f.send("POST", path, registrar.token, "zone-boundary", body("2026-12-01"))
	f.check(created, 201, "")
	f.exec("UPDATE amuniva.users SET time_zone = 'America/El_Salvador' WHERE id = $1", registrar.user)
	replay := f.send("POST", path, registrar.token, "zone-boundary", body("2026-12-01"))
	f.check(replay, 201, "")
	if replay.Body.String() != created.Body.String() {
		t.Fatalf("replay differs from registration")
	}
	f.check(f.send("POST", path, registrar.token, "zone-boundary", body("2026-11-30")), 409, "IDEMPOTENCY_KEY_REUSED")

	id := decodeBudgetFixture[struct{ ID string }](t, created).ID
	var auditCount, outboxCount int
	if err := f.owner.QueryRow(t.Context(), `
		SELECT
		    (SELECT count(*) FROM amuniva.audit_events
		     WHERE resource_id = $1 AND space_id = $2 AND actor_user_id = $3
		       AND action = 'SHARED_EXPENSE_REGISTERED' AND resource_type = 'SHARED_EXPENSE'),
		    (SELECT count(*) FROM amuniva.outbox_events
		     WHERE aggregate_public_id = $1 AND aggregate_type = 'shared_expense'
		       AND event_type = 'household.shared_expense.changed'
		       AND payload = jsonb_build_object('expense_id', $1::uuid, 'household_id', $2::uuid))`,
		id, home.ID, registrar.user).Scan(&auditCount, &outboxCount); err != nil {
		t.Fatal(err)
	}
	if auditCount != 1 || outboxCount != 1 {
		t.Fatalf("registration and replay produced %d audit records and %d outbox events", auditCount, outboxCount)
	}

	f.check(f.send("POST", path+"/"+id+"/commands", payer.token, "confirm-external",
		`{"action":"CONFIRM_PAYER","externalPayment":true}`), 200, "")
	f.check(f.send("POST", path+"/"+id+"/commands", payer.token, "confirm-external",
		`{"action":"REJECT_PAYER"}`), 409, "IDEMPOTENCY_KEY_REUSED")
	var categoryID string
	if err := f.runtime.QueryRow(t.Context(), `
		SELECT public_id::text FROM amuniva.transaction_categories
		WHERE space_id = $1 AND kind = 'EXPENSE' AND active ORDER BY id LIMIT 1`, registrar.space).Scan(&categoryID); err != nil {
		t.Fatal(err)
	}
	f.check(f.send("POST", path+"/"+id+"/commands", registrar.token, "accept",
		fmt.Sprintf(`{"action":"ACCEPT","categoryId":%q}`, categoryID)), 200, "")
	var effectiveDate string
	if err := f.owner.QueryRow(t.Context(), `
		SELECT to_char(j.effective_date, 'YYYY-MM-DD')
		FROM amuniva.shared_expense_postings p
		JOIN amuniva.shared_expenses e ON e.id = p.expense_id
		JOIN amuniva.journal_entries j ON j.id = p.journal_entry_id AND j.space_id = p.personal_space_id
		WHERE e.public_id = $1 AND p.actor_user_id = $2`, id, registrar.user).Scan(&effectiveDate); err != nil {
		t.Fatal(err)
	}
	if effectiveDate != "2026-12-01" {
		t.Fatalf("posting date = %q, want stored expense date", effectiveDate)
	}
	f.exec("UPDATE amuniva.users SET display_name = $1 WHERE id = $2", "Pagador visible", payer.user)
	detail := f.send("GET", path+"/"+id, payer.token, "", "")
	f.check(detail, 200, "")
	snapshot := decodeBudgetFixture[struct {
		ID          string `json:"id"`
		PayerName   string `json:"payerName"`
		ExpenseDate string `json:"expenseDate"`
		TotalMinor  string `json:"totalMinor"`
		Status      string `json:"status"`
		Allocations []struct {
			Status string `json:"status"`
		} `json:"allocations"`
	}](t, detail)
	if snapshot.ID != id || snapshot.PayerName != "Pagador visible" || snapshot.ExpenseDate != "2026-12-01" ||
		snapshot.TotalMinor != "100" || snapshot.Status != "CONFIRMED" ||
		len(snapshot.Allocations) != 1 || snapshot.Allocations[0].Status != "ACCEPTED" {
		t.Fatalf("unexpected shared projection: %+v", snapshot)
	}
	list := f.send("GET", path, payer.token, "", "")
	f.check(list, 200, "")
	for _, response := range []string{detail.Body.String(), list.Body.String()} {
		for _, private := range []string{categoryID, registrar.space, payer.space, "accountId", "journalEntryId", "balance"} {
			if strings.Contains(response, private) {
				t.Fatalf("shared projection exposed private value %q", private)
			}
		}
	}
	page := decodeBudgetFixture[struct {
		Items      []struct{ ID string }
		NextCursor *string
	}](t, list)
	if len(page.Items) != 3 || page.Items[0].ID != id || page.NextCursor != nil {
		t.Fatalf("unexpected shared expenses page: %+v", page)
	}

	outsider := f.register()
	other := createHouseholdFixture(t, f, outsider, "other-household", `{"name":"Otra casa"}`)
	otherPath := "/api/v1/spaces/" + other.ID + "/shared-expenses"
	f.check(f.send("GET", otherPath+"/"+id, outsider.token, "", ""), 404, "NOT_FOUND")
	f.check(f.send("GET", path+"/"+id, outsider.token, "", ""), 404, "NOT_FOUND")

}

func TestHouseholdDefaultSplitRule(t *testing.T) {
	f := newBudgetFixture(t)
	admin, member, outsider := f.register(), f.register(), f.register()
	home := createHouseholdFixture(t, f, admin, "new-household", `{"name":"Casa"}`)
	addHouseholdFixtureMember(f, home.ID, member.user, "MEMBER")
	expenses := "/api/v1/spaces/" + home.ID + "/shared-expenses"
	path := expenses + "/default-split"
	get := func(user budgetUser, want string) {
		t.Helper()
		response := f.send("GET", path, user.token, "", "")
		f.check(response, 200, "")
		if got := response.Body.String(); got != want+"\n" {
			t.Fatalf("rule = %s, want %s", got, want)
		}
	}
	const equal = `{"splitMethod":"EQUAL","weights":[]}`
	get(member, equal)
	f.check(f.send("GET", path, outsider.token, "", ""), 404, "NOT_FOUND")
	f.check(f.send("PUT", path, outsider.token, "", equal), 404, "NOT_FOUND")
	f.check(f.send("PUT", path, member.token, "", equal), 403, "FORBIDDEN")

	registered := f.send("POST", expenses, admin.token, "before-rule",
		fmt.Sprintf(`{"payerId":%q,"externalPayment":true,"description":"Compra","expenseDate":"2026-11-30","totalMinor":"100","splitMethod":"EQUAL","members":[{"userId":%q},{"userId":%q}]}`, admin.user, admin.user, member.user))
	f.check(registered, 201, "")
	id := decodeBudgetFixture[struct{ ID string }](t, registered).ID

	weights := func(user string, basis int) string {
		return fmt.Sprintf(`{"splitMethod":"PERCENT","weights":[{"userId":%q,"basisPoints":%d}]}`, user, basis)
	}
	f.check(f.send("PUT", path, admin.token, "", weights(member.user, 9999)), 400, "VALIDATION_FAILED")
	f.check(f.send("PUT", path, admin.token, "", weights(outsider.user, 10000)), 400, "VALIDATION_FAILED")
	valid := weights(member.user, 10000)
	f.check(f.send("PUT", path, admin.token, "", valid), 204, "")
	get(member, valid)

	var method string
	var amounts []int64
	if err := f.runtime.QueryRow(t.Context(), `
		SELECT e.split_method, array_agg(a.amount_minor ORDER BY a.member_order)
		FROM amuniva.shared_expenses AS e
		JOIN amuniva.shared_expense_allocations AS a ON a.expense_id = e.id
		WHERE e.public_id = $1 GROUP BY e.id`, id).Scan(&method, &amounts); err != nil {
		t.Fatal(err)
	}
	if method != "EQUAL" || !slices.Equal(amounts, []int64{50, 50}) {
		t.Fatalf("rule update changed past expense: %s %v", method, amounts)
	}
	f.check(f.send("DELETE", "/api/v1/spaces/"+home.ID+"/members/"+member.user, admin.token, "", ""), 204, "")
	f.check(f.send("GET", path, member.token, "", ""), 404, "NOT_FOUND")
	get(admin, equal)
}

func TestHouseholdSharedExpenseContributions(t *testing.T) {
	f := newBudgetFixture(t)
	payer, member, outsider := f.register(), f.register(), f.register()
	home := createHouseholdFixture(t, f, payer, "new-contributions-home", `{"name":"Casa"}`)
	addHouseholdFixtureMember(f, home.ID, member.user, "MEMBER")
	path := "/api/v1/spaces/" + home.ID + "/shared-expenses"
	type line struct {
		UserID         string `json:"userId"`
		PaidMinor      string `json:"paidMinor"`
		AllocatedMinor string `json:"allocatedMinor"`
		NetMinor       string `json:"netMinor"`
	}
	check := func(expected ...line) {
		t.Helper()
		response := f.send("GET", path+"/contributions", member.token, "", "")
		f.check(response, 200, "")
		rows := decodeBudgetFixture[[]line](t, response)
		if !slices.Equal(rows, expected) {
			t.Fatalf("contributions = %+v, want %+v", rows, expected)
		}
	}
	f.check(f.send("GET", path+"/contributions", outsider.token, "", ""), 404, "NOT_FOUND")
	check(line{payer.user, "0", "0", "0"}, line{member.user, "0", "0", "0"})

	register := func(actor budgetUser, key string, external string) string {
		t.Helper()
		body := fmt.Sprintf(`{"payerId":%q,%s"description":"Compra","expenseDate":"2026-11-30","totalMinor":"101","splitMethod":"EQUAL","members":[{"userId":%q},{"userId":%q}]}`, payer.user, external, payer.user, member.user)
		response := f.send("POST", path, actor.token, key, body)
		f.check(response, 201, "")
		return decodeBudgetFixture[struct{ ID string }](t, response).ID
	}
	id := register(payer, "confirmed", `"externalPayment":true,`)
	register(member, "pending", "")
	check(line{payer.user, "101", "51", "50"}, line{member.user, "0", "50", "-50"})

	f.check(f.send("POST", path+"/"+id+"/commands", member.token, "dispute", `{"action":"REJECT"}`), 200, "")
	check(line{payer.user, "101", "51", "50"}, line{member.user, "0", "50", "-50"})

	f.check(f.send("POST", path+"/"+id+"/commands", payer.token, "void", `{"action":"VOID"}`), 200, "")
	check(line{payer.user, "0", "0", "0"}, line{member.user, "0", "0", "0"})
}

func TestSharedExpenseInboxOnlyShowsOwnPendingActions(t *testing.T) {
	f := newBudgetFixture(t)
	registrar, payer, outsider := f.register(), f.register(), f.register()
	home := createHouseholdFixture(t, f, registrar, "inbox-home", `{"name":"Casa"}`)
	addHouseholdFixtureMember(f, home.ID, payer.user, "MEMBER")
	path := "/api/v1/spaces/" + home.ID + "/shared-expenses"
	body := fmt.Sprintf(`{"payerId":%q,"description":"Compra para bandeja","expenseDate":"2026-11-30","totalMinor":"100","splitMethod":"EQUAL","members":[{"userId":%q}]}`, payer.user, registrar.user)
	created := f.send("POST", path, registrar.token, "pending-inbox", body)
	f.check(created, 201, "")
	id := decodeBudgetFixture[struct{ ID string }](t, created).ID
	var categoryID string
	if err := f.runtime.QueryRow(t.Context(), `
		SELECT public_id::text FROM amuniva.transaction_categories
		WHERE space_id = $1 AND kind = 'EXPENSE' AND active ORDER BY id LIMIT 1`, registrar.space).Scan(&categoryID); err != nil {
		t.Fatal(err)
	}
	check := func(user budgetUser, action string) {
		t.Helper()
		response := f.send("GET", "/api/v1/me/shared-expense-inbox", user.token, "", "")
		f.check(response, 200, "")
		checkPrivacySentinels(t, response, []string{categoryID, registrar.space, payer.space, "journalEntryId", "accountId"})
		page := decodeBudgetFixture[struct {
			Items []struct {
				ExpenseID   string `json:"expenseId"`
				HouseholdID string `json:"householdId"`
				Action      string `json:"action"`
			} `json:"items"`
		}](t, response)
		if action == "" {
			if len(page.Items) != 0 {
				t.Fatal("inbox exposed an unrelated pending action")
			}
			return
		}
		if len(page.Items) != 1 || page.Items[0].ExpenseID != id || page.Items[0].HouseholdID != home.ID || page.Items[0].Action != action {
			t.Fatalf("unexpected inbox action: %+v", page)
		}
	}

	check(payer, "PAYER_RESPONSE")
	check(registrar, "")
	check(outsider, "")
	command := path + "/" + id + "/commands"
	f.check(f.send("POST", command, payer.token, "inbox-confirm", `{"action":"CONFIRM_PAYER","externalPayment":true}`), 200, "")
	check(payer, "")
	check(registrar, "ALLOCATION_RESPONSE")
	f.check(f.send("POST", command, registrar.token, "inbox-accept", fmt.Sprintf(`{"action":"ACCEPT","categoryId":%q}`, categoryID)), 200, "")
	check(registrar, "")
	f.check(f.send("POST", command, payer.token, "inbox-void", `{"action":"VOID"}`), 200, "")
	check(registrar, "ALLOCATION_VOID_CONFIRMATION")
	f.check(f.send("POST", command, registrar.token, "inbox-confirm-void", `{"action":"CONFIRM_VOID"}`), 200, "")
	check(registrar, "")
	activityPath := registrar.path() + "/shared-expense-activity"
	f.check(f.send("GET", activityPath, payer.token, "", ""), 404, "NOT_FOUND")
	f.check(f.send("GET", "/api/v1/spaces/"+home.ID+"/shared-expense-activity", registrar.token, "", ""), 404, "NOT_FOUND")
	activity := f.send("GET", activityPath, registrar.token, "", "")
	f.check(activity, 200, "")
	page := decodeBudgetFixture[struct {
		Items []struct {
			MovementID   string
			Kind         string
			CategoryID   string
			ExpenseMinor string
			FundedMinor  string
		}
	}](t, activity)
	if len(page.Items) != 2 || page.Items[0].Kind != "REVERSAL" || page.Items[0].ExpenseMinor != "-100" ||
		page.Items[1].Kind != "EXPENSE" || page.Items[1].ExpenseMinor != "100" {
		t.Fatalf("personal activity should show original and reversal: %+v", page.Items)
	}
	for _, item := range page.Items {
		if item.CategoryID != categoryID || item.FundedMinor != "0" {
			t.Fatalf("incorrect personal category or funding: %+v", item)
		}
	}
	movementPath := "/transactions/" + page.Items[1].MovementID + "/reversal"
	f.check(f.send("POST", registrar.path()+movementPath, registrar.token, "normal-shared-reversal", ""),
		409, "SHARED_EXPENSE_REVERSAL_REQUIRED")
	f.check(f.send("POST", payer.path()+movementPath, payer.token, "foreign-shared-reversal", ""),
		404, "NOT_FOUND")
	f.check(f.send("POST", path, registrar.token, "inbox-pending-removal", body), 201, "")
	f.check(f.send("DELETE", "/api/v1/spaces/"+home.ID+"/members/"+payer.user, registrar.token, "", ""), 204, "")
	check(payer, "")
}
