-- name: LockConsoleAccounts :exec
SELECT id FROM amuniva.users WHERE id IN (sqlc.arg(actor)::uuid, sqlc.narg(target)::uuid)
ORDER BY id FOR NO KEY UPDATE;

-- name: LockConsoleActor :one
SELECT r.role FROM amuniva.user_sessions s
JOIN amuniva.users u ON u.id=s.user_id AND u.status='ACTIVE'
JOIN amuniva.console_roles r ON r.user_id=s.user_id
WHERE s.id=$1 AND s.user_id=$2 AND s.kind='CONSOLE' AND s.mfa_verified_at IS NOT NULL
  AND s.revoked_at IS NULL AND least(s.idle_expires_at,s.absolute_expires_at)>clock_timestamp()
FOR NO KEY UPDATE OF s;

-- name: ConsoleSearchWait :one
SELECT coalesce((SELECT ceil(extract(epoch FROM occurred_at + interval '15 minutes' - statement_timestamp()))::integer
    FROM amuniva.console_events WHERE actor_id=$1 AND action IN ('USER_SEARCH','HOUSEHOLD_SEARCH')
      AND occurred_at>statement_timestamp()-interval '15 minutes'
    ORDER BY occurred_at DESC OFFSET 14 LIMIT 1),0)::integer AS seconds;

-- name: RecordConsoleSupport :exec
INSERT INTO amuniva.console_events(actor_id,target_id,action,success,reason)
VALUES ($1,$2,$3,$4,nullif(sqlc.arg(reason)::text,''));

-- name: ConsoleUser :one
SELECT u.id,u.email,u.status,u.created_at,u.deletion_scheduled_at,
    EXISTS (SELECT FROM amuniva.console_roles r WHERE r.user_id=u.id AND r.role='Owner') AS is_owner,
    (u.email_verified_at IS NOT NULL)::boolean AS verified,
    EXISTS (SELECT FROM amuniva.mfa_totp_factors f WHERE f.user_id=u.id AND f.purpose='USER'
        AND f.disabled_at IS NULL AND f.confirmed_at IS NOT NULL) AS totp,
    (SELECT count(*)::integer FROM amuniva.user_sessions s WHERE s.user_id=u.id AND s.kind='USER'
        AND s.revoked_at IS NULL AND least(s.idle_expires_at,s.absolute_expires_at)>statement_timestamp()) AS sessions,
    (SELECT max(e.occurred_at) FROM amuniva.auth_events e WHERE e.user_id=u.id AND e.event_type='LOGIN_SUCCEEDED')::timestamptz AS last_login,
    coalesce(l.text_version,'')::text AS legal_version,l.recorded_at
FROM amuniva.users u
LEFT JOIN LATERAL (SELECT text_version,recorded_at FROM amuniva.legal_acceptances
    WHERE user_id=u.id ORDER BY recorded_at DESC,text_version DESC LIMIT 1) l ON true
WHERE (u.id=sqlc.narg(id)::uuid OR u.email=sqlc.arg(email)::text) AND u.purged_at IS NULL;

-- name: ConsoleMemberships :many
SELECT m.space_id,s.name FROM amuniva.space_memberships m
JOIN amuniva.spaces s ON s.id=m.space_id AND s.kind='HOUSEHOLD'
WHERE m.user_id=$1 AND m.space_kind='HOUSEHOLD' ORDER BY m.joined_at DESC,m.space_id;

-- name: ConsoleHousehold :one
SELECT h.space_id,s.name,h.created_at FROM amuniva.households h
JOIN amuniva.spaces s ON s.id=h.space_id AND s.kind='HOUSEHOLD' WHERE h.space_id=$1;

-- name: ConsoleMembers :many
SELECT (CASE WHEN u.purged_at IS NULL THEN u.id::text ELSE '' END)::text AS member,
    m.role,m.status,m.joined_at
FROM amuniva.space_memberships m JOIN amuniva.users u ON u.id=m.user_id
WHERE m.space_id=$1 AND m.space_kind='HOUSEHOLD' ORDER BY m.joined_at,m.id;

-- name: ConsoleTarget :one
SELECT u.status,u.deletion_scheduled_at,(u.email_verified_at IS NOT NULL)::boolean AS verified,
    EXISTS (SELECT FROM amuniva.console_roles r WHERE r.user_id=u.id AND r.role='Owner') AS is_owner
FROM amuniva.users u WHERE u.id=$1;

-- name: ConsoleChangeStatus :execrows
UPDATE amuniva.users SET status=sqlc.arg(next_status)::text,updated_at=clock_timestamp()
WHERE id=sqlc.arg(id)::uuid AND status=sqlc.arg(previous_status)::text AND deletion_scheduled_at IS NULL AND purged_at IS NULL;

-- name: ConsoleRevokeUserSessions :exec
UPDATE amuniva.user_sessions SET revoked_at=clock_timestamp()
WHERE user_id=$1 AND kind='USER' AND revoked_at IS NULL;

-- name: ConsoleActiveHome :one
SELECT m.space_id,m.role,(h.archived_at IS NOT NULL)::boolean AS archived
FROM amuniva.space_memberships m JOIN amuniva.households h ON h.space_id=m.space_id
WHERE m.user_id=$1 AND m.space_kind='HOUSEHOLD' AND m.status='ACTIVE';
