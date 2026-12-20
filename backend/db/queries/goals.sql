-- name: ReadGoals :many
SELECT g.id, g.public_id, g.name, g.target_minor, g.target_date, g.note, g.status,
       g.created_at, g.updated_at, g.archived_at, g.featured,
       COALESCE(p.progress, 0)::bigint AS progress_minor,
       COALESCE(p.used, 0)::bigint AS used_minor
FROM amuniva.goals g
LEFT JOIN LATERAL (
    -- The contribution net already includes the amounts that USE moves out of earmarks.
    SELECT sum(CASE c.kind
                   WHEN 'CONTRIBUTION' THEN c.amount_minor
                   WHEN 'WITHDRAWAL' THEN -c.amount_minor
                   ELSE 0
               END) AS progress,
           sum(c.amount_minor) FILTER (WHERE c.kind = 'USE') AS used
    FROM amuniva.goal_contributions c
    WHERE c.goal_id = g.id AND c.space_id = g.space_id AND c.voided_at IS NULL
) p ON true
WHERE g.space_id = sqlc.arg(space_id)
  AND (sqlc.narg(public_id)::uuid IS NULL OR g.public_id = sqlc.narg(public_id))
  AND (sqlc.narg(status)::text IS NULL OR g.status = sqlc.narg(status))
ORDER BY g.id DESC;

-- name: CreateGoal :one
INSERT INTO amuniva.goals (space_id, name, target_minor, target_date, note)
VALUES ($1, $2, $3, $4, $5)
RETURNING public_id;

-- name: LockGoal :one
SELECT id FROM amuniva.goals WHERE space_id = $1 AND public_id = $2 FOR UPDATE;

-- name: LockSpaceGoals :many
SELECT id FROM amuniva.goals WHERE space_id = $1 ORDER BY id FOR UPDATE;

-- name: ClearOtherFeaturedGoal :one
UPDATE amuniva.goals
SET featured = false, updated_at = now()
WHERE space_id = $1 AND featured AND public_id <> $2
RETURNING public_id;

-- name: UpdateGoal :exec
UPDATE amuniva.goals
SET name = sqlc.arg(name), target_minor = sqlc.arg(target_minor), target_date = sqlc.arg(target_date),
    note = sqlc.arg(note), status = sqlc.arg(status), featured = sqlc.arg(featured), updated_at = now(),
    archived_at = CASE WHEN sqlc.arg(status) = 'ARCHIVED' THEN COALESCE(archived_at, now()) ELSE NULL END
WHERE space_id = sqlc.arg(space_id) AND public_id = sqlc.arg(public_id);

-- name: CreateGoalContribution :one
INSERT INTO amuniva.goal_contributions (goal_id, space_id, kind, amount_minor, contribution_date, note, financial_account_id)
VALUES ($1, $2, $3, $4, $5, $6, $7)
RETURNING public_id;

-- name: GetGoalContribution :one
SELECT c.public_id, c.kind, c.amount_minor, c.contribution_date, c.note, c.created_at, c.voided_at,
       c.financial_account_id, t.public_id AS movement_id
FROM amuniva.goal_contributions c
LEFT JOIN amuniva.financial_transactions t ON t.id = c.financial_transaction_id AND t.space_id = c.space_id
WHERE c.goal_id = $1 AND c.space_id = $2 AND c.public_id = $3;

-- name: ListGoalContributions :many
SELECT c.public_id, c.kind, c.amount_minor, c.contribution_date, c.note, c.created_at, c.voided_at,
       c.financial_account_id, t.public_id AS movement_id
FROM amuniva.goal_contributions c
LEFT JOIN amuniva.financial_transactions t ON t.id = c.financial_transaction_id AND t.space_id = c.space_id
WHERE c.goal_id = sqlc.arg(goal_id) AND c.space_id = sqlc.arg(space_id)
  AND (sqlc.narg(after_date)::date IS NULL OR (c.contribution_date, c.public_id) < (sqlc.narg(after_date), sqlc.narg(after_id)::uuid))
ORDER BY c.contribution_date DESC, c.public_id DESC LIMIT sqlc.arg(page_limit);

-- name: VoidGoalContribution :exec
UPDATE amuniva.goal_contributions SET voided_at = now(), voided_by = sqlc.arg(actor_id)
WHERE goal_id = sqlc.arg(goal_id) AND space_id = sqlc.arg(space_id) AND public_id = sqlc.arg(public_id)
  AND voided_at IS NULL AND kind <> 'USE';

-- name: GetGoalAccountFunds :one
SELECT COALESCE(sum(e.amount_minor) FILTER (WHERE e.goal_id = sqlc.arg(goal_id)::bigint), 0)::bigint AS goal_minor,
       (COALESCE(sum(e.amount_minor), 0) + sqlc.arg(delta)::bigint <=
           CASE WHEN sqlc.arg(check_balance)::boolean THEN b.debit_total_minor - b.credit_total_minor
                ELSE 9223372036854775807 END)::boolean AS fits
FROM amuniva.financial_accounts f
JOIN amuniva.ledger_account_balances b ON b.space_id = f.space_id AND b.ledger_account_id = f.ledger_account_id
LEFT JOIN amuniva.goal_earmarks e ON e.space_id = f.space_id AND e.financial_account_id = f.id
WHERE f.space_id = sqlc.arg(space_id) AND f.id = sqlc.arg(account_id)
GROUP BY f.id, b.debit_total_minor, b.credit_total_minor;

-- name: ListGoalEarmarks :many
SELECT f.id AS account_id, f.name AS account_name, e.amount_minor::bigint AS amount_minor,
       (sum(e.amount_minor) OVER (PARTITION BY e.financial_account_id) >
        b.debit_total_minor - b.credit_total_minor)::boolean AS overdrawn,
       e.goal_id
FROM amuniva.goal_earmarks e
JOIN amuniva.financial_accounts f ON f.space_id = e.space_id AND f.id = e.financial_account_id
JOIN amuniva.ledger_account_balances b ON b.space_id = f.space_id AND b.ledger_account_id = f.ledger_account_id
WHERE e.space_id = $1 AND e.amount_minor > 0
ORDER BY f.name, f.id;

-- name: GetLegacyGoalProgress :one
SELECT COALESCE(sum(CASE WHEN kind = 'CONTRIBUTION' THEN amount_minor ELSE -amount_minor END), 0)::bigint
FROM amuniva.goal_contributions
WHERE space_id = $1 AND goal_id = $2 AND financial_account_id IS NULL AND voided_at IS NULL;

-- name: GoalUseScopeExists :one
SELECT (EXISTS (SELECT 1 FROM amuniva.goals g
                WHERE g.space_id = sqlc.arg(space_id)::uuid AND g.public_id = sqlc.arg(goal_id)::uuid)
    AND EXISTS (SELECT 1 FROM amuniva.financial_accounts a
                WHERE a.space_id = sqlc.arg(space_id)::uuid AND a.id = sqlc.arg(account_id)::uuid)
    AND EXISTS (SELECT 1 FROM amuniva.transaction_categories c
                WHERE c.space_id = sqlc.arg(space_id)::uuid AND c.public_id = sqlc.arg(category_id)::uuid))::boolean;

-- name: RecordGoalUse :one
SELECT amuniva.record_goal_use(
    sqlc.arg(space_id)::uuid, sqlc.arg(actor_id)::uuid, sqlc.arg(goal_id)::uuid,
    sqlc.arg(account_id)::uuid, sqlc.arg(category_id)::uuid, sqlc.arg(amount)::bigint,
    sqlc.narg(description)::text, sqlc.arg(effective_date)::date
)::uuid;

-- name: LockGoalForMovementReversal :one
SELECT g.id
FROM amuniva.goals g
JOIN amuniva.goal_contributions c ON c.goal_id = g.id AND c.space_id = g.space_id
JOIN amuniva.financial_transactions t ON t.id = c.financial_transaction_id AND t.space_id = c.space_id
WHERE g.space_id = sqlc.arg(space_id) AND t.public_id = sqlc.arg(movement_id)
FOR UPDATE OF g;

-- name: SaveGoalUseResponse :exec
INSERT INTO amuniva.goal_use_responses (reservation_id, response) VALUES ($1, $2);

-- name: GetGoalUseResponse :one
SELECT response FROM amuniva.goal_use_responses WHERE reservation_id = $1;
