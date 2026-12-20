//go:build integration

package main

import (
	"fmt"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestReimbursementStateActorMatrix(t *testing.T) {
	for _, state := range []string{"PENDING_CONFIRMATION", "DISPUTED", "CONFIRMED", "CANCELLED"} {
		t.Run(state, func(t *testing.T) {
			f := newBudgetFixture(t)
			creditor, debtor, other := f.register(), f.register(), f.register()
			home := createHouseholdFixture(t, f, creditor, "matrix-home", `{"name":"Casa"}`)
			addHouseholdFixtureMember(f, home.ID, debtor.user, "MEMBER")
			addHouseholdFixtureMember(f, home.ID, other.user, "MEMBER")
			root := "/api/v1/spaces/" + home.ID
			accounts := map[string]string{
				creditor.user: f.account(creditor, "BANK", "0"),
				debtor.user:   f.account(debtor, "BANK", "0"),
				other.user:    f.account(other, "BANK", "0"),
			}
			body := fmt.Sprintf(`{"payerId":%q,"accountId":%q,"categoryId":%q,"description":"Compra","expenseDate":"2026-11-30","totalMinor":"1000","splitMethod":"EQUAL","members":[{"userId":%q},{"userId":%q}]}`,
				creditor.user, accounts[creditor.user], f.category(creditor, "EXPENSE", 0), creditor.user, debtor.user)
			expense := f.send("POST", root+"/shared-expenses", creditor.token, "fund", body)
			f.check(expense, 201, "")
			expenseID := decodeBudgetFixture[struct{ ID string }](t, expense).ID
			accept := fmt.Sprintf(`{"action":"ACCEPT","categoryId":%q}`, f.category(debtor, "EXPENSE", 0))
			f.check(f.send("POST", root+"/shared-expenses/"+expenseID+"/commands", debtor.token, "accept", accept), 200, "")
			send := func(actor budgetUser, id, key, action string) *httptest.ResponseRecorder {
				counterparty := debtor.user
				if action == "CANCEL" {
					counterparty = creditor.user
				}
				body := fmt.Sprintf(`{"action":%q,"counterpartyId":%q}`, action, counterparty)
				if action == "DISPUTE" {
					body = fmt.Sprintf(`{"action":"DISPUTE","reason":"NOT_RECEIVED","counterpartyId":%q}`, counterparty)
				}
				if action == "CONFIRM" {
					body = fmt.Sprintf(`{"action":"CONFIRM","counterpartyId":%q,"accountId":%q}`, counterparty, accounts[actor.user])
				}
				return f.send("POST", root+"/reimbursements/"+id+"/commands", actor.token, key, body)
			}
			for _, actor := range []struct {
				name string
				user budgetUser
			}{{"debtor", debtor}, {"creditor", creditor}, {"third", other}} {
				for _, action := range []string{"CONFIRM", "DISPUTE", "CANCEL"} {
					t.Run(actor.name+"/"+action, func(t *testing.T) {
						key := actor.name + "-" + action
						request := fmt.Sprintf(`{"counterpartyId":%q,"accountId":%q,"amountMinor":"1","effectiveDate":"2026-11-30"}`, creditor.user, accounts[debtor.user])
						payment := f.send("POST", root+"/reimbursements", debtor.token, key, request)
						f.check(payment, 201, "")
						id := decodeBudgetFixture[struct{ ID string }](t, payment).ID
						switch state {
						case "DISPUTED":
							f.check(send(creditor, id, key+"-prepare", "DISPUTE"), 200, "")
						case "CONFIRMED":
							f.check(send(creditor, id, key+"-prepare", "CONFIRM"), 200, "")
						case "CANCELLED":
							f.check(send(debtor, id, key+"-prepare", "CANCEL"), 200, "")
						}
						response := send(actor.user, id, key+"-act", action)
						canAct := (actor.name == "debtor" && action == "CANCEL") ||
							(actor.name == "creditor" && action != "CANCEL")
						switch {
						case !canAct:
							checkPrivacy404(t, f, response, send(actor.user, privacyMissingID, key+"-missing", action))
						case state == "PENDING_CONFIRMATION" || (state == "DISPUTED" && action == "CANCEL"):
							f.check(response, 200, "")
						default:
							f.check(response, 409, "SHARED_EXPENSE_STATE_CONFLICT")
						}
					})
				}
			}
		})
	}
}

func TestPersonalHouseholdPrivacyMatrix(t *testing.T) {
	expectedRoutes := []string{
		"GET /api/v1/me/household-balances",
		"GET /api/v1/me/shared-expense-inbox",
		"POST /api/v1/me/household-balances/{householdId}/reimbursements",
		"POST /api/v1/me/household-balances/{householdId}/reimbursements/{reimbursementId}/commands",
		"POST /api/v1/me/shared-expense-inbox/{householdId}/{expenseId}/confirm-gift",
		"POST /api/v1/me/shared-expense-inbox/{householdId}/{expenseId}/confirm-void",
	}
	var routes []string
	for _, route := range readOpenAPIRoutes(t) {
		_, path, _ := strings.Cut(route, " ")
		if strings.HasPrefix(path, "/api/v1/me/household-balances") || strings.HasPrefix(path, "/api/v1/me/shared-expense-inbox") {
			routes = append(routes, route)
		}
	}
	slices.Sort(routes)
	if !slices.Equal(routes, expectedRoutes) {
		t.Fatalf("personal settlement matrix routes = %v, want %v", routes, expectedRoutes)
	}

	f := newBudgetFixture(t)
	payer := seedPrivacyData(t, f, f.register(), "Gift payer", "712345")
	member := seedPrivacyData(t, f, f.register(), "Gift member", "612345")
	stranger := f.register()
	home := createHouseholdFixture(t, f, payer.user, "personal-privacy-home", `{"name":"household-name-sentinel"}`)
	addHouseholdFixtureMember(f, home.ID, member.user.user, "MEMBER")
	root := "/api/v1/spaces/" + home.ID
	makeExpense := func(key string) string {
		t.Helper()
		body := fmt.Sprintf(`{"payerId":%q,"accountId":%q,"categoryId":%q,"description":"description-sentinel","expenseDate":"2026-11-30","totalMinor":"100","splitMethod":"EQUAL","members":[{"userId":%q},{"userId":%q}]}`,
			payer.user.user, payer.ids["accountId"], payer.ids["categoryId"], payer.user.user, member.user.user)
		expense := f.send("POST", root+"/shared-expenses", payer.user.token, key, body)
		f.check(expense, 201, "")
		id := decodeBudgetFixture[struct{ ID string }](t, expense).ID
		body = fmt.Sprintf(`{"action":"ACCEPT","categoryId":%q}`, member.ids["categoryId"])
		f.check(f.send("POST", root+"/shared-expenses/"+id+"/commands", member.user.token, key, body), 200, "")
		return id
	}
	giftExpense := makeExpense("gift-fixture")
	makeExpense("payment-fixture")
	f.check(f.send("DELETE", root+"/membership", member.user.token, "", ""), 204, "")
	gift := fmt.Sprintf(`{"participantId":%q,"categoryId":%q}`, member.user.user, payer.ids["categoryId"])
	f.check(f.send("POST", root+"/shared-expenses/"+giftExpense+"/gift", payer.user.token, "gift", gift), 204, "")
	body := fmt.Sprintf(`{"counterpartyId":%q,"accountId":%q,"amountMinor":"10","effectiveDate":"2026-11-30"}`, payer.user.user, member.ids["accountId"])
	paymentPath := "/api/v1/me/household-balances/" + home.ID + "/reimbursements"
	payment := f.send("POST", paymentPath, member.user.token, "payment", body)
	f.check(payment, 201, "")
	paymentID := decodeBudgetFixture[struct{ ID string }](t, payment).ID
	dispute := fmt.Sprintf(`{"action":"DISPUTE","counterpartyId":%q,"reason":"WRONG_AMOUNT"}`, member.user.user)
	f.check(f.send("POST", paymentPath+"/"+paymentID+"/commands", payer.user.token, "dispute-visible", dispute), 200, "")

	actors := []budgetUser{payer.user, member.user, stranger}
	before := privacyDBSnapshot(t, f, actors, []string{home.ID})
	private := append(slices.Clone(payer.private), member.private...)
	private = append(private, "household-name-sentinel", "description-sentinel")
	requests := []struct{ path, missing, body string }{
		{paymentPath, "/api/v1/me/household-balances/" + privacyMissingID + "/reimbursements", body},
		{paymentPath + "/" + paymentID + "/commands", paymentPath + "/" + privacyMissingID + "/commands",
			fmt.Sprintf(`{"action":"DISPUTE","reason":"NOT_RECEIVED","counterpartyId":%q}`, member.user.user)},
		{"/api/v1/me/shared-expense-inbox/" + home.ID + "/" + giftExpense + "/confirm-gift",
			"/api/v1/me/shared-expense-inbox/" + home.ID + "/" + privacyMissingID + "/confirm-gift", ""},
	}
	for _, request := range requests {
		actual := f.send("POST", request.path, stranger.token, "denied", request.body)
		missing := f.send("POST", request.missing, stranger.token, "missing", request.body)
		checkPrivacy404(t, f, actual, missing)
		checkPrivacySentinels(t, actual, private)
	}
	for _, tc := range []struct {
		actor budgetUser
		name  string
	}{{member.user, "Member Gift payer"}, {payer.user, "Member Gift member"}} {
		own := f.send("GET", "/api/v1/me/household-balances", tc.actor.token, "", "")
		f.check(own, 200, "")
		checkPrivacySentinels(t, own, private)
		data := decodeBudgetFixture[struct {
			Balances       []struct{ DisplayName string }
			Reimbursements []struct{ DisplayName, DisputeReason string }
		}](t, own)
		if len(data.Balances) != 1 || data.Balances[0].DisplayName != tc.name ||
			len(data.Reimbursements) != 1 || data.Reimbursements[0].DisplayName != tc.name ||
			data.Reimbursements[0].DisputeReason != "WRONG_AMOUNT" {
			t.Fatalf("unexpected visible counterpart or dispute details: %+v", data)
		}
	}
	inbox := f.send("GET", "/api/v1/me/shared-expense-inbox", member.user.token, "", "")
	f.check(inbox, 200, "")
	checkPrivacySentinels(t, inbox, private)
	items := decodeBudgetFixture[struct {
		Items []struct{ DisplayName string }
	}](t, inbox).Items
	if len(items) != 1 || items[0].DisplayName != "Member Gift payer" {
		t.Fatalf("unexpected counterpart in former member inbox: %+v", items)
	}
	for _, path := range []string{"/api/v1/me/household-balances", "/api/v1/me/shared-expense-inbox"} {
		foreign := f.send("GET", path, stranger.token, "", "")
		f.check(foreign, 200, "")
		checkPrivacySentinels(t, foreign, append(slices.Clone(private), home.ID, paymentID, giftExpense,
			"Member Gift payer", "Member Gift member", "WRONG_AMOUNT"))
	}
	assertPrivacyDBUnchanged(t, before, privacyDBSnapshot(t, f, actors, []string{home.ID}))
}

func TestReimbursementInboxKeepsOlderPendingPayments(t *testing.T) {
	clock := time.Date(2026, 12, 1, 0, 30, 0, 0, time.UTC)
	f := newBudgetFixtureWithClock(t, func() time.Time { return clock })
	creditor, debtor := f.register(), f.register()
	home := createHouseholdFixture(t, f, creditor, "old-payment-home", `{"name":"Casa"}`)
	addHouseholdFixtureMember(f, home.ID, debtor.user, "MEMBER")
	root := "/api/v1/spaces/" + home.ID
	body := fmt.Sprintf(`{"payerId":%q,"accountId":%q,"categoryId":%q,"description":"Compra","expenseDate":"2026-11-30","totalMinor":"200","splitMethod":"EQUAL","members":[{"userId":%q},{"userId":%q}]}`,
		creditor.user, f.account(creditor, "BANK", "0"), f.category(creditor, "EXPENSE", 0), creditor.user, debtor.user)
	expense := f.send("POST", root+"/shared-expenses", creditor.token, "fund", body)
	f.check(expense, 201, "")
	id := decodeBudgetFixture[struct{ ID string }](t, expense).ID
	accept := fmt.Sprintf(`{"action":"ACCEPT","categoryId":%q}`, f.category(debtor, "EXPENSE", 0))
	f.check(f.send("POST", root+"/shared-expenses/"+id+"/commands", debtor.token, "accept", accept), 200, "")

	path := root + "/reimbursements"
	register := func(key string) string {
		t.Helper()
		response := f.send("POST", path, debtor.token, key, body)
		f.check(response, 201, "")
		return decodeBudgetFixture[struct{ ID string }](t, response).ID
	}
	body = fmt.Sprintf(`{"counterpartyId":%q,"accountId":%q,"amountMinor":"1","effectiveDate":"2026-11-30"}`,
		creditor.user, f.account(debtor, "BANK", "0"))
	oldest := register("old-pending")
	cancel := fmt.Sprintf(`{"action":"CANCEL","counterpartyId":%q}`, creditor.user)
	for i := range 51 {
		clock = clock.Add(time.Minute)
		key := fmt.Sprintf("new-payment-%d", i)
		newID := register(key)
		f.check(f.send("POST", path+"/"+newID+"/commands", debtor.token, key, cancel), 200, "")
	}

	type row struct{ ID, Status string }
	own := f.send("GET", path, creditor.token, "", "")
	f.check(own, 200, "")
	household := decodeBudgetFixture[[]row](t, own)
	personal := f.send("GET", "/api/v1/me/household-balances", creditor.token, "", "")
	f.check(personal, 200, "")
	personalRows := decodeBudgetFixture[struct{ Reimbursements []row }](t, personal)
	for _, rows := range [][]row{household, personalRows.Reimbursements} {
		if len(rows) != 51 || !slices.Contains(rows, row{ID: oldest, Status: "PENDING_CONFIRMATION"}) {
			t.Fatalf("oldest pending payment missing from %d results", len(rows))
		}
	}
	for i := range 9 {
		register(fmt.Sprintf("open-payment-%d", i))
	}
	f.check(f.send("POST", path, debtor.token, "too-many-open", body), 409, "OPEN_REIMBURSEMENT_LIMIT")
	assertLifecycleAudit(t, f, home.ID, oldest, "HOUSEHOLD_REIMBURSEMENT_REGISTERED", debtor.user, creditor.user, "")

}
