-- +goose Up
SET lock_timeout = '5s';

ALTER TABLE amuniva.users
    ADD COLUMN display_name text
    CONSTRAINT users_display_name_check CHECK (
        char_length(display_name) BETWEEN 1 AND 60
        AND octet_length(display_name) <= 240
        AND btrim(display_name) = display_name
    );

GRANT UPDATE (display_name) ON amuniva.users TO app_runtime;

-- +goose Down
-- Down destruye los nombres guardados. Usar solo antes de tener datos reales
-- o después de exportar los nombres para su recuperación.
SET lock_timeout = '5s';

REVOKE UPDATE (display_name) ON amuniva.users FROM app_runtime;
ALTER TABLE amuniva.users DROP COLUMN display_name;
