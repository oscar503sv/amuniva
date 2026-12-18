-- +goose Up
SET LOCAL lock_timeout = '5s';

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
    ADD COLUMN previous_opening_balance_minor bigint,
    ADD COLUMN new_opening_balance_minor bigint,
    ADD CONSTRAINT audit_events_opening_balance_values_check CHECK (
        CASE WHEN action = 'FINANCIAL_ACCOUNT_OPENING_BALANCE_CORRECTED' THEN
            (resource_type = 'FINANCIAL_ACCOUNT' AND space_id IS NOT NULL AND actor_user_id IS NOT NULL
                AND previous_opening_balance_minor BETWEEN 0 AND 100000000000000
                AND new_opening_balance_minor BETWEEN 0 AND 100000000000000
                AND previous_opening_balance_minor <> new_opening_balance_minor) IS TRUE
        ELSE previous_opening_balance_minor IS NULL AND new_opening_balance_minor IS NULL
        END
    );

-- +goose StatementBegin
CREATE FUNCTION amuniva.correct_financial_account_opening(
    p_space_id uuid, p_actor_user_id uuid, p_account_id uuid, p_amount bigint, p_request_id text
) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    account record;
    opening record;
    previous_amount bigint;
    equity_id bigint;
BEGIN
    IF current_setting('transaction_isolation') <> 'read committed' THEN
        RAISE EXCEPTION 'La corrección requiere READ COMMITTED' USING ERRCODE = '0A000';
    END IF;

    IF (p_amount BETWEEN 0 AND 100000000000000) IS NOT TRUE THEN
        RAISE EXCEPTION 'Importe de apertura inválido' USING ERRCODE = 'AM102';
    END IF;

    PERFORM 1
    FROM amuniva.space_memberships AS m
    JOIN amuniva.spaces AS s ON s.id = m.space_id AND s.kind = m.space_kind
    WHERE s.id = p_space_id AND s.kind = 'PERSONAL' AND s.personal_owner_user_id = p_actor_user_id
      AND m.user_id = p_actor_user_id AND m.role = 'OWNER' AND m.status = 'ACTIVE'
    FOR SHARE OF m;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'Cuenta no encontrada' USING ERRCODE = 'AM107';
    END IF;

    -- Movement façades take FOR SHARE on financial accounts before posting.
    -- NO KEY UPDATE also allows the foreign keys' KEY SHARE locks.
    SELECT f.ledger_account_id, f.currency_code, f.ledger_class, f.status INTO account
    FROM amuniva.financial_accounts AS f
    WHERE f.id = p_account_id AND f.space_id = p_space_id
    FOR NO KEY UPDATE;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'Cuenta no encontrada' USING ERRCODE = 'AM107';
    END IF;

    -- Start a fresh READ COMMITTED snapshot after taking the lock.
    IF account.status <> 'ACTIVE' OR EXISTS (
        SELECT 1 FROM amuniva.financial_transactions AS t
        WHERE t.space_id = p_space_id AND (t.primary_account_id = p_account_id OR t.other_account_id = p_account_id)
    ) THEN
        RAISE EXCEPTION 'El saldo inicial no admite corrección' USING ERRCODE = 'AM118';
    END IF;

    SELECT e.public_id, e.effective_date, greatest(p.debit_minor, p.credit_minor) AS amount,
           count(*) OVER () AS opening_count
    INTO opening
    FROM amuniva.journal_postings AS p
    JOIN amuniva.journal_entries AS e ON e.id = p.journal_entry_id
    WHERE p.ledger_account_id = account.ledger_account_id AND e.kind = 'OPENING'
      AND NOT EXISTS (SELECT 1 FROM amuniva.journal_entries AS r WHERE r.reversal_of_id = e.id);

    previous_amount := coalesce(opening.amount, 0);
    IF opening.opening_count > 1 OR p_amount = previous_amount THEN
        RAISE EXCEPTION 'El saldo inicial no admite corrección' USING ERRCODE = 'AM118';
    END IF;

    IF opening.public_id IS NOT NULL THEN
        PERFORM amuniva.reverse_journal_entry(p_space_id, opening.public_id, p_actor_user_id, opening.effective_date);
    END IF;
    IF p_amount > 0 THEN
        SELECT a.id INTO STRICT equity_id FROM amuniva.ledger_accounts AS a
        WHERE a.space_id = p_space_id AND a.system_key = 'OPENING_EQUITY';

        IF account.ledger_class = 'LIABILITY' THEN
            PERFORM amuniva.post_journal_entry(
                p_space_id, account.currency_code, 'OPENING', coalesce(opening.effective_date, CURRENT_DATE), p_actor_user_id,
                ARRAY[equity_id, account.ledger_account_id], ARRAY[p_amount, 0::bigint], ARRAY[0::bigint, p_amount]
            );
        ELSE
            PERFORM amuniva.post_journal_entry(
                p_space_id, account.currency_code, 'OPENING', coalesce(opening.effective_date, CURRENT_DATE), p_actor_user_id,
                ARRAY[account.ledger_account_id, equity_id], ARRAY[p_amount, 0::bigint], ARRAY[0::bigint, p_amount]
            );
        END IF;
    END IF;

    INSERT INTO amuniva.audit_events
        (actor_user_id, action, resource_type, resource_id, space_id, request_id,
         previous_opening_balance_minor, new_opening_balance_minor)
    VALUES (p_actor_user_id, 'FINANCIAL_ACCOUNT_OPENING_BALANCE_CORRECTED', 'FINANCIAL_ACCOUNT',
            p_account_id, p_space_id, nullif(p_request_id, ''), previous_amount, p_amount);
END;
$$;
-- +goose StatementEnd

REVOKE ALL ON FUNCTION amuniva.correct_financial_account_opening(uuid, uuid, uuid, bigint, text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION amuniva.correct_financial_account_opening(uuid, uuid, uuid, bigint, text) TO app_runtime;

-- +goose Down
-- Restoring the old action constraint fails atomically if corrections exist.
-- Keep their audit values and ledger entries, and roll forward in deployed environments.
SET LOCAL lock_timeout = '5s';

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

DROP FUNCTION amuniva.correct_financial_account_opening(uuid, uuid, uuid, bigint, text);
ALTER TABLE amuniva.audit_events
    DROP CONSTRAINT audit_events_opening_balance_values_check,
    DROP COLUMN previous_opening_balance_minor,
    DROP COLUMN new_opening_balance_minor;
