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
