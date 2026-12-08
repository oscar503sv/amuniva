-- Down retira las rutas y protecciones de DB-05 y conserva asientos y saldos.
-- Úsalo solo en desarrollo y CI. En producción, corrige con una migración nueva.
-- +goose Up
SET lock_timeout = '5s';

ALTER TABLE amuniva.journal_entries ADD CONSTRAINT journal_entries_effective_date_check
    CHECK (isfinite(effective_date) AND effective_date BETWEEN DATE '1900-01-01' AND DATE '9999-12-31');

-- +goose StatementBegin
CREATE FUNCTION amuniva.mark_open_journal_entry() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    -- Cada ruta escribe una cabecera y todas sus partidas antes de abrir la siguiente.
    PERFORM pg_catalog.set_config('amuniva.open_journal_entry', NEW.id::text, true);
    RETURN NULL;
END;
$$;

CREATE FUNCTION amuniva.prevent_late_journal_posting() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM amuniva.journal_entries AS e WHERE e.id = NEW.journal_entry_id
    ) THEN
        RAISE EXCEPTION 'La partida requiere una cabecera visible'
            USING ERRCODE = '23503', CONSTRAINT = 'journal_postings_journal_entry_fkey';
    END IF;
    -- La marca local evita escrituras manuales accidentales; no concede permisos.
    IF pg_catalog.current_setting('amuniva.open_journal_entry', true) IS DISTINCT FROM NEW.journal_entry_id::text THEN
        RAISE EXCEPTION 'El asiento ya está cerrado' USING ERRCODE = 'AM002';
    END IF;
    RETURN NEW;
END;
$$;

CREATE FUNCTION amuniva.assert_journal_balance() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM amuniva.journal_postings AS p
        WHERE p.journal_entry_id = NEW.id
        HAVING count(*) >= 2 AND sum(p.debit_minor) = sum(p.credit_minor)
    ) THEN
        RAISE EXCEPTION 'El asiento no contiene partidas suficientes y equilibradas' USING ERRCODE = 'AM103';
    END IF;
    RETURN NULL;
END;
$$;

CREATE FUNCTION amuniva.write_journal_entry(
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

CREATE FUNCTION amuniva.post_journal_entry(
    p_space_id uuid, p_currency_code character, p_kind text, p_effective_date date,
    p_actor_user_id uuid, p_account_ids bigint[], p_debits bigint[], p_credits bigint[]
) RETURNS TABLE (id bigint, public_id uuid)
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    IF p_kind = 'REVERSAL' THEN
        RAISE EXCEPTION 'Las reversiones usan la función de reversión' USING ERRCODE = 'AM108';
    END IF;
    RETURN QUERY SELECT e.id, e.public_id FROM amuniva.write_journal_entry(
        p_space_id, p_currency_code, p_kind, p_effective_date, p_actor_user_id,
        p_account_ids, p_debits, p_credits, NULL
    ) AS e;
END;
$$;

CREATE FUNCTION amuniva.reverse_journal_entry(
    p_space_id uuid, p_public_id uuid, p_actor_user_id uuid, p_effective_date date
) RETURNS TABLE (id bigint, public_id uuid)
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    original record;
    account_ids bigint[];
    debits bigint[];
    credits bigint[];
    violation_constraint text;
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM amuniva.spaces AS s
        WHERE s.id = p_space_id AND s.kind = 'PERSONAL' AND s.personal_owner_user_id = p_actor_user_id
    ) THEN
        RAISE EXCEPTION 'El actor debe ser titular del espacio personal' USING ERRCODE = 'AM107';
    END IF;

    -- Serializa reversiones del mismo original y permite el bloqueo KEY SHARE de la FK.
    SELECT e.id, e.currency_code INTO original
    FROM amuniva.journal_entries AS e
    WHERE e.public_id = p_public_id AND e.space_id = p_space_id AND e.kind <> 'REVERSAL'
    FOR NO KEY UPDATE OF e;
    IF NOT FOUND OR EXISTS (SELECT 1 FROM amuniva.journal_entries AS r WHERE r.reversal_of_id = original.id) THEN
        RAISE EXCEPTION 'El asiento no admite reversión' USING ERRCODE = 'AM108';
    END IF;

    SELECT array_agg(p.ledger_account_id ORDER BY p.id),
           array_agg(p.credit_minor ORDER BY p.id),
           array_agg(p.debit_minor ORDER BY p.id)
    INTO account_ids, debits, credits
    FROM amuniva.journal_postings AS p WHERE p.journal_entry_id = original.id;

    RETURN QUERY SELECT e.id, e.public_id FROM amuniva.write_journal_entry(
        p_space_id, original.currency_code, 'REVERSAL', p_effective_date, p_actor_user_id,
        account_ids, debits, credits, original.id
    ) AS e;
EXCEPTION WHEN unique_violation THEN
    GET STACKED DIAGNOSTICS violation_constraint = CONSTRAINT_NAME;
    IF violation_constraint = 'journal_entries_reversal_of_id_key' THEN
        RAISE EXCEPTION 'El asiento no admite reversión' USING ERRCODE = 'AM108';
    END IF;
    RAISE;
END;
$$;
-- +goose StatementEnd

REVOKE EXECUTE ON FUNCTION amuniva.mark_open_journal_entry(),
    amuniva.prevent_late_journal_posting(), amuniva.assert_journal_balance(),
    amuniva.write_journal_entry(uuid, character, text, date, uuid, bigint[], bigint[], bigint[], bigint),
    amuniva.post_journal_entry(uuid, character, text, date, uuid, bigint[], bigint[], bigint[]),
    amuniva.reverse_journal_entry(uuid, uuid, uuid, date) FROM PUBLIC;

GRANT EXECUTE ON FUNCTION
    amuniva.post_journal_entry(uuid, character, text, date, uuid, bigint[], bigint[], bigint[]),
    amuniva.reverse_journal_entry(uuid, uuid, uuid, date) TO app_runtime;

CREATE TRIGGER journal_entries_mark_open AFTER INSERT ON amuniva.journal_entries
    FOR EACH ROW EXECUTE FUNCTION amuniva.mark_open_journal_entry();
CREATE TRIGGER journal_postings_prevent_late_insert BEFORE INSERT ON amuniva.journal_postings
    FOR EACH ROW EXECUTE FUNCTION amuniva.prevent_late_journal_posting();

CREATE CONSTRAINT TRIGGER journal_entries_assert_balance AFTER INSERT ON amuniva.journal_entries
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION amuniva.assert_journal_balance();

-- El nombre ordena AM001 antes de AM002 para cambios de columnas.
CREATE TRIGGER journal_entries_reject_mutation BEFORE UPDATE OR DELETE ON amuniva.journal_entries
    FOR EACH ROW EXECUTE FUNCTION amuniva.prevent_event_mutation();
CREATE TRIGGER journal_postings_reject_mutation BEFORE UPDATE OR DELETE ON amuniva.journal_postings
    FOR EACH ROW EXECUTE FUNCTION amuniva.prevent_event_mutation();
CREATE TRIGGER journal_entries_reject_truncate BEFORE TRUNCATE ON amuniva.journal_entries
    FOR EACH STATEMENT EXECUTE FUNCTION amuniva.prevent_event_mutation();
CREATE TRIGGER journal_postings_reject_truncate BEFORE TRUNCATE ON amuniva.journal_postings
    FOR EACH STATEMENT EXECUTE FUNCTION amuniva.prevent_event_mutation();

-- +goose Down
SET lock_timeout = '5s';

ALTER TABLE amuniva.journal_entries DROP CONSTRAINT journal_entries_effective_date_check;

DROP TRIGGER journal_entries_reject_truncate ON amuniva.journal_entries;
DROP TRIGGER journal_postings_reject_truncate ON amuniva.journal_postings;
DROP TRIGGER journal_entries_reject_mutation ON amuniva.journal_entries;
DROP TRIGGER journal_postings_reject_mutation ON amuniva.journal_postings;
DROP TRIGGER journal_entries_assert_balance ON amuniva.journal_entries;
DROP TRIGGER journal_postings_prevent_late_insert ON amuniva.journal_postings;
DROP TRIGGER journal_entries_mark_open ON amuniva.journal_entries;

DROP FUNCTION amuniva.reverse_journal_entry(uuid, uuid, uuid, date);
DROP FUNCTION amuniva.post_journal_entry(uuid, character, text, date, uuid, bigint[], bigint[], bigint[]);
DROP FUNCTION amuniva.write_journal_entry(uuid, character, text, date, uuid, bigint[], bigint[], bigint[], bigint);
DROP FUNCTION amuniva.assert_journal_balance();
DROP FUNCTION amuniva.prevent_late_journal_posting();
DROP FUNCTION amuniva.mark_open_journal_entry();
