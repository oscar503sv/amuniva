-- +goose Up
SET LOCAL lock_timeout = '5s';

CREATE TABLE amuniva.shared_expense_gifts (
    expense_id bigint NOT NULL,
    participant_id uuid NOT NULL,
    marked_by uuid NOT NULL REFERENCES amuniva.users(id),
    payer_entry_id bigint UNIQUE REFERENCES amuniva.journal_entries(id),
    category_id bigint REFERENCES amuniva.transaction_categories(id),
    marked_at timestamptz NOT NULL DEFAULT now(),
    requires_confirmation boolean NOT NULL,
    confirmed_at timestamptz,
    PRIMARY KEY (expense_id, participant_id),
    FOREIGN KEY (expense_id, participant_id) REFERENCES amuniva.shared_expense_allocations(expense_id, user_id),
    CHECK ((payer_entry_id IS NULL) = (category_id IS NULL)),
    CHECK (requires_confirmation OR confirmed_at IS NULL)
);
CREATE INDEX shared_expense_gifts_marker_idx ON amuniva.shared_expense_gifts (marked_by);
CREATE INDEX shared_expense_gifts_participant_idx ON amuniva.shared_expense_gifts (participant_id, expense_id);
CREATE INDEX shared_expense_gifts_category_idx ON amuniva.shared_expense_gifts (category_id);
GRANT SELECT (expense_id, participant_id, requires_confirmation, confirmed_at) ON amuniva.shared_expense_gifts TO app_runtime;

-- +goose StatementBegin
CREATE FUNCTION amuniva.command_shared_expense_gift(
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
REVOKE ALL ON FUNCTION amuniva.command_shared_expense_gift(uuid, uuid, uuid, uuid, uuid, boolean) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION amuniva.command_shared_expense_gift(uuid, uuid, uuid, uuid, uuid, boolean) TO app_runtime;


CREATE VIEW amuniva.shared_expense_reimbursable_allocations AS
SELECT a.* FROM amuniva.shared_expense_allocations AS a
WHERE NOT EXISTS (
    SELECT 1 FROM amuniva.shared_expense_gifts AS gift
    WHERE gift.expense_id = a.expense_id AND gift.participant_id = a.user_id
);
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
CREATE OR REPLACE FUNCTION amuniva.guard_shared_expense_reversal() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    IF EXISTS (
        SELECT 1 FROM amuniva.shared_expense_postings AS p
        JOIN amuniva.shared_expenses AS e ON e.id = p.expense_id
        LEFT JOIN amuniva.shared_expense_allocations AS a
            ON a.expense_id = p.expense_id AND a.user_id = p.actor_user_id
        WHERE p.journal_entry_id = NEW.reversal_of_id
          AND NOT EXISTS (
              SELECT 1 FROM amuniva.shared_expense_gifts AS gift
              WHERE gift.expense_id = p.expense_id AND gift.participant_id = p.actor_user_id
                AND gift.confirmed_at IS NOT NULL
          )
          AND NOT (e.status IN ('VOIDING', 'VOIDED')
              AND (p.actor_user_id = e.payer_user_id OR a.status IS NOT DISTINCT FROM 'VOIDED'))
    ) THEN
        RAISE EXCEPTION 'Use shared expense cancellation to reverse this entry' USING ERRCODE = 'AM131';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION amuniva.shared_expense_reverse(p_expense_id bigint, p_actor uuid) RETURNS void
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    original record;
    gift_entry record;
BEGIN
    SELECT p.personal_space_id, j.public_id, j.effective_date INTO original
    FROM amuniva.shared_expense_postings AS p
    JOIN amuniva.journal_entries AS j ON j.id = p.journal_entry_id
    JOIN amuniva.space_memberships AS m ON m.space_id = p.personal_space_id AND m.user_id = p_actor
    WHERE p.expense_id = p_expense_id AND p.actor_user_id = p_actor
      AND NOT EXISTS (SELECT 1 FROM amuniva.journal_entries AS r WHERE r.reversal_of_id = j.id)
      AND m.status = 'ACTIVE' AND m.role = 'OWNER'
    FOR SHARE OF m;
    IF FOUND THEN
        FOR gift_entry IN
            SELECT j.public_id, j.effective_date
            FROM amuniva.shared_expense_gifts AS g
            JOIN amuniva.journal_entries AS j ON j.id = g.payer_entry_id
            WHERE g.expense_id = p_expense_id AND j.created_by_user_id = p_actor
            ORDER BY j.id
        LOOP
            PERFORM amuniva.reverse_journal_entry(original.personal_space_id, gift_entry.public_id, p_actor, gift_entry.effective_date);
        END LOOP;
        PERFORM amuniva.reverse_journal_entry(original.personal_space_id, original.public_id, p_actor, original.effective_date);
        UPDATE amuniva.shared_expense_gifts SET confirmed_at = statement_timestamp()
        WHERE expense_id = p_expense_id AND participant_id = p_actor
          AND requires_confirmation AND confirmed_at IS NULL;
    ELSIF EXISTS (
        SELECT 1 FROM amuniva.shared_expense_postings WHERE expense_id = p_expense_id AND actor_user_id = p_actor
          AND NOT EXISTS (SELECT 1 FROM amuniva.journal_entries AS r WHERE r.reversal_of_id = journal_entry_id)
    ) THEN
        RAISE EXCEPTION 'Personal space unavailable' USING ERRCODE = 'AM107';
    END IF;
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
CREATE OR REPLACE FUNCTION amuniva.command_shared_expense(
    p_household uuid, p_actor uuid, p_expense uuid, p_action text,
    p_account uuid, p_category uuid,
    p_payer uuid, p_description text, p_date date, p_total bigint, p_method text,
    p_members uuid[], p_parameters bigint[], p_amounts bigint[]
) RETURNS uuid
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    expense amuniva.shared_expenses%ROWTYPE;
    allocation amuniva.shared_expense_allocations%ROWTYPE;
    event text;
BEGIN
    -- Use a separate statement so READ COMMITTED rechecks membership with a
    -- fresh snapshot after waiting for a concurrent household mutation.
    PERFORM amuniva.lock_household(p_household);
    IF NOT EXISTS (
        SELECT 1 FROM amuniva.space_memberships
        WHERE space_id = p_household AND user_id = p_actor AND space_kind = 'HOUSEHOLD' AND status = 'ACTIVE'
    ) THEN
        RAISE EXCEPTION 'Household unavailable' USING ERRCODE = 'AM130';
    END IF;

    IF p_action = 'REGISTER' THEN
        IF NOT EXISTS (
            SELECT 1 FROM amuniva.space_memberships
            WHERE space_id = p_household AND user_id = p_payer AND status = 'ACTIVE'
        ) OR coalesce(cardinality(p_members), 0) NOT BETWEEN 1 AND 6
           OR cardinality(p_members) IS DISTINCT FROM cardinality(p_parameters)
           OR cardinality(p_members) IS DISTINCT FROM cardinality(p_amounts)
           OR (SELECT count(*) FROM amuniva.space_memberships
               WHERE space_id = p_household AND status = 'ACTIVE' AND user_id = ANY(p_members)) <> cardinality(p_members)
           OR (p_actor <> p_payer AND (p_account IS NOT NULL OR p_category IS NOT NULL)) THEN
            RAISE EXCEPTION 'Invalid shared expense participants or funding' USING ERRCODE = 'AM132';
        END IF;

        INSERT INTO amuniva.shared_expenses
            (space_id, registered_by_user_id, payer_user_id, description, expense_date, total_minor, split_method)
        VALUES (p_household, p_actor, p_payer, p_description, p_date, p_total, p_method) RETURNING * INTO expense;

        INSERT INTO amuniva.shared_expense_allocations
            (expense_id, space_id, user_id, member_order, split_parameter, amount_minor)
        SELECT expense.id, p_household, a.user_id, row_number() OVER (ORDER BY m.joined_at, m.user_id),
               a.split_parameter, a.amount_minor
        FROM unnest(p_members, p_parameters, p_amounts) AS a(user_id, split_parameter, amount_minor)
        JOIN amuniva.space_memberships AS m ON m.space_id = p_household AND m.user_id = a.user_id;

        INSERT INTO amuniva.shared_expense_events (expense_id, space_id, actor_user_id, event_type)
        VALUES (expense.id, p_household, p_actor, 'REGISTERED');

        IF p_actor <> p_payer THEN
            RETURN expense.public_id;
        END IF;
        p_action := 'CONFIRM_PAYER';
    ELSE
        SELECT * INTO expense FROM amuniva.shared_expenses WHERE public_id = p_expense AND space_id = p_household FOR UPDATE;
        IF NOT FOUND THEN
            RAISE EXCEPTION 'Shared expense unavailable' USING ERRCODE = 'AM130';
        END IF;
    END IF;

    CASE p_action
        WHEN 'CONFIRM_PAYER', 'REJECT_PAYER' THEN
            IF p_actor <> expense.payer_user_id OR expense.status <> 'PENDING_PAYER' THEN
                RAISE EXCEPTION 'Payer action unavailable' USING ERRCODE = 'AM133';
            END IF;

            IF p_action = 'CONFIRM_PAYER' THEN
                IF p_account IS NULL THEN
                    RAISE EXCEPTION 'Funding account required' USING ERRCODE = 'AM135';
                END IF;
                UPDATE amuniva.shared_expense_allocations SET status = CASE
                    WHEN user_id = p_actor THEN 'PAYER'
                    WHEN amount_minor = 0 THEN 'ACCEPTED'
                    ELSE 'PENDING' END
                WHERE expense_id = expense.id;
                PERFORM amuniva.shared_expense_post(expense, p_actor, p_account, p_category);
                INSERT INTO amuniva.shared_expense_payments (expense_id, space_id, payer_user_id, amount_minor)
                VALUES (expense.id, p_household, p_actor, expense.total_minor);
                UPDATE amuniva.shared_expenses SET status = 'CONFIRMED' WHERE id = expense.id;
                event := 'PAYER_CONFIRMED';
            ELSE
                UPDATE amuniva.shared_expense_allocations SET status = 'CLOSED' WHERE expense_id = expense.id;
                UPDATE amuniva.shared_expenses SET status = 'REJECTED' WHERE id = expense.id;
                event := 'PAYER_REJECTED';
            END IF;

        WHEN 'ACCEPT', 'REJECT', 'CONFIRM_VOID' THEN
            SELECT * INTO allocation FROM amuniva.shared_expense_allocations
            WHERE expense_id = expense.id AND user_id = p_actor FOR UPDATE;

            IF p_actor = expense.payer_user_id OR NOT FOUND THEN
                RAISE EXCEPTION 'Allocation unavailable' USING ERRCODE = 'AM130';
            END IF;

            IF p_action = 'CONFIRM_VOID' THEN
                IF expense.status <> 'VOIDING' OR allocation.status <> 'VOID_PENDING' THEN
                    RAISE EXCEPTION 'Cancellation confirmation unavailable' USING ERRCODE = 'AM133';
                END IF;
                UPDATE amuniva.shared_expense_allocations SET status = 'VOIDED'
                WHERE expense_id = expense.id AND user_id = p_actor;
                PERFORM amuniva.shared_expense_reverse(expense.id, p_actor);
                event := 'ALLOCATION_VOID_CONFIRMED';
            ELSE
                IF expense.status <> 'CONFIRMED' OR allocation.status <> 'PENDING' OR EXISTS (
                    SELECT 1 FROM amuniva.shared_expense_gifts
                    WHERE expense_id = expense.id AND participant_id = p_actor
                ) THEN
                    RAISE EXCEPTION 'Allocation response unavailable' USING ERRCODE = 'AM133';
                END IF;
                IF p_action = 'ACCEPT' THEN
                    PERFORM amuniva.shared_expense_post(expense, p_actor, NULL, p_category);
                    UPDATE amuniva.shared_expense_allocations SET status = 'ACCEPTED'
                    WHERE expense_id = expense.id AND user_id = p_actor;
                    event := 'ALLOCATION_ACCEPTED';
                ELSE
                    UPDATE amuniva.shared_expense_allocations SET status = 'REJECTED'
                    WHERE expense_id = expense.id AND user_id = p_actor;
                    UPDATE amuniva.shared_expenses SET status = 'DISPUTED' WHERE id = expense.id;
                    event := 'ALLOCATION_REJECTED';
                END IF;
            END IF;

        WHEN 'VOID' THEN
            IF (expense.status = 'PENDING_PAYER' AND p_actor NOT IN (expense.registered_by_user_id, expense.payer_user_id))
               OR (expense.status IN ('CONFIRMED', 'DISPUTED') AND p_actor <> expense.payer_user_id)
               OR expense.status NOT IN ('PENDING_PAYER', 'CONFIRMED', 'DISPUTED')
               OR amuniva.shared_expense_has_reimbursement(expense.id) THEN
                RAISE EXCEPTION 'Shared expense cancellation unavailable' USING ERRCODE = 'AM133';
            END IF;
            UPDATE amuniva.shared_expense_allocations SET status = CASE
                WHEN status = 'ACCEPTED' AND amount_minor > 0 AND NOT EXISTS (
                    SELECT 1 FROM amuniva.shared_expense_gifts AS g
                    WHERE g.expense_id = expense.id AND g.participant_id = shared_expense_allocations.user_id
                      AND g.confirmed_at IS NOT NULL
                ) THEN 'VOID_PENDING' ELSE 'CLOSED' END
            WHERE expense_id = expense.id;

            UPDATE amuniva.shared_expenses SET status = 'VOIDING' WHERE id = expense.id;
            IF p_actor = expense.payer_user_id THEN
                PERFORM amuniva.shared_expense_reverse(expense.id, p_actor);
            END IF;
            event := 'VOID_REQUESTED';
        ELSE
            RAISE EXCEPTION 'Invalid shared expense command' USING ERRCODE = 'AM132';
    END CASE;

    INSERT INTO amuniva.shared_expense_events (expense_id, space_id, actor_user_id, event_type)
    VALUES (expense.id, p_household, p_actor, event);

    IF p_action IN ('VOID', 'CONFIRM_VOID') AND NOT EXISTS (
        SELECT 1 FROM amuniva.shared_expense_allocations WHERE expense_id = expense.id AND status = 'VOID_PENDING'
    ) THEN
        UPDATE amuniva.shared_expenses SET status = 'VOIDED' WHERE id = expense.id;
        INSERT INTO amuniva.shared_expense_events (expense_id, space_id, actor_user_id, event_type)
        VALUES (expense.id, p_household, p_actor, 'VOID_COMPLETED');
    END IF;

    RETURN expense.public_id;
END;
$$;
-- +goose StatementEnd

-- +goose Down
SET LOCAL lock_timeout = '5s';
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM amuniva.shared_expense_gifts) THEN
        RAISE EXCEPTION 'Gift history exists; use a forward migration';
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
        JOIN amuniva.shared_expense_allocations AS a ON a.expense_id = e.id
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
        JOIN amuniva.shared_expense_allocations AS a ON a.expense_id = e.id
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
            JOIN amuniva.shared_expense_allocations AS a ON a.expense_id = e.id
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
            JOIN amuniva.shared_expense_allocations AS a ON a.expense_id = e.id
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
CREATE OR REPLACE FUNCTION amuniva.guard_shared_expense_reversal() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    IF EXISTS (
        SELECT 1 FROM amuniva.shared_expense_postings AS p
        JOIN amuniva.shared_expenses AS e ON e.id = p.expense_id
        LEFT JOIN amuniva.shared_expense_allocations AS a
            ON a.expense_id = p.expense_id AND a.user_id = p.actor_user_id
        WHERE p.journal_entry_id = NEW.reversal_of_id
          AND NOT (e.status IN ('VOIDING', 'VOIDED')
              AND (p.actor_user_id = e.payer_user_id OR a.status IS NOT DISTINCT FROM 'VOIDED'))
    ) THEN
        RAISE EXCEPTION 'Use shared expense cancellation to reverse this entry' USING ERRCODE = 'AM131';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION amuniva.shared_expense_reverse(p_expense_id bigint, p_actor uuid) RETURNS void
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    original record;
BEGIN
    SELECT p.personal_space_id, j.public_id, j.effective_date INTO original
    FROM amuniva.shared_expense_postings AS p
    JOIN amuniva.journal_entries AS j ON j.id = p.journal_entry_id
    JOIN amuniva.space_memberships AS m ON m.space_id = p.personal_space_id AND m.user_id = p_actor
    WHERE p.expense_id = p_expense_id AND p.actor_user_id = p_actor
      AND m.status = 'ACTIVE' AND m.role = 'OWNER'
    FOR SHARE OF m;
    IF FOUND THEN
        PERFORM amuniva.reverse_journal_entry(original.personal_space_id, original.public_id, p_actor, original.effective_date);
    ELSIF EXISTS (
        SELECT 1 FROM amuniva.shared_expense_postings WHERE expense_id = p_expense_id AND actor_user_id = p_actor
    ) THEN
        RAISE EXCEPTION 'Personal space unavailable' USING ERRCODE = 'AM107';
    END IF;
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
    FROM amuniva.shared_expense_postings AS link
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
CREATE OR REPLACE FUNCTION amuniva.command_shared_expense(
    p_household uuid, p_actor uuid, p_expense uuid, p_action text,
    p_account uuid, p_category uuid,
    p_payer uuid, p_description text, p_date date, p_total bigint, p_method text,
    p_members uuid[], p_parameters bigint[], p_amounts bigint[]
) RETURNS uuid
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    expense amuniva.shared_expenses%ROWTYPE;
    allocation amuniva.shared_expense_allocations%ROWTYPE;
    event text;
BEGIN
    -- Use a separate statement so READ COMMITTED rechecks membership with a
    -- fresh snapshot after waiting for a concurrent household mutation.
    PERFORM amuniva.lock_household(p_household);
    IF NOT EXISTS (
        SELECT 1 FROM amuniva.space_memberships
        WHERE space_id = p_household AND user_id = p_actor AND space_kind = 'HOUSEHOLD' AND status = 'ACTIVE'
    ) THEN
        RAISE EXCEPTION 'Household unavailable' USING ERRCODE = 'AM130';
    END IF;

    IF p_action = 'REGISTER' THEN
        IF NOT EXISTS (
            SELECT 1 FROM amuniva.space_memberships
            WHERE space_id = p_household AND user_id = p_payer AND status = 'ACTIVE'
        ) OR coalesce(cardinality(p_members), 0) NOT BETWEEN 1 AND 6
           OR cardinality(p_members) IS DISTINCT FROM cardinality(p_parameters)
           OR cardinality(p_members) IS DISTINCT FROM cardinality(p_amounts)
           OR (SELECT count(*) FROM amuniva.space_memberships
               WHERE space_id = p_household AND status = 'ACTIVE' AND user_id = ANY(p_members)) <> cardinality(p_members)
           OR (p_actor <> p_payer AND (p_account IS NOT NULL OR p_category IS NOT NULL)) THEN
            RAISE EXCEPTION 'Invalid shared expense participants or funding' USING ERRCODE = 'AM132';
        END IF;

        INSERT INTO amuniva.shared_expenses
            (space_id, registered_by_user_id, payer_user_id, description, expense_date, total_minor, split_method)
        VALUES (p_household, p_actor, p_payer, p_description, p_date, p_total, p_method) RETURNING * INTO expense;

        INSERT INTO amuniva.shared_expense_allocations
            (expense_id, space_id, user_id, member_order, split_parameter, amount_minor)
        SELECT expense.id, p_household, a.user_id, row_number() OVER (ORDER BY m.joined_at, m.user_id),
               a.split_parameter, a.amount_minor
        FROM unnest(p_members, p_parameters, p_amounts) AS a(user_id, split_parameter, amount_minor)
        JOIN amuniva.space_memberships AS m ON m.space_id = p_household AND m.user_id = a.user_id;

        INSERT INTO amuniva.shared_expense_events (expense_id, space_id, actor_user_id, event_type)
        VALUES (expense.id, p_household, p_actor, 'REGISTERED');

        IF p_actor <> p_payer THEN
            RETURN expense.public_id;
        END IF;
        p_action := 'CONFIRM_PAYER';
    ELSE
        SELECT * INTO expense FROM amuniva.shared_expenses WHERE public_id = p_expense AND space_id = p_household FOR UPDATE;
        IF NOT FOUND THEN
            RAISE EXCEPTION 'Shared expense unavailable' USING ERRCODE = 'AM130';
        END IF;
    END IF;

    CASE p_action
        WHEN 'CONFIRM_PAYER', 'REJECT_PAYER' THEN
            IF p_actor <> expense.payer_user_id OR expense.status <> 'PENDING_PAYER' THEN
                RAISE EXCEPTION 'Payer action unavailable' USING ERRCODE = 'AM133';
            END IF;

            IF p_action = 'CONFIRM_PAYER' THEN
                IF p_account IS NULL THEN
                    RAISE EXCEPTION 'Funding account required' USING ERRCODE = 'AM135';
                END IF;
                UPDATE amuniva.shared_expense_allocations SET status = CASE
                    WHEN user_id = p_actor THEN 'PAYER'
                    WHEN amount_minor = 0 THEN 'ACCEPTED'
                    ELSE 'PENDING' END
                WHERE expense_id = expense.id;
                PERFORM amuniva.shared_expense_post(expense, p_actor, p_account, p_category);
                INSERT INTO amuniva.shared_expense_payments (expense_id, space_id, payer_user_id, amount_minor)
                VALUES (expense.id, p_household, p_actor, expense.total_minor);
                UPDATE amuniva.shared_expenses SET status = 'CONFIRMED' WHERE id = expense.id;
                event := 'PAYER_CONFIRMED';
            ELSE
                UPDATE amuniva.shared_expense_allocations SET status = 'CLOSED' WHERE expense_id = expense.id;
                UPDATE amuniva.shared_expenses SET status = 'REJECTED' WHERE id = expense.id;
                event := 'PAYER_REJECTED';
            END IF;

        WHEN 'ACCEPT', 'REJECT', 'CONFIRM_VOID' THEN
            SELECT * INTO allocation FROM amuniva.shared_expense_allocations
            WHERE expense_id = expense.id AND user_id = p_actor FOR UPDATE;

            IF p_actor = expense.payer_user_id OR NOT FOUND THEN
                RAISE EXCEPTION 'Allocation unavailable' USING ERRCODE = 'AM130';
            END IF;

            IF p_action = 'CONFIRM_VOID' THEN
                IF expense.status <> 'VOIDING' OR allocation.status <> 'VOID_PENDING' THEN
                    RAISE EXCEPTION 'Cancellation confirmation unavailable' USING ERRCODE = 'AM133';
                END IF;
                UPDATE amuniva.shared_expense_allocations SET status = 'VOIDED'
                WHERE expense_id = expense.id AND user_id = p_actor;
                PERFORM amuniva.shared_expense_reverse(expense.id, p_actor);
                event := 'ALLOCATION_VOID_CONFIRMED';
            ELSE
                IF expense.status <> 'CONFIRMED' OR allocation.status <> 'PENDING' THEN
                    RAISE EXCEPTION 'Allocation response unavailable' USING ERRCODE = 'AM133';
                END IF;
                IF p_action = 'ACCEPT' THEN
                    PERFORM amuniva.shared_expense_post(expense, p_actor, NULL, p_category);
                    UPDATE amuniva.shared_expense_allocations SET status = 'ACCEPTED'
                    WHERE expense_id = expense.id AND user_id = p_actor;
                    event := 'ALLOCATION_ACCEPTED';
                ELSE
                    UPDATE amuniva.shared_expense_allocations SET status = 'REJECTED'
                    WHERE expense_id = expense.id AND user_id = p_actor;
                    UPDATE amuniva.shared_expenses SET status = 'DISPUTED' WHERE id = expense.id;
                    event := 'ALLOCATION_REJECTED';
                END IF;
            END IF;

        WHEN 'VOID' THEN
            IF (expense.status = 'PENDING_PAYER' AND p_actor NOT IN (expense.registered_by_user_id, expense.payer_user_id))
               OR (expense.status IN ('CONFIRMED', 'DISPUTED') AND p_actor <> expense.payer_user_id)
               OR expense.status NOT IN ('PENDING_PAYER', 'CONFIRMED', 'DISPUTED')
               OR amuniva.shared_expense_has_reimbursement(expense.id) THEN
                RAISE EXCEPTION 'Shared expense cancellation unavailable' USING ERRCODE = 'AM133';
            END IF;
            UPDATE amuniva.shared_expense_allocations SET status = CASE
                WHEN status = 'ACCEPTED' AND amount_minor > 0 THEN 'VOID_PENDING' ELSE 'CLOSED' END
            WHERE expense_id = expense.id;

            UPDATE amuniva.shared_expenses SET status = 'VOIDING' WHERE id = expense.id;
            IF p_actor = expense.payer_user_id THEN
                PERFORM amuniva.shared_expense_reverse(expense.id, p_actor);
            END IF;
            event := 'VOID_REQUESTED';
        ELSE
            RAISE EXCEPTION 'Invalid shared expense command' USING ERRCODE = 'AM132';
    END CASE;

    INSERT INTO amuniva.shared_expense_events (expense_id, space_id, actor_user_id, event_type)
    VALUES (expense.id, p_household, p_actor, event);

    IF p_action IN ('VOID', 'CONFIRM_VOID') AND NOT EXISTS (
        SELECT 1 FROM amuniva.shared_expense_allocations WHERE expense_id = expense.id AND status = 'VOID_PENDING'
    ) THEN
        UPDATE amuniva.shared_expenses SET status = 'VOIDED' WHERE id = expense.id;
        INSERT INTO amuniva.shared_expense_events (expense_id, space_id, actor_user_id, event_type)
        VALUES (expense.id, p_household, p_actor, 'VOID_COMPLETED');
    END IF;

    RETURN expense.public_id;
END;
$$;
-- +goose StatementEnd
DROP FUNCTION amuniva.command_shared_expense_gift(uuid, uuid, uuid, uuid, uuid, boolean);
DROP VIEW amuniva.shared_expense_reimbursable_allocations;
DROP TABLE amuniva.shared_expense_gifts;
