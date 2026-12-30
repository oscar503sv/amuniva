//go:build integration

package db_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"
)

const maxEnteredMinor int64 = 100_000_000_000_000

func createGTQTestSpace(t *testing.T, q *dbgen.Queries, owner pgtype.UUID) pgtype.UUID {
	t.Helper()
	space, err := q.CreatePersonalSpace(t.Context(), dbgen.CreatePersonalSpaceParams{
		CurrencyCode: "GTQ", Name: "Personal", PersonalOwnerUserID: owner,
	})
	if err != nil {
		t.Fatal(err)
	}
	return space.ID
}

func TestProvisionSystemLedgerAccounts(t *testing.T) {
	runtime := connect(t, "DB_TEST_RUNTIME_URL")
	tx, err := runtime.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(t.Context()) }()
	q := dbgen.New(tx)

	user := createTestUser(t, q)
	space := createGTQTestSpace(t, q, user.ID)
	addTestMembership(t, q, space, user.ID, "PERSONAL", "OWNER")
	for range 2 {
		if err := q.ProvisionSystemLedgerAccounts(t.Context(), space); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}

	q = dbgen.New(runtime)
	accounts, err := q.ListLedgerAccountsBySpace(t.Context(), space)
	if err != nil || len(accounts) != 3 {
		t.Fatalf("cuentas provisionadas: %d, error: %v", len(accounts), err)
	}
	wantClasses := map[string]string{"OPENING_EQUITY": "EQUITY", "INCOME": "INCOME", "EXPENSE": "EXPENSE"}
	for _, account := range accounts {
		if !account.SystemKey.Valid || wantClasses[account.SystemKey.String] != account.Class ||
			account.CurrencyCode != "GTQ" || account.CounterpartySpaceID.Valid {
			t.Fatalf("cuenta de sistema inesperada: %+v", account)
		}
		delete(wantClasses, account.SystemKey.String)
	}

	requireSQLState(t, runtime, `
		INSERT INTO amuniva.ledger_accounts (space_id, currency_code, name, class, system_key)
		VALUES ($1, 'GTQ', 'Ingresos duplicados', 'INCOME', 'INCOME')`, uniqueViolation, space)

	household := createTestHousehold(t, runtime, user.ID)
	if err := q.ProvisionSystemLedgerAccounts(t.Context(), household); err != nil {
		t.Fatal(err)
	}
	accounts, err = q.ListLedgerAccountsBySpace(t.Context(), household)
	if err != nil || len(accounts) != 0 {
		t.Fatalf("cuentas del hogar: %d, error: %v", len(accounts), err)
	}
}

func TestProvisionSystemLedgerAccountsConcurrently(t *testing.T) {
	runtime := connect(t, "DB_TEST_RUNTIME_URL")
	q := dbgen.New(runtime)
	space := createPersonalTestSpace(t, q, createTestUser(t, q).ID)
	for _, err := range runConcurrent(t, func(ctx context.Context, q *dbgen.Queries) error {
		return q.ProvisionSystemLedgerAccounts(ctx, space)
	}) {
		if err != nil {
			t.Fatal(err)
		}
	}
	accounts, err := q.ListLedgerAccountsBySpace(t.Context(), space)
	if err != nil || len(accounts) != 3 {
		t.Fatalf("cuentas tras provisión concurrente: %d, error: %v", len(accounts), err)
	}
}

func TestLedgerAccountDiscriminatorsAndBalance(t *testing.T) {
	runtime := connect(t, "DB_TEST_RUNTIME_URL")
	owner := connect(t, "DB_TEST_MIGRATE_URL")
	q := dbgen.New(runtime)
	user := createTestUser(t, q)
	space := createPersonalTestSpace(t, q, user.ID)
	household := createTestHousehold(t, runtime, user.ID)

	const insertLedger = `
		INSERT INTO amuniva.ledger_accounts (space_id, currency_code, name, class)
		VALUES ($1, 'USD', 'Cuenta', $2) RETURNING id`
	// DBT-004: un hogar no puede tener cuentas contables.
	requireSQLState(t, runtime, insertLedger, fkViolation, household, "ASSET")
	account := scalar[int64](t, runtime, insertLedger, space, "ASSET")

	const insertCounterparty = `
		INSERT INTO amuniva.ledger_accounts (space_id, currency_code, name, class, system_key, counterparty_space_id)
		VALUES ($1, 'USD', 'Contraparte', $2, $3, $4)`
	requireSQLState(t, runtime, insertCounterparty, fkViolation, space, "ASSET", "HOUSEHOLD_RECEIVABLE", space)
	requireSQLState(t, runtime, insertCounterparty, checkViolation, space, "ASSET", "HOUSEHOLD_RECEIVABLE", nil)
	requireSQLState(t, runtime, insertCounterparty, checkViolation, space, "LIABILITY", "HOUSEHOLD_RECEIVABLE", household)
	requireSQLState(t, runtime, insertCounterparty, checkViolation, space, "ASSET", nil, household)
	mustExec(t, runtime, insertCounterparty, space, "ASSET", "HOUSEHOLD_RECEIVABLE", household)
	// Una cuenta por cobrar por hogar contraparte: se rechaza el duplicado y se admite otro hogar.
	requireSQLState(t, runtime, insertCounterparty, uniqueViolation, space, "ASSET", "HOUSEHOLD_RECEIVABLE", household)
	otherHousehold := createTestHousehold(t, runtime, user.ID)
	mustExec(t, runtime, insertCounterparty, space, "ASSET", "HOUSEHOLD_RECEIVABLE", otherHousehold)

	params := dbgen.GetLedgerAccountBalanceParams{LedgerAccountID: account, SpaceID: space}
	balance, err := q.GetLedgerAccountBalance(t.Context(), params)
	if err != nil {
		t.Fatal(err)
	}
	if balance.CurrencyCode != "USD" || balance.DebitTotalMinor != 0 || balance.CreditTotalMinor != 0 {
		t.Fatalf("saldo inicial inesperado: %+v", balance)
	}
	params.SpaceID = household
	if _, err := q.GetLedgerAccountBalance(t.Context(), params); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("consulta del saldo desde otro espacio: %v", err)
	}

	const changeClass = "UPDATE amuniva.ledger_accounts SET class = 'LIABILITY' WHERE id = $1"
	requireRollbackSQLState(t, runtime, changeClass, insufficientPrivilege, account)
	requireRollbackSQLState(t, owner, changeClass, "AM001", account)
}

func TestFinancialAccountAndCardDiscriminators(t *testing.T) {
	runtime := connect(t, "DB_TEST_RUNTIME_URL")
	owner := connect(t, "DB_TEST_MIGRATE_URL")
	q := dbgen.New(runtime)
	space := createPersonalTestSpace(t, q, createTestUser(t, q).ID)
	otherSpace := createPersonalTestSpace(t, q, createTestUser(t, q).ID)

	const insertLedger = `
		INSERT INTO amuniva.ledger_accounts (space_id, currency_code, name, class)
		VALUES ($1, 'USD', 'Cuenta', $2) RETURNING id`
	asset := scalar[int64](t, runtime, insertLedger, space, "ASSET")
	liability := scalar[int64](t, runtime, insertLedger, space, "LIABILITY")

	const insertFinancial = `
		INSERT INTO amuniva.financial_accounts (space_id, currency_code, ledger_account_id, name, kind, ledger_class)
		VALUES ($1, 'USD', $2, 'Cuenta visible', $3, $4) RETURNING id`
	// DBT-005: la clase declarada debe corresponder al tipo y a la cuenta contable real.
	requireSQLState(t, runtime, insertFinancial, checkViolation, space, asset, "CREDIT_CARD", "ASSET")
	requireSQLState(t, runtime, insertFinancial, fkViolation, space, asset, "CREDIT_CARD", "LIABILITY")
	for _, kind := range []string{"CASH", "BANK", "OTHER_ASSET"} {
		requireSQLState(t, runtime, insertFinancial, checkViolation, space, liability, kind, "LIABILITY")
	}
	requireSQLState(t, runtime, insertFinancial, checkViolation, space, asset, "OTHER_LIABILITY", "ASSET")
	requireSQLState(t, runtime, insertFinancial, fkViolation, otherSpace, asset, "BANK", "ASSET")
	// La cuenta visible comparte moneda con su cuenta contable.
	const insertFinancialCurrency = `
		INSERT INTO amuniva.financial_accounts (space_id, currency_code, ledger_account_id, name, kind, ledger_class)
		VALUES ($1, $2, $3, 'Cuenta visible', 'BANK', 'ASSET')`
	requireSQLState(t, runtime, insertFinancialCurrency, fkViolation, space, "GTQ", asset)

	card := scalar[pgtype.UUID](t, runtime, insertFinancial, space, liability, "CREDIT_CARD", "LIABILITY")
	bank := scalar[pgtype.UUID](t, runtime, insertFinancial, space, asset, "BANK", "ASSET")
	const insertDetails = `
		INSERT INTO amuniva.credit_card_details (financial_account_id, credit_limit_minor)
		VALUES ($1, $2)`
	requireSQLState(t, runtime, insertDetails, fkViolation, bank, nil)
	mustExec(t, runtime, insertDetails, card, nil)
	const changeLimit = "UPDATE amuniva.credit_card_details SET credit_limit_minor = $2 WHERE financial_account_id = $1"
	mustExec(t, runtime, changeLimit, card, int64(0))
	mustExec(t, runtime, changeLimit, card, maxEnteredMinor)
	requireSQLState(t, runtime, changeLimit, checkViolation, card, int64(-1))
	requireSQLState(t, runtime, changeLimit, checkViolation, card, maxEnteredMinor+1)

	const changeKind = "UPDATE amuniva.financial_accounts SET kind = 'CASH' WHERE id = $1"
	requireRollbackSQLState(t, runtime, changeKind, insufficientPrivilege, bank)
	requireRollbackSQLState(t, owner, changeKind, "AM001", bank)

	accounts, err := q.ListFinancialAccountsBySpace(t.Context(), space)
	if err != nil || len(accounts) != 2 {
		t.Fatalf("cuentas visibles del espacio: %d, error: %v", len(accounts), err)
	}
	accounts, err = q.ListFinancialAccountsBySpace(t.Context(), otherSpace)
	if err != nil || len(accounts) != 0 {
		t.Fatalf("cuentas visibles de otro espacio: %d, error: %v", len(accounts), err)
	}
}

func TestJournalPostingIntegrity(t *testing.T) {
	runtime := connect(t, "DB_TEST_RUNTIME_URL")
	owner := connect(t, "DB_TEST_MIGRATE_URL")
	q := dbgen.New(runtime)
	user := createTestUser(t, q)
	space := createPersonalTestSpace(t, q, user.ID)
	otherSpace := createPersonalTestSpace(t, q, createTestUser(t, q).ID)
	gtqUser := createTestUser(t, q)
	gtqSpace := createGTQTestSpace(t, q, gtqUser.ID)

	const insertLedger = `
		INSERT INTO amuniva.ledger_accounts (space_id, currency_code, name, class)
		VALUES ($1, $2, 'Cuenta', 'ASSET') RETURNING id`
	account := scalar[int64](t, runtime, insertLedger, space, "USD")
	otherAccount := scalar[int64](t, runtime, insertLedger, otherSpace, "USD")
	gtqAccount := scalar[int64](t, runtime, insertLedger, gtqSpace, "GTQ")

	const insertEntry = `
		INSERT INTO amuniva.journal_entries (space_id, currency_code, kind, effective_date, created_by_user_id)
		VALUES ($1, $2, 'OPENING', CURRENT_DATE, $3) RETURNING id`
	const insertPosting = `
		INSERT INTO amuniva.journal_postings (journal_entry_id, ledger_account_id, space_id, currency_code, debit_minor, credit_minor)
		VALUES ($1, $2, $3, $4, $5, $6)`
	tx, err := owner.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(t.Context()) }()
	reject := func(sql, state string, args ...any) {
		t.Helper()
		savepoint, err := tx.Begin(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = savepoint.Rollback(t.Context()) }()
		requireSQLState(t, savepoint, sql, state, args...)
	}
	// El asiento usa la moneda del espacio y se atribuye a su titular.
	reject(insertEntry, fkViolation, space, "GTQ", user.ID)
	reject(insertEntry, fkViolation, space, "USD", gtqUser.ID)

	gtqEntry := scalar[int64](t, tx, insertEntry, gtqSpace, "GTQ", gtqUser.ID)
	reject(insertPosting, fkViolation, gtqEntry, gtqAccount, gtqSpace, "USD", int64(1), int64(0))
	mustExec(t, tx, insertPosting, gtqEntry, gtqAccount, gtqSpace, "GTQ", int64(1), int64(0))

	entry := scalar[int64](t, tx, insertEntry, space, "USD", user.ID)
	reject(insertPosting, fkViolation, entry, otherAccount, space, "USD", int64(1), int64(0))
	reject(insertPosting, fkViolation, entry, otherAccount, otherSpace, "USD", int64(1), int64(0))
	reject(insertPosting, fkViolation, entry, gtqAccount, space, "USD", int64(1), int64(0))

	// DBT-009: ambos lados tienen los mismos límites y solo uno puede ser positivo.
	for _, amounts := range [][2]int64{{0, 0}, {-1, 0}, {0, -1}, {1, -1}, {-1, 1}, {1, 1},
		{maxEnteredMinor + 1, 0}, {0, maxEnteredMinor + 1}} {
		reject(insertPosting, checkViolation, entry, account, space, "USD", amounts[0], amounts[1])
	}
	for _, amounts := range [][2]int64{{1, 0}, {0, 1}, {maxEnteredMinor, 0}, {0, maxEnteredMinor}} {
		mustExec(t, tx, insertPosting, entry, account, space, "USD", amounts[0], amounts[1])
	}

	// AM001: asientos y partidas son inmutables incluso para el dueño del schema.
	for _, sql := range []string{
		"UPDATE amuniva.journal_entries SET kind = 'ADJUSTMENT' WHERE id = $1",
		"UPDATE amuniva.journal_entries SET effective_date = effective_date + 1 WHERE id = $1",
		"UPDATE amuniva.journal_postings SET debit_minor = debit_minor + credit_minor WHERE journal_entry_id = $1 AND credit_minor > 0",
		"UPDATE amuniva.journal_postings SET credit_minor = credit_minor + debit_minor WHERE journal_entry_id = $1 AND debit_minor > 0",
	} {
		reject(sql, "AM001", entry)
	}
	reject("UPDATE amuniva.journal_postings SET ledger_account_id = $2 WHERE journal_entry_id = $1", "AM001", entry, otherAccount)
}

func TestSystemAccountsStayActiveAndCurrencyCatalog(t *testing.T) {
	runtime := connect(t, "DB_TEST_RUNTIME_URL")
	q := dbgen.New(runtime)
	space := createPersonalTestSpace(t, q, createTestUser(t, q).ID)
	if err := q.ProvisionSystemLedgerAccounts(t.Context(), space); err != nil {
		t.Fatal(err)
	}
	const archive = "UPDATE amuniva.ledger_accounts SET status = 'ARCHIVED' WHERE space_id = $1 AND system_key = 'INCOME'"
	requireSQLState(t, runtime, archive, checkViolation, space)
	mustExec(t, runtime, "UPDATE amuniva.ledger_accounts SET name = 'Ingresos' WHERE space_id = $1 AND system_key = 'INCOME'", space)

	const seeded = "SELECT count(*) FROM amuniva.currencies WHERE code IN ('USD', 'GTQ', 'MXN', 'HNL') AND minor_units = 2"
	if got := scalar[int64](t, runtime, seeded); got != 4 {
		t.Fatalf("monedas del catálogo con dos decimales: %d, se esperaban 4", got)
	}
}

func TestImmutableColumnTriggersCoverAllColumns(t *testing.T) {
	owner := connect(t, "DB_TEST_MIGRATE_URL")
	for table, mutable := range map[string][]string{
		"amuniva.journal_entries":        nil,
		"amuniva.journal_postings":       nil,
		"amuniva.financial_transactions": {"category_id", "description"},
		"amuniva.transaction_categories": {"name", "active"},
		"amuniva.idempotency_records":    {"resource_type", "resource_public_id", "response_code"},
		"amuniva.outbox_events":          {"available_at", "attempts", "last_error", "claimed_until", "claim_token", "processed_at", "dead_at", "plus_exhausted_at", "plus_skipped"},
		// H-05: las columnas mutables son exactamente las concedidas por el grant
		// de UPDATE de app_runtime en 00001.
		"amuniva.user_credentials":   {"password_hash", "updated_at"},
		"amuniva.mfa_totp_factors":   {"confirmed_at", "last_used_step", "disabled_at"},
		"amuniva.mfa_recovery_codes": {"used_at"},
	} {
		columns := scalar[[]string](t, owner, `
			SELECT array_agg(attname::text ORDER BY attname::text COLLATE "C")
			FROM pg_attribute
			WHERE attrelid = $1::text::regclass AND attnum > 0 AND NOT attisdropped`, table)
		args := scalar[[]byte](t, owner, `
			SELECT tgargs
			FROM pg_trigger
			WHERE tgrelid = $1::text::regclass
			  AND tgfoid = 'amuniva.prevent_immutable_columns()'::regprocedure
			  AND NOT tgisinternal`, table)
		columns = slices.DeleteFunc(columns, func(column string) bool { return slices.Contains(mutable, column) })
		protected := strings.Split(strings.TrimSuffix(string(args), "\x00"), "\x00")
		slices.Sort(protected)
		if !slices.Equal(columns, protected) {
			t.Errorf("%s: columnas %v, protegidas por AM001 %v", table, columns, protected)
		}
	}
}

// The delivery decision changes under a lease. No application role may
// fabricate a skip or erase evidence of a possible delivery directly.
func TestPlusSkipRequiresFacade(t *testing.T) {
	owner := connect(t, "DB_TEST_MIGRATE_URL")
	for _, role := range []string{"app_runtime", "app_worker", "app_readonly"} {
		if scalar[bool](t, owner, `SELECT has_column_privilege($1::name,'amuniva.outbox_events','plus_skipped','INSERT, UPDATE')`, role) {
			t.Errorf("%s can forge a skipped Plus notification", role)
		}
	}
}
