-- name: BootstrapConsole :one
SELECT amuniva.bootstrap_console(sqlc.arg(email)::text)::boolean;

-- name: RecoverConsole :one
SELECT amuniva.recover_console(sqlc.arg(owner_id)::uuid,sqlc.arg(successor_id)::uuid)::boolean;

-- name: ChangeConsoleRole :one
SELECT amuniva.change_console_role(sqlc.arg(token_hash)::bytea,sqlc.arg(email)::text,
    sqlc.arg(role)::text,sqlc.narg(remove_id)::uuid)::text;

-- name: LastConsoleOwner :one
SELECT EXISTS (SELECT FROM amuniva.console_roles r WHERE r.user_id=$1 AND role='Owner')
    AND NOT EXISTS (SELECT FROM amuniva.console_roles other WHERE other.user_id<>$1 AND role='Owner') AS last_owner;

-- name: ConsoleMember :one
SELECT EXISTS (SELECT FROM amuniva.console_roles WHERE user_id=$1);

-- name: ConsoleFactor :one
SELECT id,secret_ciphertext,key_id,last_used_step FROM amuniva.mfa_totp_factors
WHERE user_id=$1 AND purpose='CONSOLE' AND disabled_at IS NULL;

-- name: ClearConsoleChallenge :exec
DELETE FROM amuniva.console_challenges WHERE user_id=$1;

-- name: StartConsoleChallenge :exec
INSERT INTO amuniva.console_challenges(user_id,token_hash,pending_secret) VALUES ($1,$2,$3);

-- name: LockConsoleLogin :one
SELECT u.id FROM amuniva.console_challenges c JOIN amuniva.users u ON u.id=c.user_id
WHERE c.token_hash=$1 AND u.status='ACTIVE' AND c.expires_at>clock_timestamp() AND c.attempts<5
FOR NO KEY UPDATE OF u;

-- name: AttemptConsoleChallenge :one
UPDATE amuniva.console_challenges SET attempts=attempts+1
WHERE user_id=$1 AND token_hash=$2 AND attempts<5 AND expires_at>clock_timestamp()
RETURNING pending_secret;

-- name: DeleteConsoleFactor :exec
DELETE FROM amuniva.mfa_totp_factors WHERE user_id=$1 AND purpose='CONSOLE';

-- name: ConfirmConsoleFactor :exec
INSERT INTO amuniva.mfa_totp_factors(user_id,purpose,key_id,secret_ciphertext,confirmed_at,last_used_step)
VALUES ($1,'CONSOLE',$2,$3,clock_timestamp(),$4);

-- name: AcceptConsoleStep :execrows
UPDATE amuniva.mfa_totp_factors SET last_used_step=$3
WHERE user_id=$1 AND id=$2 AND purpose='CONSOLE' AND disabled_at IS NULL AND last_used_step<$3;

-- name: DeleteConsoleCodes :exec
DELETE FROM amuniva.mfa_recovery_codes WHERE user_id=$1 AND purpose='CONSOLE';

-- name: InsertConsoleCode :exec
INSERT INTO amuniva.mfa_recovery_codes(user_id,purpose,code_hash) VALUES ($1,'CONSOLE',$2);

-- name: ConsumeConsoleCode :execrows
UPDATE amuniva.mfa_recovery_codes SET used_at=clock_timestamp()
WHERE user_id=$1 AND purpose='CONSOLE' AND code_hash=$2 AND used_at IS NULL;

-- name: ConsoleEvent :exec
INSERT INTO amuniva.console_events(actor_id,target_id,action,success) VALUES ($1,$1,$2,$3);

-- name: RevokeConsoleSessions :exec
UPDATE amuniva.user_sessions SET revoked_at=clock_timestamp()
WHERE user_id=$1 AND kind='CONSOLE' AND revoked_at IS NULL;

-- name: FindConsoleSession :one
SELECT s.id,s.user_id,r.role,(s.last_seen_at<clock_timestamp()-interval '1 minute')::boolean AS refresh_due
FROM amuniva.user_sessions s
JOIN amuniva.users u ON u.id=s.user_id AND u.status='ACTIVE'
JOIN amuniva.console_roles r ON r.user_id=u.id
WHERE s.token_hash=$1 AND s.kind='CONSOLE' AND s.mfa_verified_at IS NOT NULL AND s.revoked_at IS NULL
  AND s.idle_expires_at>clock_timestamp() AND s.absolute_expires_at>clock_timestamp();

-- name: RefreshConsoleSession :execrows
UPDATE amuniva.user_sessions SET last_seen_at=statement_timestamp(),
    idle_expires_at=least(statement_timestamp()+interval '15 minutes',absolute_expires_at)
WHERE id=$1 AND kind='CONSOLE' AND revoked_at IS NULL AND mfa_verified_at IS NOT NULL
    AND idle_expires_at>clock_timestamp() AND absolute_expires_at>clock_timestamp()
    AND last_seen_at<statement_timestamp()-interval '1 minute';

-- name: ListConsoleRoles :many
SELECT r.user_id,r.role,u.email FROM amuniva.console_roles r JOIN amuniva.users u ON u.id=r.user_id
ORDER BY r.role,r.user_id;

-- name: ListConsoleEvents :many
SELECT occurred_at,actor_id,target_id,action,coalesce(role,'')::text AS role,success,coalesce(reason,'')::text AS reason
FROM amuniva.console_events ORDER BY occurred_at DESC,id DESC LIMIT 100;
