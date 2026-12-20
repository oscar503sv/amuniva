-- +goose Up
SET LOCAL lock_timeout = '5s';

CREATE TABLE amuniva.household_reimbursements (
    id uuid PRIMARY KEY DEFAULT uuidv7(),
    household_id uuid NOT NULL,
    debtor_id uuid NOT NULL,
    creditor_id uuid NOT NULL CHECK (creditor_id <> debtor_id),
    amount_minor bigint NOT NULL CHECK (amount_minor BETWEEN 1 AND 100000000000000),
    offset_minor bigint NOT NULL CHECK (offset_minor BETWEEN 0 AND 100000000000000),
    effective_date date NOT NULL,
    status text NOT NULL DEFAULT 'PENDING_CONFIRMATION'
        CHECK (status IN ('PENDING_CONFIRMATION', 'DISPUTED', 'CONFIRMED', 'CANCELLED')),
    outbound_entry_id bigint NOT NULL UNIQUE REFERENCES amuniva.journal_entries(id),
    FOREIGN KEY (household_id, debtor_id) REFERENCES amuniva.space_memberships(space_id, user_id),
    FOREIGN KEY (household_id, creditor_id) REFERENCES amuniva.space_memberships(space_id, user_id)
);
CREATE INDEX household_reimbursements_pair_idx
    ON amuniva.household_reimbursements (household_id, least(debtor_id, creditor_id), greatest(debtor_id, creditor_id));

CREATE TABLE amuniva.household_reimbursement_events (
    id uuid PRIMARY KEY DEFAULT uuidv7(),
    reimbursement_id uuid NOT NULL REFERENCES amuniva.household_reimbursements(id),
    actor_id uuid NOT NULL REFERENCES amuniva.users(id),
    status text NOT NULL CHECK (status IN ('PENDING_CONFIRMATION', 'DISPUTED', 'CONFIRMED', 'CANCELLED')),
    journal_entry_id bigint UNIQUE REFERENCES amuniva.journal_entries(id),
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE amuniva.household_reimbursement_applications (
    reimbursement_id uuid NOT NULL REFERENCES amuniva.household_reimbursements(id),
    expense_id bigint NOT NULL,
    participant_id uuid NOT NULL,
    amount_minor bigint NOT NULL CHECK (amount_minor > 0),
    PRIMARY KEY (expense_id, participant_id, reimbursement_id),
    FOREIGN KEY (expense_id, participant_id) REFERENCES amuniva.shared_expense_allocations(expense_id, user_id)
);

CREATE INDEX household_reimbursement_events_actor_idx
    ON amuniva.household_reimbursement_events (actor_id);
CREATE INDEX household_reimbursement_events_payment_idx
    ON amuniva.household_reimbursement_events (reimbursement_id);
CREATE INDEX household_reimbursement_applications_payment_idx
    ON amuniva.household_reimbursement_applications (reimbursement_id);

CREATE TRIGGER household_reimbursement_events_immutable
    BEFORE UPDATE OR DELETE ON amuniva.household_reimbursement_events
    FOR EACH ROW EXECUTE FUNCTION amuniva.prevent_event_mutation();
CREATE TRIGGER household_reimbursement_events_no_truncate
    BEFORE TRUNCATE ON amuniva.household_reimbursement_events
    FOR EACH STATEMENT EXECUTE FUNCTION amuniva.prevent_event_mutation();
CREATE TRIGGER household_reimbursement_applications_immutable
    BEFORE UPDATE OR DELETE ON amuniva.household_reimbursement_applications
    FOR EACH ROW EXECUTE FUNCTION amuniva.prevent_event_mutation();
CREATE TRIGGER household_reimbursement_applications_no_truncate
    BEFORE TRUNCATE ON amuniva.household_reimbursement_applications
    FOR EACH STATEMENT EXECUTE FUNCTION amuniva.prevent_event_mutation();

CREATE OR REPLACE FUNCTION amuniva.shared_expense_has_reimbursement(p_expense_id bigint) RETURNS boolean
LANGUAGE sql STABLE SET search_path = pg_catalog, pg_temp
RETURN EXISTS (
    SELECT 1
    FROM amuniva.household_reimbursement_applications AS a
    JOIN amuniva.household_reimbursements AS r ON r.id = a.reimbursement_id
    WHERE a.expense_id = p_expense_id AND r.status <> 'CANCELLED'
);

-- +goose StatementBegin
CREATE FUNCTION amuniva.guard_expense_reimbursement_change() RETURNS trigger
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
REVOKE ALL ON FUNCTION amuniva.guard_expense_reimbursement_change() FROM PUBLIC;
CREATE TRIGGER guard_expense_reimbursement_change
    BEFORE UPDATE OF status ON amuniva.shared_expenses
    FOR EACH ROW WHEN (OLD.status IS DISTINCT FROM NEW.status AND NEW.status IN ('VOIDING', 'VOIDED'))
    EXECUTE FUNCTION amuniva.guard_expense_reimbursement_change();

-- +goose StatementBegin
CREATE FUNCTION amuniva.household_reimbursement_post(
    p_household uuid, p_actor uuid, p_account uuid, p_date date,
    p_amount bigint, p_offset bigint, p_outbound boolean
) RETURNS bigint
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    personal_id uuid;
    asset_id bigint;
    payable_id bigint;
    receivable_id bigint;
    entry_id bigint;
    account_ids bigint[];
    debits bigint[];
    credits bigint[];
BEGIN
    SELECT s.id INTO personal_id
    FROM amuniva.spaces AS s
    JOIN amuniva.space_memberships AS m ON m.space_id = s.id AND m.user_id = p_actor
    WHERE s.personal_owner_user_id = p_actor AND s.currency_code = 'USD'
      AND m.role = 'OWNER' AND m.status = 'ACTIVE'
    FOR SHARE OF m;

    SELECT f.ledger_account_id INTO asset_id FROM amuniva.financial_accounts AS f
    WHERE f.id = p_account AND f.space_id = personal_id AND f.currency_code = 'USD'
      AND f.kind IN ('BANK', 'CASH', 'OTHER_ASSET') AND f.status = 'ACTIVE'
    FOR SHARE OF f;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'Funding account unavailable' USING ERRCODE = 'AM113';
    END IF;

    SELECT id INTO payable_id FROM amuniva.ledger_accounts
    WHERE space_id = personal_id AND system_key = 'HOUSEHOLD_PAYABLE' AND counterparty_space_id = p_household;
    SELECT id INTO receivable_id FROM amuniva.ledger_accounts
    WHERE space_id = personal_id AND system_key = 'HOUSEHOLD_RECEIVABLE' AND counterparty_space_id = p_household;

    IF p_outbound THEN
        account_ids := ARRAY[payable_id, asset_id];
        debits := ARRAY[p_amount, 0::bigint];
        credits := ARRAY[0::bigint, p_amount];
    ELSE
        account_ids := ARRAY[asset_id, receivable_id];
        debits := ARRAY[p_amount, 0::bigint];
        credits := ARRAY[0::bigint, p_amount];
    END IF;

    IF p_offset > 0 THEN
        account_ids := account_ids || ARRAY[payable_id, receivable_id];
        debits := debits || ARRAY[p_offset, 0::bigint];
        credits := credits || ARRAY[0::bigint, p_offset];
    END IF;

    SELECT id INTO STRICT entry_id FROM amuniva.post_journal_entry(
        personal_id, 'USD', 'TRANSFER', p_date, p_actor, account_ids, debits, credits
    );
    RETURN entry_id;
END;
$$;
-- +goose StatementEnd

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

REVOKE ALL ON FUNCTION amuniva.household_reimbursement_post(uuid, uuid, uuid, date, bigint, bigint, boolean),
    amuniva.command_household_reimbursement(uuid, uuid, uuid, uuid, text, uuid, date, bigint) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION amuniva.command_household_reimbursement(uuid, uuid, uuid, uuid, text, uuid, date, bigint) TO app_runtime;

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
CREATE FUNCTION amuniva.read_household_reimbursements(p_household uuid, p_actor uuid)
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
REVOKE ALL ON FUNCTION amuniva.read_household_reimbursements(uuid, uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION amuniva.read_household_reimbursements(uuid, uuid) TO app_runtime;

-- +goose Down
SET LOCAL lock_timeout = '5s';
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM amuniva.household_reimbursements) THEN
        RAISE EXCEPTION 'Reimbursement history exists; use a forward migration';
    END IF;
END;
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

DROP FUNCTION amuniva.command_household_reimbursement(uuid, uuid, uuid, uuid, text, uuid, date, bigint);
DROP FUNCTION amuniva.household_reimbursement_post(uuid, uuid, uuid, date, bigint, bigint, boolean);
DROP FUNCTION amuniva.read_household_reimbursements(uuid, uuid);
DROP TRIGGER guard_expense_reimbursement_change ON amuniva.shared_expenses;
DROP FUNCTION amuniva.guard_expense_reimbursement_change();
CREATE OR REPLACE FUNCTION amuniva.shared_expense_has_reimbursement(p_expense_id bigint) RETURNS boolean
LANGUAGE sql STABLE SET search_path = pg_catalog, pg_temp
RETURN false;
DROP TABLE amuniva.household_reimbursement_applications;
DROP TABLE amuniva.household_reimbursement_events;
DROP TABLE amuniva.household_reimbursements;
