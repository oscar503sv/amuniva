-- +goose Up
-- AMU-116: reenvío público de verificación con enfriamiento por cuenta y un
-- único enlace activo. Nota de coordinación: esta rama usa 00020 porque otra
-- rama en paralelo reserva 00019; si esa rama aterriza antes, renumerar antes
-- de integrar para conservar el orden de goose.
SET lock_timeout = '5s';

-- La API solo necesita metadatos del outbox para aplicar el enfriamiento por
-- cuenta antes de encolar. El payload no se concede.
GRANT SELECT (event_type, aggregate_type, aggregate_public_id, created_at)
    ON amuniva.outbox_events TO app_runtime;

CREATE INDEX outbox_events_email_verification_recent_idx
    ON amuniva.outbox_events (aggregate_public_id, created_at)
    WHERE event_type = 'identity.email_verification.requested';

ALTER TABLE amuniva.auth_events DROP CONSTRAINT auth_events_event_type_check;
ALTER TABLE amuniva.auth_events ADD CONSTRAINT auth_events_event_type_check CHECK (event_type IN (
    'LOGIN_SUCCEEDED', 'LOGIN_FAILED', 'LOGOUT', 'PASSWORD_CHANGED', 'SESSION_REVOKED',
    'MFA_ENABLED', 'MFA_DISABLED', 'MFA_FAILED', 'EMAIL_VERIFIED',
    'EMAIL_VERIFICATION_REQUESTED', 'PASSWORD_RESET_REQUESTED',
    'PASSWORD_RESET_COMPLETED', 'REGISTRATION_SUCCEEDED'
));

-- Emitir un token nuevo invalida los anteriores no consumidos del mismo
-- propósito. Los reintentos del mismo evento no ejecutan este UPDATE porque
-- conservan el token ya emitido (issued.id IS NOT NULL).
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION amuniva.issue_user_token(p_event_id uuid, p_user_id uuid, p_purpose text, p_token_hash bytea)
RETURNS TABLE (recipient text, locale text, expires_at timestamptz, should_send boolean)
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    account amuniva.users%ROWTYPE;
    issued amuniva.user_tokens%ROWTYPE;
    requested_type text;
    lifetime interval;
    issued_at timestamptz;
    event_created_at timestamptz;
BEGIN
    CASE p_purpose
        WHEN 'EMAIL_VERIFY' THEN
            requested_type := 'identity.email_verification.requested';
            lifetime := interval '24 hours';
        WHEN 'PASSWORD_RESET' THEN
            requested_type := 'identity.password_reset.requested';
            lifetime := interval '30 minutes';
        ELSE
            RAISE EXCEPTION 'invalid token purpose' USING ERRCODE = '22023';
    END CASE;
    IF octet_length(p_token_hash) IS DISTINCT FROM 32 THEN
        RAISE EXCEPTION 'invalid token hash length' USING ERRCODE = '22023';
    END IF;
    recipient := NULL;
    locale := NULL;
    expires_at := NULL;
    should_send := false;

    SELECT e.created_at INTO event_created_at FROM amuniva.outbox_events AS e
        WHERE e.event_id = p_event_id AND e.event_type = requested_type
          AND e.aggregate_type = 'user' AND e.aggregate_public_id = p_user_id
          AND e.payload = jsonb_build_object('user_id', p_user_id::text)
          AND e.claimed_until > statement_timestamp() AND e.processed_at IS NULL AND e.dead_at IS NULL
          -- A token can be purged after seven days. Never reissue a token for
          -- an event that could already have had its issuance record removed.
          AND e.created_at >= statement_timestamp() - interval '7 days';
    IF NOT FOUND THEN
        RETURN NEXT;
        RETURN;
    END IF;

    -- Serialize issuance and confirmation for an account. The fresh clock
    -- also handles time spent waiting for its lock.
    SELECT u.* INTO account FROM amuniva.users AS u
    WHERE u.id = p_user_id AND u.status = 'ACTIVE'
    FOR NO KEY UPDATE;
    IF NOT FOUND OR (p_purpose = 'EMAIL_VERIFY' AND account.email_verified_at IS NOT NULL) THEN
        RETURN NEXT;
        RETURN;
    END IF;
    SELECT t.* INTO issued FROM amuniva.user_tokens AS t WHERE t.delivery_event_id = p_event_id;
    issued_at := clock_timestamp();
    IF event_created_at < issued_at - interval '7 days' THEN
        RETURN NEXT;
        RETURN;
    END IF;
    IF issued.id IS NOT NULL THEN
        IF issued.user_id <> p_user_id OR issued.purpose <> p_purpose
           OR issued.token_hash <> p_token_hash OR issued.consumed_at IS NOT NULL
           OR issued.delivery_email_hash IS DISTINCT FROM sha256(convert_to(account.email, 'UTF8'))
           OR issued.expires_at <= issued_at THEN
            RETURN NEXT;
            RETURN;
        END IF;
    END IF;

    IF (SELECT count(*) FROM (
        SELECT 1 FROM amuniva.user_tokens AS t
        WHERE t.user_id = p_user_id AND t.purpose = p_purpose
          AND t.created_at >= issued_at - interval '1 hour'
          AND t.delivery_event_id IS DISTINCT FROM p_event_id
        LIMIT 3
    ) AS recent) = 3 THEN
        RETURN NEXT;
        RETURN;
    END IF;

    IF issued.id IS NULL THEN
        UPDATE amuniva.user_tokens AS t
        SET consumed_at = issued_at
        WHERE t.user_id = p_user_id AND t.purpose = p_purpose
          AND t.consumed_at IS NULL AND t.expires_at > issued_at
          AND (t.delivery_event_id IS NULL OR t.delivery_event_id <> p_event_id);
        INSERT INTO amuniva.user_tokens
            (user_id, purpose, token_hash, created_at, expires_at, delivery_event_id, delivery_locale, delivery_email_hash)
        VALUES (p_user_id, p_purpose, p_token_hash, issued_at, issued_at + lifetime, p_event_id, account.preferred_locale, sha256(convert_to(account.email, 'UTF8')))
        RETURNING * INTO issued;
    END IF;
    recipient := account.email;
    locale := issued.delivery_locale;
    expires_at := issued.expires_at;
    should_send := true;
    RETURN NEXT;
END;
$$;
-- +goose StatementEnd

-- +goose Down
-- Reversión segura: retira el índice y los permisos de lectura del outbox,
-- restaura la versión anterior de issue_user_token (sin invalidar enlaces
-- previos) y deja la constraint de auth_events NOT VALID para conservar los
-- eventos nuevos ya registrados. Los enlaces que ya fueron invalidados siguen
-- consumidos (consumed_at es definitivo por AM003); no se restauran.
SET lock_timeout = '5s';

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION amuniva.issue_user_token(p_event_id uuid, p_user_id uuid, p_purpose text, p_token_hash bytea)
RETURNS TABLE (recipient text, locale text, expires_at timestamptz, should_send boolean)
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    account amuniva.users%ROWTYPE;
    issued amuniva.user_tokens%ROWTYPE;
    requested_type text;
    lifetime interval;
    issued_at timestamptz;
    event_created_at timestamptz;
BEGIN
    CASE p_purpose
        WHEN 'EMAIL_VERIFY' THEN
            requested_type := 'identity.email_verification.requested';
            lifetime := interval '24 hours';
        WHEN 'PASSWORD_RESET' THEN
            requested_type := 'identity.password_reset.requested';
            lifetime := interval '30 minutes';
        ELSE
            RAISE EXCEPTION 'invalid token purpose' USING ERRCODE = '22023';
    END CASE;
    IF octet_length(p_token_hash) IS DISTINCT FROM 32 THEN
        RAISE EXCEPTION 'invalid token hash length' USING ERRCODE = '22023';
    END IF;
    recipient := NULL;
    locale := NULL;
    expires_at := NULL;
    should_send := false;

    SELECT e.created_at INTO event_created_at FROM amuniva.outbox_events AS e
        WHERE e.event_id = p_event_id AND e.event_type = requested_type
          AND e.aggregate_type = 'user' AND e.aggregate_public_id = p_user_id
          AND e.payload = jsonb_build_object('user_id', p_user_id::text)
          AND e.claimed_until > statement_timestamp() AND e.processed_at IS NULL AND e.dead_at IS NULL
          -- A token can be purged after seven days. Never reissue a token for
          -- an event that could already have had its issuance record removed.
          AND e.created_at >= statement_timestamp() - interval '7 days';
    IF NOT FOUND THEN
        RETURN NEXT;
        RETURN;
    END IF;

    -- Serialize issuance and confirmation for an account. The fresh clock
    -- also handles time spent waiting for its lock.
    SELECT u.* INTO account FROM amuniva.users AS u
    WHERE u.id = p_user_id AND u.status = 'ACTIVE'
    FOR NO KEY UPDATE;
    IF NOT FOUND OR (p_purpose = 'EMAIL_VERIFY' AND account.email_verified_at IS NOT NULL) THEN
        RETURN NEXT;
        RETURN;
    END IF;
    SELECT t.* INTO issued FROM amuniva.user_tokens AS t WHERE t.delivery_event_id = p_event_id;
    issued_at := clock_timestamp();
    IF event_created_at < issued_at - interval '7 days' THEN
        RETURN NEXT;
        RETURN;
    END IF;
    IF issued.id IS NOT NULL THEN
        IF issued.user_id <> p_user_id OR issued.purpose <> p_purpose
           OR issued.token_hash <> p_token_hash OR issued.consumed_at IS NOT NULL
           OR issued.delivery_email_hash IS DISTINCT FROM sha256(convert_to(account.email, 'UTF8'))
           OR issued.expires_at <= issued_at THEN
            RETURN NEXT;
            RETURN;
        END IF;
    END IF;

    IF (SELECT count(*) FROM (
        SELECT 1 FROM amuniva.user_tokens AS t
        WHERE t.user_id = p_user_id AND t.purpose = p_purpose
          AND t.created_at >= issued_at - interval '1 hour'
          AND t.delivery_event_id IS DISTINCT FROM p_event_id
        LIMIT 3
    ) AS recent) = 3 THEN
        RETURN NEXT;
        RETURN;
    END IF;

    IF issued.id IS NULL THEN
        INSERT INTO amuniva.user_tokens
            (user_id, purpose, token_hash, created_at, expires_at, delivery_event_id, delivery_locale, delivery_email_hash)
        VALUES (p_user_id, p_purpose, p_token_hash, issued_at, issued_at + lifetime, p_event_id, account.preferred_locale, sha256(convert_to(account.email, 'UTF8')))
        RETURNING * INTO issued;
    END IF;
    recipient := account.email;
    locale := issued.delivery_locale;
    expires_at := issued.expires_at;
    should_send := true;
    RETURN NEXT;
END;
$$;
-- +goose StatementEnd

ALTER TABLE amuniva.auth_events DROP CONSTRAINT auth_events_event_type_check;
ALTER TABLE amuniva.auth_events ADD CONSTRAINT auth_events_event_type_check CHECK (event_type IN (
    'LOGIN_SUCCEEDED', 'LOGIN_FAILED', 'LOGOUT', 'PASSWORD_CHANGED', 'SESSION_REVOKED',
    'MFA_ENABLED', 'MFA_DISABLED', 'MFA_FAILED', 'EMAIL_VERIFIED', 'PASSWORD_RESET_REQUESTED',
    'PASSWORD_RESET_COMPLETED', 'REGISTRATION_SUCCEEDED'
)) NOT VALID;

DROP INDEX amuniva.outbox_events_email_verification_recent_idx;
REVOKE SELECT (event_type, aggregate_type, aggregate_public_id, created_at)
    ON amuniva.outbox_events FROM app_runtime;
