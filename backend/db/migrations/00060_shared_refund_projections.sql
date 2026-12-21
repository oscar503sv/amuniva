-- +goose Up
SET LOCAL lock_timeout = '5s';

-- History retains the original signed share on a reversal, just as for
-- ordinary expenses. Activity reports the actual signed legs of each entry.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION amuniva.read_shared_expense_movements(
    p_space uuid, p_actor uuid, p_id uuid, p_account uuid, p_category uuid,
    p_types text[], p_from date, p_to date, p_before date, p_before_id uuid, p_limit integer
) RETURNS TABLE (
    journal_id bigint, public_id uuid, effective_date date, created_at timestamptz, kind text,
    amount_minor bigint, account_id uuid, category_public_id uuid, description text,
    expense_id uuid, household_id uuid, reversal_of uuid, reversed_by uuid
)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
    SET plan_cache_mode = force_custom_plan
AS $$
    WITH owner AS (
        SELECT 1 FROM amuniva.space_memberships AS m
        WHERE m.space_id = p_space AND m.user_id = p_actor
          AND m.space_kind = 'PERSONAL' AND m.role = 'OWNER' AND m.status = 'ACTIVE'
    ), cursor_entry AS (
        SELECT cursor_row.id FROM amuniva.journal_entries AS cursor_row
        WHERE cursor_row.space_id = p_space AND cursor_row.public_id = p_before_id
    ), category_filter AS (
        SELECT category.id FROM amuniva.transaction_categories AS category
        WHERE category.space_id = p_space AND category.public_id = p_category
    ), account_filter AS (
        SELECT account.ledger_account_id FROM amuniva.financial_accounts AS account
        WHERE account.space_id = p_space AND account.id = p_account
    ), detail_entry AS (
        SELECT coalesce(entry.reversal_of_id, entry.id) AS original_id
        FROM amuniva.journal_entries AS entry
        WHERE entry.space_id = p_space AND entry.public_id = p_id
    ), owner_links AS MATERIALIZED (
        SELECT link.journal_entry_id, link.expense_id, link.category_id, consumption.amount_minor
        FROM amuniva.shared_expense_postings AS link
        -- Both branches page only links with personal consumption. A pure
        -- advance and its reversal must never occupy a cursor position.
        CROSS JOIN LATERAL (
            SELECT sum(p.debit_minor - p.credit_minor)::bigint AS amount_minor
            FROM amuniva.journal_postings AS p
            WHERE p.journal_entry_id = link.journal_entry_id
              AND p.ledger_account_id = (
                  SELECT a.id FROM amuniva.ledger_accounts AS a
                  WHERE a.space_id = p_space AND a.system_key = 'EXPENSE'
              )
        ) AS consumption
        WHERE link.personal_space_id = p_space AND link.actor_user_id = p_actor
          AND EXISTS (SELECT 1 FROM owner)
          AND consumption.amount_minor <> 0
          AND (p_account IS NULL OR EXISTS (
              SELECT 1 FROM amuniva.shared_expenses AS expense
              JOIN amuniva.journal_postings AS payment ON payment.journal_entry_id = link.journal_entry_id
              WHERE expense.id = link.expense_id AND expense.payer_user_id = p_actor
                AND payment.ledger_account_id = (SELECT ledger_account_id FROM account_filter)))
          AND (p_id IS NULL OR link.journal_entry_id = (SELECT original_id FROM detail_entry))
          AND (p_category IS NULL OR link.category_id = (SELECT id FROM category_filter))
    ), originals AS (
        -- Each branch applies every filter and takes its own page before the union.
        SELECT entry.id AS journal_id, entry.public_id, entry.effective_date, entry.created_at,
               entry.kind, entry.id AS original_id, link.amount_minor
        FROM owner_links AS link
        JOIN LATERAL (
            SELECT j.id, j.public_id, j.effective_date, j.created_at, j.kind
            FROM amuniva.journal_entries AS j
            WHERE j.id = link.journal_entry_id AND j.space_id = p_space
            OFFSET 0
        ) AS entry ON true
        WHERE (p_types IS NULL OR entry.kind = ANY(p_types))
          AND (p_id IS NULL OR entry.public_id = p_id)
          AND (p_from IS NULL OR entry.effective_date >= p_from)
          AND (p_to IS NULL OR entry.effective_date <= p_to)
          AND (p_before IS NULL OR entry.effective_date <= p_before)
          AND (p_before IS NULL OR entry.effective_date < p_before
               OR (p_before_id IS NULL OR entry.id < (SELECT id FROM cursor_entry)))
        ORDER BY entry.effective_date DESC, entry.id DESC
        LIMIT least(greatest(p_limit, 0), 101)
    ), reversals AS (
        SELECT entry.id AS journal_id, entry.public_id, entry.effective_date, entry.created_at,
               'REVERSAL'::text AS kind, link.journal_entry_id AS original_id, link.amount_minor
        FROM owner_links AS link
        JOIN LATERAL (
            SELECT j.id, j.public_id, j.effective_date, j.created_at
            FROM amuniva.journal_entries AS j
            WHERE j.reversal_of_id = link.journal_entry_id AND j.space_id = p_space
            OFFSET 0
        ) AS entry ON true
        WHERE (p_types IS NULL OR 'REVERSAL' = ANY(p_types))
          AND (p_id IS NULL OR entry.public_id = p_id)
          AND (p_from IS NULL OR entry.effective_date >= p_from)
          AND (p_to IS NULL OR entry.effective_date <= p_to)
          AND (p_before IS NULL OR entry.effective_date <= p_before)
          AND (p_before IS NULL OR entry.effective_date < p_before
               OR (p_before_id IS NULL OR entry.id < (SELECT id FROM cursor_entry)))
        ORDER BY entry.effective_date DESC, entry.id DESC
        LIMIT least(greatest(p_limit, 0), 101)
    ), page AS (
        SELECT * FROM (
            SELECT * FROM originals UNION ALL SELECT * FROM reversals
        ) AS merged
        ORDER BY merged.effective_date DESC, merged.journal_id DESC
        LIMIT least(greatest(p_limit, 0), 101)
    )
    SELECT page.journal_id, page.public_id, page.effective_date, page.created_at, page.kind,
           page.amount_minor, funding.account_id, category.public_id, expense.description,
           expense.public_id, expense.space_id, original.public_id, reversal.public_id
    FROM page
    JOIN amuniva.shared_expense_postings AS link ON link.journal_entry_id = page.original_id
    JOIN amuniva.shared_expenses AS expense ON expense.id = link.expense_id
    LEFT JOIN amuniva.transaction_categories AS category
        ON category.id = link.category_id AND category.space_id = p_space
    LEFT JOIN amuniva.journal_entries AS original
        ON page.kind = 'REVERSAL' AND original.id = page.original_id
    LEFT JOIN amuniva.journal_entries AS reversal
        ON page.kind <> 'REVERSAL' AND reversal.reversal_of_id = page.original_id
    LEFT JOIN LATERAL (
        SELECT account.id AS account_id
        FROM amuniva.journal_postings AS payment
        JOIN amuniva.financial_accounts AS account
            ON account.ledger_account_id = payment.ledger_account_id AND account.space_id = p_space
        WHERE payment.journal_entry_id = page.original_id
          AND link.actor_user_id = expense.payer_user_id
        LIMIT 1
    ) AS funding ON true
    ORDER BY page.effective_date DESC, page.journal_id DESC;
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION amuniva.list_personal_shared_expense_activity(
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
           coalesce((
               SELECT sum(payment.credit_minor - payment.debit_minor)
               FROM amuniva.journal_postings AS payment
               JOIN amuniva.financial_accounts AS account
                 ON account.ledger_account_id = payment.ledger_account_id AND account.space_id = p_space
               WHERE payment.journal_entry_id = j.id AND p_actor = e.payer_user_id
           ), 0)::bigint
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

REVOKE ALL ON FUNCTION amuniva.read_shared_expense_movements(uuid, uuid, uuid, uuid, uuid, text[], date, date, date, uuid, integer) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION amuniva.read_shared_expense_movements(uuid, uuid, uuid, uuid, uuid, text[], date, date, date, uuid, integer) TO app_runtime;
REVOKE ALL ON FUNCTION amuniva.list_personal_shared_expense_activity(uuid, uuid, uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION amuniva.list_personal_shared_expense_activity(uuid, uuid, uuid) TO app_runtime;

-- +goose Down
SET LOCAL lock_timeout = '5s';

-- Restore only the prior reads (00047 and 00044), never rewrite entries.
-- Roll back clients first. This restores the old omissions and funding sign,
-- so prefer a forward fix wherever refunds have already been recorded.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION amuniva.read_shared_expense_movements(
    p_space uuid, p_actor uuid, p_id uuid, p_account uuid, p_category uuid,
    p_types text[], p_from date, p_to date, p_before date, p_before_id uuid, p_limit integer
) RETURNS TABLE (
    journal_id bigint, public_id uuid, effective_date date, created_at timestamptz, kind text,
    amount_minor bigint, account_id uuid, category_public_id uuid, description text,
    expense_id uuid, household_id uuid, reversal_of uuid, reversed_by uuid
)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
    SET plan_cache_mode = force_custom_plan
AS $$
    WITH owner AS (
        SELECT 1 FROM amuniva.space_memberships AS m
        WHERE m.space_id = p_space AND m.user_id = p_actor
          AND m.space_kind = 'PERSONAL' AND m.role = 'OWNER' AND m.status = 'ACTIVE'
    ), cursor_entry AS (
        SELECT cursor_row.id FROM amuniva.journal_entries AS cursor_row
        WHERE cursor_row.space_id = p_space AND cursor_row.public_id = p_before_id
    ), category_filter AS (
        SELECT category.id FROM amuniva.transaction_categories AS category
        WHERE category.space_id = p_space AND category.public_id = p_category
    ), account_filter AS (
        SELECT account.ledger_account_id FROM amuniva.financial_accounts AS account
        WHERE account.space_id = p_space AND account.id = p_account
    ), detail_entry AS (
        SELECT coalesce(entry.reversal_of_id, entry.id) AS original_id
        FROM amuniva.journal_entries AS entry
        WHERE entry.space_id = p_space AND entry.public_id = p_id
    ), owner_links AS MATERIALIZED (
        SELECT link.journal_entry_id, link.expense_id, link.category_id
        FROM amuniva.shared_expense_postings AS link
        WHERE link.personal_space_id = p_space AND link.actor_user_id = p_actor
          AND EXISTS (SELECT 1 FROM owner)
          AND (p_id IS NULL OR link.journal_entry_id = (SELECT original_id FROM detail_entry))
          AND (p_category IS NULL OR link.category_id = (SELECT id FROM category_filter))
    ), originals AS (
        -- Each branch applies every filter and takes its own page before the union.
        SELECT entry.id AS journal_id, entry.public_id, entry.effective_date, entry.created_at,
               'EXPENSE'::text AS kind, entry.id AS original_id
        FROM owner_links AS link
        JOIN LATERAL (
            SELECT j.id, j.public_id, j.effective_date, j.created_at
            FROM amuniva.journal_entries AS j
            WHERE j.id = link.journal_entry_id AND j.space_id = p_space
            OFFSET 0
        ) AS entry ON true
        WHERE (p_types IS NULL OR 'EXPENSE' = ANY(p_types))
          AND (p_id IS NULL OR entry.public_id = p_id)
          AND (p_from IS NULL OR entry.effective_date >= p_from)
          AND (p_to IS NULL OR entry.effective_date <= p_to)
          AND (p_before IS NULL OR entry.effective_date <= p_before)
          AND (p_before IS NULL OR entry.effective_date < p_before
               OR (p_before_id IS NULL OR entry.id < (SELECT id FROM cursor_entry)))
          AND (p_account IS NULL OR EXISTS (
              SELECT 1 FROM amuniva.shared_expenses AS expense
              JOIN amuniva.journal_postings AS payment ON payment.journal_entry_id = entry.id AND payment.credit_minor > 0
              WHERE expense.id = link.expense_id AND expense.payer_user_id = p_actor
                AND payment.ledger_account_id = (SELECT ledger_account_id FROM account_filter)))
        ORDER BY entry.effective_date DESC, entry.id DESC
        LIMIT least(greatest(p_limit, 0), 101)
    ), reversals AS (
        SELECT entry.id AS journal_id, entry.public_id, entry.effective_date, entry.created_at,
               'REVERSAL'::text AS kind, link.journal_entry_id AS original_id
        FROM owner_links AS link
        JOIN LATERAL (
            SELECT j.id, j.public_id, j.effective_date, j.created_at
            FROM amuniva.journal_entries AS j
            WHERE j.reversal_of_id = link.journal_entry_id AND j.space_id = p_space
            OFFSET 0
        ) AS entry ON true
        WHERE (p_types IS NULL OR 'REVERSAL' = ANY(p_types))
          AND (p_id IS NULL OR entry.public_id = p_id)
          AND (p_from IS NULL OR entry.effective_date >= p_from)
          AND (p_to IS NULL OR entry.effective_date <= p_to)
          AND (p_before IS NULL OR entry.effective_date <= p_before)
          AND (p_before IS NULL OR entry.effective_date < p_before
               OR (p_before_id IS NULL OR entry.id < (SELECT id FROM cursor_entry)))
          AND (p_account IS NULL OR EXISTS (
              SELECT 1 FROM amuniva.shared_expenses AS expense
              JOIN amuniva.journal_postings AS payment ON payment.journal_entry_id = link.journal_entry_id AND payment.credit_minor > 0
              WHERE expense.id = link.expense_id AND expense.payer_user_id = p_actor
                AND payment.ledger_account_id = (SELECT ledger_account_id FROM account_filter)))
        ORDER BY entry.effective_date DESC, entry.id DESC
        LIMIT least(greatest(p_limit, 0), 101)
    ), page AS (
        SELECT * FROM (
            SELECT * FROM originals UNION ALL SELECT * FROM reversals
        ) AS merged
        ORDER BY merged.effective_date DESC, merged.journal_id DESC
        LIMIT least(greatest(p_limit, 0), 101)
    )
    SELECT page.journal_id, page.public_id, page.effective_date, page.created_at, page.kind,
           consumption.debit_minor, funding.account_id, category.public_id, expense.description,
           expense.public_id, expense.space_id, original.public_id, reversal.public_id
    FROM page
    JOIN amuniva.shared_expense_postings AS link ON link.journal_entry_id = page.original_id
    JOIN amuniva.shared_expenses AS expense ON expense.id = link.expense_id
    LEFT JOIN amuniva.transaction_categories AS category
        ON category.id = link.category_id AND category.space_id = p_space
    LEFT JOIN amuniva.journal_entries AS original
        ON page.kind = 'REVERSAL' AND original.id = page.original_id
    LEFT JOIN amuniva.journal_entries AS reversal
        ON page.kind = 'EXPENSE' AND reversal.reversal_of_id = page.original_id
    CROSS JOIN LATERAL (
        SELECT posting.debit_minor
        FROM amuniva.journal_postings AS posting
        JOIN amuniva.ledger_accounts AS ledger ON ledger.id = posting.ledger_account_id AND ledger.system_key = 'EXPENSE'
        WHERE posting.journal_entry_id = page.original_id AND posting.debit_minor > 0
        LIMIT 1
    ) AS consumption
    LEFT JOIN LATERAL (
        SELECT account.id AS account_id
        FROM amuniva.journal_postings AS payment
        JOIN amuniva.financial_accounts AS account
            ON account.ledger_account_id = payment.ledger_account_id AND account.space_id = p_space
        WHERE payment.journal_entry_id = page.original_id AND payment.credit_minor > 0
          AND link.actor_user_id = expense.payer_user_id
        LIMIT 1
    ) AS funding ON true
    ORDER BY page.effective_date DESC, page.journal_id DESC;
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION amuniva.list_personal_shared_expense_activity(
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
