-- name: CreateHouseholdGoal :one
INSERT INTO amuniva.goals(space_id,space_kind,creator_id,name,target_minor,target_date)
VALUES ($1,'HOUSEHOLD',$2,$3,$4,$5) RETURNING public_id;

-- name: LockHouseholdGoal :one
SELECT id,creator_id,status,target_date,name,target_minor FROM amuniva.goals
WHERE space_id=$1 AND public_id=$2 AND space_kind='HOUSEHOLD' FOR NO KEY UPDATE;

-- name: HouseholdGoalList :many
SELECT id,public_id,creator_id,name,target_minor,target_date,status
FROM amuniva.goals WHERE space_id=$1 AND space_kind='HOUSEHOLD'
ORDER BY status,id DESC;

-- name: HouseholdGoalTotals :many
WITH totals AS (
    SELECT l.goal_id,l.user_id,count(*) AS deposits,sum(l.committed)::bigint AS committed,
        sum(CASE WHEN l.released_at IS NULL THEN l.amount_minor-l.withdrawn-l.spent ELSE 0 END)::bigint AS reserved,
        sum(COALESCE((SELECT sum(x.amount_minor) FROM amuniva.household_goal_uses x
            WHERE x.lot_id=l.id AND x.state='USED'),0))::bigint AS used_minor
    FROM amuniva.household_goal_lots l WHERE l.space_id=$1
    GROUP BY l.goal_id,l.user_id
)
SELECT t.*,coalesce(CASE WHEN u.status<>'CLOSED' THEN u.display_name END,'')::text AS display_name,
    (u.status='CLOSED')::boolean AS account_deleted,
    (CASE WHEN u.status='ACTIVE' THEN t.reserved-t.committed ELSE 0 END)::bigint AS spendable
FROM totals t JOIN amuniva.users u ON u.id=t.user_id
ORDER BY t.goal_id,t.reserved+t.used_minor DESC,t.user_id;

-- name: HouseholdGoalHistoryScope :one
SELECT g.id,(sqlc.narg(after_id)::uuid IS NULL OR EXISTS (
    SELECT FROM amuniva.household_goal_lots l WHERE l.goal_id=g.id
    AND l.public_id=sqlc.narg(after_id) AND l.contribution_date=sqlc.narg(after_date)::date
))::boolean AS valid_cursor
FROM amuniva.goals g WHERE g.space_id=$1 AND g.public_id=$2 AND g.space_kind='HOUSEHOLD';

-- name: HouseholdGoalHistory :many
SELECT l.public_id,l.user_id,coalesce(CASE WHEN u.status<>'CLOSED' THEN u.display_name END,'')::text AS display_name,
    (u.status='CLOSED')::boolean AS account_deleted,l.contribution_date,l.amount_minor,l.committed,
    (CASE WHEN l.released_at IS NULL THEN l.amount_minor-l.withdrawn-l.spent ELSE 0 END)::bigint AS reserved,
    COALESCE((SELECT sum(x.amount_minor) FROM amuniva.household_goal_uses x
        WHERE x.lot_id=l.id AND x.state='USED'),0)::bigint AS used_minor
FROM amuniva.household_goal_lots l JOIN amuniva.users u ON u.id=l.user_id
WHERE l.goal_id=sqlc.arg(goal_id) AND l.space_id=sqlc.arg(space_id)
  AND (sqlc.narg(after_date)::date IS NULL OR (l.contribution_date,l.public_id)<(sqlc.narg(after_date),sqlc.narg(after_id)::uuid))
ORDER BY l.contribution_date DESC,l.public_id DESC LIMIT sqlc.arg(page_limit);

-- name: MyHouseholdEarmarks :many
SELECT g.public_id,g.name,l.account_id,
    sum(CASE WHEN l.released_at IS NULL THEN l.amount_minor-l.withdrawn-l.spent ELSE 0 END)::bigint AS reserved,
    sum(l.committed)::bigint AS held,
    bool_or(l.reversed_through_lot IS NOT NULL AND NOT EXISTS (
        SELECT FROM amuniva.household_goal_lots n WHERE n.goal_id=l.goal_id AND n.user_id=l.user_id
        AND n.id>l.reversed_through_lot))::boolean AS reversed
FROM amuniva.household_goal_lots l JOIN amuniva.goals g ON g.id=l.goal_id
JOIN amuniva.space_memberships m ON m.space_id=l.space_id AND m.user_id=l.user_id AND m.status='ACTIVE'
WHERE l.personal_id=$1 AND l.user_id=$2
GROUP BY g.public_id,g.name,l.account_id ORDER BY g.public_id,l.account_id;

-- name: HouseholdGoalOwnerSpace :one
SELECT space_id FROM amuniva.space_memberships
WHERE user_id=$1 AND space_kind='PERSONAL' AND role='OWNER' AND status='ACTIVE' FOR SHARE;

-- name: HouseholdGoalRemaining :one
SELECT COALESCE(sum(amount_minor-withdrawn-spent),0)::bigint FROM amuniva.household_goal_lots
WHERE goal_id=$1 AND released_at IS NULL;

-- name: AddHouseholdLot :exec
INSERT INTO amuniva.household_goal_lots(goal_id,space_id,user_id,personal_id,account_id,amount_minor,contribution_date)
VALUES ($1,$2,$3,$4,$5,$6,$7);

-- name: WithdrawHouseholdLot :one
WITH lots AS (
    SELECT id,(amount_minor-withdrawn-spent-committed) AS free FROM amuniva.household_goal_lots AS s
    WHERE s.goal_id=$1 AND s.personal_id=$2 AND s.account_id=$3 AND released_at IS NULL
), parts AS (
    SELECT id,least(free,greatest(0,sqlc.arg(amount)::bigint+free::numeric-sum(free) OVER (ORDER BY id)))::bigint AS part
    FROM lots
), changed AS (
    UPDATE amuniva.household_goal_lots l SET withdrawn=l.withdrawn+p.part FROM parts p
    WHERE l.id=p.id AND p.part>0 RETURNING p.part
)
SELECT coalesce(sum(part),0)::bigint FROM changed;

-- name: HouseholdGoalWeights :many
SELECT m.user_id,coalesce(sum(l.amount_minor-l.withdrawn-l.spent-l.committed),0)::bigint AS weight
FROM amuniva.space_memberships m JOIN amuniva.users u ON u.id=m.user_id AND u.status='ACTIVE'
LEFT JOIN amuniva.household_goal_lots l ON l.goal_id=$2 AND l.user_id=m.user_id AND l.released_at IS NULL
WHERE m.space_id=$1 AND m.status='ACTIVE'
GROUP BY m.user_id,m.joined_at ORDER BY m.joined_at,m.user_id;

-- name: HouseholdGoalFunding :one
SELECT EXISTS (SELECT FROM amuniva.financial_accounts a
    JOIN amuniva.space_memberships m ON m.space_id=a.space_id AND m.status='ACTIVE' AND m.role='OWNER'
    WHERE m.user_id=$1 AND a.id=$2)::boolean;

-- name: CommitHouseholdGoalShare :one
WITH lots AS (
    SELECT id,(amount_minor-withdrawn-spent-committed) AS free FROM amuniva.household_goal_lots AS s
    WHERE goal_id=$1 AND s.user_id=$2 AND released_at IS NULL
), parts AS (
    SELECT id,least(free,greatest(0,sqlc.arg(amount)::bigint+free::numeric-sum(free) OVER (ORDER BY id)))::bigint AS part
    FROM lots
), applied AS (
    INSERT INTO amuniva.household_goal_uses(expense_id,lot_id,space_id,user_id,amount_minor,state)
    SELECT e.id,p.id,e.space_id,$2,p.part,CASE WHEN e.payer_user_id=$2 THEN 'USED' ELSE 'HELD' END
    FROM parts p CROSS JOIN amuniva.shared_expenses e
    WHERE e.public_id=$3 AND p.part>0 RETURNING amount_minor
)
SELECT coalesce(sum(amount_minor),0)::bigint FROM applied;

-- name: HouseholdGoalProgressFits :one
SELECT (coalesce(sum(CASE WHEN l.released_at IS NULL THEN l.amount_minor-l.withdrawn ELSE l.spent END),0)
    + sqlc.arg(amount)::bigint <= 9223372036854775807)::boolean
FROM amuniva.household_goal_lots l WHERE l.goal_id=sqlc.arg(goal_id);
