-- +goose Up
SET LOCAL lock_timeout = '5s';

ALTER TABLE amuniva.mfa_totp_factors ADD COLUMN purpose text NOT NULL DEFAULT 'USER'
    CHECK (purpose IN ('USER','CONSOLE') AND (purpose='USER' OR
        (enrollment_session_id IS NULL AND confirmed_at IS NOT NULL AND last_used_step IS NOT NULL)));
ALTER TABLE amuniva.mfa_recovery_codes ADD COLUMN purpose text NOT NULL DEFAULT 'USER'
    CHECK (purpose IN ('USER','CONSOLE'));
DROP INDEX amuniva.mfa_totp_factors_active_user_id_key;
CREATE UNIQUE INDEX mfa_active_by_purpose ON amuniva.mfa_totp_factors(user_id,purpose)
    WHERE disabled_at IS NULL;
CREATE OR REPLACE TRIGGER mfa_totp_factors_prevent_immutable_columns BEFORE UPDATE ON amuniva.mfa_totp_factors
    FOR EACH ROW EXECUTE FUNCTION amuniva.prevent_immutable_columns(
        'id','user_id','secret_ciphertext','key_id','created_at','enrollment_session_id','purpose'
    );
CREATE OR REPLACE TRIGGER mfa_recovery_codes_prevent_immutable_columns BEFORE UPDATE ON amuniva.mfa_recovery_codes
    FOR EACH ROW EXECUTE FUNCTION amuniva.prevent_immutable_columns(
        'id','user_id','code_hash','created_at','purpose'
    );

CREATE TABLE amuniva.console_roles (
    user_id uuid PRIMARY KEY REFERENCES amuniva.users(id) ON DELETE RESTRICT,
    role text NOT NULL CHECK (role IN ('Owner','Admin','Support','Billing','Viewer'))
);
GRANT SELECT ON amuniva.console_roles TO app_runtime;

-- Pending enrollment is bound to a single password challenge, never an active factor.
CREATE TABLE amuniva.console_challenges (
    user_id uuid PRIMARY KEY REFERENCES amuniva.console_roles(user_id) ON DELETE CASCADE,
    token_hash bytea NOT NULL UNIQUE CHECK (octet_length(token_hash)=32),
    pending_secret bytea CHECK (octet_length(pending_secret)=48),
    attempts integer NOT NULL DEFAULT 0 CHECK (attempts BETWEEN 0 AND 5),
    expires_at timestamptz NOT NULL DEFAULT clock_timestamp()+interval '5 minutes'
);
CREATE INDEX console_challenge_expiry ON amuniva.console_challenges(expires_at);
GRANT SELECT, INSERT(user_id,token_hash,pending_secret), UPDATE(attempts), DELETE
    ON amuniva.console_challenges TO app_runtime;

CREATE TABLE amuniva.console_events (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    occurred_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    actor_id uuid,
    target_id uuid,
    action text NOT NULL CHECK (action IN ('BOOTSTRAP','OWNER_GRANTED','OWNER_REMOVED','LOGIN','ENROLL','RECOVERY','LOGOUT','ASSIGN','REVOKE','DEACTIVATE')),
    role text CHECK (role IN ('Owner','Admin','Support','Billing','Viewer')),
    success boolean NOT NULL,
    CHECK (action NOT IN ('BOOTSTRAP','OWNER_GRANTED','OWNER_REMOVED')
        OR (actor_id IS NULL AND role='Owner' AND success)),
    CHECK (NOT success OR (target_id IS NOT NULL AND (actor_id IS NOT NULL OR action IN ('BOOTSTRAP','OWNER_GRANTED','OWNER_REMOVED')))),
    CHECK ((action IN ('BOOTSTRAP','OWNER_GRANTED','OWNER_REMOVED','ASSIGN','REVOKE','DEACTIVATE')) = (role IS NOT NULL))
);
CREATE INDEX console_event_retention ON amuniva.console_events(occurred_at);
GRANT SELECT, INSERT(actor_id,target_id,action,success) ON amuniva.console_events TO app_runtime;
-- +goose StatementBegin
CREATE FUNCTION amuniva.guard_console_retention() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    IF current_user='amuniva_owner' AND OLD.occurred_at<now()-interval '365 days' THEN RETURN OLD; END IF;
    RAISE EXCEPTION 'Console history is append-only' USING ERRCODE='AM002';
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION amuniva.guard_console_retention() FROM PUBLIC;
CREATE TRIGGER console_event_delete BEFORE DELETE ON amuniva.console_events
    FOR EACH ROW EXECUTE FUNCTION amuniva.guard_console_retention();
CREATE TRIGGER console_event_update BEFORE UPDATE ON amuniva.console_events
    FOR EACH ROW EXECUTE FUNCTION amuniva.prevent_event_mutation();
CREATE TRIGGER console_event_truncate BEFORE TRUNCATE ON amuniva.console_events
    FOR EACH STATEMENT EXECUTE FUNCTION amuniva.prevent_event_mutation();

-- +goose StatementBegin
CREATE FUNCTION amuniva.purge_console_data() RETURNS bigint
LANGUAGE sql SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
    WITH events AS (
        DELETE FROM amuniva.console_events WHERE id IN (
            SELECT id FROM amuniva.console_events WHERE occurred_at < now()-interval '365 days'
            ORDER BY occurred_at LIMIT 1000 FOR UPDATE SKIP LOCKED) RETURNING 1
    ), challenges AS (
        DELETE FROM amuniva.console_challenges WHERE token_hash IN (
            SELECT token_hash FROM amuniva.console_challenges WHERE expires_at <= statement_timestamp()
            ORDER BY expires_at LIMIT 1000 FOR UPDATE SKIP LOCKED) RETURNING 1
    )
    SELECT (SELECT count(*) FROM events)+(SELECT count(*) FROM challenges)
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION amuniva.purge_console_data() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION amuniva.purge_console_data() TO app_worker;

-- Lock all participating users in UUID order before the role advisory lock.
-- Account closure holds the user and may revoke sessions before deactivate_console.
-- Never take the advisory lock and then wait for a closing actor's session.
-- +goose StatementBegin
CREATE FUNCTION amuniva.bootstrap_console(p_email text) RETURNS boolean
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
DECLARE target uuid;
BEGIN
    SELECT id INTO target FROM amuniva.users WHERE email=p_email AND status='ACTIVE'
        AND email_verified_at IS NOT NULL FOR NO KEY UPDATE;
    PERFORM pg_advisory_xact_lock(73085,1);
    IF target IS NULL OR EXISTS (SELECT FROM amuniva.console_roles) THEN RETURN false; END IF;
    INSERT INTO amuniva.console_roles VALUES (target,'Owner');
    INSERT INTO amuniva.console_events(target_id,action,role,success) VALUES (target,'BOOTSTRAP','Owner',true);
    RETURN true;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION amuniva.bootstrap_console(text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION amuniva.bootstrap_console(text) TO app_migrator;

-- +goose StatementBegin
CREATE FUNCTION amuniva.recover_console(p_owner uuid,p_successor uuid) RETURNS boolean
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
DECLARE locked_count integer;
BEGIN
    IF p_owner IS NULL OR p_successor IS NULL OR p_owner=p_successor THEN RETURN false; END IF;
    PERFORM FROM amuniva.users WHERE id IN (p_owner,p_successor) ORDER BY id FOR NO KEY UPDATE;
    GET DIAGNOSTICS locked_count = ROW_COUNT;
    IF locked_count<>2 THEN RETURN false; END IF;
    PERFORM pg_advisory_xact_lock(73085,1);
    IF NOT EXISTS (SELECT FROM amuniva.console_roles WHERE user_id=p_owner AND role='Owner')
        OR EXISTS (SELECT FROM amuniva.console_roles WHERE user_id<>p_owner AND role='Owner')
        OR NOT EXISTS (SELECT FROM amuniva.users WHERE id=p_successor AND status='ACTIVE'
            AND email_verified_at IS NOT NULL) THEN RETURN false; END IF;

    INSERT INTO amuniva.console_roles VALUES (p_successor,'Owner')
        ON CONFLICT (user_id) DO UPDATE SET role='Owner';
    DELETE FROM amuniva.console_roles WHERE user_id=p_owner;
    DELETE FROM amuniva.console_challenges WHERE user_id=p_successor;
    UPDATE amuniva.user_sessions SET revoked_at=clock_timestamp()
        WHERE user_id IN (p_owner,p_successor) AND kind='CONSOLE' AND revoked_at IS NULL;
    INSERT INTO amuniva.console_events(target_id,action,role,success)
        VALUES (p_successor,'OWNER_GRANTED','Owner',true),(p_owner,'OWNER_REMOVED','Owner',true);
    RETURN true;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION amuniva.recover_console(uuid,uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION amuniva.recover_console(uuid,uuid) TO app_migrator;

-- +goose StatementBegin
CREATE FUNCTION amuniva.change_console_role(p_hash bytea,p_email text,p_role text,p_remove uuid) RETURNS text
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
DECLARE target uuid; actor uuid; prior text;
BEGIN
    SELECT user_id INTO actor FROM amuniva.user_sessions WHERE token_hash=p_hash AND kind='CONSOLE';
    IF actor IS NULL THEN RETURN 'forbidden'; END IF;
    target := p_remove;
    IF target IS NULL THEN
        SELECT id INTO target FROM amuniva.users WHERE email=p_email;
    END IF;
    PERFORM FROM amuniva.users WHERE id IN (actor,target) ORDER BY id FOR NO KEY UPDATE;
    PERFORM pg_advisory_xact_lock(73085,1);
    SELECT u.id INTO actor FROM amuniva.user_sessions s
        JOIN amuniva.users u ON u.id=s.user_id AND u.status='ACTIVE'
        JOIN amuniva.console_roles r ON r.user_id=u.id AND r.role='Owner'
        WHERE s.user_id=actor AND s.token_hash=p_hash AND s.kind='CONSOLE' AND s.mfa_verified_at IS NOT NULL
          AND s.revoked_at IS NULL AND least(s.idle_expires_at,s.absolute_expires_at)>clock_timestamp()
        FOR NO KEY UPDATE OF s;
    IF actor IS NULL OR actor=target THEN RETURN 'forbidden'; END IF;
    IF target IS NULL OR (p_remove IS NULL AND NOT EXISTS (
        SELECT FROM amuniva.users WHERE id=target AND email=p_email AND status='ACTIVE'
            AND email_verified_at IS NOT NULL)) THEN RETURN 'missing'; END IF;
    SELECT role INTO prior FROM amuniva.console_roles WHERE user_id=target;
    -- The distinct, currently active actor is an Owner, including on demotion.
    IF p_remove IS NULL THEN
        IF prior=p_role THEN RETURN 'ok'; END IF;
        INSERT INTO amuniva.console_roles VALUES (target,p_role)
            ON CONFLICT (user_id) DO UPDATE SET role=excluded.role;
        INSERT INTO amuniva.console_events(actor_id,target_id,action,role,success)
            VALUES (actor,target,'ASSIGN',p_role,true);
    ELSE
        IF prior IS NULL THEN RETURN 'missing'; END IF;
        DELETE FROM amuniva.console_roles WHERE user_id=target;
        INSERT INTO amuniva.console_events(actor_id,target_id,action,role,success)
            VALUES (actor,target,'REVOKE',prior,true);
    END IF;
    DELETE FROM amuniva.console_challenges WHERE user_id=target;
    UPDATE amuniva.user_sessions SET revoked_at=clock_timestamp()
        WHERE user_id=target AND kind='CONSOLE' AND revoked_at IS NULL;
    RETURN 'ok';
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION amuniva.change_console_role(bytea,text,text,uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION amuniva.change_console_role(bytea,text,text,uuid) TO app_runtime;

-- +goose StatementBegin
CREATE FUNCTION amuniva.deactivate_console() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
DECLARE prior text;
BEGIN
    IF NOT EXISTS (SELECT FROM amuniva.console_roles WHERE user_id=NEW.id) THEN RETURN NEW; END IF;
    PERFORM pg_advisory_xact_lock(73085,1);
    DELETE FROM amuniva.console_roles WHERE user_id=NEW.id RETURNING role INTO prior;
    IF NOT EXISTS (SELECT FROM amuniva.console_roles WHERE role='Owner') THEN
        RAISE EXCEPTION 'Last console owner' USING ERRCODE='AM185';
    END IF;
    UPDATE amuniva.user_sessions SET revoked_at=clock_timestamp()
        WHERE user_id=NEW.id AND kind='CONSOLE' AND revoked_at IS NULL;
    INSERT INTO amuniva.console_events(actor_id,target_id,action,role,success)
        VALUES (NEW.id,NEW.id,'DEACTIVATE',prior,true);
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION amuniva.deactivate_console() FROM PUBLIC;
CREATE TRIGGER deactivate_console AFTER UPDATE OF status ON amuniva.users
    FOR EACH ROW WHEN (OLD.status='ACTIVE' AND NEW.status<>'ACTIVE') EXECUTE FUNCTION amuniva.deactivate_console();

-- +goose Down
SET LOCAL lock_timeout = '5s';
-- +goose StatementBegin
DO $$
BEGIN
    LOCK TABLE amuniva.console_roles,amuniva.console_events,amuniva.mfa_totp_factors,
        amuniva.mfa_recovery_codes IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT FROM amuniva.console_roles) OR EXISTS (SELECT FROM amuniva.console_events)
        OR EXISTS (SELECT FROM amuniva.mfa_totp_factors WHERE purpose='CONSOLE')
        OR EXISTS (SELECT FROM amuniva.mfa_recovery_codes WHERE purpose='CONSOLE') THEN
        RAISE EXCEPTION 'Refusing to discard console history or credentials';
    END IF;
END;
$$;
-- +goose StatementEnd
DROP TRIGGER deactivate_console ON amuniva.users;
DROP FUNCTION amuniva.deactivate_console(), amuniva.change_console_role(bytea,text,text,uuid),
    amuniva.bootstrap_console(text), amuniva.recover_console(uuid,uuid), amuniva.purge_console_data();
DROP TABLE amuniva.console_challenges,amuniva.console_roles,amuniva.console_events;
DROP FUNCTION amuniva.guard_console_retention();
CREATE OR REPLACE TRIGGER mfa_totp_factors_prevent_immutable_columns BEFORE UPDATE ON amuniva.mfa_totp_factors
    FOR EACH ROW EXECUTE FUNCTION amuniva.prevent_immutable_columns(
        'id','user_id','secret_ciphertext','key_id','created_at','enrollment_session_id'
    );
CREATE OR REPLACE TRIGGER mfa_recovery_codes_prevent_immutable_columns BEFORE UPDATE ON amuniva.mfa_recovery_codes
    FOR EACH ROW EXECUTE FUNCTION amuniva.prevent_immutable_columns(
        'id','user_id','code_hash','created_at'
    );
DROP INDEX amuniva.mfa_active_by_purpose;
CREATE UNIQUE INDEX mfa_totp_factors_active_user_id_key ON amuniva.mfa_totp_factors(user_id) WHERE disabled_at IS NULL;
ALTER TABLE amuniva.mfa_recovery_codes DROP COLUMN purpose;
ALTER TABLE amuniva.mfa_totp_factors DROP COLUMN purpose;
