-- +goose Up
SET LOCAL lock_timeout = '5s';

-- Apply this migration and its backend together with traffic paused. The old
-- backend calls the 15-argument signature, and the new one calls the 14-argument
-- signature. Neither backend can run against the other schema.
-- ADR-049 amendment (2026-12-20): external payment is removed. The payer always
-- funds the expense from an own active account, so the payer's consumption share
-- always has a ledger entry and an account. Rows that were confirmed as external
-- payments before this migration are kept untouched and projections tolerate them.
-- AM135 is raised when a payer confirmation, or a registration by the payer, has
-- no funding account.
DROP FUNCTION amuniva.command_shared_expense(uuid, uuid, uuid, text, uuid, uuid, boolean, uuid, text, date, bigint, text, uuid[], bigint[], bigint[]);

-- +goose StatementBegin
CREATE FUNCTION amuniva.command_shared_expense(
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

REVOKE ALL ON FUNCTION amuniva.command_shared_expense(uuid, uuid, uuid, text, uuid, uuid, uuid, text, date, bigint, text, uuid[], bigint[], bigint[]) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION amuniva.command_shared_expense(uuid, uuid, uuid, text, uuid, uuid, uuid, text, date, bigint, text, uuid[], bigint[], bigint[]) TO app_runtime;

-- +goose Down
SET LOCAL lock_timeout = '5s';

-- Restores the previous facade. It only replaces a function: no expense, entry or
-- link is read or changed, so it is safe with data present. The previous facade
-- also accepted external payment; the application of this release must be rolled
-- back before running it, because it sends no p_external argument.
DROP FUNCTION amuniva.command_shared_expense(uuid, uuid, uuid, text, uuid, uuid, uuid, text, date, bigint, text, uuid[], bigint[], bigint[]);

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

REVOKE ALL ON FUNCTION amuniva.command_shared_expense(uuid, uuid, uuid, text, uuid, uuid, boolean, uuid, text, date, bigint, text, uuid[], bigint[], bigint[]) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION amuniva.command_shared_expense(uuid, uuid, uuid, text, uuid, uuid, boolean, uuid, text, date, bigint, text, uuid[], bigint[], bigint[]) TO app_runtime;
