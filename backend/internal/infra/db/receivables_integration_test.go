//go:build integration

package db_test

import (
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"
)

func TestReceivableFacadeInvariantsAndValidation(t *testing.T) {
	runtime := connect(t, "DB_TEST_RUNTIME_URL")
	owner := connect(t, "DB_TEST_MIGRATE_URL")
	q := dbgen.New(runtime)
	user := createTestUser(t, q)
	space := createPersonalTestSpace(t, q, user.ID)
	addTestMembership(t, q, space, user.ID, "PERSONAL", "OWNER")
	if err := q.ProvisionSystemLedgerAccounts(t.Context(), space); err != nil {
		t.Fatal(err)
	}
	otherSpace := createPersonalTestSpace(t, q, createTestUser(t, q).ID)
	if err := q.ProvisionSystemLedgerAccounts(t.Context(), otherSpace); err != nil {
		t.Fatal(err)
	}
	const insertAccount = `
		INSERT INTO amuniva.financial_accounts
			(space_id, currency_code, ledger_account_id, name, kind, ledger_class)
		VALUES ($1, 'USD', $2, $3, $4, $5) RETURNING id`
	insertLedger := func(spaceID pgtype.UUID, class, name, kind string) (int64, pgtype.UUID) {
		t.Helper()
		ledgerID := scalar[int64](t, runtime, `
			INSERT INTO amuniva.ledger_accounts (space_id, currency_code, name, class)
			VALUES ($1, 'USD', $2, $3) RETURNING id`, spaceID, name, class)
		accountID := scalar[pgtype.UUID](t, runtime, insertAccount, spaceID, ledgerID, name, kind, class)
		return ledgerID, accountID
	}
	bankLedger, bank := insertLedger(space, "ASSET", "Banco", "BANK")
	receivableLedger, receivable := insertLedger(space, "ASSET", "Me deben", "RECEIVABLE")
	_, otherReceivable := insertLedger(space, "ASSET", "Me deben 2", "RECEIVABLE")
	_, foreignBank := insertLedger(otherSpace, "ASSET", "Banco ajeno", "BANK")
	_, foreignReceivable := insertLedger(otherSpace, "ASSET", "Me deben ajeno", "RECEIVABLE")
	incomeLedger := scalar[int64](t, runtime, `
		SELECT id FROM amuniva.ledger_accounts WHERE space_id = $1 AND system_key = 'INCOME'`, space)
	insertDetails := func(account, spaceID pgtype.UUID, debtor string, original int64, date any, note any) {
		t.Helper()
		mustExec(t, runtime, `
			INSERT INTO amuniva.receivable_details
				(financial_account_id, space_id, account_kind, debtor, original_minor, expected_date, note)
			VALUES ($1, $2, 'RECEIVABLE', $3, $4, $5, $6)`,
			account, spaceID, debtor, original, date, note)
	}
	requireSQLState(t, runtime, `
		INSERT INTO amuniva.receivable_details
			(financial_account_id, space_id, account_kind, debtor, original_minor)
		VALUES ($1, $2, 'LOAN', 'Deudor', 100)`, checkViolation, receivable, space)
	requireSQLState(t, runtime, `
		INSERT INTO amuniva.receivable_details
			(financial_account_id, space_id, account_kind, debtor, original_minor, note)
		VALUES ($1, $2, 'RECEIVABLE', 'Deudor', 100, repeat('a', 501))`, checkViolation, otherReceivable, space)
	requireSQLState(t, runtime, `
		INSERT INTO amuniva.receivable_details
			(financial_account_id, space_id, account_kind, debtor, original_minor, expected_date)
		VALUES ($1, $2, 'RECEIVABLE', 'Deudor', 100, DATE '1899-12-31')`, checkViolation, otherReceivable, space)
	requireSQLState(t, runtime, `
		INSERT INTO amuniva.receivable_details
			(financial_account_id, space_id, account_kind, debtor, original_minor)
		VALUES ($1, $2, 'RECEIVABLE', 'Deudor', 100)`, fkViolation, bank, space)
	insertDetails(receivable, space, "Deudor", 1000, "2027-01-15", "Nota")
	insertDetails(otherReceivable, space, "Otro", 500, nil, nil)
	// Immutable key columns on receivable_details (owner bypasses grants).
	requireRollbackSQLState(t, owner, `
		UPDATE amuniva.receivable_details SET account_kind = 'RECEIVABLE', space_id = $2
		WHERE financial_account_id = $1`, "AM001", receivable, otherSpace)
	requireRollbackSQLState(t, runtime, `
		UPDATE amuniva.receivable_details SET space_id = $2 WHERE financial_account_id = $1`, insufficientPrivilege, receivable, otherSpace)

	incomeCategory := scalar[int64](t, runtime, `
		INSERT INTO amuniva.transaction_categories (space_id, kind, name)
		VALUES ($1, 'INCOME', 'Intereses') RETURNING id`, space)
	incomePublic := scalar[pgtype.UUID](t, runtime, `
		SELECT public_id FROM amuniva.transaction_categories WHERE id = $1`, incomeCategory)
	expenseCategory := scalar[int64](t, runtime, `
		INSERT INTO amuniva.transaction_categories (space_id, kind, name)
		VALUES ($1, 'EXPENSE', 'Condonado') RETURNING id`, space)
	expensePublic := scalar[pgtype.UUID](t, runtime, `
		SELECT public_id FROM amuniva.transaction_categories WHERE id = $1`, expenseCategory)
	foreignIncome := scalar[pgtype.UUID](t, runtime, `
		INSERT INTO amuniva.transaction_categories (space_id, kind, name)
		VALUES ($1, 'INCOME', 'Ajena') RETURNING public_id`, otherSpace)
	const date = "2026-12-17"

	record := func(kind string, primary, other pgtype.UUID, amount int64, category pgtype.UUID, description string) (pgtype.UUID, error) {
		var transactionID pgtype.UUID
		err := runtime.QueryRow(t.Context(), `
			SELECT transaction_public_id FROM amuniva.record_financial_transaction(
				$1, $2, $3, $4, $5, $6, $7, $8, $9::date
			)`, space, user.ID, kind, primary, other, category, amount, description, date).Scan(&transactionID)
		return transactionID, err
	}
	// Fund the bank account and lend to the receivable via TRANSFER (no income/expense).
	opening, err := record("OPENING", bank, pgtype.UUID{}, 200000, pgtype.UUID{}, "")
	if err != nil {
		t.Fatal(err)
	}
	lending, err := record("TRANSFER", bank, receivable, 100000, pgtype.UUID{}, "Préstamo")
	if err != nil {
		t.Fatal(err)
	}
	if got := scalar[int64](t, runtime, `
		SELECT count(*) FROM amuniva.financial_transactions t
		JOIN amuniva.journal_postings p ON p.journal_entry_id = t.journal_entry_id
		JOIN amuniva.ledger_accounts la ON la.id = p.ledger_account_id
		WHERE t.public_id IN ($1, $2) AND la.system_key IN ('INCOME', 'EXPENSE')`, opening, lending); got != 0 {
		t.Fatal("opening or lending touched INCOME or EXPENSE")
	}
	assertJournalBalance(t, q, space, receivableLedger, 100000, 0)

	recordCollection := func(receivableID, assetID pgtype.UUID, principal, interest int64, category pgtype.UUID, description string) (pgtype.UUID, error) {
		var transactionID pgtype.UUID
		err := runtime.QueryRow(t.Context(), `
			SELECT transaction_public_id FROM amuniva.record_receivable_collection(
				$1, $2, $3, $4, $5, $6, $7, $8, $9::date
			)`, space, user.ID, receivableID, assetID, principal, interest, category, description, date).Scan(&transactionID)
		return transactionID, err
	}

	// Compound collection: principal is not income; interest is income with category.
	collectionID, err := recordCollection(receivable, bank, 70000, 20000, incomePublic, "Cobro 1")
	if err != nil {
		t.Fatal(err)
	}
	var lines int
	var receivableCredit, incomeCredit, bankDebit, debitTotal, creditTotal int64
	if err := runtime.QueryRow(t.Context(), `
		SELECT count(*),
		       coalesce(sum(p.credit_minor) FILTER (WHERE la.id = $2), 0)::bigint,
		       coalesce(sum(p.credit_minor) FILTER (WHERE la.system_key = 'INCOME'), 0)::bigint,
		       coalesce(sum(p.debit_minor) FILTER (WHERE fa.id = $3), 0)::bigint,
		       sum(p.debit_minor), sum(p.credit_minor)
		FROM amuniva.financial_transactions AS t
		JOIN amuniva.journal_postings AS p ON p.journal_entry_id = t.journal_entry_id
		JOIN amuniva.ledger_accounts AS la ON la.id = p.ledger_account_id
		LEFT JOIN amuniva.financial_accounts AS fa ON fa.ledger_account_id = p.ledger_account_id AND fa.space_id = t.space_id
		WHERE t.public_id = $1`, collectionID, receivableLedger, bank).Scan(
		&lines, &receivableCredit, &incomeCredit, &bankDebit, &debitTotal, &creditTotal); err != nil {
		t.Fatal(err)
	}
	if lines != 3 || receivableCredit != 70000 || incomeCredit != 20000 || bankDebit != 90000 ||
		debitTotal != 90000 || creditTotal != 90000 {
		t.Fatalf("compound collection lines=%d receivable=%d income=%d bank=%d totals=%d/%d",
			lines, receivableCredit, incomeCredit, bankDebit, debitTotal, creditTotal)
	}
	var movementKind, description string
	var primary, other pgtype.UUID
	var amount int64
	if err := runtime.QueryRow(t.Context(), `
		SELECT kind, primary_account_id, other_account_id, amount_minor, description
		FROM amuniva.financial_transactions WHERE public_id = $1`, collectionID).Scan(
		&movementKind, &primary, &other, &amount, &description); err != nil {
		t.Fatal(err)
	}
	if movementKind != "RECEIVABLE_COLLECTION" || primary != bank || other != receivable || amount != 90000 || description != "Cobro 1" {
		t.Fatalf("unexpected receivable collection movement: %s %v %v %d %q", movementKind, primary, other, amount, description)
	}
	var detailPrincipal, detailInterest, detailCategory int64
	if err := runtime.QueryRow(t.Context(), `
		SELECT d.principal_minor, d.interest_minor, d.category_id
		FROM amuniva.receivable_collection_details AS d
		JOIN amuniva.financial_transactions AS t ON t.id = d.transaction_id
		WHERE t.public_id = $1`, collectionID).Scan(&detailPrincipal, &detailInterest, &detailCategory); err != nil {
		t.Fatal(err)
	}
	if detailPrincipal != 70000 || detailInterest != 20000 || detailCategory != incomeCategory {
		t.Fatalf("unexpected collection detail: %d %d %d", detailPrincipal, detailInterest, detailCategory)
	}
	assertJournalBalance(t, q, space, receivableLedger, 100000, 70000)
	assertJournalBalance(t, q, space, incomeLedger, 0, 20000)
	assertJournalBalance(t, q, space, bankLedger, 290000, 100000)

	// Zero legs are omitted.
	principalOnly, err := recordCollection(receivable, bank, 20000, 0, pgtype.UUID{}, "")
	if err != nil {
		t.Fatal(err)
	}
	interestOnly, err := recordCollection(receivable, bank, 0, 5000, incomePublic, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		id    pgtype.UUID
		lines int
	}{{principalOnly, 2}, {interestOnly, 2}} {
		if got := scalar[int](t, runtime, `
			SELECT count(*) FROM amuniva.financial_transactions t
			JOIN amuniva.journal_postings p ON p.journal_entry_id = t.journal_entry_id
			WHERE t.public_id = $1`, tc.id); got != tc.lines {
			t.Fatalf("zero leg was not omitted: got %d lines, want %d", got, tc.lines)
		}
	}
	if got := scalar[int](t, runtime, `
		SELECT count(*) FROM amuniva.financial_transactions t
		JOIN amuniva.journal_postings p ON p.journal_entry_id = t.journal_entry_id
		JOIN amuniva.ledger_accounts la ON la.id = p.ledger_account_id
		WHERE t.public_id = $1 AND la.system_key = 'INCOME'`, principalOnly); got != 0 {
		t.Fatal("principal-only collection credited INCOME")
	}
	if got := scalar[int](t, runtime, `
		SELECT count(*) FROM amuniva.financial_transactions t
		JOIN amuniva.journal_postings p ON p.journal_entry_id = t.journal_entry_id
		WHERE t.public_id = $1 AND p.ledger_account_id = $2`, interestOnly, receivableLedger); got != 0 {
		t.Fatal("interest-only collection touched the receivable account")
	}
	assertJournalBalance(t, q, space, receivableLedger, 100000, 90000)
	assertJournalBalance(t, q, space, incomeLedger, 0, 25000)

	// Facade validation SQLSTATEs.
	for _, tc := range []struct {
		name                string
		receivable, asset   pgtype.UUID
		principal, interest int64
		category            pgtype.UUID
		description         string
		date                string
		want                string
	}{
		{"negative principal", receivable, bank, -1, 0, pgtype.UUID{}, "", date, "AM102"},
		{"negative interest", receivable, bank, 0, -1, pgtype.UUID{}, "", date, "AM102"},
		{"overflow total", receivable, bank, maxEnteredMinor, 1, pgtype.UUID{}, "", date, "AM102"},
		{"zero total", receivable, bank, 0, 0, pgtype.UUID{}, "", date, "AM102"},
		{"asset equals receivable", receivable, receivable, 100, 0, pgtype.UUID{}, "", date, "AM113"},
		{"asset is receivable", receivable, otherReceivable, 100, 0, pgtype.UUID{}, "", date, "AM113"},
		{"receivable is bank", bank, bank, 100, 0, pgtype.UUID{}, "", date, "AM113"},
		{"overpayment", receivable, bank, 10001, 0, pgtype.UUID{}, "", date, "AM122"},
		{"expense category", receivable, bank, 0, 100, expensePublic, "", date, "AM114"},
		{"foreign category", receivable, bank, 0, 100, foreignIncome, "", date, "AM114"},
		{"foreign asset", receivable, foreignBank, 0, 100, pgtype.UUID{}, "", date, "AM104"},
		{"foreign receivable", foreignReceivable, bank, 0, 100, pgtype.UUID{}, "", date, "AM104"},
		{"long description", receivable, bank, 0, 100, pgtype.UUID{}, strings.Repeat("a", 501), date, "AM115"},
		{"invalid date", receivable, bank, 0, 100, pgtype.UUID{}, "", "1899-12-31", "AM111"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var transactionID pgtype.UUID
			err := runtime.QueryRow(t.Context(), `
				SELECT transaction_public_id FROM amuniva.record_receivable_collection(
					$1, $2, $3, $4, $5, $6, $7, $8, $9::date
				)`, space, user.ID, tc.receivable, tc.asset, tc.principal, tc.interest, tc.category, tc.description, tc.date).Scan(&transactionID)
			requireJournalState(t, err, tc.want)
		})
	}

	// Archived receivable is rejected.
	mustExec(t, runtime, "UPDATE amuniva.financial_accounts SET status = 'ARCHIVED' WHERE id = $1", receivable)
	_, err = recordCollection(receivable, bank, 0, 100, pgtype.UUID{}, "")
	requireJournalState(t, err, "AM106")
	mustExec(t, runtime, "UPDATE amuniva.financial_accounts SET status = 'ACTIVE' WHERE id = $1", receivable)

	// Condonation is an EXPENSE whose primary account is the receivable.
	forgiven, err := record("EXPENSE", receivable, pgtype.UUID{}, 5000, expensePublic, "Condonado")
	if err != nil {
		t.Fatal(err)
	}
	if got := scalar[int64](t, runtime, `
		SELECT coalesce(sum(p.debit_minor) FILTER (WHERE la.system_key = 'EXPENSE'), 0)::bigint
		FROM amuniva.financial_transactions t
		JOIN amuniva.journal_postings p ON p.journal_entry_id = t.journal_entry_id
		JOIN amuniva.ledger_accounts la ON la.id = p.ledger_account_id
		WHERE t.public_id = $1`, forgiven); got != 5000 {
		t.Fatalf("condonation expense debit = %d", got)
	}
	assertJournalBalance(t, q, space, receivableLedger, 100000, 95000)

	// Generic INCOME to a receivable is rejected; LOAN_* and RECEIVABLE_COLLECTION are not generic kinds.
	for _, tc := range []struct {
		name string
		kind string
		want string
	}{
		{"income to receivable", "INCOME", "AM113"},
		{"receivable collection generic", "RECEIVABLE_COLLECTION", "AM112"},
		{"loan payment generic", "LOAN_PAYMENT", "AM112"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := record(tc.kind, receivable, pgtype.UUID{}, 100, pgtype.UUID{}, "")
			requireJournalState(t, err, tc.want)
		})
	}

	// Detail table is append-only even for the owner; runtime cannot write it.
	requireRollbackSQLState(t, owner, `
		UPDATE amuniva.receivable_collection_details SET principal_minor = 0
		WHERE transaction_id = (SELECT id FROM amuniva.financial_transactions WHERE public_id = $1)`, "AM002", collectionID)
	requireRollbackSQLState(t, owner, `
		DELETE FROM amuniva.receivable_collection_details
		WHERE transaction_id = (SELECT id FROM amuniva.financial_transactions WHERE public_id = $1)`, "AM002", collectionID)
	requireRollbackSQLState(t, owner, `TRUNCATE amuniva.receivable_collection_details`, "AM002")
	requireRollbackSQLState(t, runtime, `
		INSERT INTO amuniva.receivable_collection_details
			(transaction_id, space_id, principal_minor, interest_minor)
		VALUES ($1, $2, 1, 0)`,
		insufficientPrivilege, scalar[int64](t, runtime, "SELECT id FROM amuniva.financial_transactions WHERE public_id = $1", collectionID), space)
	requireRollbackSQLState(t, runtime, `
		UPDATE amuniva.receivable_collection_details SET principal_minor = 0 WHERE false`, insufficientPrivilege)
	requireRollbackSQLState(t, runtime, `
		DELETE FROM amuniva.receivable_collection_details WHERE false`, insufficientPrivilege)

	// Reversal keeps the original breakdown visible and restores balances.
	var reversalPublicID pgtype.UUID
	if err := runtime.QueryRow(t.Context(), `
		SELECT transaction_public_id FROM amuniva.reverse_financial_transaction($1, $2, $3, $4::date)`,
		space, collectionID, user.ID, date).Scan(&reversalPublicID); err != nil {
		t.Fatal(err)
	}
	row, err := q.GetFinancialTransactionByPublicID(t.Context(), dbgen.GetFinancialTransactionByPublicIDParams{
		SpaceID: space, PublicID: reversalPublicID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if row.Kind != "REVERSAL" || !row.ReceivablePrincipalMinor.Valid || row.ReceivablePrincipalMinor.Int64 != 70000 ||
		row.ReceivableInterestMinor.Int64 != 20000 || row.ReceivableCategoryPublicID != incomePublic {
		t.Fatalf("reversal read model lost receivable detail: %+v", row)
	}
	assertJournalBalance(t, q, space, receivableLedger, 170000, 95000)
	assertJournalBalance(t, q, space, incomeLedger, 20000, 25000)
	assertJournalConsistency(t, q, space)
	_, err = q.ReverseFinancialTransaction(t.Context(), dbgen.ReverseFinancialTransactionParams{
		SpaceID: space, ActorUserID: user.ID, TransactionPublicID: reversalPublicID,
		EffectiveDate: pgtype.Date{Time: mustDate(t, date), Valid: true},
	})
	requireJournalState(t, err, "AM108")

	// Adjusting a receivable below zero is rejected by the shared balance policy.
	requireJournalState(t, runtime.QueryRow(t.Context(), `
		SELECT transaction_public_id FROM amuniva.adjust_financial_account_balance($1, $2, $3, -1, $4::date, NULL)`,
		space, user.ID, receivable, date).Scan(&reversalPublicID), "AM122")
}

func TestLoanFacadeRejectsReceivableAsset(t *testing.T) {
	runtime := connect(t, "DB_TEST_RUNTIME_URL")
	q := dbgen.New(runtime)
	user := createTestUser(t, q)
	space := createPersonalTestSpace(t, q, user.ID)
	addTestMembership(t, q, space, user.ID, "PERSONAL", "OWNER")
	if err := q.ProvisionSystemLedgerAccounts(t.Context(), space); err != nil {
		t.Fatal(err)
	}
	const insertAccount = `
		INSERT INTO amuniva.financial_accounts
			(space_id, currency_code, ledger_account_id, name, kind, ledger_class)
		VALUES ($1, 'USD', $2, $3, $4, $5) RETURNING id`
	insertLedger := func(name, kind, class string) pgtype.UUID {
		t.Helper()
		ledgerID := scalar[int64](t, runtime, `
			INSERT INTO amuniva.ledger_accounts (space_id, currency_code, name, class)
			VALUES ($1, 'USD', $2, $3) RETURNING id`, space, name, class)
		return scalar[pgtype.UUID](t, runtime, insertAccount, space, ledgerID, name, kind, class)
	}
	receivable := insertLedger("Me deben", "RECEIVABLE", "ASSET")
	loanAccount := insertLedger("Préstamo", "LOAN", "LIABILITY")
	const date = "2026-12-17"
	for _, kind := range []string{"LOAN_PAYMENT", "LOAN_DISBURSEMENT"} {
		t.Run(kind, func(t *testing.T) {
			var transactionID pgtype.UUID
			err := runtime.QueryRow(t.Context(), `
				SELECT transaction_public_id FROM amuniva.record_loan_movement(
					$1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11::date
				)`, space, user.ID, kind, receivable, loanAccount, int64(100), int64(0), int64(0),
				pgtype.UUID{}, "", date).Scan(&transactionID)
			requireJournalState(t, err, "AM113")
		})
	}
}
