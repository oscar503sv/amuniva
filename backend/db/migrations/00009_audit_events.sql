-- Down elimina `amuniva.audit_events` y, con ella, todo el historial de auditoría.
-- Es irreversible: úsalo solo en desarrollo y CI. En producción, corrige con una
-- migración hacia adelante y recupera el historial únicamente desde un respaldo
-- verificado en un entorno aislado.
-- +goose Up
SET lock_timeout = '5s';

-- AMU-017. Auditoría de cambios sensibles con actor, recurso y acción tipados.
-- No guarda valores anteriores/nuevos, payloads, IP ni user agent: solo el hecho
-- de que un actor cambió un recurso, la acción y la solicitud que lo originó.
CREATE TABLE amuniva.audit_events (
    id bigint GENERATED ALWAYS AS IDENTITY CONSTRAINT audit_events_pkey PRIMARY KEY,
    occurred_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    -- NULL queda reservado para un actor de sistema (tareas internas futuras).
    actor_user_id uuid
        CONSTRAINT audit_events_actor_user_id_fkey REFERENCES amuniva.users (id) ON DELETE RESTRICT,
    action text NOT NULL,
    resource_type text NOT NULL,
    resource_id uuid NOT NULL,
    space_id uuid
        CONSTRAINT audit_events_space_id_fkey REFERENCES amuniva.spaces (id) ON DELETE RESTRICT,
    request_id text,
    CONSTRAINT audit_events_action_check CHECK (action IN (
        'PROFILE_DISPLAY_NAME_CHANGED', 'PROFILE_LOCALE_CHANGED', 'PROFILE_TIME_ZONE_CHANGED'
    )),
    CONSTRAINT audit_events_resource_type_check CHECK (resource_type IN ('USER')),
    CONSTRAINT audit_events_request_id_check CHECK (
        request_id IS NULL OR request_id ~ '^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$'
    )
);

CREATE INDEX audit_events_actor_user_id_occurred_at_idx
    ON amuniva.audit_events (actor_user_id, occurred_at);
CREATE INDEX audit_events_resource_idx
    ON amuniva.audit_events (resource_type, resource_id, occurred_at);
-- Cubre futuras purgas por retención (AMU-115).
CREATE INDEX audit_events_occurred_at_idx ON amuniva.audit_events (occurred_at);

CREATE TRIGGER audit_events_prevent_mutation BEFORE UPDATE OR DELETE ON amuniva.audit_events
    FOR EACH ROW EXECUTE FUNCTION amuniva.prevent_event_mutation();
-- Los triggers de fila no cubren TRUNCATE: los eventos también lo rechazan.
CREATE TRIGGER audit_events_reject_truncate BEFORE TRUNCATE ON amuniva.audit_events
    FOR EACH STATEMENT EXECUTE FUNCTION amuniva.prevent_event_mutation();
CREATE TRIGGER auth_events_reject_truncate BEFORE TRUNCATE ON amuniva.auth_events
    FOR EACH STATEMENT EXECUTE FUNCTION amuniva.prevent_event_mutation();
CREATE TRIGGER space_membership_events_reject_truncate BEFORE TRUNCATE ON amuniva.space_membership_events
    FOR EACH STATEMENT EXECUTE FUNCTION amuniva.prevent_event_mutation();

REVOKE ALL ON amuniva.audit_events FROM PUBLIC;
-- El runtime no puede fijar id ni occurred_at: el instante lo pone el servidor.
GRANT SELECT ON amuniva.audit_events TO app_runtime;
GRANT INSERT (actor_user_id, action, resource_type, resource_id, space_id, request_id)
    ON amuniva.audit_events TO app_runtime;

-- +goose Down
SET lock_timeout = '5s';

DROP TRIGGER space_membership_events_reject_truncate ON amuniva.space_membership_events;
DROP TRIGGER auth_events_reject_truncate ON amuniva.auth_events;
DROP TRIGGER audit_events_reject_truncate ON amuniva.audit_events;
DROP TABLE amuniva.audit_events;
