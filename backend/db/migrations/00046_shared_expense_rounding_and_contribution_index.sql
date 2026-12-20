-- +goose Up
SET LOCAL lock_timeout = '5s';

-- Includes only the expenses used by the household contribution aggregates.
CREATE INDEX shared_expenses_contribution_idx
    ON amuniva.shared_expenses (space_id, id)
    WHERE status IN ('CONFIRMED', 'DISPUTED');

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION amuniva.assert_shared_expense_snapshot() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    expense amuniva.shared_expenses%ROWTYPE;
    target_id bigint;
    participant_count bigint;
    allocated numeric;
    parameters numeric;
    has_zero_weight boolean;
    has_amount_mismatch boolean;
    has_payment boolean;
    valid_allocation_states boolean;
    has_pending_void boolean;
    has_rejection boolean;
    has_rounding_mismatch boolean;
BEGIN
    IF TG_TABLE_NAME = 'shared_expenses' THEN
        target_id := NEW.id;
    ELSE
        target_id := NEW.expense_id;
    END IF;

    SELECT * INTO STRICT expense FROM amuniva.shared_expenses WHERE id = target_id;
    SELECT count(*), sum(amount_minor), sum(split_parameter), bool_or(split_parameter = 0),
           bool_or(split_parameter <> amount_minor),
           bool_and(CASE expense.status
               WHEN 'PENDING_PAYER' THEN status = 'PENDING'
               WHEN 'CONFIRMED' THEN CASE WHEN user_id = expense.payer_user_id
                   THEN status = 'PAYER' ELSE status IN ('PENDING', 'ACCEPTED') END
               WHEN 'DISPUTED' THEN CASE WHEN user_id = expense.payer_user_id
                   THEN status = 'PAYER' ELSE status IN ('PENDING', 'ACCEPTED', 'REJECTED') END
               WHEN 'REJECTED' THEN status = 'CLOSED'
               WHEN 'VOIDING' THEN status IN ('CLOSED', 'VOID_PENDING', 'VOIDED')
               WHEN 'VOIDED' THEN status IN ('CLOSED', 'VOIDED')
           END),
           bool_or(status = 'VOID_PENDING'),
           bool_or(status = 'REJECTED')
    INTO participant_count, allocated, parameters, has_zero_weight, has_amount_mismatch,
         valid_allocation_states, has_pending_void, has_rejection
    FROM amuniva.shared_expense_allocations WHERE expense_id = target_id;

    SELECT EXISTS (SELECT 1 FROM amuniva.shared_expense_payments WHERE expense_id = target_id)
    INTO has_payment;

    IF participant_count = 0 OR allocated <> expense.total_minor OR NOT valid_allocation_states
       OR (expense.status = 'VOIDING' AND NOT has_pending_void)
       OR (expense.status = 'DISPUTED' AND NOT has_rejection)
       OR (expense.split_method = 'EQUAL' AND parameters <> 0)
       OR (expense.split_method = 'PERCENT' AND parameters <> 10000)
       OR (expense.split_method = 'AMOUNTS' AND (has_zero_weight OR has_amount_mismatch))
       OR (expense.status IN ('CONFIRMED', 'DISPUTED', 'VOIDING') AND NOT has_payment)
       OR (expense.status IN ('PENDING_PAYER', 'REJECTED') AND has_payment) THEN
        RAISE EXCEPTION 'Inconsistent shared expense snapshot' USING ERRCODE = '23514';
    END IF;

    -- The allocation snapshot is already validated and immutable after its
    -- registration transaction. Historical zero-weight rounding stays intact.
    IF expense.split_method IN ('EQUAL', 'PERCENT')
       AND expense.created_in_transaction = pg_current_xact_id() THEN
        WITH floors AS (
            SELECT amount_minor,
                   (expense.split_method = 'EQUAL' OR split_parameter > 0) AS eligible,
                   row_number() OVER (
                       ORDER BY (expense.split_method = 'EQUAL' OR split_parameter > 0) DESC,
                                (user_id = expense.payer_user_id) DESC, member_order
                   ) AS priority,
                   CASE expense.split_method
                       WHEN 'EQUAL' THEN expense.total_minor / participant_count
                       WHEN 'PERCENT' THEN expense.total_minor * split_parameter / 10000
                   END AS floor_minor
            FROM amuniva.shared_expense_allocations WHERE expense_id = target_id
        ), shares AS (
            SELECT *, expense.total_minor - sum(floor_minor) OVER () AS remainder FROM floors
        )
        SELECT EXISTS (
            SELECT 1 FROM shares
            WHERE amount_minor <> floor_minor + CASE WHEN eligible AND priority <= remainder THEN 1 ELSE 0 END
        ) INTO has_rounding_mismatch;

        IF has_rounding_mismatch THEN
            RAISE EXCEPTION 'Inconsistent shared expense rounding' USING ERRCODE = '23514';
        END IF;
    END IF;

    RETURN NULL;
END;
$$;
-- +goose StatementEnd

-- +goose Down
SET LOCAL lock_timeout = '5s';

-- Conservative rollback: snapshots with zero-weight participants could use
-- either rounding rule. Keep all snapshots and correct forward when present.
LOCK TABLE amuniva.shared_expenses, amuniva.shared_expense_allocations IN ACCESS EXCLUSIVE MODE;
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (
        SELECT 1 FROM amuniva.shared_expenses AS e
        JOIN amuniva.shared_expense_allocations AS a ON a.expense_id = e.id
        WHERE e.split_method = 'PERCENT' AND a.split_parameter = 0
    ) THEN
        RAISE EXCEPTION 'Percentage snapshots with zero weights exist; use a forward migration';
    END IF;
END;
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION amuniva.assert_shared_expense_snapshot() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    expense amuniva.shared_expenses%ROWTYPE;
    target_id bigint;
    participant_count bigint;
    allocated numeric;
    parameters numeric;
    has_zero_weight boolean;
    has_amount_mismatch boolean;
    has_payment boolean;
    valid_allocation_states boolean;
    has_pending_void boolean;
    has_rejection boolean;
    has_rounding_mismatch boolean;
BEGIN
    IF TG_TABLE_NAME = 'shared_expenses' THEN
        target_id := NEW.id;
    ELSE
        target_id := NEW.expense_id;
    END IF;

    SELECT * INTO STRICT expense FROM amuniva.shared_expenses WHERE id = target_id;
    SELECT count(*), sum(amount_minor), sum(split_parameter), bool_or(split_parameter = 0),
           bool_or(split_parameter <> amount_minor),
           bool_and(CASE expense.status
               WHEN 'PENDING_PAYER' THEN status = 'PENDING'
               WHEN 'CONFIRMED' THEN CASE WHEN user_id = expense.payer_user_id
                   THEN status = 'PAYER' ELSE status IN ('PENDING', 'ACCEPTED') END
               WHEN 'DISPUTED' THEN CASE WHEN user_id = expense.payer_user_id
                   THEN status = 'PAYER' ELSE status IN ('PENDING', 'ACCEPTED', 'REJECTED') END
               WHEN 'REJECTED' THEN status = 'CLOSED'
               WHEN 'VOIDING' THEN status IN ('CLOSED', 'VOID_PENDING', 'VOIDED')
               WHEN 'VOIDED' THEN status IN ('CLOSED', 'VOIDED')
           END),
           bool_or(status = 'VOID_PENDING'),
           bool_or(status = 'REJECTED')
    INTO participant_count, allocated, parameters, has_zero_weight, has_amount_mismatch,
         valid_allocation_states, has_pending_void, has_rejection
    FROM amuniva.shared_expense_allocations WHERE expense_id = target_id;

    SELECT EXISTS (SELECT 1 FROM amuniva.shared_expense_payments WHERE expense_id = target_id)
    INTO has_payment;

    IF participant_count = 0 OR allocated <> expense.total_minor OR NOT valid_allocation_states
       OR (expense.status = 'VOIDING' AND NOT has_pending_void)
       OR (expense.status = 'DISPUTED' AND NOT has_rejection)
       OR (expense.split_method = 'EQUAL' AND parameters <> 0)
       OR (expense.split_method = 'PERCENT' AND parameters <> 10000)
       OR (expense.split_method = 'AMOUNTS' AND (has_zero_weight OR has_amount_mismatch))
       OR (expense.status IN ('CONFIRMED', 'DISPUTED', 'VOIDING') AND NOT has_payment)
       OR (expense.status IN ('PENDING_PAYER', 'REJECTED') AND has_payment) THEN
        RAISE EXCEPTION 'Inconsistent shared expense snapshot' USING ERRCODE = '23514';
    END IF;

    IF expense.split_method IN ('EQUAL', 'PERCENT') THEN
        WITH floors AS (
            SELECT amount_minor,
                   row_number() OVER (ORDER BY (user_id = expense.payer_user_id) DESC, member_order) AS priority,
                   CASE expense.split_method
                       WHEN 'EQUAL' THEN expense.total_minor / participant_count
                       WHEN 'PERCENT' THEN expense.total_minor * split_parameter / 10000
                   END AS floor_minor
            FROM amuniva.shared_expense_allocations WHERE expense_id = target_id
        ), shares AS (
            SELECT *, expense.total_minor - sum(floor_minor) OVER () AS remainder FROM floors
        )
        SELECT EXISTS (
            SELECT 1 FROM shares
            WHERE amount_minor <> floor_minor + CASE WHEN priority <= remainder THEN 1 ELSE 0 END
        ) INTO has_rounding_mismatch;

        IF has_rounding_mismatch THEN
            RAISE EXCEPTION 'Inconsistent shared expense rounding' USING ERRCODE = '23514';
        END IF;
    END IF;

    RETURN NULL;
END;
$$;
-- +goose StatementEnd

DROP INDEX amuniva.shared_expenses_contribution_idx;
