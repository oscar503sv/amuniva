-- name: CreateTicket :one
INSERT INTO amuniva.console_tickets(subject,priority,user_id,household_id)
SELECT sqlc.arg(subject)::text,sqlc.arg(priority)::text,sqlc.narg(user_id)::uuid,sqlc.narg(household_id)::uuid
WHERE (sqlc.narg(user_id)::uuid IS NULL OR EXISTS (
    SELECT FROM amuniva.users u WHERE u.id=sqlc.narg(user_id) AND u.status<>'CLOSED' AND u.purged_at IS NULL
)) AND (sqlc.narg(household_id)::uuid IS NULL OR EXISTS (
    SELECT FROM amuniva.households h WHERE h.space_id=sqlc.narg(household_id)
))
RETURNING id;

-- name: TicketStaff :many
SELECT r.user_id,r.role,u.email
FROM amuniva.console_roles r JOIN amuniva.users u ON u.id=r.user_id
WHERE r.role IN ('Owner','Admin','Support','Billing') AND u.status='ACTIVE'
  AND (sqlc.arg(full_team)::boolean OR r.user_id=ANY(sqlc.arg(participants)::uuid[]))
ORDER BY u.email;

-- name: ListTickets :many
SELECT id,subject,priority,status,assignee_id,created_at
FROM amuniva.console_tickets
WHERE (sqlc.arg(state)::text='' OR status=sqlc.arg(state))
  AND (sqlc.narg(staff)::uuid IS NULL OR assignee_id=sqlc.narg(staff))
  AND (NOT sqlc.arg(unassigned)::boolean OR assignee_id IS NULL)
  AND (sqlc.narg(cursor_id)::uuid IS NULL OR id<sqlc.narg(cursor_id))
ORDER BY id DESC LIMIT 51;

-- name: GetTicket :one
SELECT id,subject,priority,status,user_id,household_id,assignee_id,created_at
FROM amuniva.console_tickets WHERE id=$1 FOR SHARE;

-- name: TicketHistory :many
SELECT id,actor_id,occurred_at,action,coalesce(status,'')::text AS status,assignee_id,coalesce(note,'')::text AS note
FROM amuniva.console_ticket_history WHERE ticket_id=$1
    AND (sqlc.narg(cursor_id)::uuid IS NULL OR id<sqlc.narg(cursor_id))
ORDER BY id DESC LIMIT 51;

-- name: LockTicket :one
SELECT status FROM amuniva.console_tickets WHERE id=$1 FOR NO KEY UPDATE;

-- name: ChangeTicketStatus :exec
UPDATE amuniva.console_tickets SET status=sqlc.arg(state)::text,
    closed_at=CASE WHEN sqlc.arg(state)::text='CLOSED' THEN clock_timestamp() END WHERE id=$1;

-- The caller holds both the staff account and the ticket. An identical
-- assignment is a successful no-op only if the member is still eligible.
-- name: AssignTicket :one
WITH eligibility AS (
    SELECT (sqlc.narg(staff)::uuid IS NULL OR EXISTS (
        SELECT FROM amuniva.console_roles r WHERE r.user_id=sqlc.narg(staff) AND r.role IN ('Owner','Admin','Support','Billing')
    ))::boolean AS eligible
), changed AS (
    UPDATE amuniva.console_tickets SET assignee_id=sqlc.narg(staff)::uuid
    WHERE id=sqlc.arg(ticket_id) AND assignee_id IS DISTINCT FROM sqlc.narg(staff)
      AND (SELECT eligible FROM eligibility)
    RETURNING id
)
SELECT eligible, EXISTS(SELECT FROM changed) AS updated FROM eligibility;

-- name: RecordTicket :exec
INSERT INTO amuniva.console_ticket_history(ticket_id,actor_id,action,status,assignee_id,note)
VALUES ($1,$2,$3,nullif(sqlc.arg(state)::text,''),sqlc.narg(staff)::uuid,nullif(sqlc.arg(note)::text,''));

-- name: ConsoleOperations :one
WITH recent AS (
    SELECT email,accepted_by FROM amuniva.beta_invitations
    WHERE created_at>statement_timestamp()-interval '720 hours'
), activity AS (
    SELECT user_id FROM amuniva.user_sessions
    WHERE kind='USER' AND last_seen_at>=statement_timestamp()-interval '168 hours'
    UNION
    SELECT user_id FROM amuniva.auth_events
    WHERE event_type='LOGIN_SUCCEEDED' AND occurred_at>=statement_timestamp()-interval '168 hours'
), beta AS (
    SELECT count(DISTINCT i.email) AS sent,
        count(DISTINCT u.id) AS registered,
        count(DISTINCT u.id) FILTER (WHERE u.email_verified_at IS NOT NULL) AS verified,
        count(DISTINCT u.id) FILTER (WHERE u.email_verified_at IS NOT NULL AND u.status='ACTIVE'
            AND a.user_id IS NOT NULL) AS active
    FROM recent i LEFT JOIN amuniva.users u ON u.id=i.accepted_by AND u.status<>'CLOSED' AND u.purged_at IS NULL
    LEFT JOIN activity a ON a.user_id=u.id
), deadlines AS (
    SELECT count(*) FILTER (WHERE expires_at>statement_timestamp()) AS expiring,
        count(*) FILTER (WHERE expires_at<=statement_timestamp()) AS expired
    FROM amuniva.beta_invitations
    WHERE cancelled_at IS NULL AND accepted_at IS NULL AND expires_at<=statement_timestamp()+interval '48 hours'
)
SELECT sent::bigint,registered::bigint,verified::bigint,active::bigint,expiring::bigint,expired::bigint,
    (SELECT count(*) FROM amuniva.console_tickets WHERE status='OPEN' AND assignee_id IS NULL)::bigint AS unassigned,
    (SELECT count(*) FROM (
        SELECT user_id FROM amuniva.user_sessions WHERE kind='USER' AND last_seen_at>=statement_timestamp()-interval '30 days'
        UNION
        SELECT user_id FROM amuniva.auth_events WHERE event_type='LOGIN_SUCCEEDED' AND occurred_at>=statement_timestamp()-interval '30 days'
    ) a JOIN amuniva.users u ON u.id=a.user_id WHERE u.status='ACTIVE')::bigint AS active_users,
    (SELECT count(*) FROM amuniva.households WHERE archived_at IS NULL)::bigint AS active_homes,
    (SELECT count(*) FROM amuniva.space_plans WHERE manual_grant_id IS NOT NULL)::bigint AS manual_plus,
    (SELECT coalesce(sum(total),0)::bigint FROM amuniva.plus_review_counts)::bigint AS payment_reviews,
    (SELECT count(*) FROM amuniva.audit_events WHERE action='DATA_EXPORTED' AND occurred_at>=statement_timestamp()-interval '7 days')::bigint AS exports,
    (SELECT count(*) FROM amuniva.console_tickets WHERE status='OPEN')::bigint AS opened,
    (SELECT count(*) FROM amuniva.console_tickets WHERE status='PENDING')::bigint AS waiting,
    (SELECT count(*) FROM amuniva.console_tickets WHERE status='RESOLVED')::bigint AS resolved,
    pending::bigint,age_seconds::bigint,failed::bigint,last_failure::timestamptz,scheduled::bigint,retrying::bigint
FROM amuniva.console_health() CROSS JOIN beta CROSS JOIN deadlines;

-- name: ConsoleWeeks :many
WITH weeks AS (
    SELECT date_trunc('week',statement_timestamp() AT TIME ZONE 'UTC') - n * interval '7 days' AS start_at
    FROM generate_series(0,7) AS n
)
SELECT to_char(w.start_at,'YYYY-MM-DD')::text AS week,
    (SELECT count(*) FROM amuniva.users u WHERE u.created_at>=w.start_at AT TIME ZONE 'UTC'
        AND u.created_at<(w.start_at+interval '7 days') AT TIME ZONE 'UTC')::bigint AS signups,
    (SELECT count(*) FROM amuniva.users u WHERE u.purged_at>=w.start_at AT TIME ZONE 'UTC'
        AND u.purged_at<(w.start_at+interval '7 days') AT TIME ZONE 'UTC')::bigint AS closures
FROM weeks w ORDER BY w.start_at;
