-- name: LockHouseholdBudgetMember :one
SELECT s.currency_code
FROM amuniva.space_memberships m JOIN amuniva.spaces s ON s.id = m.space_id AND s.kind = m.space_kind
JOIN amuniva.users actor ON actor.id=m.user_id AND actor.status='ACTIVE'
JOIN amuniva.households h ON h.space_id=m.space_id AND h.archived_at IS NULL
WHERE m.space_id = $1 AND m.user_id = $2 AND m.status = 'ACTIVE'
  AND m.space_kind = 'HOUSEHOLD' AND m.role IN ('ADMIN','MEMBER')
FOR SHARE OF m;

-- name: ListHouseholdBudgets :many
SELECT b.id, b.period, b.total_limit, s.currency_code, b.created_at, b.updated_at, c.minor_units
FROM amuniva.household_budgets b JOIN amuniva.spaces s ON s.id = b.space_id
JOIN amuniva.currencies c ON c.code = s.currency_code
WHERE b.space_id = $1 AND b.period BETWEEN sqlc.arg(from_period)::date AND sqlc.arg(to_period)::date
ORDER BY b.period;

-- name: GetHouseholdBudget :one
SELECT b.id, b.period, b.total_limit, s.currency_code, b.created_at, b.updated_at, c.minor_units
FROM amuniva.household_budgets b JOIN amuniva.spaces s ON s.id = b.space_id
JOIN amuniva.currencies c ON c.code = s.currency_code
WHERE b.space_id = $1 AND b.id = $2;

-- name: HouseholdBudgetVersion :one
SELECT version FROM amuniva.household_budgets WHERE space_id = $1 AND id = $2;

-- name: LockPreviousHouseholdBudget :one
SELECT id, total_limit FROM amuniva.household_budgets
WHERE space_id = $1 AND period < $2 ORDER BY period DESC LIMIT 1 FOR SHARE;

-- name: CreateHouseholdBudget :one
INSERT INTO amuniva.household_budgets (space_id, period, total_limit)
VALUES ($1, $2, $3) ON CONFLICT (space_id, period) DO NOTHING RETURNING id;

-- name: SeedHouseholdCategories :exec
INSERT INTO amuniva.household_categories (space_id, code)
SELECT sqlc.arg(space_id)::uuid, unnest(ARRAY['FOOD','HOUSING','UTILITIES','TRANSPORT','HEALTH','LEISURE','OTHER'])
ON CONFLICT (space_id, code) DO NOTHING;

-- name: CopyHouseholdAllocations :exec
INSERT INTO amuniva.household_budget_allocations (budget_id, space_id, category_id, amount)
SELECT sqlc.arg(target_id)::uuid, space_id, category_id, amount
FROM amuniva.household_budget_allocations
WHERE space_id = sqlc.arg(space_id)::uuid AND budget_id = sqlc.arg(source_id)::uuid;

-- name: HouseholdBudgetCategories :many
SELECT c.id, c.code, coalesce(a.amount, 0)::bigint AS allocated
FROM amuniva.household_categories c
LEFT JOIN amuniva.household_budget_allocations a
  ON a.space_id = c.space_id AND a.category_id = c.id AND a.budget_id = $2
WHERE c.space_id = $1 ORDER BY c.code;

-- name: HouseholdBudgetExpenses :many
-- As in ReadHouseholdContributions, disputes keep the original payment until voiding.
-- Scope the UI key to the household without returning a global user UUID or internal ID.
-- The ACTIVE-only join leaves all former payers in the same anonymous bucket.
SELECT e.public_id, e.expense_date, ec.category_id,
       (CASE WHEN adj.negative THEN -p.amount_minor ELSE p.amount_minor END)::bigint AS amount,
       coalesce(encode(sha256(uuid_send(m.space_id) || uuid_send(m.user_id)), 'hex'), '')::text AS member_key,
       coalesce(u.display_name, '')::text AS display_name
FROM amuniva.shared_expenses e
JOIN amuniva.shared_expense_payments p ON p.expense_id = e.id AND p.space_id = e.space_id
LEFT JOIN amuniva.shared_expense_adjustments adj ON adj.expense_id = e.id
LEFT JOIN amuniva.household_expense_categories ec ON ec.expense_id = e.id AND ec.space_id = e.space_id
LEFT JOIN amuniva.space_memberships m ON m.space_id = e.space_id AND m.user_id = p.payer_user_id AND m.status = 'ACTIVE'
LEFT JOIN amuniva.users u ON u.id = m.user_id
WHERE e.space_id = $1 AND e.status IN ('CONFIRMED','DISPUTED')
  AND e.expense_date >= sqlc.arg(period_start)::date AND e.expense_date < sqlc.arg(period_end)::date
ORDER BY e.expense_date DESC, e.id DESC;

-- name: UpdateHouseholdLimit :execrows
UPDATE amuniva.household_budgets SET total_limit = $3
WHERE space_id = $1 AND id = $2 AND total_limit IS DISTINCT FROM $3;

-- name: TouchHouseholdBudget :exec
UPDATE amuniva.household_budgets SET version = uuidv7(), updated_at = statement_timestamp()
WHERE space_id = $1 AND id = $2;

-- name: DeleteHouseholdBudget :exec
DELETE FROM amuniva.household_budgets WHERE space_id = $1 AND id = $2;

-- name: GetHouseholdCategory :one
SELECT id FROM amuniva.household_categories WHERE space_id = $1 AND id = $2;

-- name: PutHouseholdAllocation :execrows
INSERT INTO amuniva.household_budget_allocations (space_id, budget_id, category_id, amount)
VALUES ($1, $2, $3, $4) ON CONFLICT (budget_id, category_id)
DO UPDATE SET amount = EXCLUDED.amount WHERE household_budget_allocations.amount <> EXCLUDED.amount;

-- name: DeleteHouseholdAllocation :execrows
DELETE FROM amuniva.household_budget_allocations WHERE space_id = $1 AND budget_id = $2 AND category_id = $3;

-- name: GetHouseholdBudgetExpense :one
SELECT e.id FROM amuniva.shared_expenses e
JOIN amuniva.household_budgets b ON b.space_id = e.space_id AND b.id = $2
WHERE e.space_id = $1 AND e.public_id = $3 AND e.status IN ('CONFIRMED','DISPUTED')
  AND e.expense_date >= b.period AND e.expense_date < b.period + interval '1 month';

-- name: PutHouseholdExpenseCategory :execrows
INSERT INTO amuniva.household_expense_categories (space_id, expense_id, category_id)
VALUES ($1, $2, $3) ON CONFLICT (expense_id)
DO UPDATE SET category_id = EXCLUDED.category_id WHERE household_expense_categories.category_id <> EXCLUDED.category_id;

-- name: DeleteHouseholdExpenseCategory :execrows
DELETE FROM amuniva.household_expense_categories WHERE space_id = $1 AND expense_id = $2;
