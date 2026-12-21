-- +goose Up
SET lock_timeout = '5s';

-- Only the claimed event authorizes the worker to resolve this recipient.
-- +goose StatementBegin
CREATE FUNCTION amuniva.account_email(p_event uuid, p_user uuid, p_type text)
RETURNS TABLE(recipient text, locale text)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
    SELECT u.email, u.preferred_locale
    FROM amuniva.outbox_events e
    JOIN amuniva.users u ON u.id = e.aggregate_public_id
    WHERE e.event_id = p_event AND e.aggregate_type = 'user'
      AND e.event_type = p_type AND u.id = p_user AND u.status = 'ACTIVE'
      AND e.payload = jsonb_build_object('user_id', u.id::text)
      AND e.claimed_until > statement_timestamp() AND e.processed_at IS NULL AND e.dead_at IS NULL
      AND (p_type = 'identity.password_changed'
           OR (p_type = 'identity.welcome' AND u.email_verified_at IS NOT NULL))
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION amuniva.account_email(uuid, uuid, text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION amuniva.account_email(uuid, uuid, text) TO app_worker;

-- +goose Down
DROP FUNCTION amuniva.account_email(uuid, uuid, text);
