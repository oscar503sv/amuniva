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
SELECT m.id, m.role FROM amuniva.space_memberships AS m
WHERE m.space_id = $1 AND m.user_id = $2 AND m.space_kind = 'HOUSEHOLD' AND m.status = 'ACTIVE';

-- name: ListHouseholdMembers :many
SELECT m.user_id, u.display_name, m.role, m.joined_at
FROM amuniva.households AS h
JOIN amuniva.space_memberships AS actor ON actor.space_id = h.space_id AND actor.space_kind = 'HOUSEHOLD'
JOIN amuniva.space_memberships AS m ON m.space_id = h.space_id AND m.space_kind = 'HOUSEHOLD'
JOIN amuniva.users AS u ON u.id = m.user_id
WHERE h.space_id = $1 AND actor.user_id = $2 AND actor.status = 'ACTIVE' AND m.status = 'ACTIVE'
ORDER BY m.joined_at, m.id;

-- name: CountActiveHouseholdMembers :one
SELECT count(*) FILTER (WHERE role = 'ADMIN') AS admins, count(*) AS total
FROM amuniva.space_memberships WHERE space_id = $1 AND space_kind = 'HOUSEHOLD' AND status = 'ACTIVE';

-- name: RenameHouseholdSpace :execrows
UPDATE amuniva.spaces SET name = $2, updated_at = now()
WHERE id = $1 AND kind = 'HOUSEHOLD' AND name <> $2;

-- name: UpdateHouseholdMemberRole :exec
UPDATE amuniva.space_memberships SET role = $3, updated_at = now()
WHERE space_id = $1 AND user_id = $2 AND space_kind = 'HOUSEHOLD' AND status = 'ACTIVE';

-- name: RemoveHouseholdMember :exec
UPDATE amuniva.space_memberships SET status = 'REMOVED', left_at = now(), updated_at = now()
WHERE space_id = $1 AND user_id = $2 AND space_kind = 'HOUSEHOLD' AND status = 'ACTIVE';

-- name: InsertHouseholdMembershipEvent :exec
INSERT INTO amuniva.space_membership_events (membership_id, space_id, user_id, actor_user_id, event_type)
VALUES ($1, $2, $3, $4, $5);
