//go:build integration

package main

import (
	"encoding/base64"
	"fmt"
	"slices"
	"strings"
	"testing"
)

type contractInboxItem struct {
	ExpenseID            string  `json:"expenseId"`
	HouseholdID          string  `json:"householdId"`
	Description          string  `json:"description"`
	ExpenseDate          string  `json:"expenseDate"`
	TotalMinor           string  `json:"totalMinor"`
	PayerID              string  `json:"payerId"`
	PayerName            *string `json:"payerName"`
	AllocationMinor      *string `json:"allocationMinor"`
	Action               string  `json:"action"`
	AdjustmentOf         string
	DeltaMinor           string
	AllocationDeltaMinor string
}

func contractInbox(t *testing.T, f budgetFixture, user budgetUser, suffix string) []contractInboxItem {
	t.Helper()
	response := f.send("GET", "/api/v1/me/shared-expense-inbox"+suffix, user.token, "", "")
	f.check(response, 200, "")
	return decodeBudgetFixture[struct{ Items []contractInboxItem }](t, response).Items
}

func TestSharedExpenseContractExposesRegistrarAndInboxContext(t *testing.T) {
	f := newBudgetFixture(t)
	registrar, payer, outsider := f.register(), f.register(), f.register()
	f.exec("UPDATE amuniva.users SET display_name = $1 WHERE id = $2", "Registrar Visible", registrar.user)
	f.exec("UPDATE amuniva.users SET display_name = $1 WHERE id = $2", "Payer Visible", payer.user)
	home := createHouseholdFixture(t, f, registrar, "contract-home", `{"name":"Casa"}`)
	addHouseholdFixtureMember(f, home.ID, payer.user, "MEMBER")
	path := "/api/v1/spaces/" + home.ID + "/shared-expenses"

	body := fmt.Sprintf(`{"payerId":%q,"description":"Compra contexto","expenseDate":"2026-11-30","totalMinor":"1001",
		"splitMethod":"EQUAL","members":[{"userId":%q},{"userId":%q}]}`, payer.user, payer.user, registrar.user)
	created := f.send("POST", path, registrar.token, "contract-pending", body)
	f.check(created, 201, "")
	id := decodeBudgetFixture[struct{ ID string }](t, created).ID

	type expense struct {
		ID               string  `json:"id"`
		PayerID          string  `json:"payerId"`
		RegisteredByID   string  `json:"registeredById"`
		RegisteredByName *string `json:"registeredByName"`
		Status           string  `json:"status"`
	}
	detail := f.send("GET", path+"/"+id, payer.token, "", "")
	f.check(detail, 200, "")
	got := decodeBudgetFixture[expense](t, detail)
	if got.PayerID != payer.user || got.RegisteredByID != registrar.user || got.Status != "PENDING_PAYER" ||
		got.RegisteredByName == nil || *got.RegisteredByName != "Registrar Visible" {
		t.Fatalf("detail does not identify the registrar: %+v", got)
	}
	checkPrivacySentinels(t, detail, []string{registrar.space, payer.space, "accountId", "journalEntryId"})
	list := f.send("GET", path, registrar.token, "", "")
	f.check(list, 200, "")
	items := decodeBudgetFixture[struct{ Items []expense }](t, list).Items
	if len(items) != 1 || items[0].RegisteredByID != registrar.user {
		t.Fatalf("list does not identify the registrar: %+v", items)
	}

	inbox := contractInbox(t, f, payer, "")
	if len(inbox) != 1 {
		t.Fatalf("payer inbox: %+v", inbox)
	}
	item := inbox[0]
	if item.ExpenseID != id || item.HouseholdID != home.ID || item.Action != "PAYER_RESPONSE" ||
		item.Description != "Compra contexto" || item.ExpenseDate != "2026-11-30" || item.TotalMinor != "1001" ||
		item.PayerID != payer.user || item.PayerName == nil || *item.PayerName != "Payer Visible" ||
		item.AllocationMinor == nil || (*item.AllocationMinor != "500" && *item.AllocationMinor != "501") {
		t.Fatalf("payer inbox lacks expense context or own share: %+v", item)
	}
	if got := contractInbox(t, f, registrar, ""); len(got) != 0 {
		t.Fatalf("registrar must not receive the payer task: %+v", got)
	}
	if got := contractInbox(t, f, outsider, ""); len(got) != 0 {
		t.Fatalf("outsider inbox: %+v", got)
	}

	command := path + "/" + id + "/commands"
	member := f.register()
	addHouseholdFixtureMember(f, home.ID, member.user, "MEMBER")
	account := f.account(member, "BANK", "10")
	for _, action := range []string{"CONFIRM_PAYER", "REJECT_PAYER", "VOID"} {
		t.Run(action, func(t *testing.T) {
			f := f
			f.t = t
			body := fmt.Sprintf(`{"action":%q}`, action)
			if action == "CONFIRM_PAYER" {
				body = fmt.Sprintf(`{"action":%q,"accountId":%q}`, action, account)
			}
			checkPrivacy404(t, f, f.send("POST", command, member.token, "denied", body),
				f.send("POST", path+"/"+privacyMissingID+"/commands", member.token, "missing", body))
		})
	}
	// Confirming as payer always needs an own funding account; external payment is gone.
	payerCategory := f.category(payer, "EXPENSE", 0)
	noAccount := f.send("POST", command, payer.token, "contract-confirm-unfunded", `{"action":"CONFIRM_PAYER"}`)
	f.check(noAccount, 400, "VALIDATION_FAILED")
	if !strings.Contains(noAccount.Body.String(), `"fields":["accountId"]`) {
		t.Fatalf("a payer confirmation without account must report accountId: %s", noAccount.Body)
	}
	f.check(f.send("POST", command, payer.token, "contract-confirm-external", `{"action":"CONFIRM_PAYER","externalPayment":true}`), 400, "VALIDATION_FAILED")
	f.check(f.send("POST", command, payer.token, "contract-confirm-foreign-account", fmt.Sprintf(`{"action":"CONFIRM_PAYER","accountId":%q,"categoryId":%q}`, f.account(registrar, "BANK", "0"), payerCategory)),
		400, "VALIDATION_FAILED")
	confirm := fmt.Sprintf(`{"action":"CONFIRM_PAYER","accountId":%q,"categoryId":%q}`, f.account(payer, "BANK", "0"), payerCategory)
	f.check(f.send("POST", command, payer.token, "contract-confirm", confirm), 200, "")
	f.check(f.send("POST", command, registrar.token, "late-registrar-void", `{"action":"VOID"}`), 404, "NOT_FOUND")
	item = contractInbox(t, f, registrar, "")[0]
	if item.Action != "ALLOCATION_RESPONSE" || item.PayerID != payer.user || item.AllocationMinor == nil {
		t.Fatalf("participant inbox lacks context: %+v", item)
	}
	// A state the expense no longer admits is a documented 409.
	f.check(f.send("POST", command, payer.token, "contract-confirm-again", confirm),
		409, "SHARED_EXPENSE_STATE_CONFLICT")
	f.check(f.send("POST", command, registrar.token, "contract-early-confirm-void", `{"action":"CONFIRM_VOID"}`),
		409, "SHARED_EXPENSE_STATE_CONFLICT")

	// The registrar who is not the payer can void while the payer has not answered.
	pending := f.send("POST", path, registrar.token, "contract-pending-void", body)
	f.check(pending, 201, "")
	pendingID := decodeBudgetFixture[struct{ ID string }](t, pending).ID
	f.check(f.send("POST", path+"/"+pendingID+"/commands", registrar.token, "contract-registrar-void", `{"action":"VOID"}`), 200, "")
	f.check(f.send("POST", path+"/"+pendingID+"/commands", registrar.token, "contract-registrar-void", `{"action":"VOID"}`), 200, "")
}

func TestSharedExpenseInboxNeverCrossesHouseholds(t *testing.T) {
	f := newBudgetFixture(t)
	adminA, payerA, adminB, payerB, outsider := f.register(), f.register(), f.register(), f.register(), f.register()
	homeA := createHouseholdFixture(t, f, adminA, "inbox-a", `{"name":"A"}`)
	homeB := createHouseholdFixture(t, f, adminB, "inbox-b", `{"name":"B"}`)
	addHouseholdFixtureMember(f, homeA.ID, payerA.user, "MEMBER")
	addHouseholdFixtureMember(f, homeB.ID, payerB.user, "MEMBER")
	register := func(home householdResponse, registrar, payer budgetUser, key, description string) string {
		t.Helper()
		body := fmt.Sprintf(`{"payerId":%q,"description":%q,"expenseDate":"2026-11-30","totalMinor":"200","splitMethod":"EQUAL",
			"members":[{"userId":%q},{"userId":%q}]}`, payer.user, description, payer.user, registrar.user)
		response := f.send("POST", "/api/v1/spaces/"+home.ID+"/shared-expenses", registrar.token, key, body)
		f.check(response, 201, "")
		return decodeBudgetFixture[struct{ ID string }](t, response).ID
	}
	expenseA := register(homeA, adminA, payerA, "inbox-expense-a", "Solo hogar A")
	expenseB := register(homeB, adminB, payerB, "inbox-expense-b", "Solo hogar B")

	for _, tc := range []struct {
		name         string
		user         budgetUser
		wantID, home string
	}{
		{"payer A", payerA, expenseA, homeA.ID},
		{"payer B", payerB, expenseB, homeB.ID},
	} {
		items := contractInbox(t, f, tc.user, "")
		if len(items) != 1 || items[0].ExpenseID != tc.wantID || items[0].HouseholdID != tc.home {
			t.Fatalf("%s inbox crossed households: %+v", tc.name, items)
		}
	}
	for name, user := range map[string]budgetUser{"admin A": adminA, "admin B": adminB, "outsider": outsider} {
		if items := contractInbox(t, f, user, ""); len(items) != 0 {
			t.Fatalf("%s received a task that is not theirs: %+v", name, items)
		}
	}
	const inbox = "/api/v1/me/shared-expense-inbox?before="
	for _, id := range []string{expenseB, expenseA, privacyMissingID} {
		f.check(f.send("GET", inbox+id, adminA.token, "", ""), 400, "VALIDATION_FAILED")
		cursor := base64.RawURLEncoding.EncodeToString([]byte("2026-11-30" + id))
		if items := contractInbox(t, f, adminA, "?before="+cursor); len(items) != 0 {
			t.Fatalf("foreign ordering key disclosed tasks: %+v", items)
		}
	}
	f.check(f.send("GET", "/api/v1/spaces/"+homeA.ID+"/shared-expenses/"+expenseB, adminA.token, "", ""), 404, "NOT_FOUND")
}

func TestHouseholdDefaultSplitRejectsInvalidWeights(t *testing.T) {
	f := newBudgetFixture(t)
	admin, member, retired, outsider := f.register(), f.register(), f.register(), f.register()
	home := createHouseholdFixture(t, f, admin, "split-invalid", `{"name":"Casa"}`)
	addHouseholdFixtureMember(f, home.ID, member.user, "MEMBER")
	addHouseholdFixtureMember(f, home.ID, retired.user, "MEMBER")
	f.check(f.send("DELETE", "/api/v1/spaces/"+home.ID+"/members/"+retired.user, admin.token, "", ""), 204, "")
	path := "/api/v1/spaces/" + home.ID + "/shared-expenses/default-split"
	weight := func(user string, basis int) string { return fmt.Sprintf(`{"userId":%q,"basisPoints":%d}`, user, basis) }
	rule := func(method string, weights ...string) string {
		list := ""
		for i, w := range weights {
			if i > 0 {
				list += ","
			}
			list += w
		}
		return fmt.Sprintf(`{"splitMethod":%q,"weights":[%s]}`, method, list)
	}
	const unknownUser = "0193d88a-9e4b-7ade-9856-a9c7ba23e6f1"
	seven := make([]string, 7)
	for i := range seven {
		seven[i] = weight(unknownUser, 1000)
	}
	for name, body := range map[string]string{
		"sum below 10000":          rule("PERCENT", weight(admin.user, 5000), weight(member.user, 4999)),
		"sum above 10000":          rule("PERCENT", weight(admin.user, 5000), weight(member.user, 5001)),
		"negative weight":          rule("PERCENT", weight(admin.user, -1), weight(member.user, 10001)),
		"weight above range":       rule("PERCENT", weight(admin.user, 10001)),
		"duplicate member":         rule("PERCENT", weight(admin.user, 5000), weight(admin.user, 5000)),
		"equal with weights":       rule("EQUAL", weight(admin.user, 10000)),
		"percent without weights":  rule("PERCENT"),
		"unknown method":           rule("AMOUNTS", weight(admin.user, 10000)),
		"more than six weights":    rule("PERCENT", seven...),
		"non member":               rule("PERCENT", weight(outsider.user, 10000)),
		"retired member":           rule("PERCENT", weight(admin.user, 5000), weight(retired.user, 5000)),
		"retired member alone":     rule("PERCENT", weight(retired.user, 10000)),
		"weight beyond int32":      rule("PERCENT", weight(admin.user, 4294967296)),
		"malformed member id":      `{"splitMethod":"PERCENT","weights":[{"userId":"not-a-uuid","basisPoints":10000}]}`,
		"missing weights property": `{"splitMethod":"EQUAL"}`,
	} {
		response := f.send("PUT", path, admin.token, "", body)
		if response.Code != 400 {
			t.Fatalf("%s: want 400, got %d: %s", name, response.Code, response.Body)
		}
	}
	f.check(f.send("PUT", path, admin.token, "", rule("PERCENT", weight(admin.user, 5000), weight(retired.user, 5000))), 400, "VALIDATION_FAILED")
	f.check(f.send("PUT", path, admin.token, "", rule("PERCENT", weight(admin.user, 6000), weight(member.user, 4000))), 204, "")
}

func TestSharedExpenseInboxCursorSurvivesTaskResolution(t *testing.T) {
	f := newBudgetFixture(t)
	payer, registrar := f.register(), f.register()
	home := createHouseholdFixture(t, f, registrar, "inbox-cursor", `{"name":"Casa"}`)
	addHouseholdFixtureMember(f, home.ID, payer.user, "MEMBER")
	path := "/api/v1/spaces/" + home.ID + "/shared-expenses"
	body := fmt.Sprintf(`{"payerId":%q,"description":"Compra","expenseDate":"2026-11-30","totalMinor":"100",
		"splitMethod":"EQUAL","members":[{"userId":%q},{"userId":%q}]}`, payer.user, payer.user, registrar.user)
	var ids []string
	for i := range 53 {
		response := f.send("POST", path, registrar.token, fmt.Sprintf("inbox-task-%d", i), body)
		f.check(response, 201, "")
		ids = append(ids, decodeBudgetFixture[struct{ ID string }](t, response).ID)
	}
	slices.Sort(ids)
	slices.Reverse(ids)
	inbox := f.send("GET", "/api/v1/me/shared-expense-inbox", payer.token, "", "")
	f.check(inbox, 200, "")
	page := decodeBudgetFixture[struct {
		Items      []contractInboxItem
		NextCursor *string
	}](t, inbox)
	if len(page.Items) != 50 || page.NextCursor == nil {
		t.Fatalf("expected full first page and cursor, got %d items, cursor %v", len(page.Items), page.NextCursor)
	}
	for i, item := range page.Items {
		if item.ExpenseID != ids[i] {
			t.Fatalf("unexpected task at %d: %s", i, item.ExpenseID)
		}
	}
	next := func() []string {
		var result []string
		for _, item := range contractInbox(t, f, payer, "?before="+*page.NextCursor) {
			result = append(result, item.ExpenseID)
		}
		return result
	}
	if got := next(); !slices.Equal(got, ids[50:]) {
		t.Fatalf("unexpected second page: %v", got)
	}
	f.check(f.send("POST", path+"/"+ids[49]+"/commands", payer.token, "resolve-boundary", `{"action":"REJECT_PAYER"}`), 200, "")
	if got := next(); !slices.Equal(got, ids[50:]) {
		t.Fatalf("second page changed after resolving the boundary: %v", got)
	}
}
