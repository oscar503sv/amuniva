-- name: InsertOutboxEvent :exec
INSERT INTO amuniva.outbox_events (event_type, aggregate_type, aggregate_public_id, payload)
VALUES ($1, $2, $3, $4);

-- name: ClaimOutboxEvents :many
SELECT id::bigint, event_id::uuid, event_type::text, aggregate_type::text, aggregate_public_id::uuid,
    payload::jsonb, attempts::integer, claim_token::uuid, claimed_until::timestamptz
FROM amuniva.claim_outbox_events(sqlc.arg(batch_size)::integer);

-- name: AckOutboxEvent :one
SELECT amuniva.ack_outbox_event(sqlc.arg(id)::bigint, sqlc.arg(claim_token)::uuid)::boolean;

-- name: RetryOutboxEvent :one
SELECT amuniva.retry_outbox_event(sqlc.arg(id)::bigint, sqlc.arg(claim_token)::uuid, sqlc.arg(last_error)::text)::boolean;

-- name: PurgeProcessedOutboxEvents :one
SELECT amuniva.purge_processed_outbox_events(sqlc.arg(batch_size)::integer)::bigint;

-- name: OutboxStats :one
SELECT pending_count::bigint, oldest_pending_age_seconds::bigint, dead_count::bigint
FROM amuniva.outbox_stats();

-- name: PurgeExpiredSessions :one
SELECT amuniva.purge_expired_sessions(sqlc.arg(batch_size)::integer)::bigint;

-- name: IssueUserToken :one
SELECT coalesce(recipient, '')::text AS recipient, coalesce(locale, '')::text AS locale,
    expires_at::timestamptz, should_send::boolean
FROM amuniva.issue_user_token(sqlc.arg(event_id)::uuid, sqlc.arg(user_id)::uuid,
    sqlc.arg(purpose)::text, sqlc.arg(token_hash)::bytea);

-- name: IssueHouseholdInvitation :one
SELECT coalesce(recipient, '')::text AS recipient, coalesce(locale, '')::text AS locale,
    expires_at::timestamptz, coalesce(household_name, '')::text AS household_name,
    coalesce(inviter_name, '')::text AS inviter_name, should_send::boolean
FROM amuniva.issue_household_invitation(sqlc.arg(event_id)::uuid,
    sqlc.arg(invitation_id)::uuid, sqlc.arg(token_hash)::bytea);

-- name: PurgeExpiredUserTokens :one
SELECT amuniva.purge_expired_user_tokens(sqlc.arg(batch_size)::integer)::bigint;

-- name: AccountEmail :one
SELECT recipient::text, locale::text
FROM amuniva.account_email(sqlc.arg(event_id)::uuid, sqlc.arg(user_id)::uuid, sqlc.arg(event_type)::text)
UNION ALL
SELECT recipient::text, locale::text
FROM amuniva.export_notice(sqlc.arg(event_id)::uuid, sqlc.arg(user_id)::uuid)
WHERE sqlc.arg(event_type)::text = 'identity.data_exported';

-- name: HouseholdEmail :one
SELECT recipient_id::uuid, recipient::text, locale::text, household_name::text,
    member_name::text, action::text, personal::boolean, enabled::boolean
FROM amuniva.household_email(sqlc.arg(event_id)::uuid, sqlc.arg(space_id)::uuid);

-- name: IssueEmailChange :one
SELECT recipient::text, locale::text, expires_at::timestamptz
FROM amuniva.issue_email_change(sqlc.arg(event_id)::uuid, sqlc.arg(user_id)::uuid, sqlc.arg(token_hash)::bytea);

-- name: EmailChangeNotice :one
SELECT recipient::text, locale::text, masked_email::text
FROM amuniva.email_change_notice(sqlc.arg(event_id)::uuid, sqlc.arg(user_id)::uuid);
