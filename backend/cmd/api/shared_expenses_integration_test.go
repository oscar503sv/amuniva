//go:build integration

package main

import (
	"fmt"
	"slices"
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
	f.check(f.send("POST", path+"/"+id+"/commands", payer.token, "confirm-external",
		`{"action":"CONFIRM_PAYER","externalPayment":true}`), 200, "")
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
}
