-- +goose Up
SET LOCAL lock_timeout = '5s';

ALTER TABLE amuniva.user_sessions
    ADD COLUMN public_id uuid NOT NULL DEFAULT uuidv7() UNIQUE,
    ADD COLUMN browser text NOT NULL DEFAULT 'Other'
        CHECK (browser IN ('Chrome', 'Safari', 'Firefox', 'Edge', 'Opera', 'Other'));

-- Only identifiers travel in outbox payloads. Delivery data is removed with
-- its event. The worker gets access exclusively through claimed-event functions.
GRANT SELECT (event_id) ON amuniva.outbox_events TO app_runtime;
CREATE TABLE amuniva.email_changes (
    event_id uuid PRIMARY KEY REFERENCES amuniva.outbox_events(event_id) ON DELETE CASCADE,
    user_id uuid NOT NULL REFERENCES amuniva.users(id) ON DELETE CASCADE,
    new_email text NOT NULL CHECK (new_email = lower(btrim(new_email)) AND char_length(new_email) <= 254),
    token_hash bytea UNIQUE CHECK (octet_length(token_hash) = 32),
    expires_at timestamptz NOT NULL DEFAULT (statement_timestamp() + interval '30 minutes')
);
CREATE UNIQUE INDEX email_changes_user_idx ON amuniva.email_changes(user_id);
GRANT SELECT, DELETE, INSERT (event_id, user_id, new_email) ON amuniva.email_changes TO app_runtime;

CREATE TABLE amuniva.email_change_notices (
    event_id uuid PRIMARY KEY REFERENCES amuniva.outbox_events(event_id) ON DELETE CASCADE,
    recipient text NOT NULL,
    masked_email text NOT NULL,
    locale text NOT NULL CHECK (locale IN ('es', 'en'))
);
GRANT INSERT ON amuniva.email_change_notices TO app_runtime;

-- +goose StatementBegin
CREATE FUNCTION amuniva.issue_email_change(p_event uuid, p_user uuid, p_hash bytea)
RETURNS TABLE(recipient text, locale text, expires_at timestamptz)
LANGUAGE sql SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
    UPDATE amuniva.email_changes c SET token_hash = p_hash
    FROM amuniva.outbox_events e, amuniva.users u
    WHERE c.event_id = p_event AND c.user_id = p_user AND c.expires_at > clock_timestamp()
      AND u.id = p_user AND u.status = 'ACTIVE'
      AND e.event_id = p_event AND e.event_type = 'identity.email_change.requested'
      AND e.aggregate_type = 'user' AND e.aggregate_public_id = p_user
      AND e.payload = jsonb_build_object('user_id', p_user::text)
      AND e.claimed_until > statement_timestamp() AND e.processed_at IS NULL AND e.dead_at IS NULL
      AND octet_length(p_hash) = 32 AND (c.token_hash IS NULL OR c.token_hash = p_hash)
      AND NOT EXISTS (SELECT 1 FROM amuniva.users x WHERE x.email = c.new_email)
    RETURNING c.new_email, u.preferred_locale, c.expires_at
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION amuniva.email_change_notice(p_event uuid, p_user uuid)
RETURNS TABLE(recipient text, locale text, masked_email text)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
    SELECT n.recipient, n.locale, n.masked_email
    FROM amuniva.outbox_events e JOIN amuniva.email_change_notices n ON n.event_id = e.event_id
    WHERE e.event_id = p_event AND e.event_type = 'identity.email_changed'
      AND e.aggregate_type = 'user' AND e.aggregate_public_id = p_user
      AND e.payload = jsonb_build_object('user_id', p_user::text)
      AND e.claimed_until > statement_timestamp() AND e.processed_at IS NULL AND e.dead_at IS NULL
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION amuniva.issue_email_change(uuid, uuid, bytea), amuniva.email_change_notice(uuid, uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION amuniva.issue_email_change(uuid, uuid, bytea), amuniva.email_change_notice(uuid, uuid) TO app_worker;

-- +goose Down
-- Only for isolated environments before use. Never lose a pending delivery.
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM amuniva.outbox_events WHERE event_type IN
        ('identity.email_change.requested', 'identity.email_changed') AND processed_at IS NULL) THEN
        RAISE EXCEPTION 'pending account security events';
    END IF;
    IF EXISTS (SELECT 1 FROM amuniva.email_changes WHERE expires_at > statement_timestamp()) THEN
        RAISE EXCEPTION 'unexpired email change';
    END IF;
END;
$$;
-- +goose StatementEnd
DROP FUNCTION amuniva.issue_email_change(uuid, uuid, bytea), amuniva.email_change_notice(uuid, uuid);
DROP TABLE amuniva.email_changes, amuniva.email_change_notices;
REVOKE SELECT (event_id) ON amuniva.outbox_events FROM app_runtime;
ALTER TABLE amuniva.user_sessions DROP COLUMN browser, DROP COLUMN public_id;
