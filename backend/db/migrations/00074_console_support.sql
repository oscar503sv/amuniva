-- +goose Up
SET LOCAL lock_timeout = '5s';

GRANT SELECT (deletion_scheduled_at, purged_at) ON amuniva.users TO app_runtime;
ALTER TABLE amuniva.console_events
    DROP CONSTRAINT console_events_action_check,
    ADD COLUMN reason text,
    ADD CONSTRAINT console_events_action_check CHECK (action IN (
        'BOOTSTRAP','OWNER_GRANTED','OWNER_REMOVED','LOGIN','ENROLL','RECOVERY','LOGOUT','ASSIGN','REVOKE','DEACTIVATE',
        'USER_SEARCH','HOUSEHOLD_SEARCH','SUSPEND','REACTIVATE','REVOKE_SESSIONS','RESEND_VERIFICATION')),
    ADD CONSTRAINT console_events_support_actor CHECK (
        action NOT IN ('USER_SEARCH','HOUSEHOLD_SEARCH','SUSPEND','REACTIVATE','REVOKE_SESSIONS','RESEND_VERIFICATION')
        OR actor_id IS NOT NULL),
    ADD CONSTRAINT console_events_reason CHECK (
        (reason IS NOT NULL) = (success AND action IN ('SUSPEND','REACTIVATE'))
        AND (reason IS NULL OR (char_length(btrim(reason)) BETWEEN 3 AND 120 AND reason !~ '[[:cntrl:]@]')));
GRANT INSERT (reason) ON amuniva.console_events TO app_runtime;
CREATE INDEX console_search_actor ON amuniva.console_events(actor_id, occurred_at DESC)
    WHERE action IN ('USER_SEARCH','HOUSEHOLD_SEARCH');

-- +goose Down
SET LOCAL lock_timeout = '5s';
-- Restore the old constraint first. Any support event aborts rollback without losing history.
ALTER TABLE amuniva.console_events
    DROP CONSTRAINT console_events_action_check,
    ADD CONSTRAINT console_events_action_check CHECK (action IN (
        'BOOTSTRAP','OWNER_GRANTED','OWNER_REMOVED','LOGIN','ENROLL','RECOVERY','LOGOUT','ASSIGN','REVOKE','DEACTIVATE')),
    DROP CONSTRAINT console_events_support_actor,
    DROP CONSTRAINT console_events_reason;
ALTER TABLE amuniva.console_events DROP COLUMN reason;
DROP INDEX amuniva.console_search_actor;
REVOKE SELECT (deletion_scheduled_at, purged_at) ON amuniva.users FROM app_runtime;
