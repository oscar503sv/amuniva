-- +goose Up
SET LOCAL lock_timeout = '5s';

ALTER TABLE amuniva.users
    ADD COLUMN avatar_icon text CONSTRAINT users_avatar_icon_check
        CHECK (avatar_icon IN ('leaf', 'sprout', 'mountain', 'sun', 'moon', 'wave', 'cactus', 'bird', 'fish', 'cat', 'fox', 'owl', 'hummingbird', 'pineapple', 'coffee')),
    ADD COLUMN avatar_color text CONSTRAINT users_avatar_color_check
        CHECK (avatar_color IN ('green', 'sage', 'moss', 'clay', 'terracotta', 'sand', 'ocean', 'plum', 'charcoal')),
    ADD COLUMN week_start text NOT NULL DEFAULT 'MONDAY' CONSTRAINT users_week_start_check
        CHECK (week_start IN ('MONDAY', 'SUNDAY')),
    ADD COLUMN hide_amounts_by_default boolean NOT NULL DEFAULT false;

REVOKE SELECT, INSERT ON amuniva.users FROM app_runtime;
GRANT SELECT (id, email, email_verified_at, preferred_locale, time_zone, status, created_at, updated_at, display_name, reminders_enabled, avatar_icon, avatar_color, week_start, hide_amounts_by_default),
    INSERT (id, email, email_verified_at, preferred_locale, time_zone, status, created_at, updated_at, display_name, reminders_enabled),
    UPDATE (avatar_icon, avatar_color, week_start, hide_amounts_by_default)
    ON amuniva.users TO app_runtime;

ALTER TABLE amuniva.audit_events
    DROP CONSTRAINT audit_events_action_check,
    ADD CONSTRAINT audit_events_action_check CHECK (action IN (
        'PROFILE_DISPLAY_NAME_CHANGED', 'PROFILE_LOCALE_CHANGED', 'PROFILE_TIME_ZONE_CHANGED',
        'PROFILE_REMINDERS_CHANGED', 'PROFILE_CHANGED',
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
-- Development/CI only. Keep the schema and roll forward in deployed environments.
SET LOCAL lock_timeout = '5s';

-- +goose StatementBegin
DO $$
BEGIN
    LOCK TABLE amuniva.users, amuniva.audit_events IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (
        SELECT 1 FROM amuniva.users
        WHERE avatar_icon IS NOT NULL OR avatar_color IS NOT NULL
           OR week_start <> 'MONDAY' OR hide_amounts_by_default
    ) OR EXISTS (SELECT 1 FROM amuniva.audit_events WHERE action = 'PROFILE_CHANGED') THEN
        RAISE EXCEPTION 'Cannot drop saved profile preferences or their audit history';
    END IF;
END;
$$;
-- +goose StatementEnd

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

REVOKE SELECT (id, email, email_verified_at, preferred_locale, time_zone, status, created_at, updated_at, display_name, reminders_enabled, avatar_icon, avatar_color, week_start, hide_amounts_by_default),
    INSERT (id, email, email_verified_at, preferred_locale, time_zone, status, created_at, updated_at, display_name, reminders_enabled),
    UPDATE (avatar_icon, avatar_color, week_start, hide_amounts_by_default)
    ON amuniva.users FROM app_runtime;
ALTER TABLE amuniva.users
    DROP COLUMN avatar_icon,
    DROP COLUMN avatar_color,
    DROP COLUMN week_start,
    DROP COLUMN hide_amounts_by_default;
GRANT SELECT, INSERT ON amuniva.users TO app_runtime;
