-- name: CreateEventBudget :one
INSERT INTO amuniva.event_budgets (space_id,currency_code,name,start_date,end_date,target_minor)
VALUES ($1,$2,$3,$4,$5,$6) RETURNING id;

-- name: LockEventBudget :one
SELECT status,version FROM amuniva.event_budgets WHERE space_id=$1 AND id=$2 FOR UPDATE;

-- name: UpdateEventBudget :execrows
UPDATE amuniva.event_budgets SET name=$3,start_date=$4,end_date=$5,target_minor=$6,status=$7,version=uuidv7()
WHERE space_id=$1 AND id=$2
  AND (name,start_date,end_date,target_minor,status) IS DISTINCT FROM ($3,$4,$5,$6,$7);

-- name: DeleteEventBudget :exec
DELETE FROM amuniva.event_budgets WHERE space_id=$1 AND id=$2;

-- name: ReadEventBudgets :many
-- Sum as numeric and fail on overflow at the bigint boundary.
SELECT b.id,b.currency_code,b.name,b.start_date,b.end_date,b.target_minor,b.status,b.version,c.minor_units,
    COALESCE((
        SELECT SUM(CASE WHEN t.kind='EXPENSE' THEN t.amount_minor
                        WHEN t.kind='LOAN_PAYMENT' THEN d.interest_minor+d.fees_minor END)
        FROM amuniva.event_budget_movements l
        JOIN amuniva.financial_transactions t ON t.id=l.transaction_id AND t.space_id=l.space_id
        LEFT JOIN amuniva.loan_payment_details d ON d.transaction_id=t.id AND d.space_id=t.space_id
        WHERE l.space_id=b.space_id AND l.budget_id=b.id
          AND NOT EXISTS (SELECT 1 FROM amuniva.financial_transactions r
                          WHERE r.space_id=t.space_id AND r.reversal_of_transaction_id=t.id)
    ),0)::bigint AS spent
FROM amuniva.event_budgets b JOIN amuniva.currencies c ON c.code=b.currency_code
WHERE b.space_id=sqlc.arg(space_id)::uuid
  AND (sqlc.narg(budget_id)::uuid IS NULL OR b.id=sqlc.narg(budget_id))
  AND (sqlc.narg(status)::text IS NULL OR b.status=sqlc.narg(status))
ORDER BY b.start_date,b.id;

-- name: ListEventMovements :many
SELECT t.public_id,t.effective_date,t.description,t.kind,c.minor_units,
    (CASE WHEN t.kind='EXPENSE' THEN t.amount_minor ELSE d.interest_minor+d.fees_minor END)::bigint AS contribution,
    EXISTS (SELECT 1 FROM amuniva.financial_transactions r
            WHERE r.space_id=t.space_id AND r.reversal_of_transaction_id=t.id) AS reversed
FROM amuniva.event_budget_movements l
JOIN amuniva.financial_transactions t ON t.id=l.transaction_id AND t.space_id=l.space_id
JOIN amuniva.currencies c ON c.code=t.currency_code
LEFT JOIN amuniva.loan_payment_details d ON d.transaction_id=t.id AND d.space_id=t.space_id
WHERE l.space_id=sqlc.arg(space_id)::uuid AND l.budget_id=sqlc.arg(budget_id)::uuid
  AND (sqlc.narg(cursor_id)::uuid IS NULL OR (t.effective_date,t.id) < (
       SELECT m.effective_date,m.id FROM amuniva.financial_transactions m
       WHERE m.space_id=l.space_id AND m.public_id=sqlc.narg(cursor_id)))
ORDER BY t.effective_date DESC,t.id DESC LIMIT sqlc.arg(page_size);

-- name: AssignEventMovement :execrows
INSERT INTO amuniva.event_budget_movements AS l (space_id,budget_id,transaction_id)
SELECT t.space_id,sqlc.arg(budget_id)::uuid,t.id FROM amuniva.financial_transactions t
WHERE t.space_id=sqlc.arg(space_id)::uuid AND t.public_id=sqlc.arg(movement_id)::uuid
ON CONFLICT (transaction_id) DO UPDATE SET budget_id=EXCLUDED.budget_id
WHERE l.space_id=EXCLUDED.space_id AND l.budget_id<>EXCLUDED.budget_id;

-- name: RemoveEventMovement :execrows
DELETE FROM amuniva.event_budget_movements l USING amuniva.financial_transactions t
WHERE l.space_id=$1 AND l.budget_id=$2 AND t.space_id=l.space_id AND t.id=l.transaction_id AND t.public_id=$3;

-- name: CheckEventBudget :one
-- Validate the parent without recomputing the aggregate on every page.
SELECT id FROM amuniva.event_budgets WHERE space_id=$1 AND id=$2;
