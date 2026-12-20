-- +goose Up
SET LOCAL lock_timeout = '5s';

-- Resolve private activity IDs on the ordinary reversal route without giving
-- runtime general access to the shared-expense journal references.
-- +goose StatementBegin
CREATE FUNCTION amuniva.is_personal_shared_expense_entry(
    p_space uuid, p_actor uuid, p_movement uuid
) RETURNS boolean
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
    SELECT EXISTS (
        SELECT 1
        FROM amuniva.journal_entries AS entry
        JOIN amuniva.shared_expense_postings AS link ON link.journal_entry_id = coalesce(entry.reversal_of_id, entry.id)
        JOIN amuniva.space_memberships AS member ON member.space_id = entry.space_id AND member.user_id = p_actor
        WHERE entry.public_id = p_movement AND entry.space_id = p_space
          AND link.personal_space_id = p_space AND link.actor_user_id = p_actor
          AND member.space_kind = 'PERSONAL' AND member.role = 'OWNER' AND member.status = 'ACTIVE'
    );
$$;
-- +goose StatementEnd

REVOKE ALL ON FUNCTION amuniva.is_personal_shared_expense_entry(uuid, uuid, uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION amuniva.is_personal_shared_expense_entry(uuid, uuid, uuid) TO app_runtime;

-- +goose Down
SET LOCAL lock_timeout = '5s';
DROP FUNCTION amuniva.is_personal_shared_expense_entry(uuid, uuid, uuid);
