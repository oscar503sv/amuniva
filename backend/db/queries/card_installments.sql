-- name: GetCardInstallmentAccount :one
SELECT f.id, f.currency_code, f.status, f.kind, c.minor_units, d.due_day
FROM amuniva.financial_accounts AS f
JOIN amuniva.currencies AS c ON c.code = f.currency_code
LEFT JOIN amuniva.credit_card_details AS d ON d.financial_account_id = f.id
WHERE f.space_id = sqlc.arg(space_id)::uuid AND f.id = sqlc.arg(account_id)::uuid
  AND f.kind = 'CREDIT_CARD';

-- name: CreateCardInstallmentPlan :exec
SELECT amuniva.create_card_installment_plan(
    sqlc.arg(space_id)::uuid, sqlc.arg(actor_user_id)::uuid,
    sqlc.arg(transaction_public_id)::uuid, sqlc.arg(installment_count)::smallint,
    sqlc.arg(installment_minor)::bigint, sqlc.arg(first_installment_date)::date,
    sqlc.narg(annual_rate_e4)::integer
);

-- name: ListCardInstallmentPurchases :many
SELECT t.public_id, t.primary_account_id, t.currency_code, t.amount_minor, t.effective_date,
       t.created_at, c.minor_units, t.description,
       cat.public_id AS category_public_id,
       p.installment_count, p.installment_minor, p.first_installment_date, p.annual_rate_e4
FROM amuniva.card_installment_plans AS p
JOIN amuniva.financial_transactions AS t ON t.id = p.transaction_id AND t.space_id = p.space_id
JOIN amuniva.currencies AS c ON c.code = t.currency_code
LEFT JOIN amuniva.transaction_categories AS cat ON cat.id = t.category_id AND cat.space_id = t.space_id
WHERE p.space_id = sqlc.arg(space_id)::uuid
  AND t.primary_account_id = sqlc.arg(account_id)::uuid
  AND t.kind = 'EXPENSE'
  AND NOT EXISTS (
      SELECT 1 FROM amuniva.financial_transactions AS r
      WHERE r.reversal_of_transaction_id = t.id AND r.space_id = t.space_id
  )
  AND (t.effective_date, t.id) < (
      COALESCE((SELECT cursor_tx.effective_date FROM amuniva.financial_transactions AS cursor_tx
                WHERE cursor_tx.public_id = sqlc.narg(cursor_public_id)::uuid
                  AND cursor_tx.space_id = sqlc.arg(space_id)::uuid), 'infinity'::date),
      COALESCE((SELECT cursor_tx.id FROM amuniva.financial_transactions AS cursor_tx
                WHERE cursor_tx.public_id = sqlc.narg(cursor_public_id)::uuid
                  AND cursor_tx.space_id = sqlc.arg(space_id)::uuid), 9223372036854775807::bigint)
  )
  AND (sqlc.narg(cursor_public_id)::uuid IS NULL
       OR EXISTS (SELECT 1 FROM amuniva.financial_transactions AS cursor_tx
                  WHERE cursor_tx.public_id = sqlc.narg(cursor_public_id)::uuid
                    AND cursor_tx.space_id = sqlc.arg(space_id)::uuid))
ORDER BY t.effective_date DESC, t.id DESC
LIMIT sqlc.arg(page_size)::integer;

-- name: ListCardInstallmentPlans :many
SELECT t.amount_minor, p.installment_count, p.installment_minor,
       p.first_installment_date, p.annual_rate_e4
FROM amuniva.card_installment_plans AS p
JOIN amuniva.financial_transactions AS t ON t.id = p.transaction_id AND t.space_id = p.space_id
WHERE p.space_id = sqlc.arg(space_id)::uuid
  AND t.primary_account_id = sqlc.arg(account_id)::uuid
  AND t.kind = 'EXPENSE'
  AND NOT EXISTS (
      SELECT 1 FROM amuniva.financial_transactions AS r
      WHERE r.reversal_of_transaction_id = t.id AND r.space_id = t.space_id
  )
ORDER BY t.effective_date DESC, t.id DESC;

-- name: ListCardInstallmentPlansByCards :many
SELECT t.primary_account_id AS card_account_id, t.amount_minor, p.installment_count,
       p.installment_minor, p.first_installment_date, p.annual_rate_e4
FROM amuniva.card_installment_plans AS p
JOIN amuniva.financial_transactions AS t ON t.id = p.transaction_id AND t.space_id = p.space_id
WHERE p.space_id = sqlc.arg(space_id)::uuid
  AND t.primary_account_id = ANY(sqlc.arg(card_ids)::uuid[])
  AND t.kind = 'EXPENSE'
  AND NOT EXISTS (
      SELECT 1 FROM amuniva.financial_transactions AS r
      WHERE r.reversal_of_transaction_id = t.id AND r.space_id = t.space_id
  )
ORDER BY t.primary_account_id, t.effective_date DESC, t.id DESC;
