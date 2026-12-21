-- +goose Up
SET LOCAL lock_timeout = '5s';

ALTER TABLE amuniva.console_events
    DROP CONSTRAINT console_events_action_check,
    ADD CONSTRAINT console_events_action_check CHECK (action IN (
        'BOOTSTRAP','OWNER_GRANTED','OWNER_REMOVED','LOGIN','ENROLL','RECOVERY','LOGOUT','ASSIGN','REVOKE','DEACTIVATE',
        'USER_SEARCH','HOUSEHOLD_SEARCH','SUSPEND','REACTIVATE','REVOKE_SESSIONS','RESEND_VERIFICATION',
        'TICKET_CREATE','TICKET_STATUS','TICKET_ASSIGN','TICKET_NOTE'));

CREATE TABLE amuniva.console_tickets (
    id uuid PRIMARY KEY DEFAULT uuidv7(),
    subject text NOT NULL CHECK (char_length(subject) BETWEEN 1 AND 120 AND btrim(subject) <> '' AND subject !~ '[[:cntrl:]@]'),
    priority text NOT NULL DEFAULT 'NORMAL' CHECK (priority IN ('NORMAL','HIGH')),
    status text NOT NULL DEFAULT 'OPEN' CHECK (status IN ('OPEN','PENDING','RESOLVED','CLOSED')),
    user_id uuid REFERENCES amuniva.users(id),
    household_id uuid REFERENCES amuniva.households(space_id),
    assignee_id uuid REFERENCES amuniva.console_roles(user_id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    closed_at timestamptz,
    CHECK ((status='CLOSED') = (closed_at IS NOT NULL))
);
CREATE INDEX console_ticket_status ON amuniva.console_tickets(status,id DESC);
CREATE INDEX console_ticket_staff ON amuniva.console_tickets(assignee_id,id DESC);
CREATE INDEX console_ticket_subject_user ON amuniva.console_tickets(user_id) WHERE user_id IS NOT NULL;
CREATE INDEX console_ticket_home ON amuniva.console_tickets(household_id) WHERE household_id IS NOT NULL;
CREATE INDEX console_ticket_retention ON amuniva.console_tickets(closed_at) WHERE closed_at IS NOT NULL;

-- A single append-only timeline keeps notes and structured changes together.
CREATE TABLE amuniva.console_ticket_history (
    id uuid PRIMARY KEY DEFAULT uuidv7(),
    ticket_id uuid NOT NULL REFERENCES amuniva.console_tickets(id) ON DELETE CASCADE,
    actor_id uuid NOT NULL REFERENCES amuniva.users(id),
    occurred_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    action text NOT NULL CHECK (action IN ('TICKET_CREATE','TICKET_STATUS','TICKET_ASSIGN','TICKET_NOTE')),
    status text CHECK (status IN ('OPEN','PENDING','RESOLVED','CLOSED')),
    assignee_id uuid REFERENCES amuniva.users(id),
    note text CHECK (char_length(note) BETWEEN 1 AND 1000 AND btrim(note) <> '' AND note !~ '[[:cntrl:]@]'),
    CHECK ((action='TICKET_NOTE') = (note IS NOT NULL)),
    CHECK ((action='TICKET_STATUS') = (status IS NOT NULL)),
    CHECK (action='TICKET_ASSIGN' OR assignee_id IS NULL)
);
CREATE INDEX console_ticket_timeline ON amuniva.console_ticket_history(ticket_id,id DESC);
CREATE INDEX console_ticket_author ON amuniva.console_ticket_history(actor_id);
CREATE INDEX console_ticket_assignee ON amuniva.console_ticket_history(assignee_id) WHERE assignee_id IS NOT NULL;
GRANT SELECT(id,subject,priority,status,user_id,household_id,assignee_id,created_at),
    INSERT(subject,priority,user_id,household_id),UPDATE(status,closed_at,assignee_id)
    ON amuniva.console_tickets TO app_runtime;
GRANT SELECT(id,ticket_id,actor_id,occurred_at,action,status,assignee_id,note),
    INSERT(ticket_id,actor_id,action,status,assignee_id,note) ON amuniva.console_ticket_history TO app_runtime;

-- +goose StatementBegin
CREATE FUNCTION amuniva.guard_ticket_delete() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    IF current_user='amuniva_owner' THEN
        IF TG_TABLE_NAME='console_tickets' THEN
            IF OLD.closed_at < now()-interval '365 days' THEN RETURN OLD; END IF;
        ELSIF NOT EXISTS (SELECT FROM amuniva.console_tickets WHERE id=OLD.ticket_id) THEN
            -- Only the cascade from an eligible parent.
            RETURN OLD;
        END IF;
    END IF;
    RAISE EXCEPTION 'Protected support history' USING ERRCODE='AM002';
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION amuniva.guard_ticket_delete() FROM PUBLIC;
CREATE TRIGGER ticket_delete BEFORE DELETE ON amuniva.console_tickets
    FOR EACH ROW EXECUTE FUNCTION amuniva.guard_ticket_delete();
CREATE TRIGGER ticket_history_delete BEFORE DELETE ON amuniva.console_ticket_history
    FOR EACH ROW EXECUTE FUNCTION amuniva.guard_ticket_delete();
CREATE TRIGGER ticket_history_update BEFORE UPDATE ON amuniva.console_ticket_history
    FOR EACH ROW EXECUTE FUNCTION amuniva.prevent_event_mutation();
CREATE TRIGGER ticket_history_truncate BEFORE TRUNCATE ON amuniva.console_ticket_history
    FOR EACH STATEMENT EXECUTE FUNCTION amuniva.prevent_event_mutation();

-- +goose StatementBegin
CREATE FUNCTION amuniva.unlink_ticket_user() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    UPDATE amuniva.console_tickets SET user_id=NULL WHERE user_id=NEW.id;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION amuniva.unlink_ticket_user() FROM PUBLIC;
CREATE TRIGGER unlink_ticket_user AFTER UPDATE OF purged_at ON amuniva.users
    FOR EACH ROW WHEN (OLD.purged_at IS NULL AND NEW.purged_at IS NOT NULL)
    EXECUTE FUNCTION amuniva.unlink_ticket_user();

-- +goose StatementBegin
CREATE FUNCTION amuniva.purge_tickets() RETURNS bigint
LANGUAGE sql SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
    WITH removed AS (
        DELETE FROM amuniva.console_tickets WHERE id IN (
            SELECT id FROM amuniva.console_tickets WHERE closed_at < now()-interval '365 days'
            ORDER BY closed_at LIMIT 100 FOR UPDATE SKIP LOCKED
        ) RETURNING 1
    ) SELECT count(*) FROM removed
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION amuniva.purge_tickets() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION amuniva.purge_tickets() TO app_worker;

CREATE INDEX console_signups ON amuniva.users(created_at);
CREATE INDEX console_closures ON amuniva.users(purged_at) WHERE purged_at IS NOT NULL;
CREATE INDEX console_exports ON amuniva.audit_events(occurred_at) WHERE action='DATA_EXPORTED';
CREATE INDEX console_activity ON amuniva.user_sessions(last_seen_at,user_id) WHERE kind='USER';
CREATE INDEX console_logins ON amuniva.auth_events(occurred_at,user_id) WHERE event_type='LOGIN_SUCCEEDED';

-- No reader rights on delivery payloads, errors or individual retry schedules.
-- +goose StatementBegin
CREATE FUNCTION amuniva.console_health()
RETURNS TABLE(pending bigint, age_seconds bigint, failed bigint, last_failure timestamptz, scheduled bigint, retrying bigint)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
    SELECT o.*,p.scheduled,p.retrying
    FROM (
        SELECT count(*) FILTER (WHERE dead_at IS NULL),
            greatest(0,floor(extract(epoch FROM statement_timestamp() -
                min(created_at) FILTER (WHERE dead_at IS NULL))))::bigint,
            count(*) FILTER (WHERE dead_at IS NOT NULL),max(dead_at)
        FROM amuniva.outbox_events WHERE processed_at IS NULL AND event_type IN (
            'identity.email_change.requested','identity.email_changed','household.membership.notice',
            'identity.welcome','identity.deletion_requested','identity.totp_enabled','identity.totp_disabled',
            'identity.codes_regenerated','identity.recovery_used','identity.password_changed','identity.data_exported',
            'identity.email_verification.requested','identity.password_reset.requested','household.invitation.requested')
    ) o CROSS JOIN (
        SELECT count(*) FILTER (WHERE purge_attempts=0) AS scheduled,
               count(*) FILTER (WHERE purge_attempts>0) AS retrying
        FROM amuniva.users WHERE deletion_scheduled_at IS NOT NULL
    ) p
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION amuniva.console_health() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION amuniva.console_health() TO app_runtime;

-- +goose Down
SET LOCAL lock_timeout = '5s';
-- +goose StatementBegin
DO $$
BEGIN
    LOCK TABLE amuniva.console_tickets,amuniva.console_ticket_history IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT FROM amuniva.console_tickets) THEN
        RAISE EXCEPTION 'Refusing to discard tickets or notes';
    END IF;
END;
$$;
-- +goose StatementEnd
ALTER TABLE amuniva.console_events
    DROP CONSTRAINT console_events_action_check,
    ADD CONSTRAINT console_events_action_check CHECK (action IN (
        'BOOTSTRAP','OWNER_GRANTED','OWNER_REMOVED','LOGIN','ENROLL','RECOVERY','LOGOUT','ASSIGN','REVOKE','DEACTIVATE',
        'USER_SEARCH','HOUSEHOLD_SEARCH','SUSPEND','REACTIVATE','REVOKE_SESSIONS','RESEND_VERIFICATION'));
DROP INDEX amuniva.console_signups,amuniva.console_closures,amuniva.console_exports,amuniva.console_activity,amuniva.console_logins;
DROP TRIGGER unlink_ticket_user ON amuniva.users;
DROP TABLE amuniva.console_ticket_history,amuniva.console_tickets;
DROP FUNCTION amuniva.unlink_ticket_user(),amuniva.guard_ticket_delete(),amuniva.purge_tickets(),amuniva.console_health();
