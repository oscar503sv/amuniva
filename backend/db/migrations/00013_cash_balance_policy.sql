-- +goose Up
SET LOCAL lock_timeout = '5s';

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION amuniva.write_journal_entry(
    p_space_id uuid, p_currency_code character, p_kind text, p_effective_date date,
    p_actor_user_id uuid, p_account_ids bigint[], p_debits bigint[], p_credits bigint[],
    p_reversal_of_id bigint
) RETURNS TABLE (id bigint, public_id uuid)
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    space_currency character(3);
    account_row record;
    account_count integer := 0;
    balance_row record;
    balance_count integer := 0;
    debit_total numeric;
    credit_total numeric;
    entry_id bigint;
    entry_public_id uuid;
BEGIN
    IF p_kind IS NULL
       OR p_kind NOT IN ('OPENING', 'INCOME', 'EXPENSE', 'TRANSFER', 'CARD_PAYMENT', 'REVERSAL', 'ADJUSTMENT')
       OR p_effective_date IS NULL OR NOT pg_catalog.isfinite(p_effective_date)
       OR p_effective_date NOT BETWEEN DATE '1900-01-01' AND DATE '9999-12-31' THEN
        RAISE EXCEPTION 'La cabecera del asiento tiene un tipo o una fecha inválidos' USING ERRCODE = 'AM111';
    END IF;

    IF p_account_ids IS NULL OR p_debits IS NULL OR p_credits IS NULL
       OR cardinality(p_account_ids) NOT BETWEEN 2 AND 100
       OR cardinality(p_account_ids) <> cardinality(p_debits)
       OR cardinality(p_account_ids) <> cardinality(p_credits)
       OR array_ndims(p_account_ids) <> 1 OR array_ndims(p_debits) <> 1 OR array_ndims(p_credits) <> 1 THEN
        RAISE EXCEPTION 'Se requieren de 2 a 100 partidas en arrays paralelos' USING ERRCODE = 'AM101';
    END IF;

    IF EXISTS (
        SELECT 1 FROM ROWS FROM (pg_catalog.unnest(p_debits), pg_catalog.unnest(p_credits)) AS p(debit, credit)
        WHERE ((p.debit BETWEEN 1 AND 100000000000000 AND p.credit = 0)
            OR (p.credit BETWEEN 1 AND 100000000000000 AND p.debit = 0)) IS NOT TRUE
    ) THEN
        RAISE EXCEPTION 'Cada partida requiere un único importe positivo dentro del límite' USING ERRCODE = 'AM102';
    END IF;

    IF (SELECT sum(amount) FROM pg_catalog.unnest(p_debits) AS d(amount))
       <> (SELECT sum(amount) FROM pg_catalog.unnest(p_credits) AS c(amount)) THEN
        RAISE EXCEPTION 'Los débitos y créditos deben sumar lo mismo' USING ERRCODE = 'AM103';
    END IF;

    SELECT s.currency_code INTO space_currency
    FROM amuniva.spaces AS s
    WHERE s.id = p_space_id AND s.kind = 'PERSONAL' AND s.personal_owner_user_id = p_actor_user_id;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'El actor debe ser titular del espacio personal' USING ERRCODE = 'AM107';
    END IF;
    IF space_currency IS DISTINCT FROM p_currency_code THEN
        RAISE EXCEPTION 'La moneda debe coincidir con la del espacio' USING ERRCODE = 'AM105';
    END IF;

    -- Bloqueo compartido para que el estado ACTIVE no cambie antes de confirmar.
    FOR account_row IN
        SELECT a.currency_code, a.status
        FROM amuniva.ledger_accounts AS a
        WHERE a.id = ANY(p_account_ids) AND a.space_id = p_space_id
        ORDER BY a.id FOR SHARE OF a
    LOOP
        IF account_row.currency_code IS DISTINCT FROM p_currency_code THEN
            RAISE EXCEPTION 'La moneda debe coincidir con la de las cuentas' USING ERRCODE = 'AM105';
        END IF;
        IF account_row.status <> 'ACTIVE' THEN
            RAISE EXCEPTION 'La cuenta debe estar activa' USING ERRCODE = 'AM106';
        END IF;
        account_count := account_count + 1;
    END LOOP;
    IF account_count <> (SELECT count(*) FROM (SELECT DISTINCT unnest(p_account_ids)) AS requested) THEN
        RAISE EXCEPTION 'Todas las cuentas deben existir en el espacio' USING ERRCODE = 'AM104';
    END IF;

    INSERT INTO amuniva.journal_entries AS e
        (space_id, currency_code, kind, effective_date, created_by_user_id, reversal_of_id)
    VALUES (p_space_id, p_currency_code, p_kind, p_effective_date, p_actor_user_id, p_reversal_of_id)
    RETURNING e.id, e.public_id INTO entry_id, entry_public_id;

    INSERT INTO amuniva.journal_postings
        (journal_entry_id, ledger_account_id, space_id, currency_code, debit_minor, credit_minor)
    SELECT entry_id, p.account_id, p_space_id, p_currency_code, p.debit, p.credit
    FROM ROWS FROM (
        pg_catalog.unnest(p_account_ids), pg_catalog.unnest(p_debits), pg_catalog.unnest(p_credits)
    ) AS p(account_id, debit, credit);

    -- Se conservan las partidas repetidas y se acumula una sola vez por cuenta.
    FOR balance_row IN
        SELECT b.ledger_account_id, b.debit_total_minor, b.credit_total_minor, totals.debit, totals.credit
        FROM amuniva.ledger_account_balances AS b
        JOIN (
            SELECT p.ledger_account_id, sum(p.debit_minor) AS debit, sum(p.credit_minor) AS credit
            FROM amuniva.journal_postings AS p WHERE p.journal_entry_id = entry_id
            GROUP BY p.ledger_account_id
        ) AS totals USING (ledger_account_id)
        ORDER BY b.ledger_account_id FOR UPDATE OF b
    LOOP
        debit_total := balance_row.debit_total_minor + balance_row.debit;
        credit_total := balance_row.credit_total_minor + balance_row.credit;
        IF greatest(debit_total, credit_total) > 9223372036854775807 THEN
            RAISE EXCEPTION 'El total acumulado supera el límite bigint' USING ERRCODE = 'AM109';
        END IF;

        -- Evaluar el saldo neto con la fila de saldo todavía bloqueada.
        IF debit_total < credit_total AND EXISTS (
            SELECT 1 FROM amuniva.financial_accounts AS f
            WHERE f.ledger_account_id = balance_row.ledger_account_id AND f.kind = 'CASH'
        ) THEN
            RAISE EXCEPTION 'El saldo de efectivo no puede quedar negativo' USING ERRCODE = 'AM117';
        END IF;
        UPDATE amuniva.ledger_account_balances AS b
        SET debit_total_minor = debit_total, credit_total_minor = credit_total, updated_at = pg_catalog.now()
        WHERE b.ledger_account_id = balance_row.ledger_account_id;
        balance_count := balance_count + 1;
    END LOOP;
    IF balance_count <> account_count THEN
        RAISE EXCEPTION 'Falta el saldo materializado de una cuenta' USING ERRCODE = 'AM110';
    END IF;

    RETURN QUERY SELECT entry_id, entry_public_id;
END;
$$;
-- +goose StatementEnd

-- +goose Down
-- Solo en desarrollo y CI: restaura la función anterior sin tocar asientos ni saldos.
SET LOCAL lock_timeout = '5s';

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION amuniva.write_journal_entry(
    p_space_id uuid, p_currency_code character, p_kind text, p_effective_date date,
    p_actor_user_id uuid, p_account_ids bigint[], p_debits bigint[], p_credits bigint[],
    p_reversal_of_id bigint
) RETURNS TABLE (id bigint, public_id uuid)
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    space_currency character(3);
    account_row record;
    account_count integer := 0;
    balance_row record;
    balance_count integer := 0;
    debit_total numeric;
    credit_total numeric;
    entry_id bigint;
    entry_public_id uuid;
BEGIN
    IF p_kind IS NULL
       OR p_kind NOT IN ('OPENING', 'INCOME', 'EXPENSE', 'TRANSFER', 'CARD_PAYMENT', 'REVERSAL', 'ADJUSTMENT')
       OR p_effective_date IS NULL OR NOT pg_catalog.isfinite(p_effective_date)
       OR p_effective_date NOT BETWEEN DATE '1900-01-01' AND DATE '9999-12-31' THEN
        RAISE EXCEPTION 'La cabecera del asiento tiene un tipo o una fecha inválidos' USING ERRCODE = 'AM111';
    END IF;

    IF p_account_ids IS NULL OR p_debits IS NULL OR p_credits IS NULL
       OR cardinality(p_account_ids) NOT BETWEEN 2 AND 100
       OR cardinality(p_account_ids) <> cardinality(p_debits)
       OR cardinality(p_account_ids) <> cardinality(p_credits)
       OR array_ndims(p_account_ids) <> 1 OR array_ndims(p_debits) <> 1 OR array_ndims(p_credits) <> 1 THEN
        RAISE EXCEPTION 'Se requieren de 2 a 100 partidas en arrays paralelos' USING ERRCODE = 'AM101';
    END IF;

    IF EXISTS (
        SELECT 1 FROM ROWS FROM (pg_catalog.unnest(p_debits), pg_catalog.unnest(p_credits)) AS p(debit, credit)
        WHERE ((p.debit BETWEEN 1 AND 100000000000000 AND p.credit = 0)
            OR (p.credit BETWEEN 1 AND 100000000000000 AND p.debit = 0)) IS NOT TRUE
    ) THEN
        RAISE EXCEPTION 'Cada partida requiere un único importe positivo dentro del límite' USING ERRCODE = 'AM102';
    END IF;

    IF (SELECT sum(amount) FROM pg_catalog.unnest(p_debits) AS d(amount))
       <> (SELECT sum(amount) FROM pg_catalog.unnest(p_credits) AS c(amount)) THEN
        RAISE EXCEPTION 'Los débitos y créditos deben sumar lo mismo' USING ERRCODE = 'AM103';
    END IF;

    SELECT s.currency_code INTO space_currency
    FROM amuniva.spaces AS s
    WHERE s.id = p_space_id AND s.kind = 'PERSONAL' AND s.personal_owner_user_id = p_actor_user_id;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'El actor debe ser titular del espacio personal' USING ERRCODE = 'AM107';
    END IF;
    IF space_currency IS DISTINCT FROM p_currency_code THEN
        RAISE EXCEPTION 'La moneda debe coincidir con la del espacio' USING ERRCODE = 'AM105';
    END IF;

    -- Bloqueo compartido para que el estado ACTIVE no cambie antes de confirmar.
    FOR account_row IN
        SELECT a.currency_code, a.status
        FROM amuniva.ledger_accounts AS a
        WHERE a.id = ANY(p_account_ids) AND a.space_id = p_space_id
        ORDER BY a.id FOR SHARE OF a
    LOOP
        IF account_row.currency_code IS DISTINCT FROM p_currency_code THEN
            RAISE EXCEPTION 'La moneda debe coincidir con la de las cuentas' USING ERRCODE = 'AM105';
        END IF;
        IF account_row.status <> 'ACTIVE' THEN
            RAISE EXCEPTION 'La cuenta debe estar activa' USING ERRCODE = 'AM106';
        END IF;
        account_count := account_count + 1;
    END LOOP;
    IF account_count <> (SELECT count(*) FROM (SELECT DISTINCT unnest(p_account_ids)) AS requested) THEN
        RAISE EXCEPTION 'Todas las cuentas deben existir en el espacio' USING ERRCODE = 'AM104';
    END IF;

    INSERT INTO amuniva.journal_entries AS e
        (space_id, currency_code, kind, effective_date, created_by_user_id, reversal_of_id)
    VALUES (p_space_id, p_currency_code, p_kind, p_effective_date, p_actor_user_id, p_reversal_of_id)
    RETURNING e.id, e.public_id INTO entry_id, entry_public_id;

    INSERT INTO amuniva.journal_postings
        (journal_entry_id, ledger_account_id, space_id, currency_code, debit_minor, credit_minor)
    SELECT entry_id, p.account_id, p_space_id, p_currency_code, p.debit, p.credit
    FROM ROWS FROM (
        pg_catalog.unnest(p_account_ids), pg_catalog.unnest(p_debits), pg_catalog.unnest(p_credits)
    ) AS p(account_id, debit, credit);

    -- Se conservan las partidas repetidas y se acumula una sola vez por cuenta.
    FOR balance_row IN
        SELECT b.ledger_account_id, b.debit_total_minor, b.credit_total_minor, totals.debit, totals.credit
        FROM amuniva.ledger_account_balances AS b
        JOIN (
            SELECT p.ledger_account_id, sum(p.debit_minor) AS debit, sum(p.credit_minor) AS credit
            FROM amuniva.journal_postings AS p WHERE p.journal_entry_id = entry_id
            GROUP BY p.ledger_account_id
        ) AS totals USING (ledger_account_id)
        ORDER BY b.ledger_account_id FOR UPDATE OF b
    LOOP
        debit_total := balance_row.debit_total_minor + balance_row.debit;
        credit_total := balance_row.credit_total_minor + balance_row.credit;
        IF greatest(debit_total, credit_total) > 9223372036854775807 THEN
            RAISE EXCEPTION 'El total acumulado supera el límite bigint' USING ERRCODE = 'AM109';
        END IF;

        -- ADR-016 / AMU-112: aplicar aquí la política de saldo negativo bajo el bloqueo.
        UPDATE amuniva.ledger_account_balances AS b
        SET debit_total_minor = debit_total, credit_total_minor = credit_total, updated_at = pg_catalog.now()
        WHERE b.ledger_account_id = balance_row.ledger_account_id;
        balance_count := balance_count + 1;
    END LOOP;
    IF balance_count <> account_count THEN
        RAISE EXCEPTION 'Falta el saldo materializado de una cuenta' USING ERRCODE = 'AM110';
    END IF;

    RETURN QUERY SELECT entry_id, entry_public_id;
END;
$$;
-- +goose StatementEnd
