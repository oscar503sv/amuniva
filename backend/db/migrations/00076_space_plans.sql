-- +goose Up
SET LOCAL lock_timeout = '5s';

-- Reasons live only in the corresponding administrative events (365 days).
CREATE TABLE amuniva.plan_grants (
    id uuid PRIMARY KEY DEFAULT uuidv7(),
    space_id uuid NOT NULL REFERENCES amuniva.spaces(id) ON DELETE CASCADE,
    origin text NOT NULL DEFAULT 'MANUAL' CHECK (origin='MANUAL'),
    plan text NOT NULL DEFAULT 'PLUS' CHECK (plan='PLUS'),
    version integer NOT NULL CHECK (version=1),
    granted_by uuid NOT NULL REFERENCES amuniva.users(id),
    starts_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    expires_at timestamptz CHECK (expires_at > starts_at AND
        expires_at AT TIME ZONE 'UTC' <= (starts_at AT TIME ZONE 'UTC') + interval '10 years'),
    revoked_at timestamptz CHECK (revoked_at >= starts_at AND (expires_at IS NULL OR revoked_at < expires_at)),
    revoked_by uuid REFERENCES amuniva.users(id),
    expired boolean NOT NULL DEFAULT false,
    CHECK ((revoked_at IS NULL) = (revoked_by IS NULL)),
    CHECK (NOT expired OR (expires_at IS NOT NULL AND revoked_at IS NULL))
);

-- A dated grant holds the unique slot until the next grant retires it.
-- Reads always use the actual deadline, independently of this bookkeeping.
CREATE UNIQUE INDEX plan_grants_current ON amuniva.plan_grants(space_id)
    WHERE revoked_at IS NULL AND NOT expired;
CREATE INDEX plan_grants_history ON amuniva.plan_grants(space_id, starts_at);
CREATE INDEX plan_grants_granted_by ON amuniva.plan_grants(granted_by);
CREATE INDEX plan_grants_revoked_by ON amuniva.plan_grants(revoked_by);
GRANT SELECT(id,space_id,origin,plan,version,starts_at,expires_at,revoked_at,expired),
    INSERT(space_id,version,granted_by,expires_at), UPDATE(expired,revoked_at,revoked_by)
    ON amuniva.plan_grants TO app_runtime;

-- +goose StatementBegin
CREATE FUNCTION amuniva.guard_plan_grant() RETURNS trigger LANGUAGE plpgsql
SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    IF OLD.expired OR OLD.revoked_at IS NOT NULL OR
       (NEW.expired AND OLD.expires_at > statement_timestamp()) OR
       (NOT NEW.expired AND NEW.revoked_at IS DISTINCT FROM statement_timestamp()) THEN
        RAISE EXCEPTION 'invalid grant transition' USING ERRCODE='AM002';
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION amuniva.guard_plan_grant() FROM PUBLIC;
CREATE TRIGGER plan_grant_transition BEFORE UPDATE ON amuniva.plan_grants
FOR EACH ROW EXECUTE FUNCTION amuniva.guard_plan_grant();

-- Single projection for enforcement, directory, dashboard and export.
CREATE VIEW amuniva.space_plans AS
SELECT s.id AS space_id, coalesce(g.plan,'FREE') AS plan, coalesce(g.version,1) AS version,
       g.id AS manual_grant_id, g.expires_at AS manual_expires_at
FROM amuniva.spaces s LEFT JOIN amuniva.plan_grants g
  ON g.space_id=s.id AND g.revoked_at IS NULL AND NOT g.expired
 AND g.starts_at<=statement_timestamp() AND (g.expires_at IS NULL OR g.expires_at>statement_timestamp());
GRANT SELECT ON amuniva.space_plans TO app_runtime;

ALTER TABLE amuniva.console_events
    DROP CONSTRAINT console_events_action_check, DROP CONSTRAINT console_events_reason,
    ADD CONSTRAINT console_events_action_check CHECK (action IN (
        'BOOTSTRAP','OWNER_GRANTED','OWNER_REMOVED','LOGIN','ENROLL','RECOVERY','LOGOUT','ASSIGN','REVOKE','DEACTIVATE',
        'USER_SEARCH','HOUSEHOLD_SEARCH','SUSPEND','REACTIVATE','REVOKE_SESSIONS','RESEND_VERIFICATION',
        'TICKET_CREATE','TICKET_STATUS','TICKET_ASSIGN','TICKET_NOTE',
        'USER_PLUS_GRANT','USER_PLUS_REVOKE','HOUSEHOLD_PLUS_GRANT','HOUSEHOLD_PLUS_REVOKE',
        'SELF_USER_PLUS_GRANT','SELF_USER_PLUS_REVOKE','SELF_HOUSEHOLD_PLUS_GRANT','SELF_HOUSEHOLD_PLUS_REVOKE')),
    ADD CONSTRAINT console_events_plan_actor CHECK (action NOT LIKE '%PLUS%' OR actor_id IS NOT NULL),
    ADD CONSTRAINT console_events_reason CHECK (
        (reason IS NOT NULL) = (success AND (action IN ('SUSPEND','REACTIVATE') OR action LIKE '%PLUS%'))
        AND (reason IS NULL OR (char_length(btrim(reason)) BETWEEN 3 AND 120 AND reason !~ '[[:cntrl:]@]')));

-- +goose Down
SET LOCAL lock_timeout = '5s';
LOCK TABLE amuniva.plan_grants IN ACCESS EXCLUSIVE MODE;
-- +goose StatementBegin
DO $$ BEGIN
    IF EXISTS (SELECT FROM amuniva.plan_grants) THEN
        RAISE EXCEPTION 'plan grant history exists';
    END IF;
END $$;
-- +goose StatementEnd
ALTER TABLE amuniva.console_events
    DROP CONSTRAINT console_events_action_check, DROP CONSTRAINT console_events_reason,
    DROP CONSTRAINT console_events_plan_actor,
    ADD CONSTRAINT console_events_action_check CHECK (action IN (
        'BOOTSTRAP','OWNER_GRANTED','OWNER_REMOVED','LOGIN','ENROLL','RECOVERY','LOGOUT','ASSIGN','REVOKE','DEACTIVATE',
        'USER_SEARCH','HOUSEHOLD_SEARCH','SUSPEND','REACTIVATE','REVOKE_SESSIONS','RESEND_VERIFICATION',
        'TICKET_CREATE','TICKET_STATUS','TICKET_ASSIGN','TICKET_NOTE')),
    ADD CONSTRAINT console_events_reason CHECK (
        (reason IS NOT NULL) = (success AND action IN ('SUSPEND','REACTIVATE'))
        AND (reason IS NULL OR (char_length(btrim(reason)) BETWEEN 3 AND 120 AND reason !~ '[[:cntrl:]@]')));
DROP VIEW amuniva.space_plans;
DROP TABLE amuniva.plan_grants;
DROP FUNCTION amuniva.guard_plan_grant();
