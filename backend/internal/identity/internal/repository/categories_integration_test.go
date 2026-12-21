//go:build integration

package repository

import (
	"crypto/rand"
	"fmt"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"
)

func TestProvisionPersonalSpaceWithEnglishLocale(t *testing.T) {
	ctx := t.Context()
	pool, err := pgxpool.New(ctx, os.Getenv("DB_TEST_RUNTIME_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var nonce [12]byte
	rand.Read(nonce[:])
	var user pgtype.UUID
	var locale string
	err = tx.QueryRow(ctx, `INSERT INTO amuniva.users (email, preferred_locale)
		VALUES ($1, 'en') RETURNING id, preferred_locale`, fmt.Sprintf("catalog-%x@example.test", nonce)).Scan(&user, &locale)
	if err != nil {
		t.Fatal(err)
	}
	q := dbgen.New(tx)
	if err := (Tx{queries: q, raw: tx}).provisionPersonalSpace(ctx, user, "$argon2id$fixture", locale, "2026-12-21"); err != nil {
		t.Fatal(err)
	}
	var space pgtype.UUID
	if err := tx.QueryRow(ctx, `SELECT id FROM amuniva.spaces WHERE personal_owner_user_id = $1`, user).Scan(&space); err != nil {
		t.Fatal(err)
	}
	rows, err := q.ListTransactionCategoriesBySpace(ctx, dbgen.ListTransactionCategoriesBySpaceParams{SpaceID: space})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"Food", "Groceries", "Transport", "Housing", "Utilities", "Health", "Education",
		"Entertainment", "Clothing", "Other expenses", "Salary", "Business", "Gifts", "Other income"}
	if len(rows) != len(want) {
		t.Fatalf("expected %d categories, got %d", len(want), len(rows))
	}
	for i, row := range rows {
		if row.Name != want[i] || !row.Active || !row.PublicID.Valid {
			t.Fatalf("unexpected category: %+v", row)
		}
	}
}
