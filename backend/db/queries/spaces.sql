-- name: CreatePersonalSpace :one
INSERT INTO amuniva.spaces (kind, currency_code, name, personal_owner_user_id)
VALUES ('PERSONAL', $1, $2, $3)
RETURNING id, kind, currency_code, name, personal_owner_user_id, created_at, updated_at;

-- name: CreateMembership :one
INSERT INTO amuniva.space_memberships (space_id, space_kind, user_id, role)
VALUES ($1, $2, $3, $4)
RETURNING id, space_id, space_kind, user_id, role, status, joined_at, left_at, updated_at;

-- name: ListSpacesForUser :many
SELECT s.id, s.kind, s.currency_code, s.name, m.role
FROM amuniva.space_memberships AS m
JOIN amuniva.spaces AS s ON s.id = m.space_id AND s.kind = m.space_kind
WHERE m.user_id = $1 AND m.status = 'ACTIVE'
ORDER BY s.created_at, s.id;

-- name: GetActiveMembershipForSpace :one
SELECT s.id, s.kind, s.currency_code, s.name, m.role
FROM amuniva.space_memberships AS m
JOIN amuniva.spaces AS s ON s.id = m.space_id AND s.kind = m.space_kind
WHERE s.id = $1 AND m.user_id = $2 AND m.status = 'ACTIVE';

-- name: GetPendingInvitationByTokenHash :one
SELECT id, household_space_id, email, invited_by_user_id, status, created_at, expires_at, responded_at, updated_at
FROM amuniva.household_invitations
WHERE token_hash = $1 AND status = 'PENDING' AND expires_at > now();

-- name: LockActivePersonalOwner :one
SELECT s.currency_code
FROM amuniva.space_memberships AS m
JOIN amuniva.spaces AS s ON s.id = m.space_id AND s.kind = m.space_kind
WHERE s.id = $1 AND s.kind = 'PERSONAL' AND s.personal_owner_user_id = $2
  AND m.user_id = $2 AND m.role = 'OWNER' AND m.status = 'ACTIVE'
FOR SHARE OF m;

-- name: GetPersonalCurrencyForHousehold :one
SELECT s.currency_code FROM amuniva.spaces AS s
JOIN amuniva.space_memberships AS m ON m.space_id = s.id AND m.space_kind = s.kind
WHERE s.kind = 'PERSONAL' AND s.personal_owner_user_id = $1
  AND m.user_id = $1 AND m.role = 'OWNER' AND m.status = 'ACTIVE'
FOR SHARE OF m;

-- name: CreateHouseholdSpace :one
INSERT INTO amuniva.spaces (kind, currency_code, name)
VALUES ('HOUSEHOLD', $1, $2)
RETURNING id;

-- name: CreateHousehold :exec
INSERT INTO amuniva.households (space_id, created_by_user_id) VALUES ($1, $2);

-- name: LockHousehold :one
SELECT amuniva.lock_household(sqlc.arg(space_id)::uuid)::uuid;

-- name: GetActiveHouseholdMember :one
SELECT m.id, m.role FROM amuniva.space_memberships AS m JOIN amuniva.users u ON u.id=m.user_id AND u.status='ACTIVE'
WHERE m.space_id = $1 AND m.user_id = $2 AND m.space_kind = 'HOUSEHOLD' AND m.status = 'ACTIVE';

-- name: ListHouseholdMembers :many
SELECT m.user_id, u.display_name, m.role, m.joined_at
FROM amuniva.households AS h
JOIN amuniva.space_memberships AS actor ON actor.space_id = h.space_id AND actor.space_kind = 'HOUSEHOLD'
JOIN amuniva.space_memberships AS m ON m.space_id = h.space_id AND m.space_kind = 'HOUSEHOLD'
JOIN amuniva.users AS u ON u.id = m.user_id AND u.status = 'ACTIVE'
WHERE h.space_id = $1 AND actor.user_id = $2 AND actor.status = 'ACTIVE' AND m.status = 'ACTIVE'
ORDER BY m.joined_at, m.id;

-- name: CountActiveHouseholdMembers :one
SELECT count(*) FILTER (WHERE role = 'ADMIN') AS admins, count(*) AS total
FROM amuniva.space_memberships m JOIN amuniva.users u ON u.id=m.user_id AND u.status='ACTIVE'
WHERE m.space_id = $1 AND m.space_kind = 'HOUSEHOLD' AND m.status = 'ACTIVE';

-- name: RenameHouseholdSpace :execrows
UPDATE amuniva.spaces SET name = $2, updated_at = now()
WHERE id = $1 AND kind = 'HOUSEHOLD' AND name <> $2;

-- name: UpdateHouseholdMemberRole :exec
UPDATE amuniva.space_memberships SET role = $3, updated_at = now()
WHERE space_id = $1 AND user_id = $2 AND space_kind = 'HOUSEHOLD' AND status = 'ACTIVE';

-- name: RemoveHouseholdMember :exec
UPDATE amuniva.space_memberships SET status = 'REMOVED', left_at = now(), updated_at = now()
WHERE space_id = $1 AND user_id = $2 AND space_kind = 'HOUSEHOLD' AND status = 'ACTIVE';

-- name: RevokePendingHouseholdInvitationsForUserEmail :many
UPDATE amuniva.household_invitations AS i
SET status = 'REVOKED', responded_at = statement_timestamp(), updated_at = statement_timestamp()
FROM amuniva.users AS u
WHERE u.id = $2
  AND i.household_space_id = $1
  AND i.status = 'PENDING'
  AND i.email = u.email
RETURNING i.id;

-- name: InsertHouseholdMembershipEvent :exec
WITH change AS (
    INSERT INTO amuniva.space_membership_events (membership_id, space_id, user_id, actor_user_id, event_type, notice_id)
    VALUES ($1, $2, $3, $4, $5, uuidv7())
    RETURNING space_id, user_id, event_type, notice_id
)
INSERT INTO amuniva.outbox_events (event_type, aggregate_type, aggregate_public_id, payload)
SELECT 'household.membership.notice', 'household', c.space_id,
       jsonb_build_object('notice_id', c.notice_id::text, 'subject_id', c.user_id::text, 'recipient_id', m.user_id::text)
FROM change c JOIN amuniva.space_memberships m ON m.space_id = c.space_id AND m.space_kind = 'HOUSEHOLD'
JOIN amuniva.users u ON u.id = m.user_id AND u.status = 'ACTIVE' AND u.household_emails
WHERE c.event_type IN ('JOINED', 'REJOINED', 'LEFT', 'REMOVED')
  AND (m.status = 'ACTIVE' OR m.user_id = c.user_id);

-- name: InsertHouseholdInvitation :one
INSERT INTO amuniva.household_invitations (household_space_id, email, invited_by_user_id, expires_at)
VALUES ($1, $2, $3, statement_timestamp() + interval '7 days')
RETURNING id, email, created_at, expires_at;

-- name: InsertHouseholdInvitationEvent :exec
INSERT INTO amuniva.outbox_events (event_type, aggregate_type, aggregate_public_id, payload)
VALUES ('household.invitation.requested', 'household_invitation', sqlc.arg(invitation_id)::uuid,
        jsonb_build_object('invitation_id', (sqlc.arg(invitation_id)::uuid)::text));

-- name: GetHouseholdInvitationInSpace :one
SELECT id, email, created_at, expires_at
FROM amuniva.household_invitations
WHERE id = $1 AND household_space_id = $2;

-- name: ListPendingHouseholdInvitations :many
SELECT id, email, created_at, expires_at
FROM amuniva.household_invitations
WHERE household_space_id = $1 AND status = 'PENDING' AND expires_at > statement_timestamp()
ORDER BY created_at, id;

-- name: LockHouseholdInvitation :one
SELECT id, household_space_id, email, invited_by_user_id, status, created_at, expires_at, responded_at, updated_at
FROM amuniva.household_invitations
WHERE id = $1 AND household_space_id = $2
FOR UPDATE;

-- name: LockPendingHouseholdInvitationByEmail :one
SELECT id, household_space_id, email, invited_by_user_id, status, created_at, expires_at, responded_at, updated_at
FROM amuniva.household_invitations
WHERE household_space_id = $1 AND email = $2 AND status = 'PENDING'
FOR UPDATE;

-- name: ExpireHouseholdInvitation :execrows
UPDATE amuniva.household_invitations
SET status = 'EXPIRED', updated_at = statement_timestamp()
WHERE id = $1 AND household_space_id = $2 AND status = 'PENDING';

-- name: RevokeHouseholdInvitation :execrows
UPDATE amuniva.household_invitations
SET status = 'REVOKED', responded_at = statement_timestamp(), updated_at = statement_timestamp()
WHERE id = $1 AND household_space_id = $2 AND status = 'PENDING';

-- name: RespondHouseholdInvitation :execrows
UPDATE amuniva.household_invitations
SET status = $3, responded_at = statement_timestamp(), updated_at = statement_timestamp()
WHERE id = $1 AND household_space_id = $2 AND status = 'PENDING'
  AND expires_at > statement_timestamp();

-- name: HouseholdHasActiveMemberEmail :one
SELECT EXISTS (
    SELECT 1 FROM amuniva.space_memberships AS m
    JOIN amuniva.users AS u ON u.id = m.user_id AND u.status = 'ACTIVE'
    WHERE m.space_id = $1 AND m.space_kind = 'HOUSEHOLD' AND m.status = 'ACTIVE'
      AND u.email = $2
)::boolean AS exists;

-- name: HouseholdInvitationUsage :one
SELECT
    (SELECT count(*)::integer FROM amuniva.space_memberships m JOIN amuniva.users u ON u.id=m.user_id AND u.status='ACTIVE'
     WHERE m.space_id = $1 AND m.space_kind = 'HOUSEHOLD' AND m.status = 'ACTIVE') AS active_count,
    (SELECT count(*)::integer FROM amuniva.household_invitations
     WHERE household_space_id = $1 AND status = 'PENDING' AND expires_at > statement_timestamp()
       AND id IS DISTINCT FROM sqlc.narg(exclude_invitation_id)::uuid) AS pending_count;

-- name: LockInvitationRecipient :exec
SELECT pg_advisory_xact_lock(hashtextextended('household-invitation:' || sqlc.arg(email)::text, 0));

-- name: HouseholdInvitationSendState :one
WITH state AS (
    SELECT
        count(*) FILTER (WHERE i.created_at > statement_timestamp() - interval '1 hour') AS recent_count,
        max(i.created_at) FILTER (WHERE i.email = sqlc.arg(email)) AS latest_email_at,
        min(i.created_at) FILTER (WHERE i.created_at > statement_timestamp() - interval '1 hour') AS oldest_recent_at
    FROM amuniva.household_invitations AS i
    WHERE i.household_space_id = sqlc.arg(space_id)
      AND (i.created_at > statement_timestamp() - interval '1 hour' OR i.email = sqlc.arg(email))
)
SELECT
    (SELECT count(*) FROM amuniva.household_invitations AS pending
     WHERE pending.email = sqlc.arg(email) AND pending.status = 'PENDING'
       AND pending.expires_at > statement_timestamp()
       AND pending.id IS DISTINCT FROM sqlc.narg(replacing_id)::uuid) AS recipient_pending,
    (SELECT count(*) FROM amuniva.household_invitations AS sent
     WHERE sent.email = sqlc.arg(email)
       AND sent.created_at > statement_timestamp() - interval '24 hours') AS recipient_daily,
    recent_count::integer AS recent_count,
    greatest(0, ceil(extract(epoch from (
        coalesce(latest_email_at, statement_timestamp() - interval '1 hour')
            + interval '60 seconds' - statement_timestamp()
    ))))::integer AS email_retry_after,
    greatest(0, ceil(extract(epoch from (
        coalesce(oldest_recent_at, statement_timestamp() - interval '1 hour')
            + interval '1 hour' - statement_timestamp()
    ))))::integer AS hourly_retry_after
FROM state;

-- name: GetPendingInvitationForEmailByID :one
SELECT id, household_space_id, email, invited_by_user_id, status, created_at, expires_at
FROM amuniva.household_invitations
WHERE id = $1 AND email = $2 AND status = 'PENDING' AND expires_at > statement_timestamp();

-- name: ListPendingInvitationsForEmail :many
SELECT i.id, s.name AS household_name, u.display_name AS inviter_name, i.created_at, i.expires_at
FROM amuniva.household_invitations AS i
JOIN amuniva.spaces AS s ON s.id = i.household_space_id AND s.kind = 'HOUSEHOLD'
JOIN amuniva.users AS u ON u.id = i.invited_by_user_id
WHERE i.email = $1 AND i.status = 'PENDING' AND i.expires_at > statement_timestamp()
ORDER BY i.created_at, i.id;

-- name: PreviewHouseholdInvitationByTokenHash :one
SELECT s.name AS household_name, u.display_name AS inviter_name, i.expires_at
FROM amuniva.household_invitations AS i
JOIN amuniva.spaces AS s ON s.id = i.household_space_id AND s.kind = 'HOUSEHOLD'
JOIN amuniva.users AS u ON u.id = i.invited_by_user_id
WHERE i.token_hash = $1 AND i.email = $2 AND i.status = 'PENDING'
  AND i.expires_at > statement_timestamp();

-- name: GetInvitationActorEmail :one
SELECT email, (email_verified_at IS NOT NULL)::boolean AS email_verified
FROM amuniva.users
WHERE id = $1 AND status = 'ACTIVE';

-- name: GetOtherActiveHouseholdMembershipForUser :one
SELECT id, space_id
FROM amuniva.space_memberships
WHERE user_id = $1 AND space_kind = 'HOUSEHOLD' AND status = 'ACTIVE'
  AND space_id <> $2;

-- name: LockHouseholdMembershipForUser :one
SELECT id, status, role
FROM amuniva.space_memberships
WHERE space_id = $1 AND space_kind = 'HOUSEHOLD' AND user_id = $2
FOR NO KEY UPDATE;

-- name: ReactivateHouseholdMembership :one
UPDATE amuniva.space_memberships
SET status = 'ACTIVE', role = 'MEMBER', left_at = NULL, updated_at = statement_timestamp()
WHERE id = $1 AND space_id = $2 AND space_kind = 'HOUSEHOLD' AND status <> 'ACTIVE'
RETURNING id;

-- name: LeaveHouseholdMembership :exec
UPDATE amuniva.space_memberships SET status = 'LEFT', left_at = now(), updated_at = now()
WHERE space_id = sqlc.arg(household_id)::uuid AND user_id = sqlc.arg(actor_id)::uuid
  AND space_kind = 'HOUSEHOLD' AND status = 'ACTIVE';

-- name: ArchiveEmptyHousehold :exec
SELECT amuniva.archive_empty_household(sqlc.arg(household_id)::uuid, sqlc.arg(actor_id)::uuid);
