-- name: AcceptBetaInvitation :execrows
UPDATE amuniva.beta_invitations
SET accepted_at=statement_timestamp(), accepted_by=sqlc.arg(accepted_by),
    accepted_indirectly=NOT coalesce(token_hash=sqlc.arg(token_hash)::bytea,false)
WHERE email=sqlc.arg(email) AND (token_hash=sqlc.arg(token_hash)::bytea OR sqlc.arg(admitted)::boolean)
  AND cancelled_at IS NULL AND accepted_at IS NULL AND expires_at>clock_timestamp();

-- name: LockRegistrationSponsor :one
-- Lock the user before the household, never the invitation first.
SELECT i.household_space_id
FROM amuniva.household_invitations i JOIN amuniva.users u ON u.id=i.invited_by_user_id
WHERE i.email=$1 AND i.token_hash=$2 AND i.status='PENDING' AND i.registered_at IS NULL
  AND i.expires_at>clock_timestamp() AND u.status='ACTIVE'
FOR SHARE OF u;

-- name: RegisterWithHouseholdInvitation :execrows
-- Fresh snapshot after locking the household, which serializes membership changes.
UPDATE amuniva.household_invitations i SET registered_at=statement_timestamp()
FROM amuniva.households h JOIN amuniva.space_memberships m ON m.space_id=h.space_id
WHERE i.email=$1 AND i.token_hash=$2 AND i.household_space_id=$3
  AND i.status='PENDING' AND i.registered_at IS NULL AND i.expires_at>clock_timestamp()
  AND h.space_id=i.household_space_id AND h.archived_at IS NULL
  AND m.user_id=i.invited_by_user_id AND m.space_kind='HOUSEHOLD' AND m.status='ACTIVE';

-- name: IssueBetaInvitation :one
SELECT recipient::text,locale::text,expires_at::timestamptz FROM amuniva.issue_beta_invitation(
    sqlc.arg(event_id)::uuid,sqlc.arg(invitation_id)::uuid,sqlc.arg(token_hash)::bytea);

-- name: BetaPage :many
WITH invitations AS (
    SELECT id,email,locale,created_at,expires_at,accepted_by,
        (CASE WHEN accepted_at IS NOT NULL THEN 'ACCEPTED'
              WHEN cancelled_at IS NOT NULL THEN 'CANCELLED'
              WHEN expires_at<=statement_timestamp() THEN 'EXPIRED' ELSE 'PENDING' END)::text AS status
    FROM amuniva.beta_invitations
    WHERE sqlc.narg(cursor_id)::uuid IS NULL OR id<sqlc.narg(cursor_id)::uuid
)
SELECT * FROM invitations WHERE sqlc.arg(state)::text='' OR status=sqlc.arg(state)
ORDER BY id DESC LIMIT 26;

-- name: BetaActorWait :one
SELECT coalesce((SELECT ceil(extract(epoch FROM occurred_at + interval '15 minutes' - statement_timestamp()))::integer
    FROM amuniva.console_events WHERE actor_id=$1 AND action LIKE 'BETA_%'
      AND occurred_at>statement_timestamp()-interval '15 minutes'
    ORDER BY occurred_at DESC OFFSET 59 LIMIT 1),0)::integer AS seconds;

-- name: LockBetaRecipient :exec
SELECT pg_advisory_xact_lock(hashtextextended('beta:' || sqlc.arg(email)::text,0));

-- name: BetaRecipientWait :one
SELECT greatest(0,ceil(extract(epoch FROM max(created_at)+interval '60 seconds'-statement_timestamp())),
    ceil(extract(epoch FROM (SELECT i.created_at FROM amuniva.beta_invitations i WHERE i.email=$1
        ORDER BY i.created_at DESC OFFSET 4 LIMIT 1)+interval '24 hours'-statement_timestamp())))::integer AS seconds
FROM amuniva.beta_invitations WHERE email=$1;

-- name: BetaAddress :one
SELECT email FROM amuniva.beta_invitations WHERE id=$1;

-- name: LockBetaInvitation :one
SELECT email,locale,cancelled_at,accepted_at
FROM amuniva.beta_invitations WHERE id=$1 FOR NO KEY UPDATE;

-- name: OpenBetaInvitation :one
SELECT id,expires_at>statement_timestamp() AS live FROM amuniva.beta_invitations
WHERE email=$1 AND accepted_at IS NULL AND cancelled_at IS NULL FOR NO KEY UPDATE;

-- name: BetaAccountExists :one
SELECT EXISTS(SELECT FROM amuniva.users WHERE email=$1);

-- name: CancelBetaInvitation :exec
UPDATE amuniva.beta_invitations SET cancelled_at=statement_timestamp()
WHERE id=$1 AND cancelled_at IS NULL AND accepted_at IS NULL;

-- name: CreateBetaInvitation :one
INSERT INTO amuniva.beta_invitations(email,locale) VALUES ($1,$2) RETURNING id;

-- name: EnqueueBetaInvitation :exec
INSERT INTO amuniva.outbox_events(event_type,aggregate_type,aggregate_public_id,payload)
VALUES ('beta.invitation.requested','beta_invitation',sqlc.arg(id)::uuid,
    jsonb_build_object('invitation_id',sqlc.arg(id)::uuid::text));
