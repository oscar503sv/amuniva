-- +goose Up
SET LOCAL lock_timeout = '5s';

CREATE TABLE amuniva.goals (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    public_id uuid NOT NULL UNIQUE DEFAULT uuidv7(),
    space_id uuid NOT NULL,
    space_kind text NOT NULL DEFAULT 'PERSONAL' CHECK (space_kind = 'PERSONAL'),
    currency_code char(3) NOT NULL DEFAULT 'USD' CHECK (currency_code = 'USD'),
    name text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 60 AND name = btrim(name) AND name !~ '[[:cntrl:]]'),
    target_minor bigint NOT NULL CHECK (target_minor BETWEEN 1 AND 100000000000000),
    target_date date CHECK (target_date BETWEEN DATE '1900-01-01' AND DATE '9999-12-31'),
    note text CHECK (char_length(note) <= 280 AND note !~ '[[:cntrl:]]'),
    status text NOT NULL DEFAULT 'ACTIVE' CHECK (status IN ('ACTIVE', 'ARCHIVED')),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    archived_at timestamptz,
    CHECK ((status = 'ARCHIVED') = (archived_at IS NOT NULL)),
    UNIQUE (id, space_id),
    FOREIGN KEY (space_id, space_kind, currency_code)
        REFERENCES amuniva.spaces (id, kind, currency_code) ON DELETE RESTRICT
);

CREATE INDEX goals_space_status_idx ON amuniva.goals (space_id, status, id DESC);

CREATE TABLE amuniva.goal_contributions (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    public_id uuid NOT NULL UNIQUE DEFAULT uuidv7(),
    goal_id bigint NOT NULL,
    space_id uuid NOT NULL,
    kind text NOT NULL CHECK (kind IN ('CONTRIBUTION', 'WITHDRAWAL')),
    amount_minor bigint NOT NULL CHECK (amount_minor BETWEEN 1 AND 100000000000000),
    contribution_date date NOT NULL CHECK (contribution_date BETWEEN DATE '1900-01-01' AND DATE '9999-12-31'),
    note text CHECK (char_length(note) <= 280 AND note !~ '[[:cntrl:]]'),
    created_at timestamptz NOT NULL DEFAULT now(),
    voided_at timestamptz,
    voided_by uuid REFERENCES amuniva.users (id) ON DELETE RESTRICT,
    CHECK ((voided_at IS NULL) = (voided_by IS NULL)),
    FOREIGN KEY (goal_id, space_id) REFERENCES amuniva.goals (id, space_id) ON DELETE RESTRICT
);

CREATE INDEX goal_contributions_history_idx
    ON amuniva.goal_contributions (goal_id, space_id, contribution_date DESC, public_id DESC);
CREATE INDEX goal_contributions_voided_by_idx
    ON amuniva.goal_contributions (voided_by) WHERE voided_by IS NOT NULL;

-- +goose StatementBegin
CREATE FUNCTION amuniva.guard_goal_contribution_void() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    IF OLD.voided_at IS NOT NULL OR NEW.voided_at IS NULL OR NEW.voided_by IS NULL THEN
        RAISE EXCEPTION 'Goal contribution can only be voided once' USING ERRCODE = '23514';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER goal_contribution_void BEFORE UPDATE ON amuniva.goal_contributions
    FOR EACH ROW EXECUTE FUNCTION amuniva.guard_goal_contribution_void();
REVOKE ALL ON FUNCTION amuniva.guard_goal_contribution_void() FROM PUBLIC;

GRANT SELECT (id, public_id, space_id, name, target_minor, target_date, note, status, created_at, updated_at, archived_at),
      INSERT (space_id, name, target_minor, target_date, note),
      UPDATE (name, target_minor, target_date, note, status, updated_at, archived_at)
      ON amuniva.goals TO app_runtime;
GRANT SELECT (public_id, goal_id, space_id, kind, amount_minor, contribution_date, note, created_at, voided_at),
      INSERT (goal_id, space_id, kind, amount_minor, contribution_date, note),
      UPDATE (voided_at, voided_by)
      ON amuniva.goal_contributions TO app_runtime;

ALTER TABLE amuniva.audit_events
    DROP CONSTRAINT audit_events_action_check,
    ADD CONSTRAINT audit_events_action_check CHECK (action IN (
        'PROFILE_DISPLAY_NAME_CHANGED', 'PROFILE_LOCALE_CHANGED', 'PROFILE_TIME_ZONE_CHANGED',
        'PROFILE_REMINDERS_CHANGED', 'PROFILE_CHANGED',
        'FINANCIAL_ACCOUNT_CREATED', 'FINANCIAL_ACCOUNT_UPDATED',
        'FINANCIAL_ACCOUNT_ARCHIVED', 'FINANCIAL_ACCOUNT_REACTIVATED',
        'FINANCIAL_TRANSACTION_RECORDED', 'FINANCIAL_TRANSACTION_REVERSED', 'FINANCIAL_TRANSACTION_BALANCE_ADJUSTED',
        'FINANCIAL_TRANSACTION_CATEGORY_UPDATED', 'FINANCIAL_TRANSACTION_DESCRIPTION_UPDATED',
        'FINANCIAL_TRANSACTION_CATEGORY_AND_DESCRIPTION_UPDATED',
        'LOAN_DETAILS_UPDATED',
        'RECEIVABLE_DETAILS_UPDATED',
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
        'OCCURRENCE_UNLINKED_BY_REVERSAL',
        'OCCURRENCE_REMINDER_DISMISSED',
        'OCCURRENCE_REMINDER_SNOOZED',
        'GOAL_CREATED', 'GOAL_UPDATED', 'GOAL_ARCHIVED', 'GOAL_REACTIVATED', 'GOAL_CONTRIBUTION_VOIDED'
    ));

ALTER TABLE amuniva.audit_events
    DROP CONSTRAINT audit_events_resource_type_check,
    ADD CONSTRAINT audit_events_resource_type_check CHECK (resource_type IN ('USER', 'FINANCIAL_ACCOUNT', 'FINANCIAL_TRANSACTION', 'BUDGET', 'OBLIGATION', 'OBLIGATION_OCCURRENCE', 'GOAL', 'GOAL_CONTRIBUTION'));

-- +goose Down
-- Empty development/CI only. In deployments with data roll back code and keep the schema.
SET LOCAL lock_timeout = '5s';

-- +goose StatementBegin
DO $$
BEGIN
    LOCK TABLE amuniva.goals, amuniva.goal_contributions IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM amuniva.goals) THEN
        RAISE EXCEPTION 'Cannot drop nonempty goals tables';
    END IF;
END;
$$;
-- +goose StatementEnd

ALTER TABLE amuniva.audit_events
    DROP CONSTRAINT audit_events_action_check,
    ADD CONSTRAINT audit_events_action_check CHECK (action IN (
        'PROFILE_DISPLAY_NAME_CHANGED', 'PROFILE_LOCALE_CHANGED', 'PROFILE_TIME_ZONE_CHANGED',
        'PROFILE_REMINDERS_CHANGED', 'PROFILE_CHANGED',
        'FINANCIAL_ACCOUNT_CREATED', 'FINANCIAL_ACCOUNT_UPDATED',
        'FINANCIAL_ACCOUNT_ARCHIVED', 'FINANCIAL_ACCOUNT_REACTIVATED',
        'FINANCIAL_TRANSACTION_RECORDED', 'FINANCIAL_TRANSACTION_REVERSED', 'FINANCIAL_TRANSACTION_BALANCE_ADJUSTED',
        'FINANCIAL_TRANSACTION_CATEGORY_UPDATED', 'FINANCIAL_TRANSACTION_DESCRIPTION_UPDATED',
        'FINANCIAL_TRANSACTION_CATEGORY_AND_DESCRIPTION_UPDATED',
        'LOAN_DETAILS_UPDATED',
        'RECEIVABLE_DETAILS_UPDATED',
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
        'OCCURRENCE_UNLINKED_BY_REVERSAL',
        'OCCURRENCE_REMINDER_DISMISSED',
        'OCCURRENCE_REMINDER_SNOOZED'
    ));

ALTER TABLE amuniva.audit_events
    DROP CONSTRAINT audit_events_resource_type_check,
    ADD CONSTRAINT audit_events_resource_type_check CHECK (resource_type IN ('USER', 'FINANCIAL_ACCOUNT', 'FINANCIAL_TRANSACTION', 'BUDGET', 'OBLIGATION', 'OBLIGATION_OCCURRENCE'));

DROP TABLE amuniva.goal_contributions;
DROP FUNCTION amuniva.guard_goal_contribution_void();
DROP TABLE amuniva.goals;
