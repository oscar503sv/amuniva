-- +goose Up
SET LOCAL lock_timeout = '5s';

-- Both commands call this in a new READ COMMITTED statement after locking
-- the financial account. Reads use the same rule in their own snapshot.
-- +goose StatementBegin
CREATE FUNCTION amuniva.can_correct_account_opening(
    p_space_id uuid, p_actor_user_id uuid, p_account_id uuid
) RETURNS boolean
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
    SELECT EXISTS (
        SELECT 1
        FROM amuniva.financial_accounts AS f
        JOIN amuniva.space_memberships AS m ON m.space_id = f.space_id
        WHERE f.space_id = p_space_id AND f.id = p_account_id AND f.status = 'ACTIVE'
          AND m.space_kind = 'PERSONAL' AND m.role = 'OWNER' AND m.status = 'ACTIVE'
          AND m.user_id = p_actor_user_id
          -- Keep the existing guard for visible transactions, including
          -- legacy openings recorded as financial_transactions.
          AND NOT EXISTS (
              SELECT 1 FROM amuniva.financial_transactions AS t
              WHERE t.space_id = f.space_id AND (t.primary_account_id = f.id OR t.other_account_id = f.id)
          )
          -- A reversed operation still counts. Only opening corrections can
          -- leave a series of opening entries and their exact reversals.
          AND NOT EXISTS (
              SELECT 1 FROM amuniva.journal_postings AS p
              JOIN amuniva.journal_entries AS j ON j.id = p.journal_entry_id
              LEFT JOIN amuniva.journal_entries AS original ON original.id = j.reversal_of_id
              WHERE p.ledger_account_id = f.ledger_account_id AND p.space_id = f.space_id
                AND j.kind <> 'OPENING'
                AND (j.kind <> 'REVERSAL' OR original.kind IS DISTINCT FROM 'OPENING')
          )
    );
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION amuniva.can_correct_account_opening(uuid, uuid, uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION amuniva.can_correct_account_opening(uuid, uuid, uuid) TO app_runtime;

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION amuniva.correct_financial_account_opening(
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
    SELECT f.ledger_account_id, f.currency_code, f.ledger_class INTO account
    FROM amuniva.financial_accounts AS f
    WHERE f.id = p_account_id AND f.space_id = p_space_id
    FOR NO KEY UPDATE;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'Cuenta no encontrada' USING ERRCODE = 'AM107';
    END IF;

    -- Start a fresh READ COMMITTED snapshot after taking the lock.
    IF NOT amuniva.can_correct_account_opening(p_space_id, p_actor_user_id, p_account_id) THEN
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

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION amuniva.adjust_financial_account_balance(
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
    IF amuniva.can_correct_account_opening(p_space_id, p_actor_user_id, p_account_id) THEN
        RAISE EXCEPTION 'La cuenta todavía admite corrección de apertura' USING ERRCODE = 'AM119';
    END IF;
    IF p_actual_balance IS NULL THEN
        RAISE EXCEPTION 'Saldo real inválido' USING ERRCODE = 'AM102';
    END IF;
    IF account.kind = 'RECEIVABLE' AND p_actual_balance < 0 THEN
        RAISE EXCEPTION 'El saldo de la cuenta por cobrar no puede quedar negativo' USING ERRCODE = 'AM122';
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

REVOKE ALL ON FUNCTION amuniva.correct_financial_account_opening(uuid, uuid, uuid, bigint, text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION amuniva.correct_financial_account_opening(uuid, uuid, uuid, bigint, text) TO app_runtime;
REVOKE ALL ON FUNCTION amuniva.adjust_financial_account_balance(uuid, uuid, uuid, bigint, date, text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION amuniva.adjust_financial_account_balance(uuid, uuid, uuid, bigint, date, text) TO app_runtime;

-- +goose Down
SET LOCAL lock_timeout = '5s';

-- Development only, with traffic stopped and the previous backend restored.
-- Restore both writers before removing the shared predicate. No ledger or
-- audit data is modified. In deployed environments roll forward: the old
-- guards would permit corrections on accounts with shared activity.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION amuniva.correct_financial_account_opening(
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

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION amuniva.adjust_financial_account_balance(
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
    IF account.kind = 'RECEIVABLE' AND p_actual_balance < 0 THEN
        RAISE EXCEPTION 'El saldo de la cuenta por cobrar no puede quedar negativo' USING ERRCODE = 'AM122';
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

DROP FUNCTION amuniva.can_correct_account_opening(uuid, uuid, uuid);
