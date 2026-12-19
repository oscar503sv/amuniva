-- +goose Up
ALTER TABLE amuniva.goals
    ADD COLUMN featured boolean NOT NULL DEFAULT false,
    ADD CONSTRAINT goals_featured_active CHECK (NOT featured OR status = 'ACTIVE');

CREATE UNIQUE INDEX goals_one_featured_per_space_idx ON amuniva.goals (space_id) WHERE featured;

GRANT SELECT (featured), UPDATE (featured) ON amuniva.goals TO app_runtime;

-- +goose Down
-- Stop API traffic before rolling back. Only the pin selection is discarded.
DROP INDEX amuniva.goals_one_featured_per_space_idx;
ALTER TABLE amuniva.goals DROP COLUMN featured;
