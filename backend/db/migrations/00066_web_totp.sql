-- +goose Up
SET LOCAL lock_timeout = '5s';

ALTER TABLE amuniva.mfa_totp_factors ADD COLUMN enrollment_session_id bigint;
CREATE OR REPLACE TRIGGER mfa_totp_factors_prevent_immutable_columns BEFORE UPDATE ON amuniva.mfa_totp_factors
    FOR EACH ROW EXECUTE FUNCTION amuniva.prevent_immutable_columns(
        'id', 'user_id', 'secret_ciphertext', 'key_id', 'created_at', 'enrollment_session_id'
    );
CREATE INDEX mfa_pending_expiry ON amuniva.mfa_totp_factors(created_at)
    WHERE confirmed_at IS NULL AND enrollment_session_id IS NOT NULL;
GRANT DELETE ON amuniva.mfa_totp_factors TO app_runtime;

CREATE TABLE amuniva.mfa_login_challenges (
    user_id uuid PRIMARY KEY REFERENCES amuniva.users(id) ON DELETE CASCADE,
    token_hash bytea NOT NULL UNIQUE CHECK (octet_length(token_hash) = 32),
    attempts integer NOT NULL DEFAULT 0 CHECK (attempts BETWEEN 0 AND 5),
    expires_at timestamptz NOT NULL DEFAULT (clock_timestamp() + interval '5 minutes')
);
CREATE INDEX mfa_challenge_expiry ON amuniva.mfa_login_challenges(expires_at);
GRANT SELECT, INSERT (user_id, token_hash), UPDATE (attempts), DELETE
    ON amuniva.mfa_login_challenges TO app_runtime;

CREATE TRIGGER idempotency_totp_retention BEFORE INSERT ON amuniva.idempotency_records
    FOR EACH ROW WHEN (NEW.operation IN ('identity.totp_setup','identity.totp_confirm','identity.totp_regenerate','identity.totp_disable'))
    EXECUTE FUNCTION amuniva.limit_security_retry_retention();

-- +goose StatementBegin
CREATE FUNCTION amuniva.purge_expired_mfa(batch_size integer) RETURNS bigint
LANGUAGE sql SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
    WITH challenges AS (
        DELETE FROM amuniva.mfa_login_challenges WHERE user_id IN (
            SELECT user_id FROM amuniva.mfa_login_challenges WHERE expires_at <= statement_timestamp()
            ORDER BY expires_at LIMIT least(greatest(batch_size,0),1000) FOR UPDATE SKIP LOCKED
        ) RETURNING 1
    ), pending AS (
        DELETE FROM amuniva.mfa_totp_factors WHERE id IN (
            SELECT id FROM amuniva.mfa_totp_factors
            WHERE confirmed_at IS NULL AND enrollment_session_id IS NOT NULL
              AND created_at <= statement_timestamp() - interval '10 minutes'
            ORDER BY created_at LIMIT least(greatest(batch_size,0),1000) FOR UPDATE SKIP LOCKED
        ) RETURNING 1
    )
    SELECT (SELECT count(*) FROM challenges) + (SELECT count(*) FROM pending)
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION amuniva.purge_expired_mfa(integer) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION amuniva.purge_expired_mfa(integer) TO app_worker;

CREATE TABLE amuniva.mfa_recovery_notices (
    event_id uuid PRIMARY KEY REFERENCES amuniva.outbox_events(event_id) ON DELETE CASCADE,
    remaining integer NOT NULL CHECK (remaining BETWEEN 0 AND 9)
);
GRANT INSERT ON amuniva.mfa_recovery_notices TO app_runtime;

-- +goose StatementBegin
CREATE FUNCTION amuniva.mfa_notice(p_event uuid, p_user uuid, p_type text)
RETURNS TABLE(recipient text, locale text, remaining integer)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
    SELECT u.email, u.preferred_locale, coalesce(n.remaining,0)
    FROM amuniva.outbox_events e
    JOIN amuniva.users u ON u.id = e.aggregate_public_id
    LEFT JOIN amuniva.mfa_recovery_notices n ON n.event_id = e.event_id
    WHERE e.event_id = p_event AND e.aggregate_type = 'user'
      AND e.event_type = p_type AND u.id = p_user AND u.status = 'ACTIVE'
      AND e.payload = jsonb_build_object('user_id', u.id::text)
      AND e.claimed_until > statement_timestamp() AND e.processed_at IS NULL AND e.dead_at IS NULL
      AND (p_type IN ('identity.totp_enabled','identity.totp_disabled','identity.codes_regenerated')
           OR (p_type = 'identity.recovery_used' AND n.remaining IS NOT NULL))
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION amuniva.mfa_notice(uuid,uuid,text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION amuniva.mfa_notice(uuid,uuid,text) TO app_worker;

-- +goose Down
SET LOCAL lock_timeout = '5s';
-- Never revert to a password-only binary while a web factor exists.
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM amuniva.outbox_events WHERE event_type IN
        ('identity.totp_enabled','identity.totp_disabled','identity.codes_regenerated','identity.recovery_used')
        AND processed_at IS NULL) THEN
        RAISE EXCEPTION 'Pending web factor notices';
    END IF;
    IF EXISTS (SELECT 1 FROM amuniva.mfa_totp_factors WHERE enrollment_session_id IS NOT NULL AND confirmed_at IS NOT NULL) THEN
        RAISE EXCEPTION 'Active web factors require forward migration';
    END IF;
END;
$$;
-- +goose StatementEnd
DELETE FROM amuniva.mfa_totp_factors WHERE enrollment_session_id IS NOT NULL;
DROP FUNCTION amuniva.purge_expired_mfa(integer);
DROP TRIGGER idempotency_totp_retention ON amuniva.idempotency_records;
DROP TABLE amuniva.mfa_login_challenges;
REVOKE DELETE ON amuniva.mfa_totp_factors FROM app_runtime;
DROP INDEX amuniva.mfa_pending_expiry;
CREATE OR REPLACE TRIGGER mfa_totp_factors_prevent_immutable_columns BEFORE UPDATE ON amuniva.mfa_totp_factors
    FOR EACH ROW EXECUTE FUNCTION amuniva.prevent_immutable_columns(
        'id', 'user_id', 'secret_ciphertext', 'key_id', 'created_at'
    );
ALTER TABLE amuniva.mfa_totp_factors DROP COLUMN enrollment_session_id;

DROP FUNCTION amuniva.mfa_notice(uuid,uuid,text);
DROP TABLE amuniva.mfa_recovery_notices;
