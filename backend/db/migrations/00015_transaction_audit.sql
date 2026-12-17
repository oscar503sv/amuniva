-- +goose Up
SET lock_timeout = '5s';

ALTER TABLE amuniva.audit_events
    DROP CONSTRAINT audit_events_action_check,
    DROP CONSTRAINT audit_events_resource_type_check,
    ADD CONSTRAINT audit_events_action_check CHECK (action IN (
        'PROFILE_DISPLAY_NAME_CHANGED', 'PROFILE_LOCALE_CHANGED', 'PROFILE_TIME_ZONE_CHANGED',
        'FINANCIAL_ACCOUNT_CREATED',
        'FINANCIAL_TRANSACTION_RECORDED', 'FINANCIAL_TRANSACTION_REVERSED'
    )),
    ADD CONSTRAINT audit_events_resource_type_check CHECK (resource_type IN ('USER', 'FINANCIAL_ACCOUNT', 'FINANCIAL_TRANSACTION'));

-- +goose Down
-- The original checks fail atomically if transaction audit events exist.
SET lock_timeout = '5s';

ALTER TABLE amuniva.audit_events
    DROP CONSTRAINT audit_events_action_check,
    DROP CONSTRAINT audit_events_resource_type_check,
    ADD CONSTRAINT audit_events_action_check CHECK (action IN (
        'PROFILE_DISPLAY_NAME_CHANGED', 'PROFILE_LOCALE_CHANGED', 'PROFILE_TIME_ZONE_CHANGED',
        'FINANCIAL_ACCOUNT_CREATED'
    )),
    ADD CONSTRAINT audit_events_resource_type_check CHECK (resource_type IN ('USER', 'FINANCIAL_ACCOUNT'));
