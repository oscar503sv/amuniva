-- +goose Up
SET lock_timeout = '5s';

CREATE TABLE amuniva.budgets (
    id uuid PRIMARY KEY DEFAULT uuidv7(),
    space_id uuid NOT NULL,
    space_kind text NOT NULL DEFAULT 'PERSONAL',
    currency_code char(3) NOT NULL,
    period date NOT NULL CHECK (period BETWEEN DATE '1900-01-01' AND DATE '9999-12-01' AND EXTRACT(DAY FROM period) = 1),
    total_limit bigint CHECK (total_limit BETWEEN 1 AND 100000000000000),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT budgets_space_period_key UNIQUE (space_id, period),
    UNIQUE (id, space_id),
    FOREIGN KEY (space_id, space_kind, currency_code)
        REFERENCES amuniva.spaces (id, kind, currency_code) ON DELETE RESTRICT
);

CREATE TABLE amuniva.budget_allocations (
    budget_id uuid NOT NULL,
    space_id uuid NOT NULL,
    category_id bigint NOT NULL,
    category_kind text NOT NULL DEFAULT 'EXPENSE' CHECK (category_kind = 'EXPENSE'),
    amount bigint NOT NULL CHECK (amount BETWEEN 1 AND 100000000000000),
    PRIMARY KEY (budget_id, category_id),
    FOREIGN KEY (budget_id, space_id) REFERENCES amuniva.budgets (id, space_id) ON DELETE CASCADE,
    FOREIGN KEY (category_id, space_id, category_kind)
        REFERENCES amuniva.transaction_categories (id, space_id, kind) ON DELETE RESTRICT
);

CREATE INDEX budget_allocations_category_idx ON amuniva.budget_allocations (category_id);

GRANT SELECT (id, space_id, currency_code, period, total_limit, created_at, updated_at),
      INSERT (space_id, currency_code, period, total_limit),
      UPDATE (total_limit, updated_at), DELETE ON amuniva.budgets TO app_runtime;
GRANT SELECT (budget_id, space_id, category_id, amount),
      INSERT (budget_id, space_id, category_id, amount),
      UPDATE (amount), DELETE ON amuniva.budget_allocations TO app_runtime;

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
        'BUDGET_ALLOCATION_UPSERTED', 'BUDGET_ALLOCATION_DELETED'
    ));

ALTER TABLE amuniva.audit_events
    DROP CONSTRAINT audit_events_resource_type_check,
    ADD CONSTRAINT audit_events_resource_type_check CHECK (resource_type IN ('USER', 'FINANCIAL_ACCOUNT', 'FINANCIAL_TRANSACTION', 'BUDGET'));

-- +goose Down
-- Only empty development/CI databases. Applied environments roll forward.
-- The restored audit constraints also refuse any historical budget events.
SET lock_timeout = '5s';

-- +goose StatementBegin
DO $$
BEGIN
    LOCK TABLE amuniva.budgets IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM amuniva.budgets) THEN
        RAISE EXCEPTION 'Cannot drop a nonempty budgets table';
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
        'FINANCIAL_TRANSACTION_CATEGORY_AND_DESCRIPTION_UPDATED'
    ));

ALTER TABLE amuniva.audit_events
    DROP CONSTRAINT audit_events_resource_type_check,
    ADD CONSTRAINT audit_events_resource_type_check CHECK (resource_type IN ('USER', 'FINANCIAL_ACCOUNT', 'FINANCIAL_TRANSACTION'));

DROP TABLE amuniva.budget_allocations;
DROP TABLE amuniva.budgets;
