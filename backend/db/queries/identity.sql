-- name: GetUserByID :one
SELECT id, email, email_verified_at, preferred_locale, time_zone, status, created_at, updated_at
FROM amuniva.users
WHERE id = $1;

-- name: GetUserByEmail :one
SELECT id, email, email_verified_at, preferred_locale, time_zone, status, created_at, updated_at
FROM amuniva.users
WHERE email = $1;

-- name: CreateUser :one
INSERT INTO amuniva.users (email)
VALUES ($1)
RETURNING id, email, email_verified_at, preferred_locale, time_zone, status, created_at, updated_at;

-- name: GetPasswordHashByUserID :one
SELECT password_hash
FROM amuniva.user_credentials
WHERE user_id = $1;

-- name: CreateSession :one
INSERT INTO amuniva.user_sessions (user_id, token_hash, kind, idle_expires_at, absolute_expires_at)
VALUES ($1, $2, $3, $4, $5)
RETURNING id, user_id, kind, created_at, last_seen_at, idle_expires_at, absolute_expires_at, mfa_verified_at, revoked_at;

-- name: GetActiveSessionByTokenHash :one
SELECT id, user_id, kind, created_at, last_seen_at, idle_expires_at, absolute_expires_at, mfa_verified_at, revoked_at
FROM amuniva.user_sessions
WHERE token_hash = $1
  AND kind = $2
  AND revoked_at IS NULL
  AND idle_expires_at > now()
  AND absolute_expires_at > now();

-- name: RevokeSession :execrows
UPDATE amuniva.user_sessions
SET revoked_at = now()
WHERE id = $1 AND user_id = $2 AND kind = $3 AND revoked_at IS NULL;

-- name: CreateUserToken :one
INSERT INTO amuniva.user_tokens (user_id, purpose, token_hash, expires_at)
VALUES ($1, $2, $3, $4)
RETURNING id, user_id, purpose, created_at, expires_at, consumed_at;

-- name: ConsumeUserToken :one
UPDATE amuniva.user_tokens
SET consumed_at = now()
WHERE token_hash = $1 AND purpose = $2 AND consumed_at IS NULL AND expires_at > now()
RETURNING id, user_id, purpose, consumed_at;

-- name: InsertAuthEvent :one
INSERT INTO amuniva.auth_events (user_id, event_type)
VALUES ($1, $2)
RETURNING id, user_id, event_type, occurred_at;
