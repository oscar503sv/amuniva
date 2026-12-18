-- +goose Up
SET LOCAL lock_timeout = '5s';

CREATE TABLE amuniva.obligations (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    public_id uuid NOT NULL DEFAULT uuidv7() UNIQUE,
    space_id uuid NOT NULL,
    space_kind text NOT NULL DEFAULT 'PERSONAL' CHECK (space_kind = 'PERSONAL'),
    currency_code char(3) NOT NULL,
    name text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 100 AND btrim(name) <> ''),
    category_id bigint,
    category_kind text NOT NULL DEFAULT 'EXPENSE' CHECK (category_kind = 'EXPENSE'),
    suggested_account_id uuid,
    expected_minor bigint NOT NULL CHECK (expected_minor BETWEEN 1 AND 100000000000000),
    frequency text NOT NULL,
    frequency_interval smallint NOT NULL CHECK (frequency_interval BETWEEN 1 AND 12),
    day_of_month smallint,
    day_of_week smallint,
    month_of_year smallint,
    start_date date NOT NULL,
    end_date date,
    status text NOT NULL CHECK (status IN ('ACTIVE', 'PAUSED', 'ARCHIVED')),
    reminder_days smallint CHECK (reminder_days BETWEEN 0 AND 30),
    reminder_enabled boolean NOT NULL CHECK (NOT reminder_enabled OR reminder_days IS NOT NULL),
    materialized_through date,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CHECK (end_date >= start_date),
    CHECK (CASE frequency
        WHEN 'WEEKLY' THEN day_of_week IS NOT NULL AND day_of_week BETWEEN 1 AND 7
            AND day_of_month IS NULL AND month_of_year IS NULL
        WHEN 'MONTHLY' THEN day_of_month IS NOT NULL AND day_of_month BETWEEN 1 AND 31
            AND day_of_week IS NULL AND month_of_year IS NULL
        WHEN 'YEARLY' THEN month_of_year IS NOT NULL AND month_of_year BETWEEN 1 AND 12
            AND day_of_month IS NOT NULL AND day_of_month BETWEEN 1 AND
                CASE month_of_year WHEN 2 THEN 29 WHEN 4 THEN 30 WHEN 6 THEN 30
                    WHEN 9 THEN 30 WHEN 11 THEN 30 ELSE 31 END
            AND day_of_week IS NULL
        ELSE false END),
    UNIQUE (id, space_id, currency_code),
    FOREIGN KEY (space_id, space_kind, currency_code) REFERENCES amuniva.spaces (id, kind, currency_code),
    FOREIGN KEY (category_id, space_id, category_kind) REFERENCES amuniva.transaction_categories (id, space_id, kind),
    FOREIGN KEY (suggested_account_id, space_id, currency_code) REFERENCES amuniva.financial_accounts (id, space_id, currency_code)
);

CREATE INDEX obligations_space_public_idx ON amuniva.obligations (space_id, public_id);
CREATE INDEX obligations_category_idx ON amuniva.obligations (category_id) WHERE category_id IS NOT NULL;
CREATE INDEX obligations_suggested_account_idx
    ON amuniva.obligations (suggested_account_id) WHERE suggested_account_id IS NOT NULL;

CREATE TABLE amuniva.obligation_occurrences (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    public_id uuid NOT NULL DEFAULT uuidv7() UNIQUE,
    obligation_id bigint NOT NULL,
    space_id uuid NOT NULL,
    currency_code char(3) NOT NULL,
    due_date date NOT NULL,
    expected_minor bigint NOT NULL CHECK (expected_minor BETWEEN 1 AND 100000000000000),
    amount_adjusted boolean NOT NULL DEFAULT false,
    status text NOT NULL DEFAULT 'PENDING' CHECK (status IN ('PENDING', 'PAID', 'SKIPPED')),
    financial_transaction_id bigint UNIQUE,
    paid_at timestamptz,
    UNIQUE (obligation_id, due_date),
    CHECK ((status = 'PAID' AND financial_transaction_id IS NOT NULL AND paid_at IS NOT NULL)
        OR (status <> 'PAID' AND financial_transaction_id IS NULL AND paid_at IS NULL)),
    FOREIGN KEY (obligation_id, space_id, currency_code) REFERENCES amuniva.obligations (id, space_id, currency_code),
    FOREIGN KEY (financial_transaction_id, space_id, currency_code) REFERENCES amuniva.financial_transactions (id, space_id, currency_code)
);

CREATE INDEX obligation_occurrences_space_due_idx
    ON amuniva.obligation_occurrences (space_id, due_date, public_id);

GRANT SELECT (id, public_id, space_id, currency_code, name, category_id, suggested_account_id, expected_minor,
    frequency, frequency_interval, day_of_month, day_of_week, month_of_year, start_date, end_date,
    status, reminder_days, reminder_enabled, materialized_through, created_at, updated_at),
    INSERT (space_id, currency_code, name, category_id, suggested_account_id, expected_minor,
    frequency, frequency_interval, day_of_month, day_of_week, month_of_year, start_date, end_date,
    status, reminder_days, reminder_enabled),
    UPDATE (name, category_id, suggested_account_id, expected_minor, frequency, frequency_interval,
    day_of_month, day_of_week, month_of_year, start_date, end_date, status, reminder_days, reminder_enabled, materialized_through, updated_at)
    ON amuniva.obligations TO app_runtime;

GRANT SELECT (id, public_id, obligation_id, space_id, currency_code, due_date, expected_minor, amount_adjusted, status,
    financial_transaction_id, paid_at),
    INSERT (obligation_id, space_id, currency_code, due_date, expected_minor),
    UPDATE (expected_minor, amount_adjusted, status, financial_transaction_id, paid_at), DELETE
    ON amuniva.obligation_occurrences TO app_runtime;

ALTER TABLE amuniva.audit_events
    DROP CONSTRAINT audit_events_action_check,
    ADD CONSTRAINT audit_events_action_check CHECK (action IN (
        'PROFILE_DISPLAY_NAME_CHANGED', 'PROFILE_LOCALE_CHANGED', 'PROFILE_TIME_ZONE_CHANGED',
        'FINANCIAL_ACCOUNT_CREATED', 'FINANCIAL_ACCOUNT_UPDATED',
        'FINANCIAL_ACCOUNT_ARCHIVED', 'FINANCIAL_ACCOUNT_REACTIVATED',
        'FINANCIAL_TRANSACTION_RECORDED', 'FINANCIAL_TRANSACTION_REVERSED',
        'FINANCIAL_TRANSACTION_CATEGORY_UPDATED', 'FINANCIAL_TRANSACTION_DESCRIPTION_UPDATED',
        'FINANCIAL_TRANSACTION_CATEGORY_AND_DESCRIPTION_UPDATED',
        'BUDGET_CREATED', 'BUDGET_LIMIT_UPDATED', 'BUDGET_DELETED',
        'BUDGET_ALLOCATION_UPSERTED', 'BUDGET_ALLOCATION_DELETED',
        'FINANCIAL_ACCOUNT_OPENING_BALANCE_CORRECTED',
        'OBLIGATION_CREATED',
        'OBLIGATION_UPDATED',
        'OBLIGATION_ARCHIVED',
        'OCCURRENCE_LINKED',
        'OCCURRENCE_UNLINKED',
        'OCCURRENCE_PAID',
        'OCCURRENCE_SKIPPED',
        'OCCURRENCE_UNSKIPPED',
        'OCCURRENCE_AMOUNT_UPDATED',
        'OCCURRENCE_UNLINKED_BY_REVERSAL'
    ));

ALTER TABLE amuniva.audit_events
    ADD COLUMN related_transaction_public_id uuid,
    ADD CONSTRAINT audit_events_occurrence_transaction_check CHECK (
        (related_transaction_public_id IS NOT NULL) =
        (action IN ('OCCURRENCE_LINKED', 'OCCURRENCE_UNLINKED', 'OCCURRENCE_PAID', 'OCCURRENCE_UNLINKED_BY_REVERSAL'))
    );

GRANT INSERT (related_transaction_public_id) ON amuniva.audit_events TO app_runtime;

ALTER TABLE amuniva.audit_events
    DROP CONSTRAINT audit_events_resource_type_check,
    ADD CONSTRAINT audit_events_resource_type_check CHECK (resource_type IN ('USER', 'FINANCIAL_ACCOUNT', 'FINANCIAL_TRANSACTION', 'BUDGET', 'OBLIGATION', 'OBLIGATION_OCCURRENCE'));

-- +goose Down
-- Only for empty development/CI databases. Applied environments roll forward.
SET LOCAL lock_timeout = '5s';

-- +goose StatementBegin
DO $$
BEGIN
    LOCK TABLE amuniva.obligations, amuniva.obligation_occurrences IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM amuniva.obligations) THEN
        RAISE EXCEPTION 'Cannot drop nonempty obligations';
    END IF;
END;
$$;
-- +goose StatementEnd

ALTER TABLE amuniva.audit_events
    DROP CONSTRAINT audit_events_action_check,
    ADD CONSTRAINT audit_events_action_check CHECK (action IN (
        'PROFILE_DISPLAY_NAME_CHANGED', 'PROFILE_LOCALE_CHANGED', 'PROFILE_TIME_ZONE_CHANGED',
        'FINANCIAL_ACCOUNT_CREATED', 'FINANCIAL_ACCOUNT_UPDATED',
        'FINANCIAL_ACCOUNT_ARCHIVED', 'FINANCIAL_ACCOUNT_REACTIVATED',
        'FINANCIAL_TRANSACTION_RECORDED', 'FINANCIAL_TRANSACTION_REVERSED',
        'FINANCIAL_TRANSACTION_CATEGORY_UPDATED', 'FINANCIAL_TRANSACTION_DESCRIPTION_UPDATED',
        'FINANCIAL_TRANSACTION_CATEGORY_AND_DESCRIPTION_UPDATED',
        'BUDGET_CREATED', 'BUDGET_LIMIT_UPDATED', 'BUDGET_DELETED',
        'BUDGET_ALLOCATION_UPSERTED', 'BUDGET_ALLOCATION_DELETED',
        'FINANCIAL_ACCOUNT_OPENING_BALANCE_CORRECTED'
    ));

ALTER TABLE amuniva.audit_events
    DROP CONSTRAINT audit_events_occurrence_transaction_check,
    DROP COLUMN related_transaction_public_id;

ALTER TABLE amuniva.audit_events
    DROP CONSTRAINT audit_events_resource_type_check,
    ADD CONSTRAINT audit_events_resource_type_check CHECK (resource_type IN ('USER', 'FINANCIAL_ACCOUNT', 'FINANCIAL_TRANSACTION', 'BUDGET'));

DROP TABLE amuniva.obligation_occurrences;
DROP TABLE amuniva.obligations;
