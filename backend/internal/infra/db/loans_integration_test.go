//go:build integration

package db_test

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"
)

func TestLoanFacadeInvariantsAndValidation(t *testing.T) {
	runtime := connect(t, "DB_TEST_RUNTIME_URL")
	owner := connect(t, "DB_TEST_MIGRATE_URL")
	q := dbgen.New(runtime)
	user := createTestUser(t, q)
	space := createPersonalTestSpace(t, q, user.ID)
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
	insertLedger := func(space pgtype.UUID, class, name, kind string) (int64, pgtype.UUID) {
		t.Helper()
		ledgerID := scalar[int64](t, runtime, `
			INSERT INTO amuniva.ledger_accounts (space_id, currency_code, name, class)
			VALUES ($1, 'USD', $2, $3) RETURNING id`, space, name, class)
		accountID := scalar[pgtype.UUID](t, runtime, insertAccount, space, ledgerID, name, kind, class)
		return ledgerID, accountID
	}
	bankLedger, bank := insertLedger(space, "ASSET", "Banco", "BANK")
	loanLedger, loanAccount := insertLedger(space, "LIABILITY", "Préstamo", "LOAN")
	_, cash := insertLedger(space, "ASSET", "Efectivo", "CASH")
	_, otherBank := insertLedger(otherSpace, "ASSET", "Banco ajeno", "BANK")
	_, otherLoan := insertLedger(otherSpace, "LIABILITY", "Préstamo ajeno", "LOAN")
	expenseCategory := scalar[int64](t, runtime, `
		INSERT INTO amuniva.transaction_categories (space_id, kind, name)
		VALUES ($1, 'EXPENSE', 'Intereses') RETURNING id`, space)
	expensePublic := scalar[pgtype.UUID](t, runtime, `
		SELECT public_id FROM amuniva.transaction_categories WHERE id = $1`, expenseCategory)
	incomeCategory := scalar[int64](t, runtime, `
		INSERT INTO amuniva.transaction_categories (space_id, kind, name)
		VALUES ($1, 'INCOME', 'Sueldo') RETURNING id`, space)
	incomePublic := scalar[pgtype.UUID](t, runtime, `
		SELECT public_id FROM amuniva.transaction_categories WHERE id = $1`, incomeCategory)
	foreignCategory := scalar[pgtype.UUID](t, runtime, `
		INSERT INTO amuniva.transaction_categories (space_id, kind, name)
		VALUES ($1, 'EXPENSE', 'Ajena') RETURNING public_id`, otherSpace)

	const insertLoan = `
		INSERT INTO amuniva.loan_details
			(financial_account_id, space_id, account_kind, creditor, original_minor,
			 annual_rate_e4, term_months, installment_minor, payment_day, start_date)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`
	// CHECK: LOAN requires rate, term, day and start date.
	requireSQLState(t, runtime, insertLoan, checkViolation,
		loanAccount, space, "LOAN", "Banco", int64(1000), nil, nil, nil, nil, nil)
	// FK: the declared kind must match the financial account kind.
	requireSQLState(t, runtime, insertLoan, fkViolation,
		bank, space, "LOAN", "Banco", int64(1000), int32(12_0000), int16(12), nil, int16(1), "2026-01-01")
	mustExec(t, runtime, insertLoan, loanAccount, space, "LOAN", "Banco", int64(1000),
		int32(12_0000), int16(12), nil, int16(1), "2026-01-01")
	// Immutable key columns on loan_details (owner would bypass grants).
	requireRollbackSQLState(t, owner, `
		UPDATE amuniva.loan_details SET account_kind = 'INFORMAL_DEBT'
		WHERE financial_account_id = $1`, "AM001", loanAccount)
	requireRollbackSQLState(t, owner, `
		UPDATE amuniva.loan_details SET space_id = $2
		WHERE financial_account_id = $1`, "AM001", loanAccount, otherSpace)

	recordLoan := func(spaceID, actor pgtype.UUID, kind string, asset, loan pgtype.UUID,
		principal, interest, fees int64, category pgtype.UUID, date string) (pgtype.UUID, error) {
		var transactionID pgtype.UUID
		err := runtime.QueryRow(t.Context(), `
			SELECT transaction_public_id FROM amuniva.record_loan_movement(
				$1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11::date
			)`, spaceID, actor, kind, asset, loan, principal, interest, fees, category, "Pago", date).Scan(&transactionID)
		return transactionID, err
	}
	const date = "2026-12-17"

	// Valid compound payment: capital + interest + fees = total, 3 lines.
	paymentID, err := recordLoan(space, user.ID, "LOAN_PAYMENT", bank, loanAccount,
		700, 200, 100, expensePublic, date)
	if err != nil {
		t.Fatal(err)
	}
	var lines int
	var loanDebit, expenseDebit, bankCredit, debitTotal, creditTotal int64
	if err := runtime.QueryRow(t.Context(), `
		SELECT count(*),
		       coalesce(sum(p.debit_minor) FILTER (WHERE p.ledger_account_id = $2), 0)::bigint,
		       coalesce(sum(p.debit_minor) FILTER (WHERE la.system_key = 'EXPENSE'), 0)::bigint,
		       coalesce(sum(p.credit_minor) FILTER (WHERE p.ledger_account_id = $3), 0)::bigint,
		       sum(p.debit_minor), sum(p.credit_minor)
		FROM amuniva.financial_transactions AS t
		JOIN amuniva.journal_postings AS p ON p.journal_entry_id = t.journal_entry_id
		JOIN amuniva.ledger_accounts AS la ON la.id = p.ledger_account_id
		WHERE t.public_id = $1`, paymentID, loanLedger, bankLedger).Scan(&lines, &loanDebit, &expenseDebit, &bankCredit, &debitTotal, &creditTotal); err != nil {
		t.Fatal(err)
	}
	if lines != 3 || loanDebit != 700 || expenseDebit != 300 || bankCredit != 1000 || debitTotal != 1000 || creditTotal != 1000 {
		t.Fatalf("compound loan payment lines=%d loan=%d expense=%d bank=%d totals=%d/%d",
			lines, loanDebit, expenseDebit, bankCredit, debitTotal, creditTotal)
	}
	var detailPrincipal, detailInterest, detailFees int64
	var detailCategory int64
	if err := runtime.QueryRow(t.Context(), `
		SELECT d.principal_minor, d.interest_minor, d.fees_minor, d.category_id
		FROM amuniva.loan_payment_details AS d
		JOIN amuniva.financial_transactions AS t ON t.id = d.transaction_id
		WHERE t.public_id = $1`, paymentID).Scan(&detailPrincipal, &detailInterest, &detailFees, &detailCategory); err != nil {
		t.Fatal(err)
	}
	if detailPrincipal != 700 || detailInterest != 200 || detailFees != 100 || detailCategory != expenseCategory {
		t.Fatalf("unexpected loan payment detail: %d %d %d %d", detailPrincipal, detailInterest, detailFees, detailCategory)
	}

	// Zero legs are omitted.
	principalOnly, err := recordLoan(space, user.ID, "LOAN_PAYMENT", bank, loanAccount, 100, 0, 0, pgtype.UUID{}, date)
	if err != nil {
		t.Fatal(err)
	}
	interestOnly, err := recordLoan(space, user.ID, "LOAN_PAYMENT", bank, loanAccount, 0, 50, 0, expensePublic, date)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		id    pgtype.UUID
		lines int
	}{
		{principalOnly, 2}, {interestOnly, 2},
	} {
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
		WHERE t.public_id = $1 AND p.debit_minor > 0 AND la.system_key = 'EXPENSE'`, principalOnly); got != 0 {
		t.Fatal("principal-only payment debited EXPENSE")
	}
	if got := scalar[int](t, runtime, `
		SELECT count(*) FROM amuniva.financial_transactions t
		JOIN amuniva.journal_postings p ON p.journal_entry_id = t.journal_entry_id
		WHERE t.public_id = $1 AND p.ledger_account_id = $2`, interestOnly, loanLedger); got != 0 {
		t.Fatal("interest-only payment debited the loan liability")
	}

	// Disbursement is not income: 2 lines, no payment detail.
	disbursementID, err := recordLoan(space, user.ID, "LOAN_DISBURSEMENT", bank, loanAccount, 1000, 0, 0, pgtype.UUID{}, date)
	if err != nil {
		t.Fatal(err)
	}
	if got := scalar[int](t, runtime, `
		SELECT count(*) FROM amuniva.financial_transactions t
		JOIN amuniva.journal_postings p ON p.journal_entry_id = t.journal_entry_id
		JOIN amuniva.ledger_accounts la ON la.id = p.ledger_account_id
		WHERE t.public_id = $1 AND (la.system_key IN ('INCOME', 'EXPENSE'))`, disbursementID); got != 0 {
		t.Fatal("disbursement touched INCOME or EXPENSE")
	}
	if got := scalar[int](t, runtime, `
		SELECT count(*) FROM amuniva.financial_transactions t
		JOIN amuniva.journal_postings p ON p.journal_entry_id = t.journal_entry_id
		WHERE t.public_id = $1`, disbursementID); got != 2 {
		t.Fatalf("disbursement lines = %d", got)
	}

	// Facade validation SQLSTATEs.
	for _, tc := range []struct {
		name      string
		spaceID   pgtype.UUID
		kind      string
		asset     pgtype.UUID
		loan      pgtype.UUID
		principal int64
		interest  int64
		fees      int64
		category  pgtype.UUID
		want      string
	}{
		{"invalid kind", space, "EXPENSE", bank, loanAccount, 100, 0, 0, pgtype.UUID{}, "AM112"},
		{"negative principal", space, "LOAN_PAYMENT", bank, loanAccount, -1, 0, 0, pgtype.UUID{}, "AM102"},
		{"overflow total", space, "LOAN_PAYMENT", bank, loanAccount, maxEnteredMinor, 1, 0, pgtype.UUID{}, "AM102"},
		{"disbursement with interest", space, "LOAN_DISBURSEMENT", bank, loanAccount, 100, 1, 0, pgtype.UUID{}, "AM102"},
		{"disbursement with category", space, "LOAN_DISBURSEMENT", bank, loanAccount, 100, 0, 0, expensePublic, "AM114"},
		{"income category", space, "LOAN_PAYMENT", bank, loanAccount, 100, 0, 0, incomePublic, "AM114"},
		{"foreign category", space, "LOAN_PAYMENT", bank, loanAccount, 100, 0, 0, foreignCategory, "AM114"},
		{"cash loan account", space, "LOAN_PAYMENT", bank, cash, 100, 0, 0, pgtype.UUID{}, "AM113"},
		{"asset equals loan", space, "LOAN_PAYMENT", loanAccount, loanAccount, 100, 0, 0, pgtype.UUID{}, "AM113"},
		{"foreign asset", space, "LOAN_PAYMENT", otherBank, loanAccount, 100, 0, 0, pgtype.UUID{}, "AM104"},
		{"foreign loan", space, "LOAN_PAYMENT", bank, otherLoan, 100, 0, 0, pgtype.UUID{}, "AM104"},
		{"cash insufficient", space, "LOAN_PAYMENT", cash, loanAccount, 100, 0, 0, pgtype.UUID{}, "AM117"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := recordLoan(tc.spaceID, user.ID, tc.kind, tc.asset, tc.loan,
				tc.principal, tc.interest, tc.fees, tc.category, date)
			requireJournalState(t, err, tc.want)
		})
	}

	// The generic movement facade never accepts LOAN_* kinds.
	_, err = q.RecordFinancialTransaction(t.Context(), dbgen.RecordFinancialTransactionParams{
		SpaceID: space, ActorUserID: user.ID, Kind: "LOAN_PAYMENT",
		PrimaryAccountID: bank, OtherAccountID: loanAccount, AmountMinor: 100,
		EffectiveDate: pgtype.Date{Time: mustDate(t, date), Valid: true},
	})
	requireJournalState(t, err, "AM112")

	// Payment detail table is append-only even for the owner; runtime cannot mutate it.
	requireRollbackSQLState(t, owner, `
		UPDATE amuniva.loan_payment_details SET principal_minor = 0
		WHERE transaction_id = (SELECT id FROM amuniva.financial_transactions WHERE public_id = $1)`, "AM002", paymentID)
	requireRollbackSQLState(t, owner, `
		DELETE FROM amuniva.loan_payment_details
		WHERE transaction_id = (SELECT id FROM amuniva.financial_transactions WHERE public_id = $1)`, "AM002", paymentID)
	requireRollbackSQLState(t, owner, `TRUNCATE amuniva.loan_payment_details`, "AM002")
	requireRollbackSQLState(t, runtime, `
		INSERT INTO amuniva.loan_payment_details
			(transaction_id, space_id, principal_minor, interest_minor, fees_minor)
		VALUES ($1, $2, 1, 0, 0)`,
		insufficientPrivilege, scalar[int64](t, runtime, "SELECT id FROM amuniva.financial_transactions WHERE public_id = $1", paymentID), space)
	requireRollbackSQLState(t, runtime, `
		UPDATE amuniva.loan_payment_details SET principal_minor = 0 WHERE false`, insufficientPrivilege)
	requireRollbackSQLState(t, runtime, `
		DELETE FROM amuniva.loan_payment_details WHERE false`, insufficientPrivilege)

	// Reversal is balanced and keeps the original detail visible in the read model.
	var reversalPublicID pgtype.UUID
	if err := runtime.QueryRow(t.Context(), `
		SELECT transaction_public_id FROM amuniva.reverse_financial_transaction($1, $2, $3, $4::date)`,
		space, paymentID, user.ID, date).Scan(&reversalPublicID); err != nil {
		t.Fatal(err)
	}
	row, err := q.GetFinancialTransactionByPublicID(t.Context(), dbgen.GetFinancialTransactionByPublicIDParams{
		SpaceID: space, PublicID: reversalPublicID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if row.Kind != "REVERSAL" || !row.LoanPrincipalMinor.Valid || row.LoanPrincipalMinor.Int64 != 700 ||
		row.LoanInterestMinor.Int64 != 200 || row.LoanFeesMinor.Int64 != 100 ||
		row.LoanCategoryPublicID != expensePublic {
		t.Fatalf("reversal read model lost loan detail: %+v", row)
	}
	var totalDebit, totalCredit int64
	if err := runtime.QueryRow(t.Context(), `
		SELECT sum(p.debit_minor), sum(p.credit_minor)
		FROM amuniva.financial_transactions t
		JOIN amuniva.journal_postings p ON p.journal_entry_id = t.journal_entry_id
		WHERE t.public_id = $1`, reversalPublicID).Scan(&totalDebit, &totalCredit); err != nil {
		t.Fatal(err)
	}
	if totalDebit != 1000 || totalCredit != 1000 {
		t.Fatalf("reversal totals = %d/%d", totalDebit, totalCredit)
	}
	_, err = q.ReverseFinancialTransaction(t.Context(), dbgen.ReverseFinancialTransactionParams{
		SpaceID: space, ActorUserID: user.ID, TransactionPublicID: reversalPublicID,
		EffectiveDate: pgtype.Date{Time: mustDate(t, date), Valid: true},
	})
	requireJournalState(t, err, "AM108")
}

func mustDate(t *testing.T, value string) time.Time {
	t.Helper()
	day, err := time.Parse(time.DateOnly, value)
	if err != nil {
		t.Fatal(err)
	}
	return day
}
