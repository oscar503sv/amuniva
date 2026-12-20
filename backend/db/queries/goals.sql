-- name: ReadGoals :many
SELECT g.id, g.public_id, g.name, g.target_minor, g.target_date, g.note, g.status,
       g.created_at, g.updated_at, g.archived_at, g.featured,
       COALESCE(p.progress, 0)::bigint AS progress_minor
FROM amuniva.goals g
LEFT JOIN LATERAL (
    SELECT sum(CASE WHEN c.kind = 'CONTRIBUTION' THEN c.amount_minor ELSE -c.amount_minor END) AS progress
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
SELECT public_id, kind, amount_minor, contribution_date, note, created_at, voided_at, financial_account_id
FROM amuniva.goal_contributions WHERE goal_id = $1 AND space_id = $2 AND public_id = $3;

-- name: ListGoalContributions :many
SELECT public_id, kind, amount_minor, contribution_date, note, created_at, voided_at, financial_account_id
FROM amuniva.goal_contributions
WHERE goal_id = sqlc.arg(goal_id) AND space_id = sqlc.arg(space_id)
  AND (sqlc.narg(after_date)::date IS NULL OR (contribution_date, public_id) < (sqlc.narg(after_date), sqlc.narg(after_id)::uuid))
ORDER BY contribution_date DESC, public_id DESC LIMIT sqlc.arg(page_limit);

-- name: VoidGoalContribution :exec
UPDATE amuniva.goal_contributions SET voided_at = now(), voided_by = sqlc.arg(actor_id)
WHERE goal_id = sqlc.arg(goal_id) AND space_id = sqlc.arg(space_id) AND public_id = sqlc.arg(public_id)
  AND voided_at IS NULL;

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
