-- +goose Up
SET LOCAL lock_timeout = '5s';

ALTER TABLE amuniva.goal_contributions
    ADD COLUMN financial_transaction_id bigint,
    DROP CONSTRAINT goal_contributions_kind_check,
    ADD CONSTRAINT goal_contributions_kind_check CHECK (kind IN ('CONTRIBUTION', 'WITHDRAWAL', 'USE')),
    ADD CONSTRAINT goal_contributions_use_link_check CHECK (
        (kind = 'USE') = (financial_transaction_id IS NOT NULL)
        AND (kind <> 'USE' OR (financial_account_id IS NOT NULL AND note IS NULL))
    ),
    ADD CONSTRAINT goal_contributions_transaction_fk FOREIGN KEY (financial_transaction_id, space_id)
        REFERENCES amuniva.financial_transactions (id, space_id) ON DELETE RESTRICT;

CREATE UNIQUE INDEX goal_contributions_transaction_idx
    ON amuniva.goal_contributions (financial_transaction_id) WHERE financial_transaction_id IS NOT NULL;

GRANT SELECT (financial_transaction_id) ON amuniva.goal_contributions TO app_runtime;

-- The worker already purges reservations. The original composite response
-- expires with its reservation, while the durable use stays in goal history.
CREATE TABLE amuniva.goal_use_responses (
    reservation_id bigint PRIMARY KEY REFERENCES amuniva.idempotency_records (id) ON DELETE CASCADE,
    response jsonb NOT NULL CHECK (jsonb_typeof(response) = 'object')
);
GRANT SELECT, INSERT ON amuniva.goal_use_responses TO app_runtime;

-- Only the public wrapper may call the former reversal implementation.
ALTER FUNCTION amuniva.reverse_financial_transaction(uuid, uuid, uuid, date)
    RENAME TO reverse_financial_transaction_core;
REVOKE EXECUTE ON FUNCTION amuniva.reverse_financial_transaction_core(uuid, uuid, uuid, date) FROM app_runtime;

-- +goose StatementBegin
CREATE FUNCTION amuniva.guard_goal_use_void() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM amuniva.financial_transactions r
        WHERE r.space_id = OLD.space_id AND r.reversal_of_transaction_id = OLD.financial_transaction_id
    ) THEN
        RAISE EXCEPTION 'A goal use must be voided by reversing its expense' USING ERRCODE = 'AM173';
    END IF;
    RETURN NEW;
END;
$$;

CREATE FUNCTION amuniva.record_goal_use(
    p_space uuid, p_actor uuid, p_goal uuid, p_account uuid,
    p_category uuid, p_amount bigint, p_description text, p_date date
) RETURNS uuid
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
DECLARE
    goal_row amuniva.goals%ROWTYPE;
    account_row amuniva.financial_accounts%ROWTYPE;
    reserved bigint;
    released bigint;
    movement uuid;
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM amuniva.spaces
        WHERE id = p_space AND kind = 'PERSONAL' AND personal_owner_user_id = p_actor
    ) THEN
        RAISE EXCEPTION 'Personal space not found' USING ERRCODE = 'AM107';
    END IF;

    SELECT * INTO goal_row FROM amuniva.goals
    WHERE public_id = p_goal AND space_id = p_space FOR UPDATE;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'Goal not found' USING ERRCODE = 'AM107';
    END IF;
    SELECT * INTO account_row FROM amuniva.financial_accounts
    WHERE id = p_account AND space_id = p_space FOR NO KEY UPDATE;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'Account not found' USING ERRCODE = 'AM107';
    END IF;
    IF account_row.status <> 'ACTIVE' THEN
        RAISE EXCEPTION 'Account is archived' USING ERRCODE = 'AM170';
    END IF;
    IF goal_row.status <> 'ACTIVE' THEN
        RAISE EXCEPTION 'Goal is archived' USING ERRCODE = 'AM171';
    END IF;

    SELECT amount_minor INTO reserved FROM amuniva.goal_earmarks
    WHERE space_id = p_space AND financial_account_id = p_account AND goal_id = goal_row.id;
    IF coalesce(reserved, 0) <= 0 THEN
        RAISE EXCEPTION 'Goal has no earmark in this account' USING ERRCODE = 'AM172';
    END IF;
    IF p_category IS NULL THEN
        RAISE EXCEPTION 'An expense category is required' USING ERRCODE = 'AM114';
    END IF;

    IF NOT EXISTS (
        SELECT 1 FROM amuniva.transaction_categories WHERE space_id = p_space AND public_id = p_category
    ) THEN
        RAISE EXCEPTION 'Category not found' USING ERRCODE = 'AM107';
    END IF;

    released := least(p_amount, reserved);
    SELECT t.transaction_public_id INTO STRICT movement FROM amuniva.record_financial_transaction(
        p_space, p_actor, 'EXPENSE', p_account, NULL, p_category, p_amount, p_description, p_date
    ) t;

    -- Posting first preserves its account rules, including nonnegative CASH.
    -- A top-up may spend free funds only, so compare the resulting balance
    -- with all remaining earmarks while still holding the account lock.
    IF p_amount > released AND (
        SELECT b.debit_total_minor - b.credit_total_minor
        FROM amuniva.ledger_account_balances b
        WHERE b.space_id = p_space AND b.ledger_account_id = account_row.ledger_account_id
    ) < (
        SELECT coalesce(sum(e.amount_minor), 0) - released
        FROM amuniva.goal_earmarks e WHERE e.space_id = p_space AND e.financial_account_id = p_account
    ) THEN
        RAISE EXCEPTION 'Insufficient available balance' USING ERRCODE = 'AM174';
    END IF;

    INSERT INTO amuniva.goal_contributions
        (goal_id, space_id, kind, amount_minor, contribution_date, financial_account_id, financial_transaction_id)
    SELECT goal_row.id, p_space, 'USE', released, p_date, p_account, t.id
    FROM amuniva.financial_transactions t WHERE t.space_id = p_space AND t.public_id = movement;
    RETURN movement;
END;
$$;

CREATE FUNCTION amuniva.reverse_financial_transaction(
    p_space_id uuid, p_transaction_public_id uuid, p_actor_user_id uuid, p_effective_date date
) RETURNS TABLE (transaction_public_id uuid, journal_entry_public_id uuid)
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
DECLARE
    goal_use amuniva.goal_contributions%ROWTYPE;
    goal_status text;
    account_row amuniva.financial_accounts%ROWTYPE;
    reversal record;
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM amuniva.spaces
        WHERE id = p_space_id AND kind = 'PERSONAL' AND personal_owner_user_id = p_actor_user_id
    ) THEN
        RAISE EXCEPTION 'Personal space not found' USING ERRCODE = 'AM107';
    END IF;

    SELECT c.* INTO goal_use FROM amuniva.goal_contributions c
    JOIN amuniva.financial_transactions t ON t.id = c.financial_transaction_id AND t.space_id = c.space_id
    WHERE t.space_id = p_space_id AND t.public_id = p_transaction_public_id;
    IF NOT FOUND THEN
        RETURN QUERY SELECT * FROM amuniva.reverse_financial_transaction_core(
            p_space_id, p_transaction_public_id, p_actor_user_id, p_effective_date
        );
        RETURN;
    END IF;

    SELECT g.status INTO STRICT goal_status FROM amuniva.goals g
    WHERE g.id = goal_use.goal_id AND g.space_id = p_space_id FOR UPDATE;
    SELECT * INTO STRICT account_row FROM amuniva.financial_accounts
    WHERE id = goal_use.financial_account_id AND space_id = p_space_id FOR NO KEY UPDATE;

    IF EXISTS (
        SELECT 1 FROM amuniva.financial_transactions r
        WHERE r.space_id = p_space_id AND r.reversal_of_transaction_id = goal_use.financial_transaction_id
    ) THEN
        RAISE EXCEPTION 'Movement already reversed' USING ERRCODE = 'AM108';
    END IF;
    IF account_row.status <> 'ACTIVE' THEN
        RAISE EXCEPTION 'Account is archived' USING ERRCODE = 'AM170';
    END IF;
    IF goal_status <> 'ACTIVE' THEN
        RAISE EXCEPTION 'Goal is archived' USING ERRCODE = 'AM171';
    END IF;

    SELECT * INTO STRICT reversal FROM amuniva.reverse_financial_transaction_core(
        p_space_id, p_transaction_public_id, p_actor_user_id, p_effective_date
    );

    IF (
        SELECT b.debit_total_minor - b.credit_total_minor
        FROM amuniva.ledger_account_balances b
        WHERE b.space_id = p_space_id AND b.ledger_account_id = account_row.ledger_account_id
    ) < (
        SELECT coalesce(sum(e.amount_minor), 0) + goal_use.amount_minor
        FROM amuniva.goal_earmarks e
        WHERE e.space_id = p_space_id AND e.financial_account_id = goal_use.financial_account_id
    ) THEN
        RAISE EXCEPTION 'Insufficient available balance' USING ERRCODE = 'AM174';
    END IF;

    UPDATE amuniva.goal_contributions SET voided_at = now(), voided_by = p_actor_user_id
    WHERE id = goal_use.id AND space_id = p_space_id;
    RETURN QUERY SELECT reversal.transaction_public_id, reversal.journal_entry_public_id;
END;
$$;
-- +goose StatementEnd

CREATE TRIGGER goal_use_void BEFORE UPDATE ON amuniva.goal_contributions
    FOR EACH ROW WHEN (OLD.kind = 'USE') EXECUTE FUNCTION amuniva.guard_goal_use_void();

REVOKE ALL ON FUNCTION amuniva.guard_goal_use_void(),
    amuniva.record_goal_use(uuid, uuid, uuid, uuid, uuid, bigint, text, date),
    amuniva.reverse_financial_transaction(uuid, uuid, uuid, date) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION amuniva.record_goal_use(uuid, uuid, uuid, uuid, uuid, bigint, text, date),
    amuniva.reverse_financial_transaction(uuid, uuid, uuid, date) TO app_runtime;

-- +goose Down
-- Roll forward once a use exists. Removing its link would permit a reversal
-- without restoring the reservation and would change goal progress.
SET LOCAL lock_timeout = '5s';

-- +goose StatementBegin
DO $$
BEGIN
    LOCK TABLE amuniva.goal_contributions IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM amuniva.goal_contributions WHERE kind = 'USE') THEN
        RAISE EXCEPTION 'Cannot discard goal use history';
    END IF;
END;
$$;
-- +goose StatementEnd

DROP TRIGGER goal_use_void ON amuniva.goal_contributions;
DROP FUNCTION amuniva.guard_goal_use_void();
DROP FUNCTION amuniva.record_goal_use(uuid, uuid, uuid, uuid, uuid, bigint, text, date);
DROP FUNCTION amuniva.reverse_financial_transaction(uuid, uuid, uuid, date);
ALTER FUNCTION amuniva.reverse_financial_transaction_core(uuid, uuid, uuid, date)
    RENAME TO reverse_financial_transaction;
GRANT EXECUTE ON FUNCTION amuniva.reverse_financial_transaction(uuid, uuid, uuid, date) TO app_runtime;

DROP TABLE amuniva.goal_use_responses;
DROP INDEX amuniva.goal_contributions_transaction_idx;
ALTER TABLE amuniva.goal_contributions
    DROP CONSTRAINT goal_contributions_use_link_check,
    DROP CONSTRAINT goal_contributions_kind_check,
    ADD CONSTRAINT goal_contributions_kind_check CHECK (kind IN ('CONTRIBUTION', 'WITHDRAWAL')),
    DROP COLUMN financial_transaction_id;
