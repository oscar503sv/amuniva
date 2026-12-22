-- +goose Up
SET LOCAL lock_timeout = '5s';

-- Registration and joining a household are two independent, one-shot actions.
ALTER TABLE amuniva.household_invitations ADD COLUMN registered_at timestamptz
    CHECK (registered_at IS NULL OR (token_hash IS NOT NULL AND registered_at >= created_at AND registered_at < expires_at));
GRANT UPDATE(registered_at) ON amuniva.household_invitations TO app_runtime;
CREATE TRIGGER household_registration_once BEFORE UPDATE OF registered_at ON amuniva.household_invitations
FOR EACH ROW WHEN (OLD.registered_at IS NOT NULL)
EXECUTE FUNCTION amuniva.prevent_finalized_timestamp_mutation();

-- One immutable generation per delivery. Expiry is effective without a sweep.
CREATE TABLE amuniva.beta_invitations (
    id uuid PRIMARY KEY DEFAULT uuidv7(),
    email text NOT NULL CHECK (email=lower(btrim(email)) AND char_length(email)<=254 AND strpos(email,'@')>1),
    locale text NOT NULL CHECK (locale IN ('es','en')),
    token_hash bytea UNIQUE CHECK (octet_length(token_hash)=32),
    created_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    expires_at timestamptz NOT NULL DEFAULT statement_timestamp()+interval '168 hours',
    cancelled_at timestamptz CHECK (cancelled_at>=created_at),
    accepted_at timestamptz,
    accepted_by uuid REFERENCES amuniva.users(id),
    -- A different admission route can beat issuance by the worker.
    accepted_indirectly boolean NOT NULL DEFAULT false CHECK (NOT accepted_indirectly OR accepted_at IS NOT NULL),
    CHECK (expires_at=created_at+interval '168 hours'),
    CHECK ((accepted_by IS NULL)=(accepted_at IS NULL)),
    CHECK (accepted_at IS NULL OR ((token_hash IS NOT NULL OR accepted_indirectly) AND cancelled_at IS NULL
        AND accepted_at>=created_at AND accepted_at<expires_at))
);
CREATE UNIQUE INDEX beta_open ON amuniva.beta_invitations(email) WHERE accepted_at IS NULL AND cancelled_at IS NULL;
CREATE INDEX beta_recipient ON amuniva.beta_invitations(email,created_at DESC);
CREATE INDEX beta_retention ON amuniva.beta_invitations(created_at);
CREATE INDEX beta_registered ON amuniva.beta_invitations(accepted_by) WHERE accepted_by IS NOT NULL;
GRANT SELECT(id,email,locale,token_hash,created_at,expires_at,cancelled_at,accepted_at,accepted_by),
    INSERT(email,locale), UPDATE(cancelled_at,accepted_at,accepted_by,accepted_indirectly) ON amuniva.beta_invitations TO app_runtime;

CREATE TRIGGER beta_terminal BEFORE UPDATE ON amuniva.beta_invitations
FOR EACH ROW WHEN (OLD.accepted_at IS NOT NULL OR OLD.cancelled_at IS NOT NULL)
EXECUTE FUNCTION amuniva.prevent_finalized_timestamp_mutation();
CREATE TRIGGER beta_token_once BEFORE UPDATE OF token_hash ON amuniva.beta_invitations
FOR EACH ROW WHEN (OLD.token_hash IS NOT NULL AND NEW.token_hash IS DISTINCT FROM OLD.token_hash)
EXECUTE FUNCTION amuniva.prevent_finalized_timestamp_mutation();

-- +goose StatementBegin
CREATE FUNCTION amuniva.issue_beta_invitation(p_event uuid,p_id uuid,p_hash bytea)
RETURNS TABLE(recipient text,locale text,expires_at timestamptz)
LANGUAGE sql SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
    UPDATE amuniva.beta_invitations i SET token_hash=p_hash
    WHERE i.id=p_id AND i.cancelled_at IS NULL AND i.accepted_at IS NULL
      AND i.expires_at>clock_timestamp() AND octet_length(p_hash)=32
      AND (i.token_hash IS NULL OR i.token_hash=p_hash)
      AND EXISTS (SELECT FROM amuniva.outbox_events e WHERE e.event_id=p_event
          AND e.event_type='beta.invitation.requested' AND e.aggregate_type='beta_invitation'
          AND e.aggregate_public_id=p_id AND e.payload=jsonb_build_object('invitation_id',p_id::text)
          AND e.claimed_until>clock_timestamp() AND e.processed_at IS NULL AND e.dead_at IS NULL)
    RETURNING i.email,i.locale,i.expires_at
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION amuniva.issue_beta_invitation(uuid,uuid,bytea) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION amuniva.issue_beta_invitation(uuid,uuid,bytea) TO app_worker;

-- +goose StatementBegin
CREATE FUNCTION amuniva.purge_beta_invitations() RETURNS bigint
LANGUAGE sql SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
    WITH removed AS (
        DELETE FROM amuniva.beta_invitations WHERE id IN (
            SELECT id FROM amuniva.beta_invitations WHERE created_at<=statement_timestamp()-interval '720 hours'
            ORDER BY created_at LIMIT 100 FOR UPDATE SKIP LOCKED
        ) RETURNING id
    ) SELECT count(*) FROM removed
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION amuniva.purge_beta_invitations() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION amuniva.purge_beta_invitations() TO app_worker;

-- Do not keep invitations during the grace period, including after an address change.
-- +goose StatementBegin
CREATE FUNCTION amuniva.erase_beta_invitations() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    -- A reassigned address cannot erase another account's acceptance.
    DELETE FROM amuniva.beta_invitations WHERE accepted_by=OLD.id
        OR (accepted_by IS NULL AND email=OLD.email);
    RETURN NEW;
END $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION amuniva.erase_beta_invitations() FROM PUBLIC;
CREATE TRIGGER erase_beta_invitations AFTER UPDATE OF status,purged_at ON amuniva.users
FOR EACH ROW WHEN (NEW.status='CLOSED' AND (OLD.status<>'CLOSED' OR OLD.purged_at IS DISTINCT FROM NEW.purged_at))
EXECUTE FUNCTION amuniva.erase_beta_invitations();

ALTER TABLE amuniva.console_events DROP CONSTRAINT console_events_action_check,
    ADD CONSTRAINT console_beta_actor CHECK (action NOT LIKE 'BETA_%' OR actor_id IS NOT NULL),
    ADD CONSTRAINT console_events_action_check CHECK (action IN (
        'BOOTSTRAP','OWNER_GRANTED','OWNER_REMOVED','LOGIN','ENROLL','RECOVERY','LOGOUT','ASSIGN','REVOKE','DEACTIVATE',
        'USER_SEARCH','HOUSEHOLD_SEARCH','SUSPEND','REACTIVATE','REVOKE_SESSIONS','RESEND_VERIFICATION',
        'TICKET_CREATE','TICKET_STATUS','TICKET_ASSIGN','TICKET_NOTE',
        'USER_PLUS_GRANT','USER_PLUS_REVOKE','HOUSEHOLD_PLUS_GRANT','HOUSEHOLD_PLUS_REVOKE',
        'SELF_USER_PLUS_GRANT','SELF_USER_PLUS_REVOKE','SELF_HOUSEHOLD_PLUS_GRANT','SELF_HOUSEHOLD_PLUS_REVOKE',
        'BETA_LIST','BETA_CREATE','BETA_RESEND','BETA_CANCEL'));
CREATE INDEX beta_actor_quota ON amuniva.console_events(actor_id,occurred_at DESC) WHERE action LIKE 'BETA_%';
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION amuniva.console_health()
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
            'identity.email_verification.requested','identity.password_reset.requested','household.invitation.requested','beta.invitation.requested')
    ) o CROSS JOIN (
        SELECT count(*) FILTER (WHERE purge_attempts=0) AS scheduled,
               count(*) FILTER (WHERE purge_attempts>0) AS retrying
        FROM amuniva.users WHERE deletion_scheduled_at IS NOT NULL
    ) p
$$;
-- +goose StatementEnd

-- +goose Down
SET LOCAL lock_timeout = '5s';
LOCK TABLE amuniva.beta_invitations, amuniva.household_invitations IN ACCESS EXCLUSIVE MODE;
-- +goose StatementBegin
DO $$ BEGIN
    IF EXISTS (SELECT FROM amuniva.beta_invitations) OR
       EXISTS (SELECT FROM amuniva.household_invitations WHERE registered_at IS NOT NULL) OR
       EXISTS (SELECT FROM amuniva.outbox_events WHERE event_type='beta.invitation.requested') THEN
        RAISE EXCEPTION 'beta invitation history exists';
    END IF;
END $$;
-- +goose StatementEnd
DROP TRIGGER erase_beta_invitations ON amuniva.users;
DROP FUNCTION amuniva.erase_beta_invitations(),amuniva.purge_beta_invitations(),amuniva.issue_beta_invitation(uuid,uuid,bytea);
DROP TABLE amuniva.beta_invitations;
DROP TRIGGER household_registration_once ON amuniva.household_invitations;
ALTER TABLE amuniva.household_invitations DROP COLUMN registered_at;
DROP INDEX amuniva.beta_actor_quota;
ALTER TABLE amuniva.console_events DROP CONSTRAINT console_events_action_check,
    DROP CONSTRAINT console_beta_actor,
    ADD CONSTRAINT console_events_action_check CHECK (action IN (
        'BOOTSTRAP','OWNER_GRANTED','OWNER_REMOVED','LOGIN','ENROLL','RECOVERY','LOGOUT','ASSIGN','REVOKE','DEACTIVATE',
        'USER_SEARCH','HOUSEHOLD_SEARCH','SUSPEND','REACTIVATE','REVOKE_SESSIONS','RESEND_VERIFICATION',
        'TICKET_CREATE','TICKET_STATUS','TICKET_ASSIGN','TICKET_NOTE',
        'USER_PLUS_GRANT','USER_PLUS_REVOKE','HOUSEHOLD_PLUS_GRANT','HOUSEHOLD_PLUS_REVOKE',
        'SELF_USER_PLUS_GRANT','SELF_USER_PLUS_REVOKE','SELF_HOUSEHOLD_PLUS_GRANT','SELF_HOUSEHOLD_PLUS_REVOKE'));
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION amuniva.console_health()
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
