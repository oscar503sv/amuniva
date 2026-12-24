-- name: LockPersonalPlan :exec
SELECT pg_advisory_xact_lock(hashtextextended('personal-plan:' || sqlc.arg(space_id)::uuid::text, 0));

-- name: PlanForSpace :one
SELECT plan::text,version::integer,manual_grant_id::uuid,manual_expires_at::timestamptz
FROM amuniva.space_plans WHERE space_id=$1;

-- name: PersonalPlanSpace :one
SELECT id FROM amuniva.spaces WHERE personal_owner_user_id=$1 AND kind='PERSONAL';

-- name: PlanUsage :one
SELECT p.plan::text AS plan,p.version::integer AS version,
 (SELECT count(*) FROM amuniva.financial_accounts a WHERE a.space_id=p.space_id
   AND a.status='ACTIVE' AND a.kind IN ('CASH','BANK','OTHER_ASSET','CREDIT_CARD'))::bigint AS accounts,
 (SELECT count(*) FROM amuniva.goals g WHERE g.space_id=p.space_id AND g.space_kind=actor.space_kind AND g.status='ACTIVE')::bigint AS goals,
 (SELECT count(*) FROM amuniva.obligations o WHERE o.space_id=p.space_id AND o.status='ACTIVE')::bigint AS obligations,
 (CASE WHEN actor.space_kind='HOUSEHOLD' THEN
    (SELECT count(*) FROM amuniva.household_event_budgets e WHERE e.space_id=p.space_id AND e.status='ACTIVE')
    ELSE (SELECT count(*) FROM amuniva.event_budgets e WHERE e.space_id=p.space_id AND e.status='ACTIVE') END)::bigint AS event_budgets,
 ((SELECT count(*) FROM amuniva.space_memberships m JOIN amuniva.users u ON u.id=m.user_id AND u.status='ACTIVE'
   WHERE m.space_id=p.space_id AND m.space_kind='HOUSEHOLD' AND m.status='ACTIVE')
 + (SELECT count(*) FROM amuniva.household_invitations i WHERE actor.role='ADMIN' AND i.household_space_id=p.space_id
    AND i.status='PENDING' AND i.expires_at>statement_timestamp()))::bigint AS members
FROM amuniva.space_plans p
JOIN amuniva.space_memberships actor ON actor.space_id=p.space_id AND actor.status='ACTIVE'
JOIN amuniva.users au ON au.id=actor.user_id AND au.status='ACTIVE'
WHERE p.space_id=$1 AND actor.user_id=$2 AND (actor.space_kind='HOUSEHOLD' OR actor.role='OWNER');

-- name: RetireExpiredGrant :exec
UPDATE amuniva.plan_grants SET expired=true
WHERE space_id=$1 AND revoked_at IS NULL AND NOT expired AND expires_at<=statement_timestamp();

-- name: GrantPlus :execrows
INSERT INTO amuniva.plan_grants(space_id,version,granted_by,expires_at)
SELECT sqlc.arg(space_id)::uuid,sqlc.arg(version)::integer,sqlc.arg(actor)::uuid,sqlc.narg(expires_at)::timestamptz
WHERE sqlc.narg(expires_at)::timestamptz IS NULL OR sqlc.narg(expires_at)::timestamptz>statement_timestamp()
ON CONFLICT DO NOTHING;

-- name: RevokePlus :execrows
UPDATE amuniva.plan_grants SET revoked_at=statement_timestamp(),revoked_by=$1
WHERE space_id=$2 AND id=$3 AND revoked_at IS NULL AND NOT expired
AND (expires_at IS NULL OR expires_at>statement_timestamp());
