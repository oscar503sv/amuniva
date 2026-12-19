-- +goose Up
SET LOCAL lock_timeout = '5s';

ALTER TABLE amuniva.financial_transactions
    DROP CONSTRAINT financial_transactions_kind_check,
    ADD CONSTRAINT financial_transactions_kind_check CHECK (kind IN ('OPENING', 'INCOME', 'EXPENSE', 'TRANSFER', 'CARD_PAYMENT', 'REVERSAL', 'ADJUSTMENT'));

ALTER TABLE amuniva.ledger_accounts
    DROP CONSTRAINT ledger_accounts_system_key_check,
    ADD CONSTRAINT ledger_accounts_system_key_check CHECK (
        CASE system_key
            WHEN 'OPENING_EQUITY' THEN class = 'EQUITY' AND counterparty_space_id IS NULL
            WHEN 'BALANCE_ADJUSTMENT' THEN class = 'EQUITY' AND counterparty_space_id IS NULL
            WHEN 'INCOME' THEN class = 'INCOME' AND counterparty_space_id IS NULL
            WHEN 'EXPENSE' THEN class = 'EXPENSE' AND counterparty_space_id IS NULL
            WHEN 'HOUSEHOLD_RECEIVABLE' THEN class = 'ASSET' AND counterparty_space_id IS NOT NULL
            WHEN 'HOUSEHOLD_PAYABLE' THEN class = 'LIABILITY' AND counterparty_space_id IS NOT NULL
            ELSE system_key IS NULL AND counterparty_space_id IS NULL
        END
    );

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

-- +goose StatementBegin
CREATE FUNCTION amuniva.adjust_financial_account_balance(
    p_space_id uuid, p_actor_user_id uuid, p_account_id uuid, p_actual_balance bigint,
    p_effective_date date, p_note text
) RETURNS TABLE (transaction_public_id uuid)
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    account amuniva.financial_accounts%ROWTYPE;
    balance amuniva.ledger_account_balances%ROWTYPE;
    equity_id bigint;
    current_balance bigint;
    difference numeric;
    amount bigint;
    debit bigint;
    credit bigint;
    entry_id bigint;
BEGIN
    IF current_setting('transaction_isolation') <> 'read committed' THEN
        RAISE EXCEPTION 'El ajuste requiere READ COMMITTED' USING ERRCODE = '0A000';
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

    SELECT f.* INTO account
    FROM amuniva.financial_accounts AS f
    WHERE f.space_id = p_space_id AND f.id = p_account_id
    FOR NO KEY UPDATE;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'Cuenta no encontrada' USING ERRCODE = 'AM107';
    END IF;
    IF account.status <> 'ACTIVE' THEN
        RAISE EXCEPTION 'La cuenta debe estar activa' USING ERRCODE = 'AM106';
    END IF;
    IF NOT EXISTS (
        SELECT 1 FROM amuniva.financial_transactions AS t
        WHERE t.space_id = p_space_id AND (t.primary_account_id = p_account_id OR t.other_account_id = p_account_id)
    ) THEN
        RAISE EXCEPTION 'La cuenta todavía admite corrección de apertura' USING ERRCODE = 'AM119';
    END IF;
    IF p_actual_balance IS NULL THEN
        RAISE EXCEPTION 'Saldo real inválido' USING ERRCODE = 'AM102';
    END IF;
    IF account.kind = 'CASH' AND p_actual_balance < 0 THEN
        RAISE EXCEPTION 'El saldo de efectivo no puede quedar negativo' USING ERRCODE = 'AM117';
    END IF;

    INSERT INTO amuniva.ledger_accounts (space_id, currency_code, name, class, system_key)
    VALUES (p_space_id, account.currency_code, 'Ajustes de saldo', 'EQUITY', 'BALANCE_ADJUSTMENT')
    ON CONFLICT (space_id, system_key, counterparty_space_id) WHERE system_key IS NOT NULL DO NOTHING;
    SELECT a.id INTO STRICT equity_id
    FROM amuniva.ledger_accounts AS a
    WHERE a.space_id = p_space_id AND a.system_key = 'BALANCE_ADJUSTMENT';

    -- Acquire both balance locks in the same order as posting and reversal.
    PERFORM b.ledger_account_id
    FROM amuniva.ledger_account_balances AS b
    WHERE b.ledger_account_id IN (account.ledger_account_id, equity_id)
    ORDER BY b.ledger_account_id
    FOR UPDATE;

    SELECT b.* INTO STRICT balance
    FROM amuniva.ledger_account_balances AS b
    WHERE b.ledger_account_id = account.ledger_account_id;
    -- Both totals are nonnegative bigint; their difference fits bigint.
    current_balance := CASE WHEN account.ledger_class = 'LIABILITY'
        THEN balance.credit_total_minor - balance.debit_total_minor
        ELSE balance.debit_total_minor - balance.credit_total_minor END;
    difference := p_actual_balance::numeric - current_balance;
    IF difference = 0 THEN
        RAISE EXCEPTION 'El saldo ya coincide' USING ERRCODE = 'AM120';
    END IF;
    IF abs(difference) > 100000000000000 THEN
        RAISE EXCEPTION 'El ajuste supera el límite por partida' USING ERRCODE = 'AM102';
    END IF;
    amount := abs(difference)::bigint;
    IF (difference > 0) = (account.ledger_class = 'ASSET') THEN
        debit := amount;
        credit := 0;
    ELSE
        debit := 0;
        credit := amount;
    END IF;

    SELECT e.id INTO STRICT entry_id FROM amuniva.post_journal_entry(
        p_space_id, account.currency_code, 'ADJUSTMENT', p_effective_date, p_actor_user_id,
        ARRAY[account.ledger_account_id, equity_id], ARRAY[debit, credit], ARRAY[credit, debit]
    ) AS e;

    RETURN QUERY
    INSERT INTO amuniva.financial_transactions AS t
        (space_id, currency_code, journal_entry_id, kind, primary_account_id, amount_minor, description, effective_date)
    VALUES (p_space_id, account.currency_code, entry_id, 'ADJUSTMENT', p_account_id, amount, p_note, p_effective_date)
    RETURNING t.public_id;
END;
$$;
-- +goose StatementEnd

REVOKE ALL ON FUNCTION amuniva.adjust_financial_account_balance(uuid, uuid, uuid, bigint, date, text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION amuniva.adjust_financial_account_balance(uuid, uuid, uuid, bigint, date, text) TO app_runtime;

-- +goose Down
SET LOCAL lock_timeout = '5s';

-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM amuniva.financial_transactions WHERE kind = 'ADJUSTMENT')
        OR EXISTS (SELECT 1 FROM amuniva.ledger_accounts WHERE system_key = 'BALANCE_ADJUSTMENT')
        OR EXISTS (SELECT 1 FROM amuniva.audit_events WHERE action = 'FINANCIAL_TRANSACTION_BALANCE_ADJUSTED') THEN
        RAISE EXCEPTION 'Existen ajustes de saldo; corrige con una migración nueva';
    END IF;
END;
$$;
-- +goose StatementEnd

DROP FUNCTION amuniva.adjust_financial_account_balance(uuid, uuid, uuid, bigint, date, text);

ALTER TABLE amuniva.financial_transactions
    DROP CONSTRAINT financial_transactions_kind_check,
    ADD CONSTRAINT financial_transactions_kind_check CHECK (kind IN ('OPENING', 'INCOME', 'EXPENSE', 'TRANSFER', 'CARD_PAYMENT', 'REVERSAL'));

ALTER TABLE amuniva.ledger_accounts
    DROP CONSTRAINT ledger_accounts_system_key_check,
    ADD CONSTRAINT ledger_accounts_system_key_check CHECK (
        CASE system_key
            WHEN 'OPENING_EQUITY' THEN class = 'EQUITY' AND counterparty_space_id IS NULL
            WHEN 'INCOME' THEN class = 'INCOME' AND counterparty_space_id IS NULL
            WHEN 'EXPENSE' THEN class = 'EXPENSE' AND counterparty_space_id IS NULL
            WHEN 'HOUSEHOLD_RECEIVABLE' THEN class = 'ASSET' AND counterparty_space_id IS NOT NULL
            WHEN 'HOUSEHOLD_PAYABLE' THEN class = 'LIABILITY' AND counterparty_space_id IS NOT NULL
            ELSE system_key IS NULL AND counterparty_space_id IS NULL
        END
    );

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
