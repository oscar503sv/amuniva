-- +goose Up
SET LOCAL lock_timeout = '5s';

-- Credentials survive resets and the grace period. Only purge_due_account
-- deletes them, atomically removing the evidence even on a worker retry.
CREATE TABLE amuniva.legal_acceptances (
    user_id uuid NOT NULL REFERENCES amuniva.user_credentials(user_id) ON DELETE CASCADE,
    text_version text NOT NULL CHECK (text_version ~ '^[0-9]{4}-[0-9]{2}-[0-9]{2}$'),
    recorded_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    source text NOT NULL CHECK (source IN ('registration', 'renewal')),
    PRIMARY KEY (user_id, text_version)
);
GRANT SELECT, INSERT (user_id, text_version, source) ON amuniva.legal_acceptances TO app_runtime;

-- +goose Down
SET LOCAL lock_timeout = '5s';
-- +goose StatementBegin
DO $$
BEGIN
    LOCK TABLE amuniva.legal_acceptances IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT FROM amuniva.legal_acceptances) THEN
        RAISE EXCEPTION 'refusing to discard legal acceptance history';
    END IF;
END;
$$;
-- +goose StatementEnd
DROP TABLE amuniva.legal_acceptances;
