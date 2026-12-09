-- +goose Up
SET lock_timeout = '5s';

-- Junto al índice de idle_expires_at, cubre las dos ramas del filtro de purga.
CREATE INDEX user_sessions_revoked_at_idx ON amuniva.user_sessions (revoked_at)
    WHERE revoked_at IS NOT NULL;

-- Las métricas solo consultan eventos pendientes o muertos.
CREATE INDEX outbox_events_unprocessed_created_idx ON amuniva.outbox_events (created_at)
    INCLUDE (dead_at) WHERE processed_at IS NULL;

-- +goose StatementBegin
CREATE FUNCTION amuniva.outbox_stats()
RETURNS TABLE (pending_count bigint, oldest_pending_age_seconds bigint, dead_count bigint)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
    SELECT count(*) FILTER (WHERE e.dead_at IS NULL),
        coalesce(greatest(0, floor(extract(epoch FROM statement_timestamp() -
            min(e.created_at) FILTER (WHERE e.dead_at IS NULL))))::bigint, 0),
        count(*) FILTER (WHERE e.dead_at IS NOT NULL)
    FROM amuniva.outbox_events AS e
    WHERE e.processed_at IS NULL;
$$;

CREATE FUNCTION amuniva.purge_expired_sessions(p_batch integer) RETURNS bigint
LANGUAGE sql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
    WITH expired AS (
        SELECT s.id FROM amuniva.user_sessions AS s
        -- absolute_expires_at >= idle_expires_at por constraint.
        WHERE s.idle_expires_at < statement_timestamp() - interval '7 days'
            OR s.revoked_at < statement_timestamp() - interval '7 days'
        ORDER BY s.idle_expires_at, s.id
        LIMIT least(greatest(p_batch, 0), 10000)
        FOR UPDATE SKIP LOCKED
    ), removed AS (
        DELETE FROM amuniva.user_sessions AS s USING expired
        WHERE s.id = expired.id RETURNING 1
    )
    SELECT count(*) FROM removed;
$$;
-- +goose StatementEnd

REVOKE ALL ON FUNCTION amuniva.outbox_stats(), amuniva.purge_expired_sessions(integer) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION amuniva.outbox_stats(), amuniva.purge_expired_sessions(integer) TO app_worker;

-- +goose Down
-- Retira las funciones. Las sesiones y eventos ya purgados no se restauran.
SET lock_timeout = '5s';
DROP FUNCTION amuniva.purge_expired_sessions(integer);
DROP FUNCTION amuniva.outbox_stats();
DROP INDEX amuniva.user_sessions_revoked_at_idx;
DROP INDEX amuniva.outbox_events_unprocessed_created_idx;
