-- +goose Up
SET lock_timeout = '5s';

-- Keep issuance metadata with the token so a preference update cannot change
-- the message on retry. Existing tokens have no outbox association.
ALTER TABLE amuniva.user_tokens
    ADD COLUMN IF NOT EXISTS delivery_event_id uuid,
    ADD COLUMN IF NOT EXISTS delivery_locale text,
    ADD COLUMN IF NOT EXISTS delivery_email_hash bytea;

CREATE UNIQUE INDEX user_tokens_delivery_event_idx ON amuniva.user_tokens (delivery_event_id)
    WHERE delivery_event_id IS NOT NULL;
CREATE INDEX user_tokens_recent_by_purpose_idx ON amuniva.user_tokens (user_id, purpose, created_at);
CREATE INDEX user_tokens_consumed_at_idx ON amuniva.user_tokens (consumed_at) WHERE consumed_at IS NOT NULL;

-- +goose StatementBegin
CREATE FUNCTION amuniva.issue_user_token(p_event_id uuid, p_user_id uuid, p_purpose text, p_token_hash bytea)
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

-- +goose StatementBegin
CREATE FUNCTION amuniva.purge_expired_user_tokens(p_batch integer) RETURNS bigint
LANGUAGE sql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
    WITH stale AS (
        SELECT t.id FROM amuniva.user_tokens AS t
        WHERE t.expires_at < statement_timestamp() - interval '7 days'
           OR t.consumed_at < statement_timestamp() - interval '7 days'
        ORDER BY t.expires_at, t.id
        LIMIT least(greatest(p_batch, 0), 10000)
        FOR UPDATE SKIP LOCKED
    ), removed AS (
        DELETE FROM amuniva.user_tokens AS t USING stale
        WHERE t.id = stale.id RETURNING 1
    )
    SELECT count(*) FROM removed;
$$;
-- +goose StatementEnd

REVOKE ALL ON FUNCTION amuniva.issue_user_token(uuid, uuid, text, bytea), amuniva.purge_expired_user_tokens(integer) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION amuniva.issue_user_token(uuid, uuid, text, bytea), amuniva.purge_expired_user_tokens(integer) TO app_worker;

-- +goose Down
-- Retira funciones e índices. Conserva tokens y metadatos para que una nueva
-- aplicación de la migración mantenga la idempotencia de los reintentos.
SET lock_timeout = '5s';
DROP FUNCTION amuniva.purge_expired_user_tokens(integer);
DROP FUNCTION amuniva.issue_user_token(uuid, uuid, text, bytea);
DROP INDEX amuniva.user_tokens_consumed_at_idx;
DROP INDEX amuniva.user_tokens_recent_by_purpose_idx;
DROP INDEX amuniva.user_tokens_delivery_event_idx;
