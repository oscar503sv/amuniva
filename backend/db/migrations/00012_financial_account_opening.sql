-- +goose Up
SET lock_timeout = '5s';

ALTER TABLE amuniva.audit_events
    DROP CONSTRAINT audit_events_action_check,
    DROP CONSTRAINT audit_events_resource_type_check,
    ADD CONSTRAINT audit_events_action_check CHECK (action IN (
        'PROFILE_DISPLAY_NAME_CHANGED', 'PROFILE_LOCALE_CHANGED', 'PROFILE_TIME_ZONE_CHANGED',
        'FINANCIAL_ACCOUNT_CREATED'
    )),
    ADD CONSTRAINT audit_events_resource_type_check CHECK (resource_type IN ('USER', 'FINANCIAL_ACCOUNT'));

-- Keep existing rows unmarked. PostgreSQL returns the top-level xid8 even
-- inside a savepoint. Unlike xmin, this marker survives later row updates.
ALTER TABLE amuniva.ledger_accounts ADD COLUMN created_xact_id xid8;
ALTER TABLE amuniva.financial_accounts ADD COLUMN created_xact_id xid8;

-- +goose StatementBegin
CREATE FUNCTION amuniva.mark_account_creation_transaction() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    -- Overwrite any value supplied by INSERT. Runtime UPDATE grants exclude this column.
    NEW.created_xact_id := pg_current_xact_id();
    RETURN NEW;
END;
$$;
-- +goose StatementEnd

REVOKE ALL ON FUNCTION amuniva.mark_account_creation_transaction() FROM PUBLIC;
CREATE TRIGGER ledger_accounts_mark_creation_transaction BEFORE INSERT ON amuniva.ledger_accounts
    FOR EACH ROW EXECUTE FUNCTION amuniva.mark_account_creation_transaction();
CREATE TRIGGER financial_accounts_mark_creation_transaction BEFORE INSERT ON amuniva.financial_accounts
    FOR EACH ROW EXECUTE FUNCTION amuniva.mark_account_creation_transaction();

-- The runtime supplies only the account and amount. The database derives both postings.
-- +goose StatementBegin
CREATE FUNCTION amuniva.post_financial_account_opening(
    p_space_id uuid, p_actor_user_id uuid, p_account_id uuid, p_amount bigint
) RETURNS bigint
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    account record;
    equity_id bigint;
    entry_id bigint;
BEGIN
    SELECT f.ledger_account_id, f.currency_code, f.ledger_class,
           f.created_xact_id AS financial_created_xact_id, a.created_xact_id AS ledger_created_xact_id
    INTO STRICT account
    FROM amuniva.financial_accounts AS f
    JOIN amuniva.ledger_accounts AS a ON a.id = f.ledger_account_id AND a.space_id = f.space_id
    WHERE f.id = p_account_id AND f.space_id = p_space_id AND a.system_key IS NULL;

    IF account.financial_created_xact_id IS DISTINCT FROM pg_current_xact_id()
        OR account.ledger_created_xact_id IS DISTINCT FROM pg_current_xact_id() THEN
        RAISE EXCEPTION 'La cuenta financiera y su cuenta contable deben crearse en esta transacción'
            USING ERRCODE = 'AM116';
    END IF;

    SELECT a.id INTO STRICT equity_id
    FROM amuniva.ledger_accounts AS a
    WHERE a.space_id = p_space_id AND a.system_key = 'OPENING_EQUITY';

    IF EXISTS (
        SELECT 1 FROM amuniva.journal_postings AS p WHERE p.ledger_account_id = account.ledger_account_id
    ) THEN
        RAISE EXCEPTION 'La cuenta ya tiene partidas' USING ERRCODE = 'AM116';
    END IF;
    IF account.ledger_class = 'LIABILITY' THEN
        SELECT e.id INTO STRICT entry_id FROM amuniva.post_journal_entry(
            p_space_id, account.currency_code, 'OPENING', CURRENT_DATE, p_actor_user_id,
            ARRAY[equity_id, account.ledger_account_id], ARRAY[p_amount, 0::bigint], ARRAY[0::bigint, p_amount]
        ) AS e;
    ELSE
        SELECT e.id INTO STRICT entry_id FROM amuniva.post_journal_entry(
            p_space_id, account.currency_code, 'OPENING', CURRENT_DATE, p_actor_user_id,
            ARRAY[account.ledger_account_id, equity_id], ARRAY[p_amount, 0::bigint], ARRAY[0::bigint, p_amount]
        ) AS e;
    END IF;
    RETURN entry_id;
END;
$$;
-- +goose StatementEnd

REVOKE ALL ON FUNCTION amuniva.post_financial_account_opening(uuid, uuid, uuid, bigint) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION amuniva.post_financial_account_opening(uuid, uuid, uuid, bigint) TO app_runtime;

-- +goose Down
-- Restoring the old checks fails atomically if financial-account audit events exist.
SET lock_timeout = '5s';

DROP FUNCTION amuniva.post_financial_account_opening(uuid, uuid, uuid, bigint);
DROP TRIGGER financial_accounts_mark_creation_transaction ON amuniva.financial_accounts;
DROP TRIGGER ledger_accounts_mark_creation_transaction ON amuniva.ledger_accounts;
DROP FUNCTION amuniva.mark_account_creation_transaction();
ALTER TABLE amuniva.financial_accounts DROP COLUMN created_xact_id;
ALTER TABLE amuniva.ledger_accounts DROP COLUMN created_xact_id;
ALTER TABLE amuniva.audit_events
    DROP CONSTRAINT audit_events_action_check,
    DROP CONSTRAINT audit_events_resource_type_check,
    ADD CONSTRAINT audit_events_action_check CHECK (action IN (
        'PROFILE_DISPLAY_NAME_CHANGED', 'PROFILE_LOCALE_CHANGED', 'PROFILE_TIME_ZONE_CHANGED'
    )),
    ADD CONSTRAINT audit_events_resource_type_check CHECK (resource_type IN ('USER'));
