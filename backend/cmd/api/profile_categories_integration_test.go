//go:build integration

package main

import (
	"net/http/httptest"
	"reflect"
	"testing"
)

const localePath = "/api/v1/me/profile"

func TestProfileCategoryLocale(t *testing.T) {
	f := newBudgetFixture(t)
	a, b := f.register(), f.register()
	home := createHouseholdFixture(t, f, a, "locale-home", `{"name":"Home"}`)
	shared := f.createHomeBudget(a, home.ID, "2026-11", false)
	food := f.category(a, "EXPENSE", 0)
	budget := f.create(a, "locale", `{"period":"2026-11"}`)
	f.check(f.send("PUT", a.path()+"/budgets/"+budget.ID+"/allocations/"+food, a.token, "", `{"amount":"10"}`), 204, "")
	f.movement(a, "expense", "EXPENSE", f.account(a, "CASH", "10"), "", food, "2", "2026-11-01")
	f.exec("UPDATE amuniva.transaction_categories SET active=false WHERE public_id=$1", food)
	f.exec("UPDATE amuniva.transaction_categories SET name='mi casa' WHERE space_id=$1 AND name='Vivienda'", a.space)
	f.exec("UPDATE amuniva.transaction_categories SET name='salud' WHERE space_id=$1 AND name='Salud'", a.space)
	f.exec(`INSERT INTO amuniva.transaction_categories(space_id,kind,name) VALUES ($1,'EXPENSE','GROCERIES'),($1,'INCOME','Transporte')`, a.space)
	patch := func(body string) {
		t.Helper()
		f.check(f.send("PATCH", localePath, a.token, "", body), 200, "")
	}
	patch(`{"preferredLocale":"en"}`)
	deletionAssert(t, f, `SELECT count(*)=7 FROM amuniva.transaction_categories WHERE space_id=$1 AND
		((kind='EXPENSE' AND name IN ('Supermercado','GROCERIES','mi casa','salud','Transport')) OR
		 (kind='INCOME' AND name IN ('Salary','Transporte')))`, a.space)
	deletionAssert(t, f, "SELECT name='Food' AND NOT active FROM amuniva.transaction_categories WHERE public_id=$1", food)
	deletionAssert(t, f, "SELECT name='Comida' FROM amuniva.transaction_categories WHERE public_id=$1", f.category(b, "EXPENSE", 0))
	if got := f.detail(a, budget.ID); len(got.Allocations) != 1 || got.Allocations[0].CategoryID != food || got.Allocations[0].Spent != "2.00" {
		t.Fatal("allocation or movement changed")
	}
	if got := f.homeDetail(a, homeBudgetPath(home.ID)+"/"+shared.ID); !reflect.DeepEqual(got.Categories, shared.Categories) {
		t.Fatal("household catalog changed")
	}
	f.exec("UPDATE amuniva.transaction_categories SET name='Mercado' WHERE space_id=$1 AND name='GROCERIES'", a.space)
	patch(`{"preferredLocale":"en"}`)
	patch(`{"displayName":"Test"}`)
	deletionAssert(t, f, "SELECT count(*)=1 FROM amuniva.transaction_categories WHERE space_id=$1 AND name='Supermercado'", a.space)
	patch(`{"preferredLocale":"es"}`)
	deletionAssert(t, f, "SELECT name='Comida' AND NOT active FROM amuniva.transaction_categories WHERE public_id=$1", food)
	deletionAssert(t, f, "SELECT count(*)=3 FROM amuniva.transaction_categories WHERE space_id=$1 AND name IN ('Salario','mi casa','Mercado')", a.space)
}

func TestProfileCategoryConcurrentWriter(t *testing.T) {
	for _, test := range []struct{ name, sql, wantSource string }{
		{"create target", `INSERT INTO amuniva.transaction_categories(space_id,kind,name) VALUES ($1,'EXPENSE','FOOD')`, "Comida"},
		{"rename target", `UPDATE amuniva.transaction_categories SET name='FOOD' WHERE space_id=$1 AND name='Personal'`, "Comida"},
		{"customize source", `UPDATE amuniva.transaction_categories SET name='Lunch' WHERE space_id=$1 AND name='Comida'`, "Lunch"},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newBudgetFixture(t)
			a := f.register()
			food := f.category(a, "EXPENSE", 0)
			f.exec("INSERT INTO amuniva.transaction_categories(space_id,kind,name) VALUES ($1,'EXPENSE','Personal')", a.space)
			tx, err := f.runtime.Begin(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback(t.Context()) }()
			if _, err = tx.Exec(t.Context(), test.sql, a.space); err != nil {
				t.Fatal(err)
			}
			result := make(chan *httptest.ResponseRecorder, 1)
			go func() { result <- f.send("PATCH", localePath, a.token, "", `{"preferredLocale":"en"}`) }()
			// Commit only once the PATCH is waiting on the source row or unique index entry.
			waitForEarmarkBlockers(t, tx, 1)
			if err = tx.Commit(t.Context()); err != nil {
				t.Fatal(err)
			}
			f.check(<-result, 200, "")
			deletionAssert(t, f, "SELECT preferred_locale='en' FROM amuniva.users WHERE id=$1", a.user)
			deletionAssert(t, f, "SELECT name=$2 FROM amuniva.transaction_categories WHERE public_id=$1", food, test.wantSource)
			deletionAssert(t, f, "SELECT count(*)=1 FROM amuniva.transaction_categories WHERE space_id=$1 AND name='Groceries'", a.space)
			if test.wantSource == "Comida" {
				deletionAssert(t, f, "SELECT count(*)=1 FROM amuniva.transaction_categories WHERE space_id=$1 AND name='FOOD'", a.space)
			}
		})
	}
}
