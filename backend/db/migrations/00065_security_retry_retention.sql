-- +goose Up
SET LOCAL lock_timeout = '5s';

-- Match the rolling email-change quota. Keep expires_at immutable and do not
-- grant the runtime control of the retention period for financial commands.
-- +goose StatementBegin
CREATE FUNCTION amuniva.limit_security_retry_retention() RETURNS trigger
LANGUAGE plpgsql SECURITY INVOKER SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    NEW.expires_at := least(NEW.expires_at, NEW.created_at + interval '1 hour');
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION amuniva.limit_security_retry_retention() FROM PUBLIC;

CREATE TRIGGER idempotency_security_retention BEFORE INSERT ON amuniva.idempotency_records
    FOR EACH ROW WHEN (NEW.operation IN ('identity.change_password', 'identity.change_email'))
    EXECUTE FUNCTION amuniva.limit_security_retry_retention();

-- Reinsert any pre-release reservations atomically through the same trigger.
-- Keep IDs, results and creation times. Only goal.use has dependent responses.
WITH prior AS (
    DELETE FROM amuniva.idempotency_records
    WHERE operation IN ('identity.change_password', 'identity.change_email')
      AND expires_at > created_at + interval '1 hour'
    RETURNING *
)
INSERT INTO amuniva.idempotency_records OVERRIDING SYSTEM VALUE SELECT * FROM prior;

-- +goose Down
-- Existing deadlines stay shortened. Purged fingerprints cannot be recovered.
DROP TRIGGER idempotency_security_retention ON amuniva.idempotency_records;
DROP FUNCTION amuniva.limit_security_retry_retention();
