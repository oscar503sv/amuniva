//go:build integration

package main

import (
	"fmt"
	"net/http/httptest"
	"testing"
)

func TestHouseholdDepartureRetainsPersonalSettlement(t *testing.T) {
	for _, removal := range []bool{false, true} {
		t.Run(fmt.Sprintf("admin-removal=%t", removal), func(t *testing.T) {
			f := newBudgetFixture(t)
			admin, member, outsider := f.register(), f.register(), f.register()
			home := createHouseholdFixture(t, f, admin, "departure-household", `{"name":"Casa de historial"}`)
			addHouseholdFixtureMember(f, home.ID, member.user, "MEMBER")
			root := "/api/v1/spaces/" + home.ID
			adminAccount := f.account(admin, "BANK", "0")
			memberAccount := f.account(member, "BANK", "0")
			register := func(key string) string {
				t.Helper()
				body := fmt.Sprintf(`{"payerId":%q,"accountId":%q,"categoryId":%q,"description":"Private funding sentinel","expenseDate":"2026-11-30","totalMinor":"100","splitMethod":"EQUAL","members":[{"userId":%q},{"userId":%q}]}`,
					admin.user, adminAccount, f.category(admin, "EXPENSE", 0), admin.user, member.user)
				res := f.send("POST", root+"/shared-expenses", admin.token, key, body)
				f.check(res, 201, "")
				return decodeBudgetFixture[struct{ ID string }](t, res).ID
			}
			accepted := register("accepted-expense")
			accept := fmt.Sprintf(`{"action":"ACCEPT","categoryId":%q}`, f.category(member, "EXPENSE", 0))
			f.check(f.send("POST", root+"/shared-expenses/"+accepted+"/commands", member.token, "accept", accept), 200, "")
			pending := register("pending-expense")
			f.check(f.send("DELETE", root+"/membership", admin.token, "", ""), 409, "LAST_ADMIN")

			if removal {
				f.check(f.send("DELETE", root+"/members/"+member.user, admin.token, "", ""), 204, "")
			} else {
				f.check(f.send("DELETE", root+"/membership", member.token, "", ""), 204, "")
			}
			for _, path := range []string{"", "/members", "/shared-expenses", "/shared-expenses/balances", "/reimbursements"} {
				checkPrivacy404(t, f, f.send("GET", root+path, member.token, "", ""),
					f.send("GET", "/api/v1/spaces/"+privacyMissingID+path, member.token, "", ""))
			}
			f.check(f.send("POST", root+"/shared-expenses/"+pending+"/commands", member.token, "accept-after-exit", accept), 404, "NOT_FOUND")

			me := "/api/v1/me/household-balances"
			read := func(actor budgetUser, count int) {
				t.Helper()
				res := f.send("GET", me, actor.token, "", "")
				f.check(res, 200, "")
				checkPrivacySentinels(t, res, []string{adminAccount, memberAccount, "Private funding sentinel", "Casa de historial"})
				payload := decodeBudgetFixture[struct {
					Balances []struct{ HouseholdID, CounterpartyID, NetMinor string }
				}](t, res)
				if len(payload.Balances) != count {
					t.Fatalf("personal balance count = %d, want %d", len(payload.Balances), count)
				}
				if count == 1 && (payload.Balances[0].HouseholdID != home.ID ||
					payload.Balances[0].CounterpartyID != admin.user || payload.Balances[0].NetMinor != "-50") {
					t.Fatalf("unexpected balance after departure: %+v", payload.Balances)
				}
			}
			read(member, 1)
			read(outsider, 0)
			path := me + "/" + home.ID + "/reimbursements"
			body := fmt.Sprintf(`{"counterpartyId":%q,"accountId":%q,"effectiveDate":"2026-11-30","amountMinor":"50"}`, admin.user, memberAccount)
			checkPrivacy404(t, f, f.send("POST", path, outsider.token, "settle", body),
				f.send("POST", me+"/"+privacyMissingID+"/reimbursements", outsider.token, "settle", body))
			payment := f.send("POST", path, member.token, "settle", body)
			f.check(payment, 201, "")
			id := decodeBudgetFixture[struct{ ID string }](t, payment).ID
			command := fmt.Sprintf(`{"action":"CONFIRM","counterpartyId":%q,"accountId":%q}`, member.user, adminAccount)
			f.check(f.send("POST", path+"/"+id+"/commands", admin.token, "confirm", command), 200, "")
			read(member, 0)
			read(admin, 0)
			f.check(f.send("DELETE", root+"/membership", admin.token, "", ""), 204, "")
			f.check(f.send("GET", root, admin.token, "", ""), 404, "NOT_FOUND")
			var archived bool
			if err := f.owner.QueryRow(t.Context(), "SELECT archived_at IS NOT NULL FROM amuniva.households WHERE space_id = $1", home.ID).Scan(&archived); err != nil || !archived {
				t.Fatalf("household archive = %t, error = %v", archived, err)
			}
		})
	}
}

func TestHouseholdPaymentRacesDeparture(t *testing.T) {
	f := newBudgetFixture(t)
	admin, member := f.register(), f.register()
	home := createHouseholdFixture(t, f, admin, "departure-payment-race", `{"name":"Casa"}`)
	addHouseholdFixtureMember(f, home.ID, member.user, "MEMBER")
	root := "/api/v1/spaces/" + home.ID
	body := fmt.Sprintf(`{"payerId":%q,"accountId":%q,"categoryId":%q,"description":"Compra","expenseDate":"2026-11-30","totalMinor":"100","splitMethod":"EQUAL","members":[{"userId":%q},{"userId":%q}]}`,
		admin.user, f.account(admin, "BANK", "0"), f.category(admin, "EXPENSE", 0), admin.user, member.user)
	expense := f.send("POST", root+"/shared-expenses", admin.token, "create", body)
	f.check(expense, 201, "")
	id := decodeBudgetFixture[struct{ ID string }](t, expense).ID
	accept := fmt.Sprintf(`{"action":"ACCEPT","categoryId":%q}`, f.category(member, "EXPENSE", 0))
	f.check(f.send("POST", root+"/shared-expenses/"+id+"/commands", member.token, "accept", accept), 200, "")
	payment := fmt.Sprintf(`{"counterpartyId":%q,"accountId":%q,"effectiveDate":"2026-11-30","amountMinor":"50"}`,
		admin.user, f.account(member, "BANK", "0"))
	start := make(chan struct{})
	ready := make(chan struct{}, 2)
	paid := make(chan *httptest.ResponseRecorder, 1)
	left := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		ready <- struct{}{}
		<-start
		paid <- f.send("POST", root+"/reimbursements", member.token, "payment", payment)
	}()
	go func() {
		ready <- struct{}{}
		<-start
		left <- f.send("DELETE", root+"/membership", member.token, "", "")
	}()
	<-ready
	<-ready
	close(start)
	f.check(<-left, 204, "")
	response := <-paid
	if response.Code != 201 && response.Code != 404 {
		t.Fatalf("payment race returned %d", response.Code)
	}
	f.check(f.send("GET", root+"/reimbursements", member.token, "", ""), 404, "NOT_FOUND")
	f.check(f.send("POST", root+"/reimbursements", member.token, "payment", payment), 404, "NOT_FOUND")
}
