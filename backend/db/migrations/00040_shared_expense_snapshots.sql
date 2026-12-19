-- +goose Up
SET LOCAL lock_timeout = '5s';

CREATE TABLE amuniva.shared_expenses (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    public_id uuid NOT NULL DEFAULT uuidv7() UNIQUE,
    space_id uuid NOT NULL,
    space_kind text NOT NULL DEFAULT 'HOUSEHOLD' CHECK (space_kind = 'HOUSEHOLD'),
    currency_code char(3) NOT NULL DEFAULT 'USD' CHECK (currency_code = 'USD'),
    registered_by_user_id uuid NOT NULL,
    payer_user_id uuid NOT NULL,
    description text NOT NULL CHECK (char_length(description) <= 500 AND btrim(description) <> ''),
    expense_date date NOT NULL CHECK (expense_date BETWEEN DATE '1900-01-01' AND DATE '9999-12-31'),
    total_minor bigint NOT NULL CHECK (total_minor BETWEEN 1 AND 100000000000000),
    split_method text NOT NULL CHECK (split_method IN ('EQUAL', 'PERCENT', 'AMOUNTS')),
    settlement_policy text NOT NULL DEFAULT 'REIMBURSE' CHECK (settlement_policy = 'REIMBURSE'),
    status text NOT NULL DEFAULT 'PENDING_PAYER'
        CHECK (status IN ('PENDING_PAYER', 'CONFIRMED', 'DISPUTED', 'REJECTED', 'VOIDING', 'VOIDED')),
    created_at timestamptz NOT NULL DEFAULT now(),
    created_in_transaction xid8 NOT NULL DEFAULT pg_current_xact_id(),
    UNIQUE (id, space_id),
    UNIQUE (id, space_id, payer_user_id, total_minor),
    FOREIGN KEY (space_id) REFERENCES amuniva.households (space_id),
    FOREIGN KEY (space_id, space_kind, currency_code) REFERENCES amuniva.spaces (id, kind, currency_code),
    FOREIGN KEY (space_id, registered_by_user_id) REFERENCES amuniva.space_memberships (space_id, user_id),
    FOREIGN KEY (space_id, payer_user_id) REFERENCES amuniva.space_memberships (space_id, user_id)
);

CREATE INDEX shared_expenses_household_history_idx ON amuniva.shared_expenses (space_id, expense_date DESC, id DESC);
CREATE INDEX shared_expenses_payer_inbox_idx ON amuniva.shared_expenses (payer_user_id, id) WHERE status = 'PENDING_PAYER';

CREATE TABLE amuniva.shared_expense_allocations (
    expense_id bigint NOT NULL,
    space_id uuid NOT NULL,
    user_id uuid NOT NULL,
    member_order smallint NOT NULL CHECK (member_order BETWEEN 1 AND 6),
    -- Zero for EQUAL, basis points for PERCENT, minor units for AMOUNTS.
    split_parameter bigint NOT NULL CHECK (split_parameter BETWEEN 0 AND 100000000000000),
    amount_minor bigint NOT NULL CHECK (amount_minor BETWEEN 0 AND 100000000000000),
    status text NOT NULL DEFAULT 'PENDING'
        CHECK (status IN ('PENDING', 'PAYER', 'ACCEPTED', 'REJECTED', 'CLOSED', 'VOID_PENDING', 'VOIDED')),
    PRIMARY KEY (expense_id, user_id),
    UNIQUE (expense_id, member_order),
    FOREIGN KEY (expense_id, space_id) REFERENCES amuniva.shared_expenses (id, space_id),
    FOREIGN KEY (space_id, user_id) REFERENCES amuniva.space_memberships (space_id, user_id)
);

CREATE INDEX shared_expense_allocations_membership_idx ON amuniva.shared_expense_allocations (space_id, user_id);
CREATE INDEX shared_expense_allocations_member_inbox_idx ON amuniva.shared_expense_allocations (user_id, expense_id)
    WHERE status IN ('PENDING', 'VOID_PENDING');

CREATE TABLE amuniva.shared_expense_payments (
    expense_id bigint PRIMARY KEY,
    space_id uuid NOT NULL,
    payer_user_id uuid NOT NULL,
    amount_minor bigint NOT NULL CHECK (amount_minor BETWEEN 1 AND 100000000000000),
    confirmed_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (expense_id, space_id, payer_user_id, amount_minor)
        REFERENCES amuniva.shared_expenses (id, space_id, payer_user_id, total_minor)
);

CREATE TABLE amuniva.shared_expense_events (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    expense_id bigint NOT NULL,
    space_id uuid NOT NULL,
    actor_user_id uuid NOT NULL,
    event_type text NOT NULL CHECK (event_type IN (
        'REGISTERED', 'PAYER_CONFIRMED', 'PAYER_REJECTED', 'ALLOCATION_ACCEPTED', 'ALLOCATION_REJECTED',
        'VOID_REQUESTED', 'ALLOCATION_VOID_CONFIRMED', 'VOID_COMPLETED'
    )),
    created_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (expense_id, space_id) REFERENCES amuniva.shared_expenses (id, space_id),
    FOREIGN KEY (space_id, actor_user_id) REFERENCES amuniva.space_memberships (space_id, user_id)
);

CREATE INDEX shared_expense_events_expense_idx ON amuniva.shared_expense_events (expense_id, id);
CREATE INDEX shared_expense_events_membership_idx ON amuniva.shared_expense_events (space_id, actor_user_id);

CREATE TRIGGER shared_expenses_immutable_fields BEFORE UPDATE ON amuniva.shared_expenses
    FOR EACH ROW EXECUTE FUNCTION amuniva.prevent_immutable_columns(
        'id', 'public_id', 'space_id', 'space_kind', 'currency_code', 'registered_by_user_id',
        'payer_user_id', 'description', 'expense_date', 'total_minor', 'split_method', 'settlement_policy', 'created_at', 'created_in_transaction'
    );
CREATE TRIGGER shared_expense_allocations_immutable_fields BEFORE UPDATE ON amuniva.shared_expense_allocations
    FOR EACH ROW EXECUTE FUNCTION amuniva.prevent_immutable_columns(
        'expense_id', 'space_id', 'user_id', 'member_order', 'split_parameter', 'amount_minor'
    );

CREATE TRIGGER shared_expenses_prevent_delete BEFORE DELETE ON amuniva.shared_expenses
    FOR EACH ROW EXECUTE FUNCTION amuniva.prevent_event_mutation();
CREATE TRIGGER shared_expenses_prevent_truncate BEFORE TRUNCATE ON amuniva.shared_expenses
    FOR EACH STATEMENT EXECUTE FUNCTION amuniva.prevent_event_mutation();
CREATE TRIGGER shared_expense_allocations_prevent_delete BEFORE DELETE ON amuniva.shared_expense_allocations
    FOR EACH ROW EXECUTE FUNCTION amuniva.prevent_event_mutation();
CREATE TRIGGER shared_expense_allocations_prevent_truncate BEFORE TRUNCATE ON amuniva.shared_expense_allocations
    FOR EACH STATEMENT EXECUTE FUNCTION amuniva.prevent_event_mutation();

CREATE TRIGGER shared_expense_payments_immutable BEFORE UPDATE OR DELETE ON amuniva.shared_expense_payments
    FOR EACH ROW EXECUTE FUNCTION amuniva.prevent_event_mutation();
CREATE TRIGGER shared_expense_payments_prevent_truncate BEFORE TRUNCATE ON amuniva.shared_expense_payments
    FOR EACH STATEMENT EXECUTE FUNCTION amuniva.prevent_event_mutation();
CREATE TRIGGER shared_expense_events_immutable BEFORE UPDATE OR DELETE ON amuniva.shared_expense_events
    FOR EACH ROW EXECUTE FUNCTION amuniva.prevent_event_mutation();
CREATE TRIGGER shared_expense_events_prevent_truncate BEFORE TRUNCATE ON amuniva.shared_expense_events
    FOR EACH STATEMENT EXECUTE FUNCTION amuniva.prevent_event_mutation();

-- +goose StatementBegin
CREATE FUNCTION amuniva.prevent_late_shared_expense_allocation() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM amuniva.shared_expenses
        WHERE id = NEW.expense_id AND space_id = NEW.space_id AND created_in_transaction = pg_current_xact_id()
    ) THEN
        RAISE EXCEPTION 'Shared expense allocations are immutable after registration' USING ERRCODE = 'AM002';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd

REVOKE ALL ON FUNCTION amuniva.prevent_late_shared_expense_allocation() FROM PUBLIC;
CREATE TRIGGER shared_expense_allocations_prevent_late_insert BEFORE INSERT ON amuniva.shared_expense_allocations
    FOR EACH ROW EXECUTE FUNCTION amuniva.prevent_late_shared_expense_allocation();

-- +goose StatementBegin
CREATE FUNCTION amuniva.assert_shared_expense_snapshot() RETURNS trigger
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

REVOKE ALL ON FUNCTION amuniva.assert_shared_expense_snapshot() FROM PUBLIC;

CREATE CONSTRAINT TRIGGER shared_expenses_assert_snapshot
    AFTER INSERT OR UPDATE ON amuniva.shared_expenses DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW EXECUTE FUNCTION amuniva.assert_shared_expense_snapshot();
CREATE CONSTRAINT TRIGGER shared_expense_allocations_assert_snapshot
    AFTER INSERT OR UPDATE ON amuniva.shared_expense_allocations DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW EXECUTE FUNCTION amuniva.assert_shared_expense_snapshot();
CREATE CONSTRAINT TRIGGER shared_expense_payments_assert_snapshot
    AFTER INSERT ON amuniva.shared_expense_payments DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW EXECUTE FUNCTION amuniva.assert_shared_expense_snapshot();

-- The runtime reads shared facts. A later command façade owns all writes.
GRANT SELECT ON amuniva.shared_expenses, amuniva.shared_expense_allocations,
    amuniva.shared_expense_payments TO app_runtime;

-- +goose Down
SET LOCAL lock_timeout = '5s';
LOCK TABLE amuniva.shared_expenses, amuniva.shared_expense_allocations,
    amuniva.shared_expense_payments, amuniva.shared_expense_events IN ACCESS EXCLUSIVE MODE;
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM amuniva.shared_expenses) THEN
        RAISE EXCEPTION 'Shared expense history exists; use a forward migration';
    END IF;
END;
$$;
-- +goose StatementEnd

DROP TABLE amuniva.shared_expense_events, amuniva.shared_expense_payments,
    amuniva.shared_expense_allocations, amuniva.shared_expenses;
DROP FUNCTION amuniva.assert_shared_expense_snapshot();
DROP FUNCTION amuniva.prevent_late_shared_expense_allocation();
