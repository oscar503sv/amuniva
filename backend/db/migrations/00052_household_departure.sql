-- +goose Up
SET LOCAL lock_timeout = '5s';

ALTER TABLE amuniva.households ADD COLUMN archived_at timestamptz;

-- +goose StatementBegin
CREATE FUNCTION amuniva.archive_empty_household(p_household uuid, p_actor uuid)
RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    PERFORM amuniva.lock_household(p_household);
    IF NOT EXISTS (
        SELECT 1 FROM amuniva.space_memberships
        WHERE space_id = p_household AND user_id = p_actor AND status = 'LEFT' AND role = 'ADMIN'
    ) OR EXISTS (
        SELECT 1 FROM amuniva.space_memberships WHERE space_id = p_household AND status = 'ACTIVE'
    ) THEN
        RAISE EXCEPTION 'Household unavailable' USING ERRCODE = 'AM130';
    END IF;
    UPDATE amuniva.households SET archived_at = statement_timestamp()
    WHERE space_id = p_household AND archived_at IS NULL;
    UPDATE amuniva.household_invitations
    SET status = 'REVOKED', responded_at = statement_timestamp(), updated_at = statement_timestamp()
    WHERE household_space_id = p_household AND status = 'PENDING';
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION amuniva.archive_empty_household(uuid, uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION amuniva.archive_empty_household(uuid, uuid) TO app_runtime;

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
CREATE FUNCTION amuniva.read_personal_household_balances(p_actor uuid)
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
REVOKE ALL ON FUNCTION amuniva.read_personal_household_balances(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION amuniva.read_personal_household_balances(uuid) TO app_runtime;

-- +goose Down
SET LOCAL lock_timeout = '5s';
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM amuniva.households WHERE archived_at IS NOT NULL)
       OR EXISTS (SELECT 1 FROM amuniva.space_membership_events WHERE event_type = 'LEFT') THEN
        RAISE EXCEPTION 'Household departure history exists; use a forward migration';
    END IF;
END;
$$;
-- +goose StatementEnd
DROP FUNCTION amuniva.read_personal_household_balances(uuid);
DROP FUNCTION amuniva.archive_empty_household(uuid, uuid);
ALTER TABLE amuniva.households DROP COLUMN archived_at;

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
        WHERE space_id = p_household AND user_id = p_actor AND space_kind = 'HOUSEHOLD' AND status = 'ACTIVE'
    ) THEN
        RAISE EXCEPTION 'Household unavailable' USING ERRCODE = 'AM130';
    END IF;

    IF p_action = 'REGISTER' THEN
        IF p_counterparty IS NULL OR p_counterparty = p_actor OR NOT EXISTS (
            SELECT 1 FROM amuniva.space_memberships
            WHERE space_id = p_household AND user_id = p_counterparty AND status = 'ACTIVE'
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
