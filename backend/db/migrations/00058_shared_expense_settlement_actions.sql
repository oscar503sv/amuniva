-- +goose Up
SET LOCAL lock_timeout = '5s';

-- Existing disputes from the preceding contract have no recorded reason.
-- This check applies to all future writes and preserves those legacy rows.
ALTER TABLE amuniva.household_reimbursement_events
    ADD COLUMN dispute_reason text,
    ADD CONSTRAINT household_reimbursement_dispute_reason_check CHECK (
        (status = 'DISPUTED' AND dispute_reason IS NOT NULL AND dispute_reason IN ('NOT_RECEIVED', 'WRONG_AMOUNT', 'OTHER'))
        OR (status <> 'DISPUTED' AND dispute_reason IS NULL)
    ) NOT VALID;

DROP FUNCTION amuniva.command_household_reimbursement(uuid, uuid, uuid, uuid, text, uuid, date, bigint);

-- +goose StatementBegin
CREATE FUNCTION amuniva.has_household_reimbursement_relationship(
    p_household uuid, p_actor uuid, p_counterparty uuid
) RETURNS boolean
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
SET plan_cache_mode = force_custom_plan
AS $$
    SELECT p_actor <> p_counterparty AND (
        SELECT count(*) = 2 FROM amuniva.space_memberships
        WHERE space_id = p_household AND user_id IN (p_actor, p_counterparty) AND space_kind = 'HOUSEHOLD'
    ) AND (
        EXISTS (
            SELECT 1 FROM amuniva.household_reimbursements
            WHERE household_id = p_household
              AND least(debtor_id, creditor_id) = least(p_actor, p_counterparty)
              AND greatest(debtor_id, creditor_id) = greatest(p_actor, p_counterparty)
        ) OR EXISTS (
            SELECT 1 FROM amuniva.shared_expense_reimbursement_claims AS c
            WHERE c.space_id = p_household AND c.settleable AND c.amount_minor > 0
              AND ((c.debtor_id = p_actor AND c.creditor_id = p_counterparty)
                OR (c.debtor_id = p_counterparty AND c.creditor_id = p_actor))
        )
    );
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION amuniva.has_household_reimbursement_relationship(uuid, uuid, uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION amuniva.has_household_reimbursement_relationship(uuid, uuid, uuid) TO app_runtime;

-- +goose StatementBegin
CREATE FUNCTION amuniva.has_household_reimbursement_role(
    p_household uuid, p_reimbursement uuid, p_debtor uuid, p_creditor uuid
) RETURNS boolean
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
    SELECT EXISTS (
        SELECT 1 FROM amuniva.household_reimbursements
        WHERE household_id = p_household AND id = p_reimbursement
          AND debtor_id = p_debtor AND creditor_id = p_creditor
    );
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION amuniva.has_household_reimbursement_role(uuid, uuid, uuid, uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION amuniva.has_household_reimbursement_role(uuid, uuid, uuid, uuid) TO app_runtime;

-- +goose StatementBegin
CREATE FUNCTION amuniva.command_household_reimbursement(
    p_household uuid, p_actor uuid, p_id uuid, p_counterparty uuid,
    p_action text, p_account uuid, p_date date, p_amount bigint, p_reason text
) RETURNS uuid
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    payment amuniva.household_reimbursements%ROWTYPE;
    capacity record;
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

    IF (p_action = 'DISPUTE' AND (p_reason IS NULL OR p_reason NOT IN ('NOT_RECEIVED', 'WRONG_AMOUNT', 'OTHER')))
       OR (p_action <> 'DISPUTE' AND p_reason IS NOT NULL) THEN
        RAISE EXCEPTION 'Invalid dispute reason' USING ERRCODE = 'AM132';
    END IF;

    IF p_action = 'REGISTER' THEN
        SELECT * INTO capacity
        FROM amuniva.household_reimbursement_capacity(p_household, p_actor, p_counterparty);
        IF NOT FOUND OR NOT capacity.pair_has_membership THEN
            RAISE EXCEPTION 'Counterparty unavailable' USING ERRCODE = 'AM130';
        END IF;

        IF capacity.open_limit_reached THEN
            RAISE EXCEPTION 'Too many open reimbursements' USING ERRCODE = 'AM161';
        END IF;

        IF capacity.outgoing = 0 AND capacity.incoming = 0 AND NOT capacity.has_payment_history THEN
            RAISE EXCEPTION 'Counterparty unavailable' USING ERRCODE = 'AM130';
        END IF;
        IF p_amount IS NULL OR p_amount NOT BETWEEN 1 AND capacity.max_payable THEN
            RAISE EXCEPTION 'Payment exceeds available balance' USING ERRCODE = 'AM133';
        END IF;
        offset_amount := least(greatest(capacity.incoming, 0), 100000000000000)::bigint;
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

    INSERT INTO amuniva.household_reimbursement_events (reimbursement_id, actor_id, status, journal_entry_id, dispute_reason)
    VALUES (payment.id, p_actor, payment.status, entry_id, p_reason);
    INSERT INTO amuniva.outbox_events (event_type, aggregate_type, aggregate_public_id, payload)
    VALUES ('household.reimbursement.changed', 'household_reimbursement', payment.id,
            jsonb_build_object('household_id', p_household, 'reimbursement_id', payment.id));
    RETURN payment.id;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION amuniva.command_household_reimbursement(uuid, uuid, uuid, uuid, text, uuid, date, bigint, text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION amuniva.command_household_reimbursement(uuid, uuid, uuid, uuid, text, uuid, date, bigint, text) TO app_runtime;

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION amuniva.read_household_reimbursements(p_household uuid, p_actor uuid)
RETURNS jsonb
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
    SELECT coalesce((
        SELECT jsonb_agg(jsonb_build_object(
            'id', r.id, 'debtorId', r.debtor_id, 'creditorId', r.creditor_id,
            'effectiveDate', to_char(r.effective_date, 'YYYY-MM-DD'),
            'amountMinor', r.amount_minor::text, 'status', r.status,
                'disputeReason', (
                    SELECT event.dispute_reason FROM amuniva.household_reimbursement_events AS event
                    WHERE event.reimbursement_id = r.id AND event.status = 'DISPUTED'
                )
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
    )
    SELECT jsonb_build_object(
        'balances', coalesce((
            SELECT jsonb_agg(jsonb_build_object(
                'householdId', homes.space_id, 'counterpartyId', capacity.counterparty_id, 'netMinor', capacity.net::bigint::text,
                'displayName', counterparty.display_name,
                'maxPayableMinor', capacity.max_payable::text,
                'openReimbursementCount', capacity.open_count,
                'canRegisterReimbursement', capacity.can_register
            ) ORDER BY homes.space_id, capacity.counterparty_id)
            FROM homes
            CROSS JOIN LATERAL amuniva.household_reimbursement_capacity(homes.space_id, p_actor, NULL) AS capacity
            JOIN amuniva.users AS counterparty ON counterparty.id = capacity.counterparty_id
            WHERE capacity.net <> 0 OR capacity.open_count > 0
        ), '[]'::jsonb),
        'reimbursements', coalesce((
            SELECT jsonb_agg(jsonb_build_object(
                'householdId', r.household_id, 'id', r.id, 'debtorId', r.debtor_id, 'creditorId', r.creditor_id,
                'displayName', counterparty.display_name,
                'amountMinor', r.amount_minor::text, 'effectiveDate', to_char(r.effective_date, 'YYYY-MM-DD'),
                'status', r.status,
                'disputeReason', (
                    SELECT event.dispute_reason FROM amuniva.household_reimbursement_events AS event
                    WHERE event.reimbursement_id = r.id AND event.status = 'DISPUTED'
                )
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
            JOIN amuniva.users AS counterparty
                ON counterparty.id = CASE WHEN r.debtor_id = p_actor THEN r.creditor_id ELSE r.debtor_id END
        ), '[]'::jsonb)
    );
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION amuniva.read_shared_expense_settlement_actions(
    p_household uuid, p_actor uuid, p_expense uuid
) RETURNS text[]
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
    SELECT coalesce((
        SELECT CASE
            WHEN e.status = 'PENDING_PAYER' AND p_actor IN (e.payer_user_id, e.registered_by_user_id)
                THEN ARRAY['VOID']::text[]
            WHEN e.status IN ('CONFIRMED', 'DISPUTED') AND e.payer_user_id = p_actor THEN
                CASE
                    WHEN NOT amuniva.shared_expense_has_reimbursement(e.id) THEN
                        CASE WHEN NOT adjustment.negative AND e.status = 'CONFIRMED'
                                 AND NOT EXISTS (
                                     SELECT 1 FROM amuniva.shared_expense_allocations AS pending
                                     WHERE pending.expense_id = e.id AND pending.status = 'PENDING'
                                 )
                                 AND EXISTS (
                                     SELECT 1 FROM amuniva.shared_expense_allocations AS a
                                     JOIN amuniva.shared_expense_refund_capacity AS capacity
                                       ON capacity.original_id = adjustment.original_id AND capacity.user_id = a.user_id
                                     WHERE a.expense_id = e.id AND a.status IN ('ACCEPTED', 'PAYER')
                                       AND capacity.available < a.amount_minor
                                 )
                            THEN ARRAY[]::text[] ELSE ARRAY['VOID']::text[]
                        END
                    WHEN adjustment.expense_id IS NULL AND EXISTS (
                        SELECT 1 FROM amuniva.household_reimbursement_applications AS applied
                        JOIN amuniva.household_reimbursements AS payment ON payment.id = applied.reimbursement_id
                        WHERE applied.expense_id = e.id AND payment.status = 'CONFIRMED'
                    ) THEN ARRAY['ADJUST']::text[]
                    ELSE ARRAY[]::text[]
                END
            ELSE ARRAY[]::text[]
        END
        FROM amuniva.space_memberships AS actor
        JOIN amuniva.shared_expenses AS e ON e.space_id = actor.space_id
        LEFT JOIN amuniva.shared_expense_adjustments AS adjustment ON adjustment.expense_id = e.id
        WHERE actor.space_id = p_household AND actor.user_id = p_actor
          AND actor.space_kind = 'HOUSEHOLD' AND actor.status = 'ACTIVE'
          AND e.public_id = p_expense
    ), ARRAY[]::text[]);
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION amuniva.read_shared_expense_settlement_actions(uuid, uuid, uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION amuniva.read_shared_expense_settlement_actions(uuid, uuid, uuid) TO app_runtime;


-- +goose Down
SET LOCAL lock_timeout = '5s';
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM amuniva.household_reimbursement_events WHERE dispute_reason IS NOT NULL) THEN
        RAISE EXCEPTION 'Dispute reasons exist; use a forward migration';
    END IF;
END;
$$;
-- +goose StatementEnd
DROP FUNCTION amuniva.has_household_reimbursement_role(uuid, uuid, uuid, uuid);
DROP FUNCTION amuniva.has_household_reimbursement_relationship(uuid, uuid, uuid);
DROP FUNCTION amuniva.read_shared_expense_settlement_actions(uuid, uuid, uuid);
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

DROP FUNCTION amuniva.command_household_reimbursement(uuid, uuid, uuid, uuid, text, uuid, date, bigint, text);
-- +goose StatementBegin
CREATE FUNCTION amuniva.command_household_reimbursement(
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
REVOKE ALL ON FUNCTION amuniva.command_household_reimbursement(uuid, uuid, uuid, uuid, text, uuid, date, bigint) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION amuniva.command_household_reimbursement(uuid, uuid, uuid, uuid, text, uuid, date, bigint) TO app_runtime;
ALTER TABLE amuniva.household_reimbursement_events DROP COLUMN dispute_reason;
