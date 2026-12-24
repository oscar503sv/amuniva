-- name: GetUserByID :one
SELECT id, email, email_verified_at, preferred_locale, time_zone, status, created_at, updated_at, display_name
FROM amuniva.users
WHERE id = $1;

-- name: GetUserByEmail :one
SELECT id, email, email_verified_at, preferred_locale, time_zone, status, created_at, updated_at, display_name
FROM amuniva.users
WHERE email = $1;

-- name: CreateUser :one
INSERT INTO amuniva.users (email)
VALUES ($1)
RETURNING id, email, email_verified_at, preferred_locale, time_zone, status, created_at, updated_at, display_name, reminders_enabled;

-- name: GetPasswordHashByUserID :one
SELECT password_hash
FROM amuniva.user_credentials
WHERE user_id = $1;

-- name: CreateSession :one
INSERT INTO amuniva.user_sessions (user_id, token_hash, kind, idle_expires_at, absolute_expires_at, browser, mfa_verified_at)
VALUES ($1, $2, $3, $4, $5, coalesce(nullif(sqlc.arg(browser)::text, ''), 'Other'), CASE WHEN sqlc.arg(mfa_verified)::boolean THEN statement_timestamp() END)
RETURNING id, user_id, kind, created_at, last_seen_at, idle_expires_at, absolute_expires_at, mfa_verified_at, revoked_at;

-- name: GetActiveSessionByTokenHash :one
SELECT s.id, s.user_id, s.absolute_expires_at, u.preferred_locale,
       (s.last_seen_at < statement_timestamp() - interval '5 minutes')::boolean AS refresh_due,
       EXISTS (SELECT 1 FROM amuniva.legal_acceptances a
               WHERE a.user_id = s.user_id AND a.text_version = $3) AS legal_accepted
FROM amuniva.user_sessions s
JOIN amuniva.users u ON u.id = s.user_id
WHERE s.token_hash = $1 AND s.kind = $2 AND u.status = 'ACTIVE'
  AND s.revoked_at IS NULL
  AND s.idle_expires_at > statement_timestamp()
  AND s.absolute_expires_at > statement_timestamp();

-- name: RefreshUserSession :execrows
UPDATE amuniva.user_sessions s
SET last_seen_at = statement_timestamp(),
    idle_expires_at = least(statement_timestamp() + interval '24 hours', s.absolute_expires_at)
FROM amuniva.users u
WHERE s.id = $1 AND u.id = s.user_id AND s.kind = 'USER' AND u.status = 'ACTIVE'
  AND s.revoked_at IS NULL
  AND s.idle_expires_at > statement_timestamp()
  AND s.absolute_expires_at > statement_timestamp()
  AND s.last_seen_at < statement_timestamp() - interval '5 minutes';

-- name: RevokePreviousUserSession :exec
UPDATE amuniva.user_sessions s
SET revoked_at = statement_timestamp()
FROM amuniva.users u
WHERE s.token_hash = $1 AND s.user_id = $2 AND u.id = s.user_id AND s.kind = 'USER' AND u.status = 'ACTIVE'
  AND s.revoked_at IS NULL
  AND s.idle_expires_at > statement_timestamp()
  AND s.absolute_expires_at > statement_timestamp();

-- name: LockActiveSessionUser :one
SELECT id FROM amuniva.users
WHERE id = $1 AND status = 'ACTIVE'
FOR NO KEY UPDATE;

-- name: LockCurrentUserSession :one
SELECT id FROM amuniva.user_sessions
WHERE id = $1 AND user_id = $2 AND kind = 'USER' AND revoked_at IS NULL
  AND idle_expires_at > statement_timestamp() AND absolute_expires_at > statement_timestamp()
FOR NO KEY UPDATE;

-- name: RevokeAllSessionsForUser :exec
UPDATE amuniva.user_sessions
SET revoked_at = statement_timestamp()
WHERE user_id = $1 AND revoked_at IS NULL;

-- name: RevokeSession :execrows
UPDATE amuniva.user_sessions
SET revoked_at = statement_timestamp()
WHERE id = $1 AND user_id = $2 AND kind = $3 AND revoked_at IS NULL;

-- name: CreateUserToken :one
INSERT INTO amuniva.user_tokens (user_id, purpose, token_hash, expires_at)
VALUES ($1, $2, $3, $4)
RETURNING id, user_id, purpose, created_at, expires_at, consumed_at;

-- name: ConsumeUserToken :one
UPDATE amuniva.user_tokens
SET consumed_at = statement_timestamp()
WHERE token_hash = $1 AND purpose = $2 AND consumed_at IS NULL AND expires_at > statement_timestamp()
RETURNING id, user_id, purpose, consumed_at;

-- name: InsertAuthEvent :one
INSERT INTO amuniva.auth_events (user_id, event_type)
VALUES ($1, $2)
RETURNING id, user_id, event_type, occurred_at;

-- name: CreateUserForRegistration :one
WITH registered AS (
    INSERT INTO amuniva.users (email, preferred_locale)
    VALUES (sqlc.arg(email), sqlc.arg(preferred_locale))
    ON CONFLICT (email) DO NOTHING
    RETURNING id, preferred_locale
), throwaway AS (
    INSERT INTO amuniva.users (email, preferred_locale)
    SELECT sqlc.arg(throwaway_email), sqlc.arg(preferred_locale)
    WHERE NOT EXISTS (SELECT 1 FROM registered)
    RETURNING id, preferred_locale
)
SELECT id, preferred_locale, false AS duplicate FROM registered
UNION ALL
SELECT id, preferred_locale, true AS duplicate FROM throwaway;

-- name: CreateUserCredential :exec
INSERT INTO amuniva.user_credentials (user_id, password_hash)
VALUES ($1, $2);

-- name: LockUserForLogin :one
SELECT id, status
FROM amuniva.users
WHERE email = $1
FOR NO KEY UPDATE;

-- name: LockPasswordHashForLogin :one
SELECT password_hash
FROM amuniva.user_credentials
WHERE user_id = $1
FOR NO KEY UPDATE;

-- name: RehashUserPassword :exec
UPDATE amuniva.user_credentials
SET password_hash = $2, updated_at = clock_timestamp()
WHERE user_id = $1;

-- name: GetLoginThrottle :one
SELECT failed_attempts, lock_level, locked_until
FROM amuniva.auth_login_throttles
WHERE user_id = $1;

-- name: SaveLoginThrottle :exec
INSERT INTO amuniva.auth_login_throttles (user_id, failed_attempts, lock_level, locked_until)
VALUES ($1, $2, $3, $4)
ON CONFLICT (user_id) DO UPDATE
SET failed_attempts = EXCLUDED.failed_attempts, lock_level = EXCLUDED.lock_level,
    locked_until = EXCLUDED.locked_until, updated_at = clock_timestamp();

-- name: GetUserProfile :one
SELECT email, display_name, preferred_locale, time_zone, reminders_enabled, household_emails, marketing_emails, avatar_icon, avatar_color, week_start, hide_amounts_by_default,
       (email_verified_at IS NOT NULL)::boolean AS email_verified
FROM amuniva.users
WHERE id = $1 AND status = 'ACTIVE';

-- name: LockUserProfile :one
SELECT display_name, preferred_locale, time_zone, reminders_enabled, household_emails, marketing_emails, avatar_icon, avatar_color, week_start, hide_amounts_by_default
FROM amuniva.users
WHERE id = $1 AND status = 'ACTIVE'
FOR NO KEY UPDATE;

-- name: UpdateUserProfile :one
UPDATE amuniva.users
SET display_name = CASE WHEN sqlc.arg(set_display_name)::boolean THEN sqlc.narg(display_name)::text ELSE display_name END,
    preferred_locale = coalesce(sqlc.narg(preferred_locale)::text, preferred_locale),
    time_zone = coalesce(sqlc.narg(time_zone)::text, time_zone),
    household_emails = coalesce(sqlc.narg(household_emails)::boolean, household_emails),
    marketing_emails = coalesce(sqlc.narg(marketing_emails)::boolean, marketing_emails),
    reminders_enabled = coalesce(sqlc.narg(reminders_enabled)::boolean, reminders_enabled),
    avatar_icon = CASE WHEN sqlc.arg(set_avatar_icon)::boolean THEN sqlc.narg(avatar_icon)::text ELSE avatar_icon END,
    avatar_color = CASE WHEN sqlc.arg(set_avatar_color)::boolean THEN sqlc.narg(avatar_color)::text ELSE avatar_color END,
    week_start = coalesce(sqlc.narg(week_start)::text, week_start),
    hide_amounts_by_default = coalesce(sqlc.narg(hide_amounts_by_default)::boolean, hide_amounts_by_default),
    updated_at = statement_timestamp()
WHERE id = sqlc.arg(user_id) AND status = 'ACTIVE'
RETURNING email, display_name, preferred_locale, time_zone, reminders_enabled, household_emails, marketing_emails, avatar_icon, avatar_color, week_start, hide_amounts_by_default,
          (email_verified_at IS NOT NULL)::boolean AS email_verified;

-- name: GetRemindersEnabled :one
SELECT reminders_enabled
FROM amuniva.users
WHERE id = $1 AND status = 'ACTIVE';

-- name: LockActiveResetAccountByEmail :one
SELECT id FROM amuniva.users
WHERE email = $1 AND status = 'ACTIVE'
FOR NO KEY UPDATE SKIP LOCKED;

-- name: LockUnverifiedActiveAccountByEmail :one
SELECT id FROM amuniva.users
WHERE email = $1 AND status = 'ACTIVE' AND email_verified_at IS NULL
FOR NO KEY UPDATE SKIP LOCKED;

-- name: LockUnverifiedActiveAccountByID :one
SELECT id FROM amuniva.users
WHERE id = $1 AND status = 'ACTIVE' AND email_verified_at IS NULL
FOR NO KEY UPDATE SKIP LOCKED;

-- name: EmailVerificationWait :one
SELECT greatest(0,ceil(extract(epoch FROM greatest(
    max(created_at) + interval '60 seconds',
    CASE WHEN count(*) >= sqlc.arg(hourly_max)::integer THEN min(created_at) + interval '1 hour' END
) - statement_timestamp())))::integer AS seconds
FROM (
    SELECT created_at FROM amuniva.outbox_events
    WHERE event_type = 'identity.email_verification.requested'
      AND aggregate_type = 'user' AND aggregate_public_id = sqlc.arg(user_id)::uuid
      AND created_at > statement_timestamp() - interval '1 hour'
    ORDER BY created_at DESC LIMIT sqlc.arg(hourly_max)::integer
) recent;

-- name: PasswordResetRequestState :one
SELECT count(*)::integer AS recent_count,
       coalesce(bool_or(created_at > statement_timestamp() - make_interval(secs => sqlc.arg(cooldown_seconds)::integer)), false)::boolean AS cooling_down
FROM amuniva.outbox_events
WHERE event_type = 'identity.password_reset.requested'
  AND aggregate_type = 'user'
  AND aggregate_public_id = sqlc.arg(user_id)
  AND created_at > statement_timestamp() - interval '1 hour';

-- name: IsEmailVerified :one
SELECT (email_verified_at IS NOT NULL)::boolean AS email_verified
FROM amuniva.users WHERE id = $1;

-- name: LockUserForToken :one
SELECT u.id FROM amuniva.user_tokens AS t
JOIN amuniva.users AS u ON u.id = t.user_id
WHERE t.token_hash = $1 AND t.purpose = $2 AND t.consumed_at IS NULL
  AND t.expires_at > statement_timestamp() AND u.status = 'ACTIVE'
  AND (t.delivery_event_id IS NULL OR t.delivery_email_hash = sha256(convert_to(u.email, 'UTF8')))
FOR NO KEY UPDATE OF u;

-- name: VerifyUserEmail :execrows
UPDATE amuniva.users SET email_verified_at = statement_timestamp()
WHERE id = $1 AND status = 'ACTIVE' AND email_verified_at IS NULL;

-- name: ResetPasswordHash :execrows
UPDATE amuniva.user_credentials SET password_hash = $2, updated_at = statement_timestamp()
WHERE user_id = $1;

-- name: GetUserTimeZone :one
SELECT time_zone FROM amuniva.users WHERE id = $1;

-- name: RecordMarketingConsent :exec
INSERT INTO amuniva.marketing_consent_events (user_id, granted, source, text_version)
VALUES ($1, $2, 'profile', 'profile-v1');

-- name: UnsubscribeEmail :exec
WITH changed AS (
    UPDATE amuniva.users AS u
    SET household_emails = CASE WHEN sqlc.arg(category)::text = 'notification' THEN false ELSE household_emails END,
        marketing_emails = CASE WHEN sqlc.arg(category)::text = 'marketing' THEN false ELSE marketing_emails END,
        updated_at = statement_timestamp()
    WHERE u.id = sqlc.arg(user_id) AND status = 'ACTIVE'
      AND ((sqlc.arg(category)::text = 'notification' AND household_emails)
        OR (sqlc.arg(category)::text = 'marketing' AND marketing_emails))
    RETURNING u.id
)
INSERT INTO amuniva.marketing_consent_events (user_id, granted, source, text_version)
SELECT changed.id, false, 'unsubscribe', 'profile-v1' FROM changed WHERE sqlc.arg(category)::text = 'marketing';

-- name: RecordLegalAcceptance :exec
INSERT INTO amuniva.legal_acceptances (user_id, text_version, source)
VALUES ($1, $2, $3)
ON CONFLICT (user_id, text_version) DO NOTHING;
