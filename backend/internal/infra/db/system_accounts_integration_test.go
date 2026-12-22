//go:build integration

package db_test

import (
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/identity"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"
	"github.com/oscar503sv/amuniva/backend/internal/ledger"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
)

func assertDefaultSystemAccounts(t *testing.T, queries *dbgen.Queries, space pgtype.UUID, currency string) []int64 {
	t.Helper()
	rows, err := queries.ListLedgerAccountsBySpace(t.Context(), space)
	if err != nil || len(rows) != 3 {
		t.Fatalf("expected three system accounts, got %d: %v", len(rows), err)
	}
	want := map[string]string{"OPENING_EQUITY": "EQUITY", "INCOME": "INCOME", "EXPENSE": "EXPENSE"}
	ids := make([]int64, 0, len(rows))
	for _, row := range rows {
		class, ok := want[row.SystemKey.String]
		if !ok || !row.SystemKey.Valid || row.Class != class || row.SpaceID != space ||
			row.CurrencyCode != currency || row.CounterpartySpaceID.Valid || row.Status != "ACTIVE" {
			t.Fatalf("unexpected system account: %+v", row)
		}
		delete(want, row.SystemKey.String)
		balance, err := queries.GetLedgerAccountBalance(t.Context(), dbgen.GetLedgerAccountBalanceParams{
			LedgerAccountID: row.ID, SpaceID: space,
		})
		if err != nil || balance.CurrencyCode != currency || balance.DebitTotalMinor != 0 || balance.CreditTotalMinor != 0 {
			t.Fatalf("expected zero balance in %s for %s: %+v, %v", currency, row.SystemKey.String, balance, err)
		}
		ids = append(ids, row.ID)
	}
	return ids
}

func TestSystemAccountsAreScopedToAuthorizedPersonalSpace(t *testing.T) {
	runtime := connect(t, "DB_TEST_RUNTIME_URL")
	queries := dbgen.New(runtime)
	auth := identity.New(runtime, 250*time.Millisecond)
	email := authEmail()
	if err := auth.Register(t.Context(), email, authFixture, identity.LegalVersion, identity.RegistrationAccess{Open: true}); err != nil {
		t.Fatal(err)
	}
	session, err := auth.Login(t.Context(), email, authFixture)
	if err != nil {
		t.Fatal(err)
	}
	principal, err := auth.ValidateSession(t.Context(), session.Token)
	if err != nil {
		t.Fatal(err)
	}
	actor := scalar[pgtype.UUID](t, runtime, "SELECT id FROM amuniva.users WHERE email = $1", email)
	personal := scalar[pgtype.UUID](t, runtime, "SELECT id FROM amuniva.spaces WHERE personal_owner_user_id = $1", actor)
	other := createPersonalTestSpace(t, queries, createTestUser(t, queries).ID)
	if err := queries.ProvisionSystemLedgerAccounts(t.Context(), other); err != nil {
		t.Fatal(err)
	}
	household := createTestHousehold(t, runtime, actor)
	addTestMembership(t, queries, household, actor, "HOUSEHOLD", "ADMIN")

	spaceService := spaces.New(runtime)
	if _, err := spaceService.Authorize(t.Context(), principal, other); !errors.Is(err, spaces.ErrSpaceNotFound) {
		t.Fatalf("another user's personal space: %v", err)
	}
	authorized, err := spaceService.Authorize(t.Context(), principal, personal)
	if err != nil {
		t.Fatal(err)
	}
	service := ledger.New(runtime)
	accounts, err := service.SystemAccounts(t.Context(), authorized)
	if err != nil || len(accounts) != 3 {
		t.Fatalf("expected three accounts in the authorized space, got %d: %v", len(accounts), err)
	}
	ids := assertDefaultSystemAccounts(t, queries, personal, "USD")
	want := map[ledger.SystemKey]ledger.AccountClass{
		ledger.KeyOpeningEquity: ledger.ClassEquity,
		ledger.KeyIncome:        ledger.ClassIncome,
		ledger.KeyExpense:       ledger.ClassExpense,
	}
	for _, account := range accounts {
		if class, ok := want[account.Key]; !ok || class != account.Class || !slices.Contains(ids, account.ID) {
			t.Fatalf("unexpected scoped account: %+v", account)
		}
		delete(want, account.Key)
	}

	authorized, err = spaceService.Authorize(t.Context(), principal, household)
	if err != nil {
		t.Fatal(err)
	}
	if accounts, err := service.SystemAccounts(t.Context(), authorized); accounts != nil || !errors.Is(err, spaces.ErrSpaceNotFound) {
		t.Fatalf("household returned %v, %v", accounts, err)
	}
}

func TestBackfillSystemLedgerAccountsIsIdempotent(t *testing.T) {
	owner := connect(t, "DB_TEST_MIGRATE_URL")
	// Exercise the migration's exact Up SQL in a disposable transaction.
	migration, err := os.ReadFile("../../../db/migrations/00011_backfill_system_ledger_accounts.sql")
	if err != nil {
		t.Fatal(err)
	}
	up, _, ok := strings.Cut(string(migration), "-- +goose Down")
	if !ok {
		t.Fatal("missing migration Down marker")
	}
	tx, err := owner.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(t.Context()) }()
	queries := dbgen.New(tx)
	user := createTestUser(t, queries)
	personal := createGTQTestSpace(t, queries, user.ID)
	empty := createPersonalTestSpace(t, queries, createTestUser(t, queries).ID)
	household := scalar[pgtype.UUID](t, tx, `
		INSERT INTO amuniva.spaces (kind, currency_code, name)
		VALUES ('HOUSEHOLD', 'USD', 'Hogar') RETURNING id`)
	existing := scalar[int64](t, tx, `
		INSERT INTO amuniva.ledger_accounts (space_id, currency_code, name, class, system_key)
		VALUES ($1, 'GTQ', 'Ingresos existentes', 'INCOME', 'INCOME') RETURNING id`, personal)

	mustExec(t, tx, up)
	personalIDs := assertDefaultSystemAccounts(t, queries, personal, "GTQ")
	emptyIDs := assertDefaultSystemAccounts(t, queries, empty, "USD")
	if !slices.Contains(personalIDs, existing) {
		t.Fatal("backfill replaced existing system account")
	}
	mustExec(t, tx, up)
	if !slices.Equal(personalIDs, assertDefaultSystemAccounts(t, queries, personal, "GTQ")) ||
		!slices.Equal(emptyIDs, assertDefaultSystemAccounts(t, queries, empty, "USD")) {
		t.Fatal("reapplying backfill changed account IDs")
	}
	if got := scalar[int64](t, tx, "SELECT count(*) FROM amuniva.ledger_accounts WHERE space_id = $1", household); got != 0 {
		t.Fatalf("backfill provisioned %d household accounts", got)
	}
}
