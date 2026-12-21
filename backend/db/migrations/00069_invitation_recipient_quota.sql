-- +goose Up
SET LOCAL lock_timeout = '5s';

-- The existing recipient index covers PENDING only. The rolling window
-- includes every outcome, including revoked and replaced invitations.
CREATE INDEX household_invitations_recipient_created_idx
    ON amuniva.household_invitations (email, created_at);

-- +goose Down
SET LOCAL lock_timeout = '5s';
DROP INDEX amuniva.household_invitations_recipient_created_idx;
