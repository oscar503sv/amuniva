-- name: GetWebFactor :one
SELECT id, secret_ciphertext, key_id, confirmed_at, last_used_step, enrollment_session_id,
       (created_at > clock_timestamp() - interval '10 minutes')::boolean AS fresh
FROM amuniva.mfa_totp_factors
WHERE purpose='USER' AND user_id = $1 AND disabled_at IS NULL AND enrollment_session_id IS NOT NULL;

-- name: InsertWebFactor :exec
INSERT INTO amuniva.mfa_totp_factors(user_id, secret_ciphertext, key_id, enrollment_session_id)
VALUES ($1,$2,$3,$4);

-- name: DeleteWebFactor :exec
DELETE FROM amuniva.mfa_totp_factors WHERE purpose='USER' AND user_id = $1 AND enrollment_session_id IS NOT NULL;

-- name: AcceptWebFactor :execrows
UPDATE amuniva.mfa_totp_factors
SET last_used_step = $3, confirmed_at = coalesce(confirmed_at, clock_timestamp())
WHERE purpose='USER' AND user_id = $1 AND id = $2 AND disabled_at IS NULL
  AND (last_used_step IS NULL OR last_used_step < $3)
  AND (confirmed_at IS NOT NULL OR created_at > clock_timestamp() - interval '10 minutes');

-- name: CountRecoveryCodes :one
SELECT count(*)::integer FROM amuniva.mfa_recovery_codes WHERE purpose='USER' AND user_id = $1 AND used_at IS NULL;

-- name: InsertRecoveryCode :exec
INSERT INTO amuniva.mfa_recovery_codes(user_id,code_hash) VALUES ($1,$2);

-- name: DeleteRecoveryCodes :exec
DELETE FROM amuniva.mfa_recovery_codes WHERE purpose='USER' AND user_id = $1;

-- name: ConsumeRecoveryCode :execrows
UPDATE amuniva.mfa_recovery_codes SET used_at = clock_timestamp()
WHERE purpose='USER' AND user_id = $1 AND code_hash = $2 AND used_at IS NULL;

-- name: DeleteLoginChallenge :exec
DELETE FROM amuniva.mfa_login_challenges WHERE user_id = $1;

-- name: InsertLoginChallenge :exec
INSERT INTO amuniva.mfa_login_challenges(user_id, token_hash) VALUES ($1,$2);

-- name: AttemptLoginChallenge :execrows
UPDATE amuniva.mfa_login_challenges SET attempts = attempts + 1
WHERE user_id = $1 AND token_hash = $2 AND attempts < 5 AND expires_at > clock_timestamp();

-- name: PurgeExpiredMFA :one
SELECT amuniva.purge_expired_mfa(sqlc.arg(batch_size)::integer)::bigint;

-- name: EnqueueRecoveryNotice :exec
WITH notice AS (
    INSERT INTO amuniva.outbox_events(event_type,aggregate_type,aggregate_public_id,payload)
    VALUES ('identity.recovery_used','user',sqlc.arg(user_id)::uuid,jsonb_build_object('user_id',sqlc.arg(user_id)::uuid::text))
    RETURNING event_id
)
INSERT INTO amuniva.mfa_recovery_notices(event_id,remaining)
SELECT event_id, (SELECT count(*)::integer FROM amuniva.mfa_recovery_codes
                  WHERE purpose='USER' AND user_id=sqlc.arg(user_id) AND used_at IS NULL) FROM notice;

-- name: FactorNotice :one
SELECT recipient::text,locale::text,remaining::integer
FROM amuniva.mfa_notice(sqlc.arg(event_id)::uuid,sqlc.arg(user_id)::uuid,sqlc.arg(event_type)::text);

-- Find the user by proof of the first step before taking the account lock.
-- AttemptLoginChallenge rechecks the hash under that lock after any wait.
-- name: LockChallengeAccount :one
SELECT u.id FROM amuniva.mfa_login_challenges c
JOIN amuniva.users u ON u.id=c.user_id
WHERE c.token_hash=$1 AND u.email=$2 AND u.status='ACTIVE'
  AND c.expires_at>clock_timestamp() AND c.attempts<5
FOR NO KEY UPDATE OF u;

-- name: CancelPendingFactor :exec
DELETE FROM amuniva.mfa_totp_factors
WHERE purpose='USER' AND user_id=$1 AND confirmed_at IS NULL AND enrollment_session_id IS NOT NULL;
