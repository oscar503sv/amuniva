-- name: ListBudgets :many
SELECT b.id, b.period, b.total_limit, b.currency_code, b.created_at, b.updated_at, c.minor_units
FROM amuniva.budgets AS b
JOIN amuniva.currencies AS c ON c.code = b.currency_code
WHERE b.space_id = $1 AND b.period BETWEEN sqlc.arg(from_period)::date AND sqlc.arg(to_period)::date
ORDER BY b.period;

-- name: GetBudget :one
SELECT b.id, b.period, b.total_limit, b.currency_code, b.created_at, b.updated_at, c.minor_units
FROM amuniva.budgets AS b
JOIN amuniva.currencies AS c ON c.code = b.currency_code
WHERE b.space_id = $1 AND b.id = $2;

-- name: LockBudget :one
SELECT id FROM amuniva.budgets WHERE space_id = $1 AND id = $2 FOR NO KEY UPDATE;

-- name: LockPreviousBudget :one
SELECT id, total_limit FROM amuniva.budgets
WHERE space_id = $1 AND period < $2 ORDER BY period DESC LIMIT 1 FOR SHARE;

-- name: CreateBudget :one
INSERT INTO amuniva.budgets (space_id, currency_code, period, total_limit)
VALUES ($1, $2, $3, $4)
ON CONFLICT ON CONSTRAINT budgets_space_period_key DO NOTHING
RETURNING id;

-- name: CopyBudgetAllocations :exec
-- An archived allocation is kept on its source budget but is ineligible for a new assignment.
INSERT INTO amuniva.budget_allocations (budget_id, space_id, category_id, amount)
SELECT sqlc.arg(target_id)::uuid, a.space_id, a.category_id, a.amount
FROM amuniva.budget_allocations AS a
JOIN amuniva.transaction_categories AS c ON c.id = a.category_id AND c.space_id = a.space_id
WHERE a.space_id = sqlc.arg(space_id)::uuid AND a.budget_id = sqlc.arg(source_id)::uuid AND c.active
ORDER BY c.id
FOR SHARE OF c;

-- name: UpdateBudgetLimit :execrows
UPDATE amuniva.budgets SET total_limit = $3, updated_at = statement_timestamp()
WHERE space_id = $1 AND id = $2 AND total_limit IS DISTINCT FROM $3;

-- name: DeleteBudget :exec
DELETE FROM amuniva.budgets WHERE space_id = $1 AND id = $2;

-- name: LockBudgetCategory :one
SELECT id, kind, active FROM amuniva.transaction_categories WHERE space_id = $1 AND public_id = $2 FOR SHARE;

-- name: GetBudgetAllocation :one
SELECT amount FROM amuniva.budget_allocations WHERE space_id = $1 AND budget_id = $2 AND category_id = $3;

-- name: UpsertBudgetAllocation :exec
INSERT INTO amuniva.budget_allocations (space_id, budget_id, category_id, amount)
VALUES ($1, $2, $3, $4)
ON CONFLICT (budget_id, category_id) DO UPDATE SET amount = EXCLUDED.amount;

-- name: DeleteBudgetAllocation :execrows
DELETE FROM amuniva.budget_allocations WHERE space_id = $1 AND budget_id = $2 AND category_id = $3;

-- name: TouchBudget :exec
UPDATE amuniva.budgets SET updated_at = statement_timestamp() WHERE space_id = $1 AND id = $2;

-- name: GetBudgetBreakdown :many
-- Reversals fully undo an original; their own effective dates are irrelevant.
-- SUM(bigint) uses numeric. Casting to bigint raises 22003 on overflow.
-- LOAN_PAYMENT contributes only interest + fees under the category stored in
-- loan_payment_details; capital and disbursements are never spending.
WITH spent_rows AS (
    SELECT t.category_id, t.amount_minor AS amount
    FROM amuniva.financial_transactions AS t
    WHERE t.space_id = sqlc.arg(space_id)::uuid AND t.kind = 'EXPENSE'
      AND t.effective_date >= sqlc.arg(period_start)::date
      AND t.effective_date < sqlc.arg(period_end)::date
      AND NOT EXISTS (
          SELECT 1 FROM amuniva.financial_transactions AS r
          WHERE r.reversal_of_transaction_id = t.id AND r.space_id = t.space_id
      )
    UNION ALL
    SELECT d.category_id, (d.interest_minor + d.fees_minor) AS amount
    FROM amuniva.financial_transactions AS t
    JOIN amuniva.loan_payment_details AS d
        ON d.transaction_id = t.id AND d.space_id = t.space_id
    WHERE t.space_id = sqlc.arg(space_id)::uuid AND t.kind = 'LOAN_PAYMENT'
      AND t.effective_date >= sqlc.arg(period_start)::date
      AND t.effective_date < sqlc.arg(period_end)::date
      AND NOT EXISTS (
          SELECT 1 FROM amuniva.financial_transactions AS r
          WHERE r.reversal_of_transaction_id = t.id AND r.space_id = t.space_id
      )
    UNION ALL
    SELECT share.category_id, share.amount_minor
    FROM amuniva.get_shared_expense_budget_consumption(
        sqlc.arg(space_id)::uuid, sqlc.arg(actor_id)::uuid, sqlc.arg(period_start)::date, sqlc.arg(period_end)::date
    ) AS share
), spent AS (
    SELECT category_id, SUM(amount)::bigint AS amount
    FROM spent_rows
    GROUP BY category_id
    HAVING SUM(amount) <> 0
), allocated AS (
    SELECT a.category_id, a.amount
    FROM amuniva.budget_allocations AS a
    WHERE a.space_id = sqlc.arg(space_id)::uuid AND a.budget_id = sqlc.arg(budget_id)::uuid
)
SELECT c.public_id AS category_id,
       COALESCE(a.amount, 0)::bigint AS allocated,
       COALESCE(s.amount, 0)::bigint AS spent
FROM allocated AS a
FULL JOIN spent AS s ON a.category_id = s.category_id
LEFT JOIN amuniva.transaction_categories AS c
    ON c.id = COALESCE(a.category_id, s.category_id) AND c.space_id = sqlc.arg(space_id)::uuid
ORDER BY c.public_id NULLS FIRST;
