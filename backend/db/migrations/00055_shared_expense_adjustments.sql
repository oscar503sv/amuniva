-- +goose Up
SET LOCAL lock_timeout = '5s';

CREATE TABLE amuniva.shared_expense_adjustments (
    expense_id bigint PRIMARY KEY REFERENCES amuniva.shared_expenses(id),
    original_id bigint NOT NULL REFERENCES amuniva.shared_expenses(id),
    negative boolean NOT NULL,
    CHECK (expense_id <> original_id)
);
CREATE INDEX shared_expense_adjustments_original_idx ON amuniva.shared_expense_adjustments (original_id, expense_id);
CREATE TRIGGER shared_expense_adjustments_immutable
    BEFORE UPDATE OR DELETE ON amuniva.shared_expense_adjustments
    FOR EACH ROW EXECUTE FUNCTION amuniva.prevent_event_mutation();
CREATE TRIGGER shared_expense_adjustments_no_truncate
    BEFORE TRUNCATE ON amuniva.shared_expense_adjustments
    FOR EACH STATEMENT EXECUTE FUNCTION amuniva.prevent_event_mutation();
GRANT SELECT ON amuniva.shared_expense_adjustments TO app_runtime;

-- Only accepted original shares and completed positive adjustments fund refunds.
-- Pending negative shares reserve that capacity until rejected or reversed.
CREATE VIEW amuniva.shared_expense_refund_capacity AS
SELECT original_id, user_id, sum(amount) AS available
FROM (
    SELECT e.id AS original_id, a.user_id, a.amount_minor AS amount
    FROM amuniva.shared_expenses AS e
    JOIN amuniva.shared_expense_reimbursable_allocations AS a ON a.expense_id = e.id
    WHERE e.status IN ('CONFIRMED', 'DISPUTED') AND a.status IN ('ACCEPTED', 'PAYER')
    UNION ALL
    SELECT h.original_id, a.user_id, CASE WHEN h.negative THEN -a.amount_minor ELSE a.amount_minor END
    FROM amuniva.shared_expense_adjustments AS h
    JOIN amuniva.shared_expenses AS e ON e.id = h.expense_id
    JOIN amuniva.shared_expense_allocations AS a ON a.expense_id = h.expense_id
    LEFT JOIN amuniva.shared_expense_admin_reversals AS pending
        ON pending.expense_id = a.expense_id AND pending.participant_id = a.user_id
    WHERE (h.negative AND (
           (e.status IN ('CONFIRMED', 'DISPUTED') AND a.status IN ('PENDING', 'PAYER', 'ACCEPTED'))
           OR (e.status = 'VOIDING' AND (a.status = 'VOID_PENDING' OR a.user_id = e.payer_user_id))
           OR (e.status = 'VOIDED' AND pending.expense_id IS NOT NULL AND pending.confirmed_at IS NULL)
       ))
       OR (NOT h.negative AND e.status = 'CONFIRMED' AND a.status IN ('PAYER', 'ACCEPTED')
           AND NOT EXISTS (
               SELECT 1 FROM amuniva.shared_expense_allocations AS pending_share
               WHERE pending_share.expense_id = h.expense_id AND pending_share.status = 'PENDING'
           ))
) AS parts
GROUP BY original_id, user_id;

-- +goose StatementBegin
CREATE FUNCTION amuniva.read_shared_expense_refund_split(p_household uuid, p_actor uuid, p_expense uuid)
RETURNS TABLE (user_id uuid, available text)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
    SELECT capacity.user_id, capacity.available::text
    FROM amuniva.shared_expenses AS e
    JOIN amuniva.space_memberships AS payer
      ON payer.space_id = e.space_id AND payer.user_id = p_actor AND payer.status = 'ACTIVE'
    JOIN amuniva.shared_expense_refund_capacity AS capacity ON capacity.original_id = e.id
    JOIN amuniva.space_memberships AS member
      ON member.space_id = e.space_id AND member.user_id = capacity.user_id AND member.status = 'ACTIVE'
    WHERE e.space_id = p_household AND e.public_id = p_expense AND e.payer_user_id = p_actor
      AND capacity.available > 0
    ORDER BY member.joined_at, capacity.user_id;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION amuniva.read_shared_expense_refund_split(uuid, uuid, uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION amuniva.read_shared_expense_refund_split(uuid, uuid, uuid) TO app_runtime;

CREATE VIEW amuniva.shared_expense_reimbursement_claims AS
SELECT e.id AS expense_id, e.space_id, a.user_id AS participant_id, a.amount_minor,
       CASE WHEN adjustment.negative THEN e.payer_user_id ELSE a.user_id END AS debtor_id,
       CASE WHEN adjustment.negative THEN a.user_id ELSE e.payer_user_id END AS creditor_id,
       e.status IN ('CONFIRMED', 'DISPUTED') AS settleable
FROM amuniva.shared_expenses AS e
JOIN amuniva.shared_expense_reimbursable_allocations AS a ON a.expense_id = e.id
LEFT JOIN amuniva.shared_expense_adjustments AS adjustment ON adjustment.expense_id = e.id
LEFT JOIN amuniva.shared_expense_admin_reversals AS pending
    ON pending.expense_id = e.id AND pending.participant_id = a.user_id
WHERE a.user_id <> e.payer_user_id AND e.settlement_policy = 'REIMBURSE'
  AND (
      (a.status = 'ACCEPTED' AND (e.status = 'CONFIRMED'
          OR (e.status = 'DISPUTED' AND amuniva.shared_expense_has_reimbursement(e.id))))
      OR (adjustment.expense_id IS NOT NULL AND (
          (e.status = 'DISPUTED' AND a.status = 'ACCEPTED')
          OR (e.status = 'VOIDING' AND a.status = 'VOID_PENDING')
          OR (e.status = 'VOIDED' AND pending.expense_id IS NOT NULL AND pending.confirmed_at IS NULL)
      ))
  );

-- +goose StatementBegin
CREATE FUNCTION amuniva.shared_expense_post_refund(
    p_expense amuniva.shared_expenses, p_actor uuid, p_account uuid, p_category uuid
) RETURNS void
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    personal_id uuid;
    cash_id bigint;
    category_key bigint;
    expense_account_id bigint;
    household_account_id bigint;
    own_amount bigint;
    household_amount bigint;
    entry_id bigint;
    account_ids bigint[] := ARRAY[]::bigint[];
    debits bigint[] := ARRAY[]::bigint[];
    credits bigint[] := ARRAY[]::bigint[];
    account_key text;
    account_class text;
BEGIN
    SELECT s.id INTO personal_id
    FROM amuniva.spaces AS s JOIN amuniva.space_memberships AS m ON m.space_id = s.id AND m.user_id = p_actor
    WHERE s.personal_owner_user_id = p_actor AND s.currency_code = 'USD' AND m.role = 'OWNER' AND m.status = 'ACTIVE'
    FOR SHARE OF m;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'Personal space unavailable' USING ERRCODE = 'AM107';
    END IF;
    SELECT coalesce((
        SELECT amount_minor FROM amuniva.shared_expense_allocations
        WHERE expense_id = p_expense.id AND user_id = p_actor
    ), 0) INTO own_amount;
    IF own_amount > 0 THEN
        SELECT c.id INTO category_key FROM amuniva.transaction_categories AS c
        WHERE c.space_id = personal_id AND c.public_id = p_category AND c.kind = 'EXPENSE' AND c.active
        FOR SHARE OF c;
        IF NOT FOUND THEN
            RAISE EXCEPTION 'Category unavailable' USING ERRCODE = 'AM114';
        END IF;
        SELECT id INTO STRICT expense_account_id FROM amuniva.ledger_accounts
        WHERE space_id = personal_id AND system_key = 'EXPENSE';
        account_ids := array_append(account_ids, expense_account_id);
        debits := array_append(debits, 0::bigint);
        credits := array_append(credits, own_amount);
    ELSIF p_category IS NOT NULL THEN
        RAISE EXCEPTION 'No personal expense to categorize' USING ERRCODE = 'AM114';
    END IF;

    IF p_actor = p_expense.payer_user_id THEN
        SELECT f.ledger_account_id INTO cash_id FROM amuniva.financial_accounts AS f
        WHERE f.space_id = personal_id AND f.id = p_account AND f.currency_code = 'USD'
          AND f.kind IN ('BANK', 'CASH', 'OTHER_ASSET', 'CREDIT_CARD') AND f.status = 'ACTIVE'
        FOR SHARE OF f;
        IF NOT FOUND THEN
            RAISE EXCEPTION 'Refund account unavailable' USING ERRCODE = 'AM113';
        END IF;
        account_ids := array_append(account_ids, cash_id);
        debits := array_append(debits, p_expense.total_minor);
        credits := array_append(credits, 0::bigint);
        household_amount := p_expense.total_minor - own_amount;
        account_key := 'HOUSEHOLD_PAYABLE';
        account_class := 'LIABILITY';
    ELSE
        household_amount := own_amount;
        account_key := 'HOUSEHOLD_RECEIVABLE';
        account_class := 'ASSET';
    END IF;

    IF household_amount > 0 THEN
        INSERT INTO amuniva.ledger_accounts (space_id, currency_code, name, class, system_key, counterparty_space_id)
        VALUES (personal_id, 'USD', CASE account_class WHEN 'ASSET' THEN 'Por cobrar (hogar)' ELSE 'Por pagar (hogar)' END,
                account_class, account_key, p_expense.space_id)
        ON CONFLICT (space_id, system_key, counterparty_space_id) WHERE system_key IS NOT NULL DO NOTHING;
        SELECT id INTO STRICT household_account_id FROM amuniva.ledger_accounts
        WHERE space_id = personal_id AND system_key = account_key AND counterparty_space_id = p_expense.space_id;
        account_ids := array_append(account_ids, household_account_id);
        debits := array_append(debits, CASE account_class WHEN 'ASSET' THEN household_amount ELSE 0 END);
        credits := array_append(credits, CASE account_class WHEN 'LIABILITY' THEN household_amount ELSE 0 END);
    END IF;

    SELECT id INTO STRICT entry_id FROM amuniva.post_journal_entry(
        personal_id, 'USD', 'ADJUSTMENT', p_expense.expense_date, p_actor, account_ids, debits, credits
    );
    INSERT INTO amuniva.shared_expense_postings
        (expense_id, household_id, actor_user_id, personal_space_id, journal_entry_id, category_id)
    VALUES (p_expense.id, p_expense.space_id, p_actor, personal_id, entry_id, category_key);
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION amuniva.shared_expense_post_refund(amuniva.shared_expenses, uuid, uuid, uuid) FROM PUBLIC;

-- +goose StatementBegin
CREATE FUNCTION amuniva.register_shared_expense_adjustment(
    p_household uuid, p_actor uuid, p_original uuid, p_negative boolean,
    p_account uuid, p_category uuid, p_description text, p_date date, p_total bigint, p_method text,
    p_members uuid[], p_parameters bigint[], p_amounts bigint[]
) RETURNS uuid
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    original amuniva.shared_expenses%ROWTYPE;
    adjustment amuniva.shared_expenses%ROWTYPE;
    available numeric;
BEGIN
    PERFORM amuniva.lock_household(p_household);
    IF NOT EXISTS (
        SELECT 1 FROM amuniva.space_memberships
        WHERE space_id = p_household AND user_id = p_actor AND status = 'ACTIVE'
    ) THEN
        RAISE EXCEPTION 'Household unavailable' USING ERRCODE = 'AM130';
    END IF;
    SELECT * INTO original FROM amuniva.shared_expenses
    WHERE space_id = p_household AND public_id = p_original AND payer_user_id = p_actor FOR UPDATE;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'Expense unavailable' USING ERRCODE = 'AM130';
    END IF;
    IF original.status NOT IN ('CONFIRMED', 'DISPUTED') OR NOT EXISTS (
           SELECT 1 FROM amuniva.household_reimbursement_applications AS applied
           JOIN amuniva.household_reimbursements AS r ON r.id = applied.reimbursement_id
           WHERE applied.expense_id = original.id AND r.status = 'CONFIRMED'
       )
       OR EXISTS (SELECT 1 FROM amuniva.shared_expense_adjustments WHERE expense_id = original.id) THEN
        RAISE EXCEPTION 'Adjustment unavailable' USING ERRCODE = 'AM133';
    END IF;
    IF p_negative IS NULL OR p_account IS NULL OR coalesce(cardinality(p_members), 0) NOT BETWEEN 1 AND 6
       OR cardinality(p_members) IS DISTINCT FROM cardinality(p_parameters)
       OR cardinality(p_members) IS DISTINCT FROM cardinality(p_amounts)
       OR (SELECT count(*) FROM amuniva.space_memberships
           WHERE space_id = p_household AND status = 'ACTIVE' AND user_id = ANY(p_members)) <> cardinality(p_members) THEN
        RAISE EXCEPTION 'Invalid adjustment participants or funding' USING ERRCODE = 'AM132';
    END IF;

    IF p_negative THEN
        SELECT coalesce(sum(capacity.available), 0) INTO available
        FROM amuniva.shared_expense_refund_capacity AS capacity
        WHERE capacity.original_id = original.id;
        IF p_total > available OR EXISTS (
            SELECT 1 FROM unnest(p_members, p_amounts) AS requested(user_id, amount)
            LEFT JOIN amuniva.shared_expense_refund_capacity AS capacity
                ON capacity.original_id = original.id AND capacity.user_id = requested.user_id
            WHERE requested.amount > coalesce(capacity.available, 0)
        ) THEN
            RAISE EXCEPTION 'Negative adjustment exceeds expense or allocation' USING ERRCODE = 'AM133';
        END IF;
    END IF;

    INSERT INTO amuniva.shared_expenses
        (space_id, registered_by_user_id, payer_user_id, description, expense_date, total_minor, split_method, status)
    VALUES (p_household, p_actor, p_actor, p_description, p_date, p_total, p_method, 'CONFIRMED')
    RETURNING * INTO adjustment;
    INSERT INTO amuniva.shared_expense_adjustments (expense_id, original_id, negative)
    VALUES (adjustment.id, original.id, p_negative);
    INSERT INTO amuniva.shared_expense_allocations
        (expense_id, space_id, user_id, member_order, split_parameter, amount_minor, status)
    SELECT adjustment.id, p_household, a.user_id, row_number() OVER (ORDER BY m.joined_at, m.user_id),
           a.split_parameter, a.amount_minor,
           CASE WHEN a.user_id = p_actor THEN 'PAYER' WHEN a.amount_minor = 0 THEN 'ACCEPTED' ELSE 'PENDING' END
    FROM unnest(p_members, p_parameters, p_amounts) AS a(user_id, split_parameter, amount_minor)
    JOIN amuniva.space_memberships AS m ON m.space_id = p_household AND m.user_id = a.user_id;
    PERFORM amuniva.shared_expense_post(adjustment, p_actor, p_account, p_category);
    INSERT INTO amuniva.shared_expense_payments (expense_id, space_id, payer_user_id, amount_minor)
    VALUES (adjustment.id, p_household, p_actor, p_total);
    INSERT INTO amuniva.shared_expense_events (expense_id, space_id, actor_user_id, event_type)
    VALUES (adjustment.id, p_household, p_actor, 'REGISTERED'), (adjustment.id, p_household, p_actor, 'PAYER_CONFIRMED');
    RETURN adjustment.public_id;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION amuniva.register_shared_expense_adjustment(
    uuid, uuid, uuid, boolean, uuid, uuid, text, date, bigint, text, uuid[], bigint[], bigint[]
) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION amuniva.register_shared_expense_adjustment(
    uuid, uuid, uuid, boolean, uuid, uuid, text, date, bigint, text, uuid[], bigint[], bigint[]
) TO app_runtime;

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
CREATE FUNCTION amuniva.household_reimbursement_capacity(p_household uuid, p_actor uuid, p_counterparty uuid)
RETURNS TABLE (
    counterparty_id uuid, net numeric, outgoing numeric, incoming numeric, max_payable bigint,
    open_count bigint, pair_has_membership boolean, open_limit_reached boolean,
    can_register boolean, has_payment_history boolean
)
-- The debt projection changes cardinality substantially between couples and
-- households. Replan the joins for the bound household and optional partner.
LANGUAGE sql STABLE SET search_path = pg_catalog, pg_temp
SET plan_cache_mode = force_custom_plan
AS $$
    WITH claims AS MATERIALIZED (
        SELECT c.expense_id, c.participant_id, c.amount_minor, c.settleable, c.debtor_id = p_actor AS owes,
               CASE WHEN c.debtor_id = p_actor THEN c.creditor_id ELSE c.debtor_id END AS counterparty
        FROM amuniva.shared_expense_reimbursement_claims AS c
        WHERE c.space_id = p_household AND p_actor IN (c.debtor_id, c.creditor_id)
          AND (p_counterparty IS NULL OR p_counterparty IN (c.debtor_id, c.creditor_id))
    ), applied AS MATERIALIZED (
        SELECT ap.expense_id, ap.participant_id, sum(ap.amount_minor) AS amount
        FROM amuniva.household_reimbursements AS r
        JOIN amuniva.household_reimbursement_applications AS ap ON ap.reimbursement_id = r.id
        WHERE r.household_id = p_household AND r.status <> 'CANCELLED'
          AND p_actor IN (r.debtor_id, r.creditor_id)
          AND (p_counterparty IS NULL OR p_counterparty IN (r.debtor_id, r.creditor_id))
        GROUP BY ap.expense_id, ap.participant_id
    ), positions AS (
        SELECT counterparty, settleable, owes, amount_minor, amount_minor - coalesce(applied.amount, 0) AS available
        FROM claims LEFT JOIN applied USING (expense_id, participant_id)
    ), totals AS (
        SELECT counterparty,
               sum(CASE WHEN owes THEN -amount_minor ELSE amount_minor END) AS net,
               coalesce(sum(available) FILTER (WHERE owes AND settleable), 0) AS outgoing,
               coalesce(sum(available) FILTER (WHERE NOT owes AND settleable), 0) AS incoming,
               sum(CASE WHEN owes THEN available ELSE -available END) AS open_net
        FROM positions
        GROUP BY counterparty
    ), payments AS (
        SELECT CASE WHEN debtor_id = p_actor THEN creditor_id ELSE debtor_id END AS counterparty,
               sum(CASE WHEN debtor_id = p_actor THEN amount_minor ELSE -amount_minor END)
                   FILTER (WHERE status = 'CONFIRMED') AS net,
               count(*) FILTER (WHERE status IN ('PENDING_CONFIRMATION', 'DISPUTED')) AS open_count
        FROM amuniva.household_reimbursements
        WHERE household_id = p_household AND p_actor IN (debtor_id, creditor_id)
          AND (p_counterparty IS NULL OR p_counterparty IN (debtor_id, creditor_id))
        GROUP BY 1
    ), limits AS (
        SELECT counterparty, coalesce(totals.net, 0) + coalesce(payments.net, 0) AS net,
               coalesce(outgoing, 0) AS outgoing, coalesce(incoming, 0) AS incoming,
               greatest(0, least(100000000000000, coalesce(outgoing, 0) - coalesce(incoming, 0), coalesce(open_net, 0)))::bigint AS max_payable,
               coalesce(open_count, 0) AS open_count, payments.counterparty IS NOT NULL AS has_payment_history,
               (SELECT count(*) = 2 FROM amuniva.space_memberships
                WHERE space_id = p_household AND space_kind = 'HOUSEHOLD'
                  AND user_id IN (p_actor, counterparty)) AS pair_has_membership
        FROM totals FULL JOIN payments USING (counterparty)
    ), eligibility AS (
        SELECT limits.*, open_count >= 10 AS open_limit_reached FROM limits
    )
    SELECT counterparty, net, outgoing, incoming, max_payable, open_count, pair_has_membership, open_limit_reached,
           pair_has_membership AND NOT open_limit_reached AND max_payable > 0, has_payment_history
    FROM eligibility
    WHERE p_counterparty IS NULL OR counterparty = p_counterparty;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION amuniva.household_reimbursement_capacity(uuid, uuid, uuid) FROM PUBLIC;

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION amuniva.read_household_pair_balances(p_household uuid, p_actor uuid)
RETURNS jsonb
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
    SELECT coalesce((
        SELECT jsonb_agg(jsonb_build_object(
            'counterpartyId', capacity.counterparty_id,
            'netMinor', capacity.net::bigint::text,
            'maxPayableMinor', capacity.max_payable::text,
            'openReimbursementCount', capacity.open_count,
            'canRegisterReimbursement', capacity.can_register
        ) ORDER BY capacity.counterparty_id)
        FROM amuniva.household_reimbursement_capacity(p_household, p_actor, NULL) AS capacity
        WHERE capacity.net <> 0 OR capacity.open_count > 0
    ), '[]'::jsonb)
    FROM amuniva.space_memberships
    WHERE space_id = p_household AND user_id = p_actor AND space_kind = 'HOUSEHOLD' AND status = 'ACTIVE';
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION amuniva.command_household_reimbursement(
    p_household uuid, p_actor uuid, p_id uuid, p_counterparty uuid,
    p_action text, p_account uuid, p_date date, p_amount bigint
) RETURNS uuid
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    payment amuniva.household_reimbursements%ROWTYPE;
    outgoing numeric;
    open_net numeric;
    incoming numeric;
    offset_amount bigint;
    entry_id bigint;
    original amuniva.journal_entries%ROWTYPE;
BEGIN
    PERFORM amuniva.lock_household(p_household);
    IF NOT EXISTS (
        SELECT 1 FROM amuniva.space_memberships
        WHERE space_id = p_household AND user_id = p_actor AND space_kind = 'HOUSEHOLD'
    ) THEN
        RAISE EXCEPTION 'Household unavailable' USING ERRCODE = 'AM130';
    END IF;

    IF p_action = 'REGISTER' THEN
        IF p_counterparty IS NULL OR p_counterparty = p_actor OR NOT EXISTS (
            SELECT 1 FROM amuniva.space_memberships
            WHERE space_id = p_household AND user_id = p_counterparty
        ) THEN
            RAISE EXCEPTION 'Counterparty unavailable' USING ERRCODE = 'AM130';
        END IF;

        IF (
            SELECT count(*) FROM amuniva.household_reimbursements
            WHERE household_id = p_household AND status IN ('PENDING_CONFIRMATION', 'DISPUTED')
              AND least(debtor_id, creditor_id) = least(p_actor, p_counterparty)
              AND greatest(debtor_id, creditor_id) = greatest(p_actor, p_counterparty)
        ) >= 10 THEN
            RAISE EXCEPTION 'Too many open reimbursements' USING ERRCODE = 'AM161';
        END IF;

        WITH positions AS (
            SELECT c.debtor_id, c.settleable, c.amount_minor - coalesce((
                SELECT sum(ap.amount_minor) FROM amuniva.household_reimbursement_applications AS ap
                JOIN amuniva.household_reimbursements AS r ON r.id = ap.reimbursement_id
                WHERE ap.expense_id = c.expense_id AND ap.participant_id = c.participant_id AND r.status <> 'CANCELLED'
            ), 0) AS available
            FROM amuniva.shared_expense_reimbursement_claims AS c
            WHERE c.space_id = p_household AND ((c.debtor_id = p_actor AND c.creditor_id = p_counterparty)
                OR (c.debtor_id = p_counterparty AND c.creditor_id = p_actor))
        )
        SELECT coalesce(sum(available) FILTER (WHERE debtor_id = p_actor AND settleable), 0),
               coalesce(sum(available) FILTER (WHERE debtor_id = p_counterparty AND settleable), 0),
               coalesce(sum(CASE WHEN debtor_id = p_actor THEN available ELSE -available END), 0)
        INTO outgoing, incoming, open_net FROM positions;

        IF outgoing = 0 AND incoming = 0 AND NOT EXISTS (
            SELECT 1 FROM amuniva.household_reimbursements
            WHERE household_id = p_household AND p_actor IN (debtor_id, creditor_id)
              AND p_counterparty IN (debtor_id, creditor_id)
        ) THEN
            RAISE EXCEPTION 'Counterparty unavailable' USING ERRCODE = 'AM130';
        END IF;
        IF p_amount IS NULL OR p_amount NOT BETWEEN 1 AND 100000000000000
           OR p_amount > outgoing - incoming OR p_amount > open_net THEN
            RAISE EXCEPTION 'Payment exceeds available balance' USING ERRCODE = 'AM133';
        END IF;
        offset_amount := least(greatest(incoming, 0), 100000000000000)::bigint;
        entry_id := amuniva.household_reimbursement_post(
            p_household, p_actor, p_account, p_date, p_amount, offset_amount, true
        );
        INSERT INTO amuniva.household_reimbursements
            (household_id, debtor_id, creditor_id, effective_date, amount_minor, offset_minor, outbound_entry_id)
        VALUES (p_household, p_actor, p_counterparty, p_date, p_amount, offset_amount, entry_id)
        RETURNING * INTO payment;

        WITH positions AS (
            SELECT c.expense_id, c.participant_id, c.debtor_id,
                   c.amount_minor - coalesce((
                       SELECT sum(ap.amount_minor) FROM amuniva.household_reimbursement_applications AS ap
                       JOIN amuniva.household_reimbursements AS r ON r.id = ap.reimbursement_id
                       WHERE ap.expense_id = c.expense_id AND ap.participant_id = c.participant_id AND r.status <> 'CANCELLED'
                   ), 0) AS available,
                   offset_amount::numeric + CASE WHEN c.debtor_id = p_actor THEN p_amount ELSE 0 END AS target
            FROM amuniva.shared_expense_reimbursement_claims AS c
            WHERE c.space_id = p_household AND c.settleable AND ((c.debtor_id = p_actor AND c.creditor_id = p_counterparty)
                OR (c.debtor_id = p_counterparty AND c.creditor_id = p_actor))
        ), applied AS (
            SELECT expense_id, participant_id, least(available, target -
                coalesce(sum(available) OVER (PARTITION BY debtor_id ORDER BY expense_id, participant_id
                    ROWS BETWEEN UNBOUNDED PRECEDING AND 1 PRECEDING), 0)) AS amount
            FROM positions
        )
        INSERT INTO amuniva.household_reimbursement_applications
            (reimbursement_id, expense_id, participant_id, amount_minor)
        SELECT payment.id, expense_id, participant_id, amount::bigint FROM applied WHERE amount > 0;

    ELSE
        SELECT * INTO payment FROM amuniva.household_reimbursements
        WHERE household_id = p_household AND id = p_id
          AND p_actor = CASE WHEN p_action = 'CANCEL' THEN debtor_id ELSE creditor_id END
          AND p_counterparty = CASE WHEN p_action = 'CANCEL' THEN creditor_id ELSE debtor_id END
        FOR UPDATE;
        IF NOT FOUND THEN
            RAISE EXCEPTION 'Reimbursement unavailable' USING ERRCODE = 'AM130';
        END IF;

        CASE p_action
            WHEN 'CONFIRM' THEN
                IF payment.status <> 'PENDING_CONFIRMATION' THEN
                    RAISE EXCEPTION 'Confirmation unavailable' USING ERRCODE = 'AM133';
                END IF;
                entry_id := amuniva.household_reimbursement_post(
                    p_household, p_actor, p_account, payment.effective_date,
                    payment.amount_minor, payment.offset_minor, false
                );
                payment.status := 'CONFIRMED';
            WHEN 'DISPUTE' THEN
                IF payment.status <> 'PENDING_CONFIRMATION' THEN
                    RAISE EXCEPTION 'Dispute unavailable' USING ERRCODE = 'AM133';
                END IF;
                payment.status := 'DISPUTED';
            WHEN 'CANCEL' THEN
                IF payment.status NOT IN ('PENDING_CONFIRMATION', 'DISPUTED') THEN
                    RAISE EXCEPTION 'Cancellation unavailable' USING ERRCODE = 'AM133';
                END IF;
                UPDATE amuniva.household_reimbursements SET status = 'CANCELLED' WHERE id = payment.id;
                SELECT * INTO STRICT original FROM amuniva.journal_entries WHERE id = payment.outbound_entry_id;
                SELECT id INTO STRICT entry_id FROM amuniva.reverse_journal_entry(
                    original.space_id, original.public_id, p_actor, original.effective_date
                );
                payment.status := 'CANCELLED';
            ELSE
                RAISE EXCEPTION 'Invalid reimbursement action' USING ERRCODE = 'AM132';
        END CASE;
        UPDATE amuniva.household_reimbursements SET status = payment.status WHERE id = payment.id;
    END IF;

    INSERT INTO amuniva.household_reimbursement_events (reimbursement_id, actor_id, status, journal_entry_id)
    VALUES (payment.id, p_actor, payment.status, entry_id);
    INSERT INTO amuniva.outbox_events (event_type, aggregate_type, aggregate_public_id, payload)
    VALUES ('household.reimbursement.changed', 'household_reimbursement', payment.id,
            jsonb_build_object('household_id', p_household, 'reimbursement_id', payment.id));
    RETURN payment.id;
END;
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION amuniva.shared_expense_post(
    p_expense amuniva.shared_expenses, p_actor uuid, p_account uuid, p_category uuid
) RETURNS void
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    personal_id uuid;
    account_id bigint;
    expense_account_id bigint;
    counterparty_id bigint;
    category_key bigint;
    own_minor bigint;
    other_minor bigint;
    entry_id bigint;
    account_ids bigint[] := ARRAY[]::bigint[];
    debits bigint[] := ARRAY[]::bigint[];
    credits bigint[] := ARRAY[]::bigint[];
    counterparty_key text;
    counterparty_class text;
BEGIN
    IF EXISTS (SELECT 1 FROM amuniva.shared_expense_adjustments WHERE expense_id = p_expense.id AND negative) THEN
        PERFORM amuniva.shared_expense_post_refund(p_expense, p_actor, p_account, p_category);
        RETURN;
    END IF;

    SELECT s.id INTO personal_id
    FROM amuniva.spaces AS s JOIN amuniva.space_memberships AS m
        ON m.space_id = s.id AND m.user_id = p_actor
    WHERE s.personal_owner_user_id = p_actor AND s.currency_code = 'USD'
      AND m.role = 'OWNER' AND m.status = 'ACTIVE'
    FOR SHARE OF m;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'Personal space unavailable' USING ERRCODE = 'AM107';
    END IF;

    SELECT coalesce((
        SELECT a.amount_minor FROM amuniva.shared_expense_allocations AS a
        WHERE a.expense_id = p_expense.id AND a.user_id = p_actor
    ), 0) INTO own_minor;

    IF own_minor > 0 THEN
        SELECT c.id INTO category_key FROM amuniva.transaction_categories AS c
        WHERE c.space_id = personal_id AND c.public_id = p_category AND c.active AND c.kind = 'EXPENSE'
        FOR SHARE OF c;
        IF NOT FOUND THEN
            RAISE EXCEPTION 'Expense category unavailable' USING ERRCODE = 'AM114';
        END IF;
        SELECT id INTO STRICT expense_account_id FROM amuniva.ledger_accounts
        WHERE space_id = personal_id AND system_key = 'EXPENSE';
        account_ids := array_append(account_ids, expense_account_id);
        debits := array_append(debits, own_minor);
        credits := array_append(credits, 0::bigint);
    ELSIF p_category IS NOT NULL THEN
        RAISE EXCEPTION 'No personal expense to categorize' USING ERRCODE = 'AM114';
    END IF;

    IF p_actor = p_expense.payer_user_id THEN
        SELECT a.ledger_account_id INTO account_id FROM amuniva.financial_accounts AS a
        WHERE a.id = p_account AND a.space_id = personal_id AND a.currency_code = 'USD'
          AND a.kind IN ('BANK', 'CASH', 'OTHER_ASSET', 'CREDIT_CARD') AND a.status = 'ACTIVE'
        FOR SHARE OF a;
        IF NOT FOUND THEN
            RAISE EXCEPTION 'Funding account unavailable' USING ERRCODE = 'AM113';
        END IF;
        other_minor := p_expense.total_minor - own_minor;
        counterparty_key := 'HOUSEHOLD_RECEIVABLE';
        counterparty_class := 'ASSET';
    ELSE
        other_minor := own_minor;
        counterparty_key := 'HOUSEHOLD_PAYABLE';
        counterparty_class := 'LIABILITY';
    END IF;

    IF other_minor > 0 THEN
        INSERT INTO amuniva.ledger_accounts (space_id, currency_code, name, class, system_key, counterparty_space_id)
        VALUES (personal_id, 'USD', CASE counterparty_class WHEN 'ASSET' THEN 'Por cobrar (hogar)' ELSE 'Por pagar (hogar)' END,
                counterparty_class, counterparty_key, p_expense.space_id)
        ON CONFLICT (space_id, system_key, counterparty_space_id) WHERE system_key IS NOT NULL DO NOTHING;
        SELECT id INTO STRICT counterparty_id FROM amuniva.ledger_accounts
        WHERE space_id = personal_id AND system_key = counterparty_key AND counterparty_space_id = p_expense.space_id;
        account_ids := array_append(account_ids, counterparty_id);
        debits := array_append(debits, CASE counterparty_class WHEN 'ASSET' THEN other_minor ELSE 0 END);
        credits := array_append(credits, CASE counterparty_class WHEN 'LIABILITY' THEN other_minor ELSE 0 END);
    END IF;

    IF p_actor = p_expense.payer_user_id THEN
        account_ids := array_append(account_ids, account_id);
        debits := array_append(debits, 0::bigint);
        credits := array_append(credits, p_expense.total_minor);
    END IF;

    SELECT j.id INTO STRICT entry_id FROM amuniva.post_journal_entry(
        personal_id, 'USD', 'EXPENSE', p_expense.expense_date, p_actor, account_ids, debits, credits
    ) AS j;

    INSERT INTO amuniva.shared_expense_postings
        (expense_id, household_id, actor_user_id, personal_space_id, journal_entry_id, category_id)
    VALUES (p_expense.id, p_expense.space_id, p_actor, personal_id, entry_id, category_key);
END;
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION amuniva.get_shared_expense_budget_consumption(p_space uuid, p_actor uuid, p_from date, p_to date)
RETURNS TABLE (category_id bigint, amount_minor bigint)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
    SET plan_cache_mode = force_custom_plan
AS $$
    SELECT link.category_id, consumption.amount_minor
    FROM (
        SELECT category_id, journal_entry_id, personal_space_id, actor_user_id
        FROM amuniva.shared_expense_postings
        WHERE personal_space_id = p_space AND actor_user_id = p_actor
        UNION ALL
        SELECT g.category_id, j.id, j.space_id, j.created_by_user_id
        FROM amuniva.shared_expense_gifts AS g
        JOIN amuniva.journal_entries AS j ON j.id = g.payer_entry_id
        WHERE j.space_id = p_space AND j.created_by_user_id = p_actor
    ) AS link
    JOIN LATERAL (
        SELECT j.id FROM amuniva.journal_entries AS j
        WHERE j.id = link.journal_entry_id AND j.space_id = p_space
          AND j.effective_date >= p_from AND j.effective_date < p_to
        OFFSET 0
    ) AS entry ON true
    LEFT JOIN LATERAL (
        SELECT true AS present FROM amuniva.journal_entries AS reversal
        WHERE reversal.reversal_of_id = entry.id
        LIMIT 1
    ) AS undo ON true
    JOIN LATERAL (
        SELECT posting.debit_minor - posting.credit_minor AS amount_minor
        FROM amuniva.journal_postings AS posting
        JOIN amuniva.ledger_accounts AS ledger ON ledger.id = posting.ledger_account_id AND ledger.system_key = 'EXPENSE'
        WHERE posting.journal_entry_id = entry.id AND posting.debit_minor <> posting.credit_minor
        LIMIT 1
    ) AS consumption ON true
    WHERE link.personal_space_id = p_space AND link.actor_user_id = p_actor
      AND undo.present IS NULL
      AND EXISTS (
          SELECT 1 FROM amuniva.space_memberships AS m
          WHERE m.space_id = p_space AND m.user_id = p_actor
            AND m.space_kind = 'PERSONAL' AND m.role = 'OWNER' AND m.status = 'ACTIVE'
      );
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION amuniva.guard_expense_reimbursement_change() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    IF amuniva.shared_expense_has_reimbursement(OLD.id) THEN
        RAISE EXCEPTION 'Expense has an applied reimbursement' USING ERRCODE = 'AM133';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION amuniva.can_gift_shared_expense_part(p_expense bigint, p_participant uuid)
RETURNS boolean
LANGUAGE sql STABLE SET search_path = pg_catalog, pg_temp
AS $$
    SELECT EXISTS (
        SELECT 1 FROM amuniva.shared_expenses AS e
        JOIN amuniva.shared_expense_reimbursable_allocations AS a ON a.expense_id = e.id
        LEFT JOIN amuniva.shared_expense_refund_capacity AS capacity
          ON capacity.original_id = e.id AND capacity.user_id = a.user_id
        WHERE e.id = p_expense AND a.user_id = p_participant AND a.user_id <> e.payer_user_id
          AND e.status IN ('CONFIRMED', 'DISPUTED') AND e.settlement_policy = 'REIMBURSE'
          AND a.status IN ('PENDING', 'ACCEPTED', 'REJECTED')
          AND NOT EXISTS (SELECT 1 FROM amuniva.shared_expense_adjustments WHERE expense_id = e.id)
          AND NOT EXISTS (
              SELECT 1 FROM amuniva.household_reimbursement_applications AS applied
              JOIN amuniva.household_reimbursements AS r ON r.id = applied.reimbursement_id
              WHERE applied.expense_id = e.id AND applied.participant_id = a.user_id AND r.status <> 'CANCELLED'
          )
          AND (a.amount_minor = 0 OR EXISTS (
              SELECT 1 FROM amuniva.shared_expense_postings
              WHERE expense_id = e.id AND actor_user_id = e.payer_user_id
          ))
          AND (a.status <> 'ACCEPTED' OR coalesce(capacity.available, 0) >= a.amount_minor)
    );
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION amuniva.can_gift_shared_expense_part(bigint, uuid) FROM PUBLIC;

-- +goose StatementBegin
CREATE FUNCTION amuniva.read_shared_expense_allocation_settlement_actions(
    p_household uuid, p_actor uuid, p_expense bigint, p_participant uuid
) RETURNS text[]
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
    SELECT CASE WHEN EXISTS (
        SELECT 1 FROM amuniva.shared_expenses AS e
        JOIN amuniva.space_memberships AS actor ON actor.space_id = e.space_id AND actor.user_id = p_actor
        WHERE e.id = p_expense AND e.space_id = p_household AND e.payer_user_id = p_actor
          AND actor.space_kind = 'HOUSEHOLD' AND actor.status = 'ACTIVE'
          AND amuniva.can_gift_shared_expense_part(e.id, p_participant)
    ) THEN ARRAY['FORGIVE']::text[] ELSE ARRAY[]::text[] END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION amuniva.read_shared_expense_allocation_settlement_actions(uuid, uuid, bigint, uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION amuniva.read_shared_expense_allocation_settlement_actions(uuid, uuid, bigint, uuid) TO app_runtime;

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION amuniva.command_shared_expense_gift(
    p_household uuid, p_actor uuid, p_expense uuid, p_participant uuid, p_category uuid, p_confirm boolean
) RETURNS uuid
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    expense amuniva.shared_expenses%ROWTYPE;
    allocation amuniva.shared_expense_allocations%ROWTYPE;
    personal_id uuid;
    expense_account_id bigint;
    receivable_id bigint;
    category_key bigint;
    entry_id bigint;
BEGIN
    PERFORM amuniva.lock_household(p_household);
    SELECT * INTO expense FROM amuniva.shared_expenses
    WHERE public_id = p_expense AND space_id = p_household FOR UPDATE;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'Expense unavailable' USING ERRCODE = 'AM130';
    END IF;

    SELECT * INTO allocation FROM amuniva.shared_expense_allocations
    WHERE expense_id = expense.id AND user_id = p_participant FOR UPDATE;
    IF NOT FOUND OR p_participant = expense.payer_user_id THEN
        RAISE EXCEPTION 'Allocation unavailable' USING ERRCODE = 'AM130';
    END IF;

    IF p_confirm THEN
        IF p_actor <> p_participant OR NOT EXISTS (
            SELECT 1 FROM amuniva.shared_expense_gifts
            WHERE expense_id = expense.id AND participant_id = p_actor
        ) THEN
            RAISE EXCEPTION 'Gift unavailable' USING ERRCODE = 'AM130';
        END IF;
        UPDATE amuniva.shared_expense_gifts SET confirmed_at = statement_timestamp()
        WHERE expense_id = expense.id AND participant_id = p_actor
          AND requires_confirmation AND confirmed_at IS NULL;
        IF NOT FOUND THEN
            RAISE EXCEPTION 'Gift confirmation unavailable' USING ERRCODE = 'AM133';
        END IF;
        PERFORM amuniva.shared_expense_reverse(expense.id, p_actor);
        IF expense.status = 'VOIDING' AND allocation.status = 'VOID_PENDING' THEN
            UPDATE amuniva.shared_expense_allocations SET status = 'VOIDED'
            WHERE expense_id = expense.id AND user_id = p_actor;
            INSERT INTO amuniva.shared_expense_events (expense_id, space_id, actor_user_id, event_type)
            VALUES (expense.id, p_household, p_actor, 'ALLOCATION_VOID_CONFIRMED');
            IF NOT EXISTS (
                SELECT 1 FROM amuniva.shared_expense_allocations WHERE expense_id = expense.id AND status = 'VOID_PENDING'
            ) THEN
                UPDATE amuniva.shared_expenses SET status = 'VOIDED' WHERE id = expense.id;
                INSERT INTO amuniva.shared_expense_events (expense_id, space_id, actor_user_id, event_type)
                VALUES (expense.id, p_household, p_actor, 'VOID_COMPLETED');
            END IF;
        END IF;
    ELSE
        IF p_actor <> expense.payer_user_id OR NOT EXISTS (
            SELECT 1 FROM amuniva.space_memberships
            WHERE space_id = p_household AND user_id = p_actor AND status = 'ACTIVE'
        ) THEN
            RAISE EXCEPTION 'Expense unavailable' USING ERRCODE = 'AM130';
        END IF;
        IF NOT amuniva.can_gift_shared_expense_part(expense.id, p_participant) THEN
            RAISE EXCEPTION 'Gift unavailable in current state' USING ERRCODE = 'AM133';
        END IF;
        IF allocation.amount_minor > 0 THEN
            SELECT s.id INTO personal_id
            FROM amuniva.spaces AS s JOIN amuniva.space_memberships AS m
                ON m.space_id = s.id AND m.user_id = p_actor
            WHERE s.personal_owner_user_id = p_actor AND s.currency_code = 'USD'
              AND m.role = 'OWNER' AND m.status = 'ACTIVE' FOR SHARE OF m;
            SELECT id INTO category_key FROM amuniva.transaction_categories
            WHERE space_id = personal_id AND public_id = p_category AND active AND kind = 'EXPENSE'
            FOR SHARE;
            IF NOT FOUND THEN
                RAISE EXCEPTION 'Category unavailable' USING ERRCODE = 'AM114';
            END IF;
            SELECT id INTO STRICT expense_account_id FROM amuniva.ledger_accounts
            WHERE space_id = personal_id AND system_key = 'EXPENSE';
            SELECT id INTO STRICT receivable_id FROM amuniva.ledger_accounts
            WHERE space_id = personal_id AND system_key = 'HOUSEHOLD_RECEIVABLE' AND counterparty_space_id = p_household;
            SELECT id INTO STRICT entry_id FROM amuniva.post_journal_entry(
                personal_id, 'USD', 'EXPENSE', expense.expense_date, p_actor,
                ARRAY[expense_account_id, receivable_id],
                ARRAY[allocation.amount_minor, 0::bigint], ARRAY[0::bigint, allocation.amount_minor]
            );
        END IF;
        INSERT INTO amuniva.shared_expense_gifts (expense_id, participant_id, marked_by, payer_entry_id, category_id, requires_confirmation)
        VALUES (expense.id, p_participant, p_actor, entry_id, category_key, allocation.status = 'ACCEPTED' AND allocation.amount_minor > 0);
    END IF;

    INSERT INTO amuniva.outbox_events (event_type, aggregate_type, aggregate_public_id, payload)
    VALUES ('household.shared_expense.gift_changed', 'shared_expense', p_expense,
            jsonb_build_object('household_id', p_household, 'expense_id', p_expense, 'participant_id', p_participant));
    RETURN p_expense;
END;
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION amuniva.guard_adjustment_floor() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    original_key bigint;
BEGIN
    IF TG_TABLE_NAME = 'shared_expense_gifts' THEN
        original_key := NEW.expense_id;
    ELSE
        SELECT original_id INTO original_key FROM amuniva.shared_expense_adjustments
        WHERE expense_id = NEW.id AND NOT negative;
    END IF;
    IF EXISTS (
        SELECT 1 FROM amuniva.shared_expense_refund_capacity
        WHERE original_id = original_key AND available < 0
    ) THEN
        RAISE EXCEPTION 'Adjustment would make an allocation negative' USING ERRCODE = 'AM133';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION amuniva.guard_adjustment_floor() FROM PUBLIC;
CREATE TRIGGER guard_gift_refund_floor AFTER INSERT ON amuniva.shared_expense_gifts
    FOR EACH ROW EXECUTE FUNCTION amuniva.guard_adjustment_floor();
CREATE TRIGGER guard_adjustment_floor AFTER UPDATE OF status ON amuniva.shared_expenses
    FOR EACH ROW WHEN (OLD.status IN ('CONFIRMED', 'DISPUTED') AND NEW.status IN ('DISPUTED', 'VOIDING'))
    EXECUTE FUNCTION amuniva.guard_adjustment_floor();

-- +goose Down
SET LOCAL lock_timeout = '5s';
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM amuniva.shared_expense_adjustments) THEN
        RAISE EXCEPTION 'Adjustment history exists; use a forward migration';
    END IF;
END;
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
        SELECT e.space_id AS household_id,
               CASE WHEN e.payer_user_id = p_actor THEN a.user_id ELSE e.payer_user_id END AS counterparty_id,
               CASE WHEN e.payer_user_id = p_actor THEN a.amount_minor ELSE -a.amount_minor END AS amount
        FROM homes
        JOIN amuniva.shared_expenses AS e ON e.space_id = homes.space_id
        JOIN amuniva.shared_expense_reimbursable_allocations AS a ON a.expense_id = e.id
        WHERE e.status = 'CONFIRMED' AND e.settlement_policy = 'REIMBURSE'
          AND a.status = 'ACCEPTED' AND p_actor IN (e.payer_user_id, a.user_id)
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
CREATE OR REPLACE FUNCTION amuniva.read_household_pair_balances(p_household uuid, p_actor uuid)
RETURNS jsonb
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
    WITH actor AS (
        SELECT space_id FROM amuniva.space_memberships
        WHERE space_id = p_household AND user_id = p_actor
          AND space_kind = 'HOUSEHOLD' AND status = 'ACTIVE'
    ), positions AS (
        SELECT CASE WHEN e.payer_user_id = p_actor THEN a.user_id ELSE e.payer_user_id END AS counterparty,
               CASE WHEN e.payer_user_id = p_actor THEN a.amount_minor ELSE -a.amount_minor END AS amount
        FROM actor
        JOIN amuniva.shared_expenses AS e ON e.space_id = actor.space_id
        JOIN amuniva.shared_expense_reimbursable_allocations AS a ON a.expense_id = e.id
        WHERE e.status = 'CONFIRMED' AND e.settlement_policy = 'REIMBURSE'
          AND a.status = 'ACCEPTED' AND a.user_id <> e.payer_user_id
          AND p_actor IN (a.user_id, e.payer_user_id)
        UNION ALL
        SELECT CASE WHEN r.debtor_id = p_actor THEN r.creditor_id ELSE r.debtor_id END,
               CASE WHEN r.debtor_id = p_actor THEN r.amount_minor ELSE -r.amount_minor END
        FROM actor JOIN amuniva.household_reimbursements AS r ON r.household_id = actor.space_id
        WHERE r.status = 'CONFIRMED' AND p_actor IN (r.debtor_id, r.creditor_id)
    ), totals AS (
        SELECT counterparty, sum(amount) AS net FROM positions
        GROUP BY counterparty HAVING sum(amount) <> 0
    )
    SELECT coalesce((
        SELECT jsonb_agg(jsonb_build_object(
            'counterpartyId', counterparty,
            'netMinor', net::bigint::text
        ) ORDER BY counterparty) FROM totals
    ), '[]'::jsonb)
    FROM actor;
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION amuniva.command_household_reimbursement(
    p_household uuid, p_actor uuid, p_id uuid, p_counterparty uuid,
    p_action text, p_account uuid, p_date date, p_amount bigint
) RETURNS uuid
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    payment amuniva.household_reimbursements%ROWTYPE;
    outgoing numeric;
    incoming numeric;
    offset_amount bigint;
    entry_id bigint;
    original amuniva.journal_entries%ROWTYPE;
BEGIN
    PERFORM amuniva.lock_household(p_household);
    IF NOT EXISTS (
        SELECT 1 FROM amuniva.space_memberships
        WHERE space_id = p_household AND user_id = p_actor AND space_kind = 'HOUSEHOLD'
    ) THEN
        RAISE EXCEPTION 'Household unavailable' USING ERRCODE = 'AM130';
    END IF;

    IF p_action = 'REGISTER' THEN
        IF p_counterparty IS NULL OR p_counterparty = p_actor OR NOT EXISTS (
            SELECT 1 FROM amuniva.space_memberships
            WHERE space_id = p_household AND user_id = p_counterparty
        ) THEN
            RAISE EXCEPTION 'Counterparty unavailable' USING ERRCODE = 'AM130';
        END IF;

        WITH positions AS (
            SELECT a.user_id, a.amount_minor - coalesce((
                SELECT sum(ap.amount_minor) FROM amuniva.household_reimbursement_applications AS ap
                JOIN amuniva.household_reimbursements AS r ON r.id = ap.reimbursement_id
                WHERE ap.expense_id = a.expense_id AND ap.participant_id = a.user_id AND r.status <> 'CANCELLED'
            ), 0) AS available
            FROM amuniva.shared_expenses AS e
            JOIN amuniva.shared_expense_reimbursable_allocations AS a ON a.expense_id = e.id
            WHERE e.space_id = p_household AND e.status = 'CONFIRMED' AND e.settlement_policy = 'REIMBURSE'
              AND a.status = 'ACCEPTED'
              AND ((a.user_id = p_actor AND e.payer_user_id = p_counterparty)
                OR (a.user_id = p_counterparty AND e.payer_user_id = p_actor))
        )
        SELECT coalesce(sum(available) FILTER (WHERE user_id = p_actor), 0),
               coalesce(sum(available) FILTER (WHERE user_id = p_counterparty), 0)
        INTO outgoing, incoming FROM positions;

        IF outgoing = 0 AND incoming = 0 AND NOT EXISTS (
            SELECT 1 FROM amuniva.household_reimbursements
            WHERE household_id = p_household AND p_actor IN (debtor_id, creditor_id)
              AND p_counterparty IN (debtor_id, creditor_id)
        ) THEN
            RAISE EXCEPTION 'Counterparty unavailable' USING ERRCODE = 'AM130';
        END IF;
        IF p_amount IS NULL OR p_amount NOT BETWEEN 1 AND 100000000000000
           OR p_amount > outgoing - incoming OR p_amount > outgoing THEN
            RAISE EXCEPTION 'Payment exceeds available balance' USING ERRCODE = 'AM133';
        END IF;
        offset_amount := least(greatest(incoming, 0), 100000000000000)::bigint;
        entry_id := amuniva.household_reimbursement_post(
            p_household, p_actor, p_account, p_date, p_amount, offset_amount, true
        );
        INSERT INTO amuniva.household_reimbursements
            (household_id, debtor_id, creditor_id, effective_date, amount_minor, offset_minor, outbound_entry_id)
        VALUES (p_household, p_actor, p_counterparty, p_date, p_amount, offset_amount, entry_id)
        RETURNING * INTO payment;

        WITH positions AS (
            SELECT a.expense_id, a.user_id,
                   a.amount_minor - coalesce((
                       SELECT sum(ap.amount_minor) FROM amuniva.household_reimbursement_applications AS ap
                       JOIN amuniva.household_reimbursements AS r ON r.id = ap.reimbursement_id
                       WHERE ap.expense_id = a.expense_id AND ap.participant_id = a.user_id AND r.status <> 'CANCELLED'
                   ), 0) AS available,
                   offset_amount::numeric + CASE WHEN a.user_id = p_actor THEN p_amount ELSE 0 END AS target
            FROM amuniva.shared_expenses AS e
            JOIN amuniva.shared_expense_reimbursable_allocations AS a ON a.expense_id = e.id
            WHERE e.space_id = p_household AND e.status = 'CONFIRMED' AND e.settlement_policy = 'REIMBURSE'
              AND a.status = 'ACCEPTED'
              AND ((a.user_id = p_actor AND e.payer_user_id = p_counterparty)
                OR (a.user_id = p_counterparty AND e.payer_user_id = p_actor))
        ), applied AS (
            SELECT expense_id, user_id, least(available, target -
                coalesce(sum(available) OVER (PARTITION BY user_id ORDER BY expense_id
                    ROWS BETWEEN UNBOUNDED PRECEDING AND 1 PRECEDING), 0)) AS amount
            FROM positions
        )
        INSERT INTO amuniva.household_reimbursement_applications
            (reimbursement_id, expense_id, participant_id, amount_minor)
        SELECT payment.id, expense_id, user_id, amount::bigint FROM applied WHERE amount > 0;

    ELSE
        SELECT * INTO payment FROM amuniva.household_reimbursements
        WHERE household_id = p_household AND id = p_id
          AND p_actor = CASE WHEN p_action = 'CANCEL' THEN debtor_id ELSE creditor_id END
          AND p_counterparty = CASE WHEN p_action = 'CANCEL' THEN creditor_id ELSE debtor_id END
        FOR UPDATE;
        IF NOT FOUND THEN
            RAISE EXCEPTION 'Reimbursement unavailable' USING ERRCODE = 'AM130';
        END IF;

        CASE p_action
            WHEN 'CONFIRM' THEN
                IF payment.status <> 'PENDING_CONFIRMATION' THEN
                    RAISE EXCEPTION 'Confirmation unavailable' USING ERRCODE = 'AM133';
                END IF;
                entry_id := amuniva.household_reimbursement_post(
                    p_household, p_actor, p_account, payment.effective_date,
                    payment.amount_minor, payment.offset_minor, false
                );
                payment.status := 'CONFIRMED';
            WHEN 'DISPUTE' THEN
                IF payment.status <> 'PENDING_CONFIRMATION' THEN
                    RAISE EXCEPTION 'Dispute unavailable' USING ERRCODE = 'AM133';
                END IF;
                payment.status := 'DISPUTED';
            WHEN 'CANCEL' THEN
                IF payment.status NOT IN ('PENDING_CONFIRMATION', 'DISPUTED') THEN
                    RAISE EXCEPTION 'Cancellation unavailable' USING ERRCODE = 'AM133';
                END IF;
                SELECT * INTO STRICT original FROM amuniva.journal_entries WHERE id = payment.outbound_entry_id;
                SELECT id INTO STRICT entry_id FROM amuniva.reverse_journal_entry(
                    original.space_id, original.public_id, p_actor, original.effective_date
                );
                payment.status := 'CANCELLED';
            ELSE
                RAISE EXCEPTION 'Invalid reimbursement action' USING ERRCODE = 'AM132';
        END CASE;
        UPDATE amuniva.household_reimbursements SET status = payment.status WHERE id = payment.id;
    END IF;

    INSERT INTO amuniva.household_reimbursement_events (reimbursement_id, actor_id, status, journal_entry_id)
    VALUES (payment.id, p_actor, payment.status, entry_id);
    INSERT INTO amuniva.outbox_events (event_type, aggregate_type, aggregate_public_id, payload)
    VALUES ('household.reimbursement.changed', 'household_reimbursement', payment.id,
            jsonb_build_object('household_id', p_household, 'reimbursement_id', payment.id));
    RETURN payment.id;
END;
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION amuniva.shared_expense_post(
    p_expense amuniva.shared_expenses, p_actor uuid, p_account uuid, p_category uuid
) RETURNS void
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    personal_id uuid;
    account_id bigint;
    expense_account_id bigint;
    counterparty_id bigint;
    category_key bigint;
    own_minor bigint;
    other_minor bigint;
    entry_id bigint;
    account_ids bigint[] := ARRAY[]::bigint[];
    debits bigint[] := ARRAY[]::bigint[];
    credits bigint[] := ARRAY[]::bigint[];
    counterparty_key text;
    counterparty_class text;
BEGIN
    SELECT s.id INTO personal_id
    FROM amuniva.spaces AS s JOIN amuniva.space_memberships AS m
        ON m.space_id = s.id AND m.user_id = p_actor
    WHERE s.personal_owner_user_id = p_actor AND s.currency_code = 'USD'
      AND m.role = 'OWNER' AND m.status = 'ACTIVE'
    FOR SHARE OF m;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'Personal space unavailable' USING ERRCODE = 'AM107';
    END IF;

    SELECT coalesce((
        SELECT a.amount_minor FROM amuniva.shared_expense_allocations AS a
        WHERE a.expense_id = p_expense.id AND a.user_id = p_actor
    ), 0) INTO own_minor;

    IF own_minor > 0 THEN
        SELECT c.id INTO category_key FROM amuniva.transaction_categories AS c
        WHERE c.space_id = personal_id AND c.public_id = p_category AND c.active AND c.kind = 'EXPENSE'
        FOR SHARE OF c;
        IF NOT FOUND THEN
            RAISE EXCEPTION 'Expense category unavailable' USING ERRCODE = 'AM114';
        END IF;
        SELECT id INTO STRICT expense_account_id FROM amuniva.ledger_accounts
        WHERE space_id = personal_id AND system_key = 'EXPENSE';
        account_ids := array_append(account_ids, expense_account_id);
        debits := array_append(debits, own_minor);
        credits := array_append(credits, 0::bigint);
    ELSIF p_category IS NOT NULL THEN
        RAISE EXCEPTION 'No personal expense to categorize' USING ERRCODE = 'AM114';
    END IF;

    IF p_actor = p_expense.payer_user_id THEN
        SELECT a.ledger_account_id INTO account_id FROM amuniva.financial_accounts AS a
        WHERE a.id = p_account AND a.space_id = personal_id AND a.currency_code = 'USD'
          AND a.kind IN ('BANK', 'CASH', 'OTHER_ASSET', 'CREDIT_CARD') AND a.status = 'ACTIVE'
        FOR SHARE OF a;
        IF NOT FOUND THEN
            RAISE EXCEPTION 'Funding account unavailable' USING ERRCODE = 'AM113';
        END IF;
        other_minor := p_expense.total_minor - own_minor;
        counterparty_key := 'HOUSEHOLD_RECEIVABLE';
        counterparty_class := 'ASSET';
    ELSE
        other_minor := own_minor;
        counterparty_key := 'HOUSEHOLD_PAYABLE';
        counterparty_class := 'LIABILITY';
    END IF;

    IF other_minor > 0 THEN
        INSERT INTO amuniva.ledger_accounts (space_id, currency_code, name, class, system_key, counterparty_space_id)
        VALUES (personal_id, 'USD', CASE counterparty_class WHEN 'ASSET' THEN 'Por cobrar (hogar)' ELSE 'Por pagar (hogar)' END,
                counterparty_class, counterparty_key, p_expense.space_id)
        ON CONFLICT (space_id, system_key, counterparty_space_id) WHERE system_key IS NOT NULL DO NOTHING;
        SELECT id INTO STRICT counterparty_id FROM amuniva.ledger_accounts
        WHERE space_id = personal_id AND system_key = counterparty_key AND counterparty_space_id = p_expense.space_id;
        account_ids := array_append(account_ids, counterparty_id);
        debits := array_append(debits, CASE counterparty_class WHEN 'ASSET' THEN other_minor ELSE 0 END);
        credits := array_append(credits, CASE counterparty_class WHEN 'LIABILITY' THEN other_minor ELSE 0 END);
    END IF;

    IF p_actor = p_expense.payer_user_id THEN
        account_ids := array_append(account_ids, account_id);
        debits := array_append(debits, 0::bigint);
        credits := array_append(credits, p_expense.total_minor);
    END IF;

    SELECT j.id INTO STRICT entry_id FROM amuniva.post_journal_entry(
        personal_id, 'USD', 'EXPENSE', p_expense.expense_date, p_actor, account_ids, debits, credits
    ) AS j;

    INSERT INTO amuniva.shared_expense_postings
        (expense_id, household_id, actor_user_id, personal_space_id, journal_entry_id, category_id)
    VALUES (p_expense.id, p_expense.space_id, p_actor, personal_id, entry_id, category_key);
END;
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION amuniva.get_shared_expense_budget_consumption(p_space uuid, p_actor uuid, p_from date, p_to date)
RETURNS TABLE (category_id bigint, amount_minor bigint)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
    SET plan_cache_mode = force_custom_plan
AS $$
    SELECT link.category_id, consumption.debit_minor
    FROM (
        SELECT category_id, journal_entry_id, personal_space_id, actor_user_id
        FROM amuniva.shared_expense_postings
        WHERE personal_space_id = p_space AND actor_user_id = p_actor
        UNION ALL
        SELECT g.category_id, j.id, j.space_id, j.created_by_user_id
        FROM amuniva.shared_expense_gifts AS g
        JOIN amuniva.journal_entries AS j ON j.id = g.payer_entry_id
        WHERE j.space_id = p_space AND j.created_by_user_id = p_actor
    ) AS link
    JOIN LATERAL (
        SELECT j.id FROM amuniva.journal_entries AS j
        WHERE j.id = link.journal_entry_id AND j.space_id = p_space
          AND j.effective_date >= p_from AND j.effective_date < p_to
        OFFSET 0
    ) AS entry ON true
    LEFT JOIN LATERAL (
        SELECT true AS present FROM amuniva.journal_entries AS reversal
        WHERE reversal.reversal_of_id = entry.id
        LIMIT 1
    ) AS undo ON true
    JOIN LATERAL (
        SELECT posting.debit_minor
        FROM amuniva.journal_postings AS posting
        JOIN amuniva.ledger_accounts AS ledger ON ledger.id = posting.ledger_account_id AND ledger.system_key = 'EXPENSE'
        WHERE posting.journal_entry_id = entry.id AND posting.debit_minor > 0
        LIMIT 1
    ) AS consumption ON true
    WHERE link.personal_space_id = p_space AND link.actor_user_id = p_actor
      AND undo.present IS NULL
      AND EXISTS (
          SELECT 1 FROM amuniva.space_memberships AS m
          WHERE m.space_id = p_space AND m.user_id = p_actor
            AND m.space_kind = 'PERSONAL' AND m.role = 'OWNER' AND m.status = 'ACTIVE'
      );
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION amuniva.guard_expense_reimbursement_change() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    IF amuniva.shared_expense_has_reimbursement(OLD.id) THEN
        RAISE EXCEPTION 'Expense has an applied reimbursement' USING ERRCODE = 'AM133';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION amuniva.command_shared_expense_gift(
    p_household uuid, p_actor uuid, p_expense uuid, p_participant uuid, p_category uuid, p_confirm boolean
) RETURNS uuid
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    expense amuniva.shared_expenses%ROWTYPE;
    allocation amuniva.shared_expense_allocations%ROWTYPE;
    personal_id uuid;
    expense_account_id bigint;
    receivable_id bigint;
    category_key bigint;
    entry_id bigint;
BEGIN
    PERFORM amuniva.lock_household(p_household);
    SELECT * INTO expense FROM amuniva.shared_expenses
    WHERE public_id = p_expense AND space_id = p_household FOR UPDATE;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'Expense unavailable' USING ERRCODE = 'AM130';
    END IF;

    SELECT * INTO allocation FROM amuniva.shared_expense_allocations
    WHERE expense_id = expense.id AND user_id = p_participant FOR UPDATE;
    IF NOT FOUND OR p_participant = expense.payer_user_id THEN
        RAISE EXCEPTION 'Allocation unavailable' USING ERRCODE = 'AM130';
    END IF;

    IF p_confirm THEN
        IF p_actor <> p_participant OR NOT EXISTS (
            SELECT 1 FROM amuniva.shared_expense_gifts
            WHERE expense_id = expense.id AND participant_id = p_actor
        ) THEN
            RAISE EXCEPTION 'Gift unavailable' USING ERRCODE = 'AM130';
        END IF;
        UPDATE amuniva.shared_expense_gifts SET confirmed_at = statement_timestamp()
        WHERE expense_id = expense.id AND participant_id = p_actor
          AND requires_confirmation AND confirmed_at IS NULL;
        IF NOT FOUND THEN
            RAISE EXCEPTION 'Gift confirmation unavailable' USING ERRCODE = 'AM133';
        END IF;
        PERFORM amuniva.shared_expense_reverse(expense.id, p_actor);
        IF expense.status = 'VOIDING' AND allocation.status = 'VOID_PENDING' THEN
            UPDATE amuniva.shared_expense_allocations SET status = 'VOIDED'
            WHERE expense_id = expense.id AND user_id = p_actor;
            INSERT INTO amuniva.shared_expense_events (expense_id, space_id, actor_user_id, event_type)
            VALUES (expense.id, p_household, p_actor, 'ALLOCATION_VOID_CONFIRMED');
            IF NOT EXISTS (
                SELECT 1 FROM amuniva.shared_expense_allocations WHERE expense_id = expense.id AND status = 'VOID_PENDING'
            ) THEN
                UPDATE amuniva.shared_expenses SET status = 'VOIDED' WHERE id = expense.id;
                INSERT INTO amuniva.shared_expense_events (expense_id, space_id, actor_user_id, event_type)
                VALUES (expense.id, p_household, p_actor, 'VOID_COMPLETED');
            END IF;
        END IF;
    ELSE
        IF p_actor <> expense.payer_user_id OR NOT EXISTS (
            SELECT 1 FROM amuniva.space_memberships
            WHERE space_id = p_household AND user_id = p_actor AND status = 'ACTIVE'
        ) THEN
            RAISE EXCEPTION 'Expense unavailable' USING ERRCODE = 'AM130';
        END IF;
        IF expense.status NOT IN ('CONFIRMED', 'DISPUTED')
           OR allocation.status NOT IN ('PENDING', 'ACCEPTED', 'REJECTED')
           OR EXISTS (
               SELECT 1 FROM amuniva.shared_expense_gifts
               WHERE expense_id = expense.id AND participant_id = p_participant
           ) OR EXISTS (
               SELECT 1 FROM amuniva.household_reimbursement_applications AS a
               JOIN amuniva.household_reimbursements AS r ON r.id = a.reimbursement_id
               WHERE a.expense_id = expense.id AND a.participant_id = p_participant AND r.status <> 'CANCELLED'
           ) THEN
            RAISE EXCEPTION 'Gift unavailable in current state' USING ERRCODE = 'AM133';
        END IF;
        IF allocation.amount_minor > 0 THEN
            IF NOT EXISTS (
                SELECT 1 FROM amuniva.shared_expense_postings
                WHERE expense_id = expense.id AND actor_user_id = p_actor
            ) THEN
                RAISE EXCEPTION 'Original funding unavailable' USING ERRCODE = 'AM133';
            END IF;
            SELECT s.id INTO personal_id
            FROM amuniva.spaces AS s JOIN amuniva.space_memberships AS m
                ON m.space_id = s.id AND m.user_id = p_actor
            WHERE s.personal_owner_user_id = p_actor AND s.currency_code = 'USD'
              AND m.role = 'OWNER' AND m.status = 'ACTIVE' FOR SHARE OF m;
            SELECT id INTO category_key FROM amuniva.transaction_categories
            WHERE space_id = personal_id AND public_id = p_category AND active AND kind = 'EXPENSE'
            FOR SHARE;
            IF NOT FOUND THEN
                RAISE EXCEPTION 'Category unavailable' USING ERRCODE = 'AM114';
            END IF;
            SELECT id INTO STRICT expense_account_id FROM amuniva.ledger_accounts
            WHERE space_id = personal_id AND system_key = 'EXPENSE';
            SELECT id INTO STRICT receivable_id FROM amuniva.ledger_accounts
            WHERE space_id = personal_id AND system_key = 'HOUSEHOLD_RECEIVABLE' AND counterparty_space_id = p_household;
            SELECT id INTO STRICT entry_id FROM amuniva.post_journal_entry(
                personal_id, 'USD', 'EXPENSE', expense.expense_date, p_actor,
                ARRAY[expense_account_id, receivable_id],
                ARRAY[allocation.amount_minor, 0::bigint], ARRAY[0::bigint, allocation.amount_minor]
            );
        END IF;
        INSERT INTO amuniva.shared_expense_gifts (expense_id, participant_id, marked_by, payer_entry_id, category_id, requires_confirmation)
        VALUES (expense.id, p_participant, p_actor, entry_id, category_key, allocation.status = 'ACCEPTED' AND allocation.amount_minor > 0);
    END IF;

    INSERT INTO amuniva.outbox_events (event_type, aggregate_type, aggregate_public_id, payload)
    VALUES ('household.shared_expense.gift_changed', 'shared_expense', p_expense,
            jsonb_build_object('household_id', p_household, 'expense_id', p_expense, 'participant_id', p_participant));
    RETURN p_expense;
END;
$$;
-- +goose StatementEnd
DROP FUNCTION amuniva.register_shared_expense_adjustment(uuid, uuid, uuid, boolean, uuid, uuid, text, date, bigint, text, uuid[], bigint[], bigint[]);
DROP FUNCTION amuniva.shared_expense_post_refund(amuniva.shared_expenses, uuid, uuid, uuid);
DROP TRIGGER guard_gift_refund_floor ON amuniva.shared_expense_gifts;
DROP TRIGGER guard_adjustment_floor ON amuniva.shared_expenses;
DROP FUNCTION amuniva.guard_adjustment_floor();
DROP FUNCTION amuniva.household_reimbursement_capacity(uuid, uuid, uuid);
DROP VIEW amuniva.shared_expense_reimbursement_claims;
DROP FUNCTION amuniva.read_shared_expense_refund_split(uuid, uuid, uuid);
DROP FUNCTION amuniva.read_shared_expense_allocation_settlement_actions(uuid, uuid, bigint, uuid);
DROP FUNCTION amuniva.can_gift_shared_expense_part(bigint, uuid);
DROP VIEW amuniva.shared_expense_refund_capacity;
DROP TABLE amuniva.shared_expense_adjustments;
