-- name: CreateHouseholdEventBudget :one
INSERT INTO amuniva.household_event_budgets (space_id,currency_code,name,start_date,end_date,target_minor)
VALUES ($1,$2,$3,$4,$5,$6) RETURNING id;

-- name: LockHouseholdEventBudget :one
SELECT status,version FROM amuniva.household_event_budgets WHERE space_id=$1 AND id=$2 FOR UPDATE;

-- name: UpdateHouseholdEventBudget :execrows
UPDATE amuniva.household_event_budgets SET name=$3,start_date=$4,end_date=$5,target_minor=$6,status=$7,version=uuidv7()
WHERE space_id=$1 AND id=$2
  AND (name,start_date,end_date,target_minor,status) IS DISTINCT FROM ($3,$4,$5,$6,$7);

-- name: DeleteHouseholdEventBudget :exec
DELETE FROM amuniva.household_event_budgets WHERE space_id=$1 AND id=$2;

-- name: ReadHouseholdEventBudgets :many
-- Sum as numeric and fail on overflow at the bigint boundary.
SELECT b.id,b.currency_code,b.name,b.start_date,b.end_date,b.target_minor,b.status,b.version,c.minor_units,
    COALESCE((
        SELECT SUM(CASE WHEN adj.negative THEN -p.amount_minor ELSE p.amount_minor END)
        FROM amuniva.household_event_expenses l
        JOIN amuniva.shared_expenses e ON e.id=l.expense_id AND e.space_id=l.space_id
        JOIN amuniva.shared_expense_payments p ON p.expense_id=e.id AND p.space_id=e.space_id
        LEFT JOIN amuniva.shared_expense_adjustments adj ON adj.expense_id=e.id
        WHERE l.space_id=b.space_id AND l.budget_id=b.id AND e.status IN ('CONFIRMED','DISPUTED')
    ),0)::bigint AS spent
FROM amuniva.household_event_budgets b JOIN amuniva.currencies c ON c.code=b.currency_code
WHERE b.space_id=sqlc.arg(space_id)::uuid
  AND (sqlc.narg(budget_id)::uuid IS NULL OR b.id=sqlc.narg(budget_id))
  AND (sqlc.narg(status)::text IS NULL OR b.status=sqlc.narg(status))
ORDER BY b.start_date,b.id;

-- name: CheckHouseholdEventBudget :one
-- Validate the parent without recomputing the aggregate on every page.
SELECT id FROM amuniva.household_event_budgets WHERE space_id=$1 AND id=$2;

-- name: ListHouseholdEventExpenses :many
-- Only public shared fields. A payer who has left has no key or name.
SELECT e.public_id,e.expense_date,e.description,e.status,c.minor_units,l.budget_id,
       (CASE WHEN e.status IN ('CONFIRMED','DISPUTED')
           THEN CASE WHEN adj.negative THEN -p.amount_minor ELSE p.amount_minor END
           ELSE 0 END)::bigint AS contribution,
       coalesce(encode(sha256(uuid_send(m.space_id) || uuid_send(m.user_id)), 'hex'), '')::text AS member_key,
       coalesce(u.display_name, '')::text AS display_name
FROM amuniva.shared_expenses e
JOIN amuniva.currencies c ON c.code=e.currency_code
LEFT JOIN amuniva.household_event_expenses l ON l.expense_id=e.id AND l.space_id=e.space_id
LEFT JOIN amuniva.shared_expense_payments p ON p.expense_id=e.id AND p.space_id=e.space_id
LEFT JOIN amuniva.shared_expense_adjustments adj ON adj.expense_id=e.id
LEFT JOIN amuniva.space_memberships m ON m.space_id=e.space_id AND m.user_id=e.payer_user_id AND m.status='ACTIVE'
LEFT JOIN amuniva.users u ON u.id=m.user_id
WHERE e.space_id=sqlc.arg(space_id)::uuid
  AND CASE WHEN sqlc.arg(candidates)::boolean THEN
        e.status IN ('CONFIRMED','DISPUTED','PENDING_PAYER') AND l.budget_id IS DISTINCT FROM sqlc.arg(budget_id)::uuid
      ELSE l.budget_id=sqlc.arg(budget_id)::uuid END
  AND (sqlc.narg(cursor_id)::uuid IS NULL OR (e.expense_date,e.id) < (
       SELECT x.expense_date,x.id FROM amuniva.shared_expenses x
       WHERE x.space_id=e.space_id AND x.public_id=sqlc.narg(cursor_id)))
ORDER BY e.expense_date DESC,e.id DESC LIMIT sqlc.arg(page_size);

-- name: HouseholdEventExpense :one
SELECT e.status,l.budget_id FROM amuniva.shared_expenses e
LEFT JOIN amuniva.household_event_expenses l ON l.space_id=e.space_id AND l.expense_id=e.id
WHERE e.space_id=$1 AND e.public_id=$2;

-- name: AssignHouseholdEventExpense :execrows
INSERT INTO amuniva.household_event_expenses AS l (space_id,budget_id,expense_id)
SELECT e.space_id,sqlc.arg(budget_id)::uuid,e.id FROM amuniva.shared_expenses e
WHERE e.space_id=sqlc.arg(space_id)::uuid AND e.public_id=sqlc.arg(expense_id)::uuid
ON CONFLICT (expense_id) DO UPDATE SET budget_id=EXCLUDED.budget_id
WHERE l.space_id=EXCLUDED.space_id AND l.budget_id<>EXCLUDED.budget_id;

-- name: RemoveHouseholdEventExpense :execrows
DELETE FROM amuniva.household_event_expenses l USING amuniva.shared_expenses e
WHERE l.space_id=$1 AND l.budget_id=$2 AND e.space_id=l.space_id AND e.id=l.expense_id AND e.public_id=$3;
