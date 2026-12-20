-- +goose Up
SET LOCAL lock_timeout = '5s';

-- Private source for the two owner-scoped projections. The finance amount is
-- the expense debit only. The receivable and payment legs remain in the ledger.
CREATE VIEW amuniva.shared_expense_consumption AS
SELECT link.personal_space_id AS space_id, link.actor_user_id AS actor_id,
       link.category_id, expense.public_id AS expense_id, expense.space_id AS household_id, expense.description,
       original.id AS original_id, original.public_id AS original_public_id,
       original.effective_date AS original_date, original.created_at AS original_created_at,
       reversal.id AS reversal_id, reversal.public_id AS reversal_public_id,
       reversal.effective_date AS reversal_date, reversal.created_at AS reversal_created_at,
       consumption.debit_minor AS amount_minor,
       funding.account_id
FROM amuniva.shared_expense_postings AS link
JOIN amuniva.shared_expenses AS expense ON expense.id = link.expense_id
JOIN amuniva.journal_entries AS original ON original.id = link.journal_entry_id
JOIN amuniva.journal_postings AS consumption ON consumption.journal_entry_id = original.id AND consumption.debit_minor > 0
JOIN amuniva.ledger_accounts AS expense_account ON expense_account.id = consumption.ledger_account_id
    AND expense_account.system_key = 'EXPENSE'
LEFT JOIN amuniva.journal_entries AS reversal ON reversal.reversal_of_id = original.id
LEFT JOIN LATERAL (
    SELECT account.id AS account_id
    FROM amuniva.journal_postings AS payment
    JOIN amuniva.financial_accounts AS account ON account.ledger_account_id = payment.ledger_account_id
        AND account.space_id = link.personal_space_id
    WHERE payment.journal_entry_id = original.id AND payment.credit_minor > 0
      AND link.actor_user_id = expense.payer_user_id
) AS funding ON true;

-- +goose StatementBegin
CREATE FUNCTION amuniva.get_shared_expense_budget_consumption(p_space uuid, p_actor uuid, p_from date, p_to date)
RETURNS TABLE (category_id bigint, amount_minor bigint)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
    SELECT c.category_id, c.amount_minor
    FROM amuniva.shared_expense_consumption AS c
    WHERE c.space_id = p_space AND c.actor_id = p_actor AND c.reversal_id IS NULL
      AND c.original_date >= p_from AND c.original_date < p_to
      AND EXISTS (
          SELECT 1 FROM amuniva.space_memberships AS m
          WHERE m.space_id = p_space AND m.user_id = p_actor
            AND m.space_kind = 'PERSONAL' AND m.role = 'OWNER' AND m.status = 'ACTIVE'
      );
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION amuniva.read_shared_expense_movements(
    p_space uuid, p_actor uuid, p_id uuid, p_account uuid, p_category uuid,
    p_types text[], p_from date, p_to date, p_before date, p_before_id uuid, p_limit integer
) RETURNS TABLE (
    journal_id bigint, public_id uuid, effective_date date, created_at timestamptz, kind text,
    amount_minor bigint, account_id uuid, category_public_id uuid, description text,
    expense_id uuid, household_id uuid, reversal_of uuid, reversed_by uuid
)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
    SELECT entry.journal_id, entry.public_id, entry.effective_date, entry.created_at, entry.kind,
           c.amount_minor, c.account_id, category.public_id, c.description,
           c.expense_id, c.household_id, entry.reversal_of, entry.reversed_by
    FROM amuniva.shared_expense_consumption AS c
    LEFT JOIN amuniva.transaction_categories AS category
        ON category.id = c.category_id AND category.space_id = c.space_id
    CROSS JOIN LATERAL (
        VALUES
            (c.original_id, c.original_public_id, c.original_date, c.original_created_at,
             'EXPENSE'::text, NULL::uuid, c.reversal_public_id),
            (c.reversal_id, c.reversal_public_id, c.reversal_date, c.reversal_created_at,
             'REVERSAL'::text, c.original_public_id, NULL::uuid)
    ) AS entry(journal_id, public_id, effective_date, created_at, kind, reversal_of, reversed_by)
    WHERE c.space_id = p_space AND c.actor_id = p_actor AND entry.journal_id IS NOT NULL
      AND (p_id IS NULL OR entry.public_id = p_id)
      AND (p_account IS NULL OR c.account_id = p_account)
      AND (p_category IS NULL OR category.public_id = p_category)
      AND (p_types IS NULL OR entry.kind = ANY(p_types))
      AND (p_from IS NULL OR entry.effective_date >= p_from)
      AND (p_to IS NULL OR entry.effective_date <= p_to)
      AND (
          p_before IS NULL OR entry.effective_date < p_before
          OR (entry.effective_date = p_before AND (p_before_id IS NULL OR entry.journal_id < (
              SELECT cursor_entry.id FROM amuniva.journal_entries AS cursor_entry
              WHERE cursor_entry.space_id = p_space AND cursor_entry.public_id = p_before_id
          )))
      )
      AND EXISTS (
          SELECT 1 FROM amuniva.space_memberships AS m
          WHERE m.space_id = p_space AND m.user_id = p_actor
            AND m.space_kind = 'PERSONAL' AND m.role = 'OWNER' AND m.status = 'ACTIVE'
      )
    ORDER BY entry.effective_date DESC, entry.journal_id DESC
    LIMIT least(greatest(p_limit, 0), 101);
$$;
-- +goose StatementEnd

REVOKE ALL ON amuniva.shared_expense_consumption FROM PUBLIC;
REVOKE ALL ON FUNCTION amuniva.get_shared_expense_budget_consumption(uuid, uuid, date, date),
    amuniva.read_shared_expense_movements(uuid, uuid, uuid, uuid, uuid, text[], date, date, date, uuid, integer)
    FROM PUBLIC;
GRANT EXECUTE ON FUNCTION amuniva.get_shared_expense_budget_consumption(uuid, uuid, date, date),
    amuniva.read_shared_expense_movements(uuid, uuid, uuid, uuid, uuid, text[], date, date, date, uuid, integer)
    TO app_runtime;

-- +goose Down
SET LOCAL lock_timeout = '5s';

DROP FUNCTION amuniva.read_shared_expense_movements(uuid, uuid, uuid, uuid, uuid, text[], date, date, date, uuid, integer);
DROP FUNCTION amuniva.get_shared_expense_budget_consumption(uuid, uuid, date, date);
DROP VIEW amuniva.shared_expense_consumption;
