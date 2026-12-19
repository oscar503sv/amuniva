-- +goose Up
SET LOCAL lock_timeout = '5s';

-- The runtime must use an owner-scoped projection to read links to private entries.
-- Neither the household read queries nor app_runtime can select the link table.
-- +goose StatementBegin
CREATE FUNCTION amuniva.list_personal_shared_expense_activity(
    p_space uuid, p_actor uuid, p_before uuid
) RETURNS TABLE (
    movement_id uuid, expense_id uuid, household_id uuid, description text, effective_date date, kind text,
    category_id uuid, category_name text, expense_minor bigint, funded_minor bigint
)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
    SELECT j.public_id, e.public_id, e.space_id, e.description, j.effective_date, j.kind,
           category.public_id, coalesce(category.name, ''),
           coalesce((
               SELECT sum(posting.debit_minor - posting.credit_minor)
               FROM amuniva.journal_postings AS posting
               JOIN amuniva.ledger_accounts AS account ON account.id = posting.ledger_account_id
               WHERE posting.journal_entry_id = j.id AND account.system_key = 'EXPENSE'
           ), 0)::bigint,
           CASE WHEN p_actor = e.payer_user_id THEN
               CASE WHEN j.kind = 'REVERSAL' THEN -e.total_minor ELSE e.total_minor END
           ELSE 0 END
    FROM amuniva.spaces AS personal
    JOIN amuniva.space_memberships AS owner_member ON owner_member.space_id = personal.id
        AND owner_member.user_id = p_actor AND owner_member.role = 'OWNER' AND owner_member.status = 'ACTIVE'
    JOIN amuniva.shared_expense_postings AS link ON link.personal_space_id = personal.id AND link.actor_user_id = p_actor
    JOIN amuniva.shared_expenses AS e ON e.id = link.expense_id
    JOIN amuniva.journal_entries AS j ON j.id = link.journal_entry_id OR j.reversal_of_id = link.journal_entry_id
    LEFT JOIN amuniva.transaction_categories AS category ON category.id = link.category_id
        AND category.space_id = link.personal_space_id
    WHERE personal.id = p_space AND personal.kind = 'PERSONAL' AND personal.personal_owner_user_id = p_actor
      AND (p_before IS NULL OR (j.effective_date, j.id) < (
          SELECT cursor_entry.effective_date, cursor_entry.id
          FROM amuniva.journal_entries AS cursor_entry
          WHERE cursor_entry.space_id = p_space AND cursor_entry.public_id = p_before
      ))
    ORDER BY j.effective_date DESC, j.id DESC
    LIMIT 51;
$$;
-- +goose StatementEnd

REVOKE ALL ON FUNCTION amuniva.list_personal_shared_expense_activity(uuid, uuid, uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION amuniva.list_personal_shared_expense_activity(uuid, uuid, uuid) TO app_runtime;

-- +goose Down
SET LOCAL lock_timeout = '5s';
DROP FUNCTION amuniva.list_personal_shared_expense_activity(uuid, uuid, uuid);
