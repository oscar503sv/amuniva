//go:build integration

package main

import (
	"archive/zip"
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/oscar503sv/amuniva/backend/internal/financialrules/money"
	"github.com/oscar503sv/amuniva/backend/internal/identity"
)

const exportPath = "/api/v1/me/export"
const proof = `{"currentPassword":"budget-long-test-passphrase"}`

func TestExportSecurity(t *testing.T) {
	f := newBudgetFixture(t)
	a := f.register()
	f.check(f.send("POST", exportPath, "", "", proof), 401, "UNAUTHENTICATED")
	f.check(sendWithOrigin(f, "POST", exportPath, a.token, "https://other.example.test", "", proof), 403, "FORBIDDEN_ORIGIN")
	for _, bad := range []string{`{}`, `{"userId":"other","currentPassword":"budget-long-test-passphrase"}`, `{"currentPassword":"a","currentPassword":"b"}`} {
		f.check(f.send("POST", exportPath, a.token, "", bad), 400, "VALIDATION_FAILED")
	}
	f.check(f.send("POST", exportPath, a.token, "", `{"currentPassword":"wrong"}`), 400, "INVALID_CREDENTIALS")
	for range 3 {
		w := f.send("POST", exportPath, a.token, "", proof)
		if w.Code != 200 || w.Header().Get("Content-Type") != "application/zip" || w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("X-Content-Type-Options") != "nosniff" || !strings.HasPrefix(w.Header().Get("Content-Disposition"), `attachment; filename="amuniva-`) {
			t.Fatal("invalid attachment", w.Code)
		}
	}
	w := f.send("POST", exportPath, a.token, "", proof)
	f.check(w, 429, "RATE_LIMITED")
	if w.Header().Get("Retry-After") == "" || w.Header().Get("Content-Disposition") != "" {
		t.Fatal("invalid rate limit headers")
	}
}

func TestExportData(t *testing.T) {
	h := newProjectionHousehold(t, "export")
	f, a, b := h.f, h.payer, h.participant
	approvePlus(t, f, makePlusOrder(t, f, a, "MONTH"))
	approvePlus(t, f, makePlusOrder(t, f, b, "YEAR"))
	f.exec(`INSERT INTO amuniva.beta_invitations(email,locale,token_hash,accepted_by,accepted_at)
 SELECT email,'es',sha256(uuid_send(uuidv7())),id,statement_timestamp() FROM amuniva.users WHERE id IN ($1,$2)`, a.user, b.user)
	f.exec("INSERT INTO amuniva.plan_grants(space_id,version,granted_by) VALUES ($1,1,$2),($3,1,$2)", a.space, b.user, b.space)
	f.exec("INSERT INTO amuniva.console_events(actor_id,target_id,action,success,reason) VALUES ($1,$2,'USER_PLUS_GRANT',true,'FOREIGN-REASON')", b.user, a.user)
	f.check(f.send("PATCH", "/api/v1/me/profile", a.token, "", `{"marketingEmails":true,"displayName":"=1+1"}`), 200, "")
	f.exec("UPDATE amuniva.users SET display_name='FOREIGN-NAME' WHERE id=$1", b.user)
	var email string
	if err := f.owner.QueryRow(t.Context(), "SELECT email FROM amuniva.users WHERE id=$1", b.user).Scan(&email); err != nil {
		t.Fatal(err)
	}
	bank := f.account(a, "BANK", "500")
	other := f.account(b, "BANK", "80")
	f.exec("UPDATE amuniva.financial_accounts SET name='FOREIGN-BANK' WHERE id=$1", other)
	createTestGoal(t, f, b, "other-goal", `{"name":"FOREIGN-GOAL","target":"5"}`)
	_, goalPath := createTestGoal(t, f, a, "goal", `{"name":"@goal","target":"50.01"}`)
	f.check(f.send("POST", goalPath+"/contributions", a.token, "contribution", goalContributionBody(bank, "CONTRIBUTION", "10")), 201, "")
	budget := f.create(a, "plan", `{"period":"2026-11","totalLimit":"20"}`)
	f.check(f.send("PUT", a.path()+"/budgets/"+budget.ID+"/allocations/"+h.payerCat, a.token, "", `{"amount":"15"}`), 204, "")
	o := obligationFixture{f, a}
	o.createWeekly("weekly")
	o.occurrences()
	const day = "2026-11-30"
	event := f.createEvent(a, "export-event")
	purchase := f.movement(a, "event-purchase", "EXPENSE", bank, "", h.payerCat, "1", day)
	f.check(f.send("PUT", eventPath(a, event.ID)+"/movements/"+purchase.ID, a.token, "", ""), 204, "")
	f.check(f.send("POST", b.path()+"/event-budgets", b.token, "other-event", strings.Replace(eventBody, "Viaje", "FOREIGN-EVENT", 1)), 201, "")
	loan := f.createLoanAccount(a, "loan", loanAccountBody("LOAN", "100", "Bank", "100", `"annualRate":"10","termMonths":12,"paymentDay":10,"startDate":"2026-11-01"`))
	f.check(f.loanPayment(a, loan.ID, "payment", loanPaymentBody(bank, "10", "2", "1", h.payerCat, day, "Loan")), 201, "")
	rec := f.createReceivable(a, "receivable", receivableBody("Receivable", "40", "Debtor", "40"))
	f.check(f.receivableCollection(a, rec.ID, "collect", collectionBody(bank, "12", "0", "", day, "Collection")), 201, "")
	card := f.installmentCard(a, "second-card", "20")
	f.check(f.installmentPost(a, card.ID, "installments", fmt.Sprintf(`{"amount":"30","installments":3,"categoryId":%q,"effectiveDate":"2026-11-30"}`, h.payerCat)), 201, "")
	expense := h.share(t, "shared", day)
	member := inHome(a, h.home.ID)
	homeEvent := f.createEvent(member, "shared-event")
	f.check(f.send("PUT", eventPath(member, homeEvent.ID)+"/movements/"+expense, b.token, "", ""), 204, "")
	path := "/api/v1/spaces/" + h.home.ID + "/reimbursements"
	w := f.send("POST", path, b.token, "reimburse", fmt.Sprintf(`{"counterpartyId":%q,"accountId":%q,"effectiveDate":"2026-11-30","amountMinor":"2000"}`, a.user, other))
	f.check(w, 201, "")
	payment := decodeBudgetFixture[struct{ ID string }](t, w).ID
	f.check(f.send("POST", path+"/"+payment+"/commands", a.token, "confirm", fmt.Sprintf(`{"action":"CONFIRM","counterpartyId":%q,"accountId":%q}`, b.user, bank)), 200, "")
	adjustment := fmt.Sprintf(`{"accountId":%q,"categoryId":%q,"description":"Refund","expenseDate":"2026-11-30","deltaMinor":"-1000","splitMethod":"EQUAL","members":[{"userId":%q},{"userId":%q}]}`, bank, h.payerCat, a.user, b.user)
	f.check(f.send("POST", h.path+"/"+expense+"/adjustments", a.token, "refund", adjustment), 201, "")

	if f.event(member, homeEvent.ID).Spent != "90.00" {
		t.Fatal("adjustment should inherit event and reimbursement should not count")
	}
	gift := h.share(t, "waived", day)
	f.check(f.send("POST", h.path+"/"+gift+"/gift", a.token, "waive", fmt.Sprintf(`{"participantId":%q,"categoryId":%q}`, b.user, h.payerCat)), 204, "")
	homeGoal := f.send("POST", privacySpacePrefix+h.home.ID+"/household-goals", a.token, "common", `{"name":"Home","target":"10"}`)
	f.check(homeGoal, 201, "")
	common := commonGoal{budgetFixture: f, goal: privacySpacePrefix + h.home.ID + "/household-goals/" + decodeBudgetFixture[struct{ ID string }](t, homeGoal).ID}
	common.fund(a, bank, "CONTRIBUTION", "1", "lot", 201, "")
	common.fund(b, other, "CONTRIBUTION", "2", "lot", 201, "")
	w = f.send("POST", exportPath, a.token, "", proof)
	if w.Code != 200 {
		t.Fatal("download", w.Code)
	}
	z, err := zip.NewReader(bytes.NewReader(w.Body.Bytes()), int64(w.Body.Len()))
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{}
	for _, entry := range z.File {
		file, err := entry.Open()
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(file)
		_ = file.Close()
		if err != nil {
			t.Fatal(err)
		}
		for _, forbidden := range []string{
			b.user, b.space, b.token, a.token, email, h.partnerCat, other, "FOREIGN-", "budget-long-test-passphrase",
			// Deletion scheduling and backoff are operational state. The
			// reimbursement proof reveals another account's erasure time.
			"deletion_scheduled_at", "purged_at", "purge_attempts", "purge_next_attempt_at", "debtor_purged_at",
		} {
			if bytes.Contains(body, []byte(forbidden)) {
				t.Fatal("privacy violation", entry.Name)
			}
		}
		files[entry.Name] = body
	}
	var data map[string]json.RawMessage
	if json.Unmarshal(files["data.json"], &data) != nil || string(data["export_version"]) != "1" || !bytes.Contains(files["README.txt"], []byte("export_version")) {
		t.Fatal("missing version")
	}
	_, english, ok := bytes.Cut(files["README.txt"], []byte("\nEN\n"))
	if !ok || !bytes.Contains(english, []byte("Integrante")) || !bytes.Contains(english, []byte("hexadecimal")) {
		t.Fatal("missing English explanation of counterparty aliases")
	}
	rows := map[string][]map[string]any{}
	for name, value := range data {
		if name == "export_version" || name == "time_zone" || name == "generated_at" {
			continue
		}
		var records []map[string]any
		if err := json.Unmarshal(value, &records); err != nil {
			t.Fatal(name, err)
		}
		rows[name] = records
		raw := files[name+".csv"]
		if !bytes.HasPrefix(raw, []byte("\ufeff")) {
			t.Fatal("missing CSV or BOM", name)
		}
		csvRows, err := csv.NewReader(bytes.NewReader(raw[3:])).ReadAll()
		if err != nil || len(csvRows) != len(records)+1 {
			t.Fatal("CSV and JSON mismatch", name, err)
		}
		for i, row := range records {
			for j, key := range csvRows[0] {
				want := ""
				if row[key] != nil {
					want = fmt.Sprint(row[key])
				}
				if want == "=1+1" || want == "@goal" {
					want = "'" + want
				}
				if csvRows[i+1][j] != want {
					t.Fatal("unexpected CSV value", name, key)
				}
			}
		}
	}
	if len(rows["beta_invitations"]) != 1 {
		t.Fatal("expected only the user's own invitation")
	}
	supportKeys(t, rows["beta_invitations"][0], "created_at", "expires_at", "accepted_at")
	if len(rows["household_goal_lots"]) != 1 || rows["household_goal_lots"][0]["account_id"] != bank {
		t.Fatal("missing own goal source")
	}
	if len(rows) != 44 || len(files) != len(rows)+2 {
		t.Fatal("unexpected entity count", len(rows))
	}
	if len(rows["plus_purchases"]) != 1 || rows["plus_purchases"][0]["amount"] != "6.99" {
		t.Fatal("wrong Plus purchases")
	}
	supportKeys(t, rows["plus_purchases"][0], "term", "recorded_at", "currency", "amount", "starts_at", "ends_at", "under_review", "refunded_at")
	if len(rows["personal_plan"]) != 1 || rows["personal_plan"][0]["plan"] != "PLUS" || len(rows["plan_grants"]) != 1 {
		t.Fatal("unexpected plan export")
	}
	supportKeys(t, rows["personal_plan"][0], "plan", "version")
	supportKeys(t, rows["plan_grants"][0], "origin", "plan", "version", "starts_at", "expires_at", "revoked_at")
	check := func(name, key string, want any) {
		t.Helper()
		for _, item := range rows[name] {
			if item[key] == want {
				return
			}
		}
		t.Fatal("missing value", name, key)
	}
	check("profile", "display_name", "=1+1")
	check("marketing_consent", "text_version", "profile-v1")
	if len(rows["legal_acceptances"]) != 1 {
		t.Fatal("unexpected legal evidence")
	}
	check("legal_acceptances", "source", "registration")
	check("legal_acceptances", "text_version", identity.LegalVersion)
	check("personal_space", "id", a.space)
	check("accounts", "id", bank)
	check("cards", "financial_account_id", card.ID)
	check("loans", "original", "100.00")
	check("loan_payments", "fees", "1.00")
	check("receivables", "original", "40.00")
	check("collections", "principal", "12.00")
	check("categories", "id", h.payerCat)
	check("movements", "category_id", h.payerCat)
	check("installments", "installment", "10.00")
	check("household_event_budgets", "id", homeEvent.ID)
	check("household_event_expenses", "budget_id", homeEvent.ID)
	if len(rows["household_event_expenses"]) != 2 {
		t.Fatal("expected expense and adjustment")
	}
	check("event_budgets", "target", "10.00")
	check("event_budget_movements", "movement_id", purchase.ID)
	check("event_budget_movements", "budget_id", event.ID)
	check("budgets", "total_limit", "20.00")
	check("budget_allocations", "amount", "15.00")
	check("goals", "target", "50.01")
	check("goal_contributions", "amount", "10.00")
	check("earmarks", "amount", "10.00")
	check("household_goal_lots", "goal_name", "Home")
	if len(rows["earmarks"]) != 2 {
		t.Fatal("expected exactly one personal and one household earmark")
	}
	check("earmarks", "goal_id", rows["household_goal_lots"][0]["goal_id"])
	check("earmarks", "amount", "1.00")
	check("obligations", "frequency", "WEEKLY")
	check("occurrences", "expected", "15.00")
	check("households", "name", "Casa")
	check("membership_history", "household_id", h.home.ID)
	check("split_rules", "method", "EQUAL")
	check("shared_expenses", "share", "40.00")
	check("shared_expenses", "adjustment_of", expense)
	check("shared_expenses", "share", "-5.00")
	check("shared_payments", "amount", "100.00")
	check("shared_movements", "consumption", "-5.00")
	check("gifts", "expense_id", gift)
	check("shared_movements", "consumption", "60.00")
	check("reimbursements", "amount", "20.00")
	check("payment_events", "status", "CONFIRMED")
	check("applications", "expense_id", expense)
	check("settlements", "net", "40.00")
	alias := rows["settlements"][0]["counterparty_member"]
	if alias != rows["reimbursements"][0]["debtor_member"] || !strings.HasPrefix(fmt.Sprint(alias), "Integrante ") {
		t.Fatal("unstable alias")
	}
	balances := map[any]int64{}
	for _, row := range rows["postings"] {
		debit, err := money.Parse(row["debit"].(string), 2)
		if err != nil {
			t.Fatal(err)
		}
		credit, err := money.Parse(row["credit"].(string), 2)
		if err != nil {
			t.Fatal(err)
		}
		balances[row["entry_id"]] += debit - credit
		check("ledger_accounts", "ledger_ref", row["ledger_ref"])
	}
	if len(balances) != len(rows["entries"]) || len(balances) == 0 {
		t.Fatal("missing accounting links")
	}
	for id, net := range balances {
		check("entries", "id", id)
		if net != 0 {
			t.Fatal("unbalanced entry")
		}
	}
}

func TestExportFormerParticipant(t *testing.T) {
	h := newProjectionHousehold(t, "export-former")
	f, a, b := h.f, h.payer, h.participant
	own := h.share(t, "past", "2026-11-30")
	member := inHome(b, h.home.ID)
	event := f.createEvent(member, "past-event")
	f.check(f.send("PUT", eventPath(member, event.ID)+"/movements/"+own, b.token, "", ""), 204, "")
	third := f.register()
	addHouseholdFixtureMember(f, h.home.ID, third.user, "MEMBER")
	other := h
	other.participant = third
	other.partnerCat = f.category(third, "EXPENSE", 1)
	unrelated := other.share(t, "private", "2026-11-30")
	f.check(f.send("DELETE", "/api/v1/spaces/"+h.home.ID+"/membership", b.token, "", ""), 204, "")
	w := f.send("POST", exportPath, b.token, "", proof)
	f.check(w, 200, "")
	z, err := zip.NewReader(bytes.NewReader(w.Body.Bytes()), int64(w.Body.Len()))
	if err != nil {
		t.Fatal(err)
	}
	file, err := z.Open("data.json")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := io.ReadAll(file)
	_ = file.Close()
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{event.ID, unrelated, third.user, a.user, a.space, h.payerCat, h.payerCard, "Compra past"} {
		if bytes.Contains(raw, []byte(forbidden)) {
			t.Fatal("foreign data in former participant export")
		}
	}
	var data struct {
		Expenses []map[string]any `json:"shared_expenses"`
		Homes    []map[string]any `json:"households"`
		Rules    []map[string]any `json:"split_rules"`
	}
	if json.Unmarshal(raw, &data) != nil || len(data.Homes) != 1 || data.Homes[0]["left_at"] == nil ||
		len(data.Rules) != 0 || len(data.Expenses) != 1 || data.Expenses[0]["id"] != own ||
		data.Expenses[0]["share"] != "60.00" || data.Expenses[0]["payer_total"] != nil {
		t.Fatal("invalid former participant scope")
	}
}
