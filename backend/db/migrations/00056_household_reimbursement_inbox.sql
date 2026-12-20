-- +goose Up
SET LOCAL lock_timeout = '5s';

CREATE INDEX household_reimbursements_debtor_history_idx ON amuniva.household_reimbursements (debtor_id, id DESC);
CREATE INDEX household_reimbursements_creditor_history_idx ON amuniva.household_reimbursements (creditor_id, id DESC);

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION amuniva.read_household_reimbursements(p_household uuid, p_actor uuid)
RETURNS jsonb
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
    SELECT coalesce((
        SELECT jsonb_agg(jsonb_build_object(
            'id', r.id, 'debtorId', r.debtor_id, 'creditorId', r.creditor_id,
            'effectiveDate', to_char(r.effective_date, 'YYYY-MM-DD'),
            'amountMinor', r.amount_minor::text, 'status', r.status
        ) ORDER BY r.id DESC)
        FROM (
            (SELECT * FROM amuniva.household_reimbursements
            WHERE household_id = p_household AND p_actor IN (debtor_id, creditor_id)
              AND status IN ('PENDING_CONFIRMATION', 'DISPUTED')
            ORDER BY id DESC LIMIT 100)
            UNION ALL
            (SELECT * FROM amuniva.household_reimbursements
             WHERE household_id = p_household AND p_actor IN (debtor_id, creditor_id)
               AND status IN ('CONFIRMED', 'CANCELLED')
             ORDER BY id DESC LIMIT 50)
        ) AS r
    ), '[]'::jsonb)
    FROM amuniva.space_memberships
    WHERE space_id = p_household AND user_id = p_actor
      AND space_kind = 'HOUSEHOLD' AND status = 'ACTIVE';
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION amuniva.read_personal_household_balances(p_actor uuid)
RETURNS jsonb
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
    WITH homes AS (
        SELECT space_id FROM amuniva.space_memberships
        WHERE user_id = p_actor AND space_kind = 'HOUSEHOLD'
    ), positions AS (
        SELECT c.space_id AS household_id,
               CASE WHEN c.creditor_id = p_actor THEN c.debtor_id ELSE c.creditor_id END AS counterparty_id,
               CASE WHEN c.creditor_id = p_actor THEN c.amount_minor ELSE -c.amount_minor END AS amount
        FROM homes JOIN amuniva.shared_expense_reimbursement_claims AS c ON c.space_id = homes.space_id
        WHERE p_actor IN (c.debtor_id, c.creditor_id)
        UNION ALL
        SELECT r.household_id,
               CASE WHEN r.debtor_id = p_actor THEN r.creditor_id ELSE r.debtor_id END,
               CASE WHEN r.debtor_id = p_actor THEN r.amount_minor ELSE -r.amount_minor END
        FROM amuniva.household_reimbursements AS r
        WHERE r.status = 'CONFIRMED' AND p_actor IN (r.debtor_id, r.creditor_id)
    ), totals AS (
        SELECT household_id, counterparty_id, sum(amount) AS net FROM positions
        GROUP BY household_id, counterparty_id HAVING sum(amount) <> 0
    )
    SELECT jsonb_build_object(
        'balances', coalesce((
            SELECT jsonb_agg(jsonb_build_object(
                'householdId', household_id, 'counterpartyId', counterparty_id, 'netMinor', net::bigint::text
            ) ORDER BY household_id, counterparty_id) FROM totals
        ), '[]'::jsonb),
        'reimbursements', coalesce((
            SELECT jsonb_agg(jsonb_build_object(
                'householdId', r.household_id, 'id', r.id, 'debtorId', r.debtor_id, 'creditorId', r.creditor_id,
                'amountMinor', r.amount_minor::text, 'effectiveDate', to_char(r.effective_date, 'YYYY-MM-DD'),
                'status', r.status
            ) ORDER BY r.id DESC)
            FROM (
                (SELECT * FROM amuniva.household_reimbursements
                WHERE p_actor IN (debtor_id, creditor_id) AND status IN ('PENDING_CONFIRMATION', 'DISPUTED')
                ORDER BY id DESC LIMIT 100)
                UNION ALL
                (SELECT * FROM amuniva.household_reimbursements
                 WHERE p_actor IN (debtor_id, creditor_id) AND status IN ('CONFIRMED', 'CANCELLED')
                 ORDER BY id DESC LIMIT 50)
            ) AS r
        ), '[]'::jsonb)
    );
$$;
-- +goose StatementEnd

-- +goose Down
-- Restore the previous read window. Reimbursement records are preserved.
SET LOCAL lock_timeout = '5s';

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION amuniva.read_personal_household_balances(p_actor uuid)
RETURNS jsonb
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
    WITH homes AS (
        SELECT space_id FROM amuniva.space_memberships
        WHERE user_id = p_actor AND space_kind = 'HOUSEHOLD'
    ), positions AS (
        SELECT c.space_id AS household_id,
               CASE WHEN c.creditor_id = p_actor THEN c.debtor_id ELSE c.creditor_id END AS counterparty_id,
               CASE WHEN c.creditor_id = p_actor THEN c.amount_minor ELSE -c.amount_minor END AS amount
        FROM homes JOIN amuniva.shared_expense_reimbursement_claims AS c ON c.space_id = homes.space_id
        WHERE p_actor IN (c.debtor_id, c.creditor_id)
        UNION ALL
        SELECT r.household_id,
               CASE WHEN r.debtor_id = p_actor THEN r.creditor_id ELSE r.debtor_id END,
               CASE WHEN r.debtor_id = p_actor THEN r.amount_minor ELSE -r.amount_minor END
        FROM amuniva.household_reimbursements AS r
        WHERE r.status = 'CONFIRMED' AND p_actor IN (r.debtor_id, r.creditor_id)
    ), totals AS (
        SELECT household_id, counterparty_id, sum(amount) AS net FROM positions
        GROUP BY household_id, counterparty_id HAVING sum(amount) <> 0
    )
    SELECT jsonb_build_object(
        'balances', coalesce((
            SELECT jsonb_agg(jsonb_build_object(
                'householdId', household_id, 'counterpartyId', counterparty_id, 'netMinor', net::bigint::text
            ) ORDER BY household_id, counterparty_id) FROM totals
        ), '[]'::jsonb),
        'reimbursements', coalesce((
            SELECT jsonb_agg(jsonb_build_object(
                'householdId', r.household_id, 'id', r.id, 'debtorId', r.debtor_id, 'creditorId', r.creditor_id,
                'amountMinor', r.amount_minor::text, 'effectiveDate', to_char(r.effective_date, 'YYYY-MM-DD'),
                'status', r.status
            ) ORDER BY r.id DESC)
            FROM (
                SELECT * FROM amuniva.household_reimbursements
                WHERE p_actor IN (debtor_id, creditor_id)
                ORDER BY id DESC LIMIT 50
            ) AS r
        ), '[]'::jsonb)
    );
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION amuniva.read_household_reimbursements(p_household uuid, p_actor uuid)
RETURNS jsonb
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
    SELECT coalesce((
        SELECT jsonb_agg(jsonb_build_object(
            'id', r.id, 'debtorId', r.debtor_id, 'creditorId', r.creditor_id,
            'effectiveDate', to_char(r.effective_date, 'YYYY-MM-DD'),
            'amountMinor', r.amount_minor::text, 'status', r.status
        ) ORDER BY r.id DESC)
        FROM (
            SELECT * FROM amuniva.household_reimbursements
            WHERE household_id = p_household AND p_actor IN (debtor_id, creditor_id)
            ORDER BY id DESC LIMIT 50
        ) AS r
    ), '[]'::jsonb)
    FROM amuniva.space_memberships
    WHERE space_id = p_household AND user_id = p_actor
      AND space_kind = 'HOUSEHOLD' AND status = 'ACTIVE';
$$;
-- +goose StatementEnd

DROP INDEX amuniva.household_reimbursements_creditor_history_idx;
DROP INDEX amuniva.household_reimbursements_debtor_history_idx;
