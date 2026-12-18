-- +goose Up
SET LOCAL lock_timeout = '5s';

ALTER TABLE amuniva.users
    ADD COLUMN reminders_enabled boolean NOT NULL DEFAULT true;

GRANT UPDATE (reminders_enabled) ON amuniva.users TO app_runtime;

ALTER TABLE amuniva.obligation_occurrences
    ADD COLUMN reminder_dismissed_at timestamptz,
    ADD COLUMN reminder_snoozed_until date;

-- Reminder state is minimised to columns on the single occurrence row: one
-- occurrence produces at most one reminder, and regenerating pending
-- occurrences deletes their state atomically with them.
GRANT SELECT (reminder_dismissed_at, reminder_snoozed_until),
    UPDATE (reminder_dismissed_at, reminder_snoozed_until)
    ON amuniva.obligation_occurrences TO app_runtime;

ALTER TABLE amuniva.audit_events
    DROP CONSTRAINT audit_events_action_check,
    ADD CONSTRAINT audit_events_action_check CHECK (action IN (
        'PROFILE_DISPLAY_NAME_CHANGED', 'PROFILE_LOCALE_CHANGED', 'PROFILE_TIME_ZONE_CHANGED',
        'PROFILE_REMINDERS_CHANGED',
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
        'OCCURRENCE_UNLINKED_BY_REVERSAL',
        'OCCURRENCE_REMINDER_DISMISSED',
        'OCCURRENCE_REMINDER_SNOOZED'
    ));

-- +goose Down
-- Only for empty development/CI databases or databases without reminder state.
-- Applied environments roll forward and keep the schema.
SET LOCAL lock_timeout = '5s';

-- +goose StatementBegin
DO $$
BEGIN
    LOCK TABLE amuniva.users, amuniva.obligation_occurrences IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (
        SELECT 1 FROM amuniva.obligation_occurrences
        WHERE reminder_dismissed_at IS NOT NULL OR reminder_snoozed_until IS NOT NULL
    ) THEN
        RAISE EXCEPTION 'Cannot drop reminder state from nonempty occurrences';
    END IF;
    IF EXISTS (SELECT 1 FROM amuniva.users WHERE NOT reminders_enabled) THEN
        RAISE EXCEPTION 'Cannot drop reminders_enabled with disabled users';
    END IF;
    IF EXISTS (
        SELECT 1 FROM amuniva.audit_events
        WHERE action IN ('PROFILE_REMINDERS_CHANGED', 'OCCURRENCE_REMINDER_DISMISSED', 'OCCURRENCE_REMINDER_SNOOZED')
    ) THEN
        RAISE EXCEPTION 'Cannot drop reminder audit actions with existing events';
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

REVOKE SELECT (reminder_dismissed_at, reminder_snoozed_until),
    UPDATE (reminder_dismissed_at, reminder_snoozed_until)
    ON amuniva.obligation_occurrences FROM app_runtime;
ALTER TABLE amuniva.obligation_occurrences
    DROP COLUMN reminder_snoozed_until,
    DROP COLUMN reminder_dismissed_at;

REVOKE UPDATE (reminders_enabled) ON amuniva.users FROM app_runtime;
ALTER TABLE amuniva.users DROP COLUMN reminders_enabled;
