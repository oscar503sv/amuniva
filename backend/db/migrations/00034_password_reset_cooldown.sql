-- +goose Up
SET lock_timeout = '5s';

CREATE INDEX outbox_events_password_reset_recent_idx
    ON amuniva.outbox_events (aggregate_public_id, created_at)
    WHERE event_type = 'identity.password_reset.requested';

-- +goose Down
SET lock_timeout = '5s';

DROP INDEX amuniva.outbox_events_password_reset_recent_idx;
