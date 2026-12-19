-- +goose Up
SET lock_timeout = '5s';

ALTER TABLE amuniva.budgets
    ADD CONSTRAINT budgets_space_kind_check CHECK (space_kind = 'PERSONAL');

-- +goose Down
SET lock_timeout = '5s';

ALTER TABLE amuniva.budgets
    DROP CONSTRAINT budgets_space_kind_check;
