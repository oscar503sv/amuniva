-- name: CreateLoanDetails :exec
INSERT INTO amuniva.loan_details (
    financial_account_id, space_id, account_kind, creditor, original_minor, annual_rate_e4,
    term_months, installment_minor, payment_day, start_date
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10);

-- name: GetLoanDetails :one
SELECT f.id, f.space_id, f.name, f.kind, f.status, f.currency_code,
       f.updated_at AS account_updated_at, c.minor_units,
       b.debit_total_minor, b.credit_total_minor,
       d.creditor, d.original_minor, d.annual_rate_e4, d.term_months, d.installment_minor,
       d.payment_day, d.start_date, d.created_at, d.updated_at
FROM amuniva.financial_accounts AS f
JOIN amuniva.loan_details AS d ON d.financial_account_id = f.id AND d.space_id = f.space_id
JOIN amuniva.currencies AS c ON c.code = f.currency_code
JOIN amuniva.ledger_account_balances AS b
    ON b.ledger_account_id = f.ledger_account_id AND b.space_id = f.space_id
WHERE f.space_id = sqlc.arg(space_id)::uuid AND f.id = sqlc.arg(account_id)::uuid
  AND f.kind IN ('LOAN', 'INFORMAL_DEBT');

-- name: LockLoanDetails :one
SELECT d.financial_account_id, d.space_id, d.account_kind, d.creditor, d.original_minor,
       d.annual_rate_e4, d.term_months, d.installment_minor, d.payment_day, d.start_date,
       d.created_at, d.updated_at
FROM amuniva.loan_details AS d
JOIN amuniva.financial_accounts AS f ON f.id = d.financial_account_id AND f.space_id = d.space_id
WHERE d.space_id = sqlc.arg(space_id)::uuid AND d.financial_account_id = sqlc.arg(account_id)::uuid
  AND f.kind IN ('LOAN', 'INFORMAL_DEBT')
FOR NO KEY UPDATE OF d;

-- name: UpdateLoanDetails :exec
UPDATE amuniva.loan_details
SET creditor = $3, original_minor = $4, annual_rate_e4 = $5, term_months = $6,
    installment_minor = $7, payment_day = $8, start_date = $9, updated_at = now()
WHERE financial_account_id = $1 AND space_id = $2;

-- name: GetLoanPaymentTotals :one
SELECT COALESCE(sum(d.principal_minor), 0)::bigint AS principal_minor,
       COALESCE(sum(d.interest_minor), 0)::bigint AS interest_minor,
       COALESCE(sum(d.fees_minor), 0)::bigint AS fees_minor
FROM amuniva.loan_payment_details AS d
JOIN amuniva.financial_transactions AS t ON t.id = d.transaction_id AND t.space_id = d.space_id
WHERE t.space_id = sqlc.arg(space_id)::uuid AND t.kind = 'LOAN_PAYMENT'
  AND t.other_account_id = sqlc.arg(loan_account_id)::uuid
  AND NOT EXISTS (
      SELECT 1 FROM amuniva.financial_transactions AS r
      WHERE r.reversal_of_transaction_id = t.id AND r.space_id = t.space_id
  );

-- name: RecordLoanMovement :one
SELECT transaction_public_id::uuid, journal_entry_public_id::uuid
FROM amuniva.record_loan_movement(
    sqlc.arg(space_id)::uuid, sqlc.arg(actor_user_id)::uuid, sqlc.arg(kind)::text,
    sqlc.arg(asset_account_id)::uuid, sqlc.arg(loan_account_id)::uuid,
    sqlc.arg(principal)::bigint, sqlc.arg(interest)::bigint, sqlc.arg(fees)::bigint,
    sqlc.narg(category_public_id)::uuid, sqlc.narg(description)::text,
    sqlc.arg(effective_date)::date
);

-- name: FindLoanAccount :one
SELECT f.id, f.kind, f.status, f.ledger_class, f.currency_code, f.ledger_account_id
FROM amuniva.financial_accounts AS f
WHERE f.space_id = sqlc.arg(space_id)::uuid AND f.id = sqlc.arg(account_id)::uuid
  AND f.kind IN ('LOAN', 'INFORMAL_DEBT');

-- name: FindSpaceFinancialAccount :one
SELECT f.id, f.kind, f.status, f.ledger_class, f.currency_code, f.ledger_account_id
FROM amuniva.financial_accounts AS f
WHERE f.space_id = sqlc.arg(space_id)::uuid AND f.id = sqlc.arg(account_id)::uuid;

-- name: FindSpaceCategoryForLoanPayment :one
SELECT c.id, c.kind, c.active
FROM amuniva.transaction_categories AS c
WHERE c.space_id = sqlc.arg(space_id)::uuid AND c.public_id = sqlc.arg(public_id)::uuid;

-- name: LockOccurrenceForLoanPayment :one
SELECT v.id, v.status, v.financial_transaction_id, v.reminder_dismissed_at,
       v.reminder_snoozed_until, o.loan_account_id, o.name AS obligation_name
FROM amuniva.obligation_occurrences AS v
JOIN amuniva.obligations AS o ON o.id = v.obligation_id AND o.space_id = v.space_id
WHERE v.space_id = sqlc.arg(space_id)::uuid AND v.public_id = sqlc.arg(public_id)::uuid
FOR NO KEY UPDATE OF v;

-- name: FindObligationLoanAccount :one
SELECT f.id, f.kind, f.status
FROM amuniva.financial_accounts AS f
WHERE f.space_id = sqlc.arg(space_id)::uuid AND f.id = sqlc.arg(account_id)::uuid;
