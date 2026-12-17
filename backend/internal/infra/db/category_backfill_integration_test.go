//go:build integration

package db_test

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"
)

func TestBackfillDefaultCategoriesIsIdempotent(t *testing.T) {
	migration, err := os.ReadFile("../../../db/migrations/00014_backfill_default_categories.sql")
	if err != nil {
		t.Fatal(err)
	}
	up, _, ok := strings.Cut(string(migration), "-- +goose Down")
	if !ok {
		t.Fatal("missing migration Down marker")
	}

	owner := connect(t, "DB_TEST_MIGRATE_URL")
	tx, err := owner.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(t.Context()) }()
	queries := dbgen.New(tx)

	personal := func(locale string) pgtype.UUID {
		t.Helper()
		user := createTestUser(t, queries)
		mustExec(t, tx, "UPDATE amuniva.users SET preferred_locale = $1 WHERE id = $2", locale, user.ID)
		return createPersonalTestSpace(t, queries, user.ID)
	}
	es, en := personal("es"), personal("en")
	custom, archived := personal("es"), personal("en")
	household := scalar[pgtype.UUID](t, tx, `
		INSERT INTO amuniva.spaces (kind, currency_code, name)
		VALUES ('HOUSEHOLD', 'USD', 'Hogar') RETURNING id`)

	createMovementCategory(t, queries, custom, "EXPENSE", "Gasto personalizado")
	for _, category := range []struct{ kind, name string }{{"EXPENSE", "Archived expense"}, {"INCOME", "Archived income"}} {
		id := createMovementCategory(t, queries, archived, category.kind, category.name)
		n, err := queries.ArchiveTransactionCategory(t.Context(), dbgen.ArchiveTransactionCategoryParams{
			SpaceID: archived, PublicID: id,
		})
		if err != nil || n != 1 {
			t.Fatalf("archiving fixture category: updated %d rows, error %v", n, err)
		}
	}

	list := func(space pgtype.UUID) []dbgen.ListTransactionCategoriesBySpaceRow {
		t.Helper()
		rows, err := queries.ListTransactionCategoriesBySpace(t.Context(), dbgen.ListTransactionCategoriesBySpaceParams{SpaceID: space})
		if err != nil {
			t.Fatal(err)
		}
		return rows
	}
	customBefore, archivedBefore := list(custom), list(archived)
	mustExec(t, tx, up)

	localized := func(locale string, space pgtype.UUID, expenses, incomes []string) []dbgen.ListTransactionCategoriesBySpaceRow {
		t.Helper()
		rows := list(space)
		var gotExpenses, gotIncomes []string
		for _, row := range rows {
			if !row.Active || !row.PublicID.Valid {
				t.Fatalf("%s backfill inserted an inactive category or invalid ID: %+v", locale, row)
			}
			switch row.Kind {
			case "EXPENSE":
				gotExpenses = append(gotExpenses, row.Name)
			case "INCOME":
				gotIncomes = append(gotIncomes, row.Name)
			default:
				t.Fatalf("%s backfill inserted unexpected category kind %q", locale, row.Kind)
			}
		}
		if !slices.Equal(gotExpenses, expenses) || !slices.Equal(gotIncomes, incomes) {
			t.Fatalf("%s backfill inserted unexpected categories: expenses %v, incomes %v", locale, gotExpenses, gotIncomes)
		}
		return rows
	}
	esAfter := localized("es", es,
		[]string{"Comida", "Supermercado", "Transporte", "Vivienda", "Servicios", "Salud", "Educación", "Entretenimiento", "Ropa", "Otros gastos"},
		[]string{"Salario", "Negocio", "Regalos", "Otros ingresos"})
	enAfter := localized("en", en,
		[]string{"Food", "Groceries", "Transport", "Housing", "Utilities", "Health", "Education", "Entertainment", "Clothing", "Other expenses"},
		[]string{"Salary", "Business", "Gifts", "Other income"})

	verifyUnchanged := func(name string, space pgtype.UUID, want []dbgen.ListTransactionCategoriesBySpaceRow) {
		t.Helper()
		if got := list(space); !slices.Equal(got, want) {
			t.Fatalf("%s categories changed: got %+v, want %+v", name, got, want)
		}
	}
	verifyUnchanged("custom", custom, customBefore)
	verifyUnchanged("archived", archived, archivedBefore)
	verifyUnchanged("household", household, nil)

	mustExec(t, tx, up)
	verifyUnchanged("Spanish", es, esAfter)
	verifyUnchanged("English", en, enAfter)
	verifyUnchanged("custom", custom, customBefore)
	verifyUnchanged("archived", archived, archivedBefore)
	verifyUnchanged("household", household, nil)
}
