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
INSERT INTO amuniva.goal_contributions (goal_id, space_id, kind, amount_minor, contribution_date, note)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING public_id;

-- name: GetGoalContribution :one
SELECT public_id, kind, amount_minor, contribution_date, note, created_at, voided_at
FROM amuniva.goal_contributions WHERE goal_id = $1 AND space_id = $2 AND public_id = $3;

-- name: ListGoalContributions :many
SELECT public_id, kind, amount_minor, contribution_date, note, created_at, voided_at
FROM amuniva.goal_contributions
WHERE goal_id = sqlc.arg(goal_id) AND space_id = sqlc.arg(space_id)
  AND (sqlc.narg(after_date)::date IS NULL OR (contribution_date, public_id) < (sqlc.narg(after_date), sqlc.narg(after_id)::uuid))
ORDER BY contribution_date DESC, public_id DESC LIMIT sqlc.arg(page_limit);

-- name: VoidGoalContribution :exec
UPDATE amuniva.goal_contributions SET voided_at = now(), voided_by = sqlc.arg(actor_id)
WHERE goal_id = sqlc.arg(goal_id) AND space_id = sqlc.arg(space_id) AND public_id = sqlc.arg(public_id)
  AND voided_at IS NULL;
