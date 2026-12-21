-- name: ListActiveUserSessions :many
SELECT public_id, browser, created_at, last_seen_at, (id = sqlc.arg(current_id))::boolean AS is_current
FROM amuniva.user_sessions
WHERE user_id = sqlc.arg(user_id) AND kind = 'USER' AND revoked_at IS NULL
  AND idle_expires_at > statement_timestamp() AND absolute_expires_at > statement_timestamp()
ORDER BY is_current DESC, last_seen_at DESC, id DESC;

-- name: RevokeOtherSessions :execrows
UPDATE amuniva.user_sessions SET revoked_at = statement_timestamp()
WHERE user_id = sqlc.arg(user_id) AND id <> sqlc.arg(current_id) AND revoked_at IS NULL
  AND (kind = 'USER' OR sqlc.arg(include_console)::boolean);

-- name: RevokeSessionByPublicID :execrows
UPDATE amuniva.user_sessions SET revoked_at = statement_timestamp()
WHERE user_id = $1 AND public_id = $2 AND kind = 'USER' AND revoked_at IS NULL
  AND idle_expires_at > statement_timestamp() AND absolute_expires_at > statement_timestamp();

-- name: InvalidateRecoveryLinks :exec
UPDATE amuniva.user_tokens SET consumed_at = statement_timestamp()
WHERE user_id = $1 AND consumed_at IS NULL AND (purpose = 'PASSWORD_RESET' OR sqlc.arg(include_verification)::boolean);

-- name: CancelEmailChange :exec
DELETE FROM amuniva.email_changes WHERE user_id = $1;

-- Count accepted attempts even for occupied addresses. Counting deliveries
-- would let a caller probe availability through their own remaining quota.
-- name: CountEmailChangeAttempts :one
SELECT count(*)::integer FROM amuniva.idempotency_records
WHERE actor_user_id = $1 AND operation = 'identity.change_email'
  AND created_at > statement_timestamp() - interval '1 hour';

-- name: RequestEmailChange :exec
WITH requested AS (
    INSERT INTO amuniva.outbox_events (event_type, aggregate_type, aggregate_public_id, payload)
    SELECT 'identity.email_change.requested', 'user', sqlc.arg(user_id)::uuid,
           jsonb_build_object('user_id', sqlc.arg(user_id)::uuid::text)
    WHERE NOT EXISTS (SELECT 1 FROM amuniva.users WHERE email = sqlc.arg(new_email)::text)
    RETURNING event_id
)
INSERT INTO amuniva.email_changes(event_id, user_id, new_email)
SELECT event_id, sqlc.arg(user_id), sqlc.arg(new_email) FROM requested;

-- name: ConsumeEmailChange :one
DELETE FROM amuniva.email_changes
WHERE user_id = $1 AND token_hash = $2 AND expires_at > clock_timestamp()
RETURNING new_email;

-- name: SetVerifiedEmail :one
UPDATE amuniva.users SET email = $2, email_verified_at = statement_timestamp(), updated_at = statement_timestamp()
WHERE id = $1 AND status = 'ACTIVE'
RETURNING preferred_locale;

-- name: EnqueueEmailChangeNotice :exec
WITH notice AS (
    INSERT INTO amuniva.outbox_events (event_type, aggregate_type, aggregate_public_id, payload)
    VALUES ('identity.email_changed', 'user', sqlc.arg(user_id)::uuid, jsonb_build_object('user_id', sqlc.arg(user_id)::uuid::text))
    RETURNING event_id
)
INSERT INTO amuniva.email_change_notices (event_id, recipient, masked_email, locale)
SELECT event_id, sqlc.arg(recipient)::text, sqlc.arg(masked_email)::text, sqlc.arg(locale)::text FROM notice;

-- name: ExportRetrySeconds :one
-- The user row is locked. A failed challenge rolls back without consuming quota.
WITH recent AS (
    SELECT occurred_at, row_number() OVER (ORDER BY occurred_at DESC) AS position
    FROM amuniva.audit_events
    WHERE actor_user_id = $1 AND action = 'DATA_EXPORTED'
      AND occurred_at > statement_timestamp() - interval '24 hours'
    ORDER BY occurred_at DESC LIMIT 10
)
SELECT greatest(0, ceil(extract(epoch FROM (max(
    CASE position WHEN 3 THEN occurred_at + interval '1 hour'
                  WHEN 10 THEN occurred_at + interval '24 hours' END
) - statement_timestamp()))))::integer AS seconds FROM recent;
