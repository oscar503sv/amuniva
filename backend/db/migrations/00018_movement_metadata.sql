-- +goose Up
SET lock_timeout = '5s';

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

DROP TRIGGER financial_transactions_prevent_immutable_columns ON amuniva.financial_transactions;
DROP TRIGGER financial_transactions_reject_mutation ON amuniva.financial_transactions;
CREATE TRIGGER financial_transactions_prevent_immutable_columns BEFORE UPDATE ON amuniva.financial_transactions
    FOR EACH ROW EXECUTE FUNCTION amuniva.prevent_immutable_columns(
        'id', 'public_id', 'space_id', 'currency_code', 'journal_entry_id', 'kind', 'primary_account_id',
        'other_account_id', 'amount_minor', 'effective_date',
        'reversal_of_transaction_id', 'created_at'
    );
CREATE TRIGGER financial_transactions_reject_mutation BEFORE DELETE ON amuniva.financial_transactions
    FOR EACH ROW EXECUTE FUNCTION amuniva.prevent_event_mutation();

GRANT UPDATE (category_id, description) ON amuniva.financial_transactions TO app_runtime;

-- Serialize even SQL callers of the reversal function with metadata edits.
-- +goose StatementBegin
CREATE FUNCTION amuniva.lock_reversed_movement() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    PERFORM 1 FROM amuniva.financial_transactions
    WHERE id = NEW.reversal_of_transaction_id AND space_id = NEW.space_id
    FOR NO KEY UPDATE;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION amuniva.lock_reversed_movement() FROM PUBLIC;

CREATE TRIGGER financial_transactions_lock_reversed_movement
    BEFORE INSERT ON amuniva.financial_transactions FOR EACH ROW
    WHEN (NEW.reversal_of_transaction_id IS NOT NULL)
    EXECUTE FUNCTION amuniva.lock_reversed_movement();

-- +goose Down
-- Refuses atomically if metadata audit events exist. Keep those events and
-- roll forward in deployed environments.
SET lock_timeout = '5s';

ALTER TABLE amuniva.audit_events
    DROP CONSTRAINT audit_events_action_check,
    ADD CONSTRAINT audit_events_action_check CHECK (action IN (
        'PROFILE_DISPLAY_NAME_CHANGED', 'PROFILE_LOCALE_CHANGED', 'PROFILE_TIME_ZONE_CHANGED',
        'FINANCIAL_ACCOUNT_CREATED', 'FINANCIAL_ACCOUNT_UPDATED',
        'FINANCIAL_ACCOUNT_ARCHIVED', 'FINANCIAL_ACCOUNT_REACTIVATED',
        'FINANCIAL_TRANSACTION_RECORDED', 'FINANCIAL_TRANSACTION_REVERSED'
    ));


DROP TRIGGER financial_transactions_lock_reversed_movement ON amuniva.financial_transactions;
DROP FUNCTION amuniva.lock_reversed_movement();
REVOKE UPDATE (category_id, description) ON amuniva.financial_transactions FROM app_runtime;
DROP TRIGGER financial_transactions_prevent_immutable_columns ON amuniva.financial_transactions;
DROP TRIGGER financial_transactions_reject_mutation ON amuniva.financial_transactions;
CREATE TRIGGER financial_transactions_prevent_immutable_columns BEFORE UPDATE ON amuniva.financial_transactions
    FOR EACH ROW EXECUTE FUNCTION amuniva.prevent_immutable_columns(
        'id', 'public_id', 'space_id', 'currency_code', 'journal_entry_id', 'kind', 'primary_account_id',
        'other_account_id', 'category_id', 'amount_minor', 'description', 'effective_date',
        'reversal_of_transaction_id', 'created_at'
    );
CREATE TRIGGER financial_transactions_reject_mutation BEFORE UPDATE OR DELETE ON amuniva.financial_transactions
    FOR EACH ROW EXECUTE FUNCTION amuniva.prevent_event_mutation();
