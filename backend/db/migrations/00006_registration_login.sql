-- +goose Up
SET lock_timeout = '5s';

CREATE TABLE amuniva.auth_login_throttles (
    user_id uuid CONSTRAINT auth_login_throttles_pkey PRIMARY KEY
        CONSTRAINT auth_login_throttles_user_id_fkey REFERENCES amuniva.users (id) ON DELETE CASCADE,
    failed_attempts integer NOT NULL,
    lock_level integer NOT NULL,
    locked_until timestamptz,
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT auth_login_throttles_failed_attempts_check CHECK (failed_attempts BETWEEN 0 AND 4),
    CONSTRAINT auth_login_throttles_lock_level_check CHECK (lock_level BETWEEN 0 AND 4),
    CONSTRAINT auth_login_throttles_locked_until_check CHECK ((lock_level = 0) = (locked_until IS NULL))
);

GRANT SELECT, INSERT (user_id, failed_attempts, lock_level, locked_until),
    UPDATE (failed_attempts, lock_level, locked_until, updated_at)
    ON amuniva.auth_login_throttles TO app_runtime;

ALTER TABLE amuniva.auth_events DROP CONSTRAINT auth_events_event_type_check;
ALTER TABLE amuniva.auth_events ADD CONSTRAINT auth_events_event_type_check CHECK (event_type IN (
    'LOGIN_SUCCEEDED', 'LOGIN_FAILED', 'LOGOUT', 'PASSWORD_CHANGED', 'SESSION_REVOKED',
    'MFA_ENABLED', 'MFA_DISABLED', 'MFA_FAILED', 'EMAIL_VERIFIED', 'PASSWORD_RESET_REQUESTED',
    'PASSWORD_RESET_COMPLETED', 'REGISTRATION_SUCCEEDED'
));

-- +goose Down
SET lock_timeout = '5s';

-- Existing registration audit rows remain append-only. The legacy check
-- applies to new rows and can be fully validated after reapplying Up.
ALTER TABLE amuniva.auth_events DROP CONSTRAINT auth_events_event_type_check;
ALTER TABLE amuniva.auth_events ADD CONSTRAINT auth_events_event_type_check CHECK (event_type IN (
    'LOGIN_SUCCEEDED', 'LOGIN_FAILED', 'LOGOUT', 'PASSWORD_CHANGED', 'SESSION_REVOKED',
    'MFA_ENABLED', 'MFA_DISABLED', 'MFA_FAILED', 'EMAIL_VERIFIED', 'PASSWORD_RESET_REQUESTED',
    'PASSWORD_RESET_COMPLETED'
)) NOT VALID;

DROP TABLE amuniva.auth_login_throttles;
