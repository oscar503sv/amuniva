-- name: CreateReceivableDetails :exec
INSERT INTO amuniva.receivable_details (
    financial_account_id, space_id, account_kind, debtor, original_minor, expected_date, note
) VALUES ($1, $2, $3, $4, $5, $6, $7);

-- name: GetReceivableDetails :one
SELECT f.id, f.space_id, f.name, f.kind, f.status, f.currency_code,
       f.updated_at AS account_updated_at, c.minor_units,
       b.debit_total_minor, b.credit_total_minor,
       d.debtor, d.original_minor, d.expected_date, d.note, d.created_at, d.updated_at
FROM amuniva.financial_accounts AS f
JOIN amuniva.receivable_details AS d ON d.financial_account_id = f.id AND d.space_id = f.space_id
JOIN amuniva.currencies AS c ON c.code = f.currency_code
JOIN amuniva.ledger_account_balances AS b
    ON b.ledger_account_id = f.ledger_account_id AND b.space_id = f.space_id
WHERE f.space_id = sqlc.arg(space_id)::uuid AND f.id = sqlc.arg(account_id)::uuid
  AND f.kind = 'RECEIVABLE';

-- name: LockReceivableDetails :one
SELECT d.financial_account_id, d.space_id, d.account_kind, d.debtor, d.original_minor,
       d.expected_date, d.note, d.created_at, d.updated_at
FROM amuniva.receivable_details AS d
JOIN amuniva.financial_accounts AS f ON f.id = d.financial_account_id AND f.space_id = d.space_id
WHERE d.space_id = sqlc.arg(space_id)::uuid AND d.financial_account_id = sqlc.arg(account_id)::uuid
  AND f.kind = 'RECEIVABLE'
FOR NO KEY UPDATE OF d;

-- name: UpdateReceivableDetails :exec
UPDATE amuniva.receivable_details
SET debtor = $3, original_minor = $4, expected_date = $5, note = $6, updated_at = now()
WHERE financial_account_id = $1 AND space_id = $2;

-- name: GetReceivableCollectionTotals :one
SELECT COALESCE(sum(d.principal_minor), 0)::bigint AS principal_minor,
       COALESCE(sum(d.interest_minor), 0)::bigint AS interest_minor
FROM amuniva.receivable_collection_details AS d
JOIN amuniva.financial_transactions AS t ON t.id = d.transaction_id AND t.space_id = d.space_id
WHERE t.space_id = sqlc.arg(space_id)::uuid AND t.kind = 'RECEIVABLE_COLLECTION'
  AND t.other_account_id = sqlc.arg(receivable_account_id)::uuid
  AND NOT EXISTS (
      SELECT 1 FROM amuniva.financial_transactions AS r
      WHERE r.reversal_of_transaction_id = t.id AND r.space_id = t.space_id
  );

-- name: GetReceivableForgivenTotal :one
SELECT COALESCE(sum(t.amount_minor), 0)::bigint AS forgiven_minor
FROM amuniva.financial_transactions AS t
WHERE t.space_id = sqlc.arg(space_id)::uuid AND t.kind = 'EXPENSE'
  AND t.primary_account_id = sqlc.arg(receivable_account_id)::uuid
  AND NOT EXISTS (
      SELECT 1 FROM amuniva.financial_transactions AS r
      WHERE r.reversal_of_transaction_id = t.id AND r.space_id = t.space_id
  );

-- name: RecordReceivableCollection :one
SELECT transaction_public_id::uuid, journal_entry_public_id::uuid
FROM amuniva.record_receivable_collection(
    sqlc.arg(space_id)::uuid, sqlc.arg(actor_user_id)::uuid,
    sqlc.arg(receivable_account_id)::uuid, sqlc.arg(asset_account_id)::uuid,
    sqlc.arg(principal)::bigint, sqlc.arg(interest)::bigint,
    sqlc.narg(category_public_id)::uuid, sqlc.narg(description)::text,
    sqlc.arg(effective_date)::date
);
