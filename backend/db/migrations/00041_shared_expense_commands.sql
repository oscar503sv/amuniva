-- +goose Up
SET LOCAL lock_timeout = '5s';

CREATE TABLE amuniva.shared_expense_postings (
    expense_id bigint NOT NULL,
    household_id uuid NOT NULL,
    actor_user_id uuid NOT NULL,
    personal_space_id uuid NOT NULL,
    currency_code char(3) NOT NULL DEFAULT 'USD' CHECK (currency_code = 'USD'),
    journal_entry_id bigint NOT NULL UNIQUE,
    category_id bigint,
    category_kind text NOT NULL DEFAULT 'EXPENSE' CHECK (category_kind = 'EXPENSE'),
    PRIMARY KEY (expense_id, actor_user_id),
    FOREIGN KEY (expense_id, household_id) REFERENCES amuniva.shared_expenses (id, space_id),
    FOREIGN KEY (household_id, actor_user_id) REFERENCES amuniva.space_memberships (space_id, user_id),
    FOREIGN KEY (personal_space_id, actor_user_id) REFERENCES amuniva.spaces (id, personal_owner_user_id),
    FOREIGN KEY (journal_entry_id, personal_space_id, currency_code)
        REFERENCES amuniva.journal_entries (id, space_id, currency_code),
    FOREIGN KEY (category_id, personal_space_id, category_kind)
        REFERENCES amuniva.transaction_categories (id, space_id, kind)
);

CREATE INDEX shared_expense_postings_membership_idx ON amuniva.shared_expense_postings (household_id, actor_user_id);
CREATE INDEX shared_expense_postings_personal_idx ON amuniva.shared_expense_postings (personal_space_id, actor_user_id);
CREATE INDEX shared_expense_postings_category_idx ON amuniva.shared_expense_postings (category_id, personal_space_id, category_kind);

CREATE TRIGGER shared_expense_postings_immutable BEFORE UPDATE OR DELETE ON amuniva.shared_expense_postings
    FOR EACH ROW EXECUTE FUNCTION amuniva.prevent_event_mutation();
CREATE TRIGGER shared_expense_postings_prevent_truncate BEFORE TRUNCATE ON amuniva.shared_expense_postings
    FOR EACH STATEMENT EXECUTE FUNCTION amuniva.prevent_event_mutation();

-- +goose StatementBegin
CREATE FUNCTION amuniva.shared_expense_post(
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

-- EP-09 must implement this check under the household and expense locks,
-- and acquire the same locks before creating settlements or reimbursements.
CREATE FUNCTION amuniva.shared_expense_has_reimbursement(p_expense_id bigint) RETURNS boolean
LANGUAGE sql STABLE SET search_path = pg_catalog, pg_temp
RETURN false;

-- +goose StatementBegin
CREATE FUNCTION amuniva.guard_shared_expense_reversal() RETURNS trigger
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

CREATE TRIGGER journal_entries_guard_shared_expense_reversal BEFORE INSERT ON amuniva.journal_entries
    FOR EACH ROW WHEN (NEW.reversal_of_id IS NOT NULL) EXECUTE FUNCTION amuniva.guard_shared_expense_reversal();

-- +goose StatementBegin
CREATE FUNCTION amuniva.shared_expense_reverse(p_expense_id bigint, p_actor uuid) RETURNS void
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
CREATE FUNCTION amuniva.command_shared_expense(
    p_household uuid, p_actor uuid, p_expense uuid, p_action text,
    p_account uuid, p_category uuid, p_external boolean,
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
           OR (p_actor <> p_payer AND (p_account IS NOT NULL OR p_category IS NOT NULL OR p_external IS TRUE)) THEN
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
                IF p_external IS NULL OR p_external = (p_account IS NOT NULL)
                   OR (p_external AND p_category IS NOT NULL) THEN
                    RAISE EXCEPTION 'Choose one funding source' USING ERRCODE = 'AM132';
                END IF;
                UPDATE amuniva.shared_expense_allocations SET status = CASE
                    WHEN user_id = p_actor THEN 'PAYER'
                    WHEN amount_minor = 0 THEN 'ACCEPTED'
                    ELSE 'PENDING' END
                WHERE expense_id = expense.id;
                IF NOT p_external THEN
                    PERFORM amuniva.shared_expense_post(expense, p_actor, p_account, p_category);
                END IF;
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

REVOKE ALL ON FUNCTION amuniva.shared_expense_post(amuniva.shared_expenses, uuid, uuid, uuid),
    amuniva.shared_expense_reverse(bigint, uuid), amuniva.shared_expense_has_reimbursement(bigint),
    amuniva.guard_shared_expense_reversal(),
    amuniva.command_shared_expense(uuid, uuid, uuid, text, uuid, uuid, boolean, uuid, text, date, bigint, text, uuid[], bigint[], bigint[])
    FROM PUBLIC;
GRANT EXECUTE ON FUNCTION
    amuniva.command_shared_expense(uuid, uuid, uuid, text, uuid, uuid, boolean, uuid, text, date, bigint, text, uuid[], bigint[], bigint[])
    TO app_runtime;

-- +goose Down
SET LOCAL lock_timeout = '5s';
LOCK TABLE amuniva.shared_expenses IN ACCESS EXCLUSIVE MODE;
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM amuniva.shared_expenses) THEN
        RAISE EXCEPTION 'Shared expense history exists; use a forward migration';
    END IF;
END;
$$;
-- +goose StatementEnd

DROP FUNCTION amuniva.command_shared_expense(uuid, uuid, uuid, text, uuid, uuid, boolean, uuid, text, date, bigint, text, uuid[], bigint[], bigint[]);
DROP TRIGGER journal_entries_guard_shared_expense_reversal ON amuniva.journal_entries;
DROP FUNCTION amuniva.guard_shared_expense_reversal();
DROP FUNCTION amuniva.shared_expense_has_reimbursement(bigint);
DROP FUNCTION amuniva.shared_expense_reverse(bigint, uuid);
DROP FUNCTION amuniva.shared_expense_post(amuniva.shared_expenses, uuid, uuid, uuid);
DROP TABLE amuniva.shared_expense_postings;
