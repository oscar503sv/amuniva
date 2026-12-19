-- ADR-044: verificación periódica de saldos materializados y reconstrucción
-- operativa auditada desde journal_postings. El Down solo se usa en desarrollo
-- y CI sin reparaciones registradas; en producción se corrige hacia adelante.
-- +goose Up
SET lock_timeout = '5s';

CREATE TABLE amuniva.ledger_balance_repairs (
    id bigint GENERATED ALWAYS AS IDENTITY CONSTRAINT ledger_balance_repairs_pkey PRIMARY KEY,
    run_id uuid NOT NULL,
    ledger_account_id bigint NOT NULL,
    space_id uuid NOT NULL,
    previous_debit_total_minor bigint NOT NULL,
    previous_credit_total_minor bigint NOT NULL,
    new_debit_total_minor bigint NOT NULL,
    new_credit_total_minor bigint NOT NULL,
    repaired_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ledger_balance_repairs_totals_check CHECK (
        previous_debit_total_minor >= 0 AND previous_credit_total_minor >= 0
        AND new_debit_total_minor >= 0 AND new_credit_total_minor >= 0
    ),
    CONSTRAINT ledger_balance_repairs_ledger_account_fkey FOREIGN KEY (ledger_account_id)
        REFERENCES amuniva.ledger_accounts (id) ON DELETE RESTRICT,
    CONSTRAINT ledger_balance_repairs_space_fkey FOREIGN KEY (space_id)
        REFERENCES amuniva.spaces (id) ON DELETE RESTRICT
);

CREATE INDEX ledger_balance_repairs_ledger_account_id_idx
    ON amuniva.ledger_balance_repairs (ledger_account_id);
CREATE INDEX ledger_balance_repairs_space_id_idx
    ON amuniva.ledger_balance_repairs (space_id);
CREATE INDEX ledger_balance_repairs_run_id_idx
    ON amuniva.ledger_balance_repairs (run_id);

CREATE TRIGGER ledger_balance_repairs_reject_mutation
    BEFORE UPDATE OR DELETE ON amuniva.ledger_balance_repairs
    FOR EACH ROW EXECUTE FUNCTION amuniva.prevent_event_mutation();
CREATE TRIGGER ledger_balance_repairs_reject_truncate
    BEFORE TRUNCATE ON amuniva.ledger_balance_repairs
    FOR EACH STATEMENT EXECUTE FUNCTION amuniva.prevent_event_mutation();

REVOKE ALL ON amuniva.ledger_balance_repairs FROM PUBLIC;
GRANT SELECT ON amuniva.ledger_balance_repairs TO app_migrator;

-- +goose StatementBegin
CREATE FUNCTION amuniva.verify_ledger_balances()
RETURNS TABLE (accounts_checked bigint, mismatched_accounts bigint, missing_balance_rows bigint)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
    WITH posting_totals AS (
        SELECT p.ledger_account_id,
               sum(p.debit_minor) AS debit_total_minor,
               sum(p.credit_minor) AS credit_total_minor
        FROM amuniva.journal_postings AS p
        GROUP BY p.ledger_account_id
    )
    SELECT
        count(*)::bigint AS accounts_checked,
        count(*) FILTER (
            WHERE b.ledger_account_id IS NOT NULL
              AND (b.debit_total_minor::numeric IS DISTINCT FROM coalesce(t.debit_total_minor, 0)
                   OR b.credit_total_minor::numeric IS DISTINCT FROM coalesce(t.credit_total_minor, 0))
        )::bigint AS mismatched_accounts,
        count(*) FILTER (WHERE b.ledger_account_id IS NULL)::bigint AS missing_balance_rows
    FROM amuniva.ledger_accounts AS a
    LEFT JOIN amuniva.ledger_account_balances AS b
      ON b.ledger_account_id = a.id AND b.space_id = a.space_id
    LEFT JOIN posting_totals AS t ON t.ledger_account_id = a.id;
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION amuniva.rebuild_ledger_balances(p_space_id uuid, p_dry_run boolean)
RETURNS TABLE (run_id uuid, spaces_processed bigint, accounts_checked bigint, accounts_repaired bigint)
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_run_id uuid;
    v_run_setting text;
    v_space_id uuid;
    v_missing_ids bigint[];
    v_spaces_processed bigint := 0;
    v_accounts_checked bigint := 0;
    v_accounts_repaired bigint := 0;
    v_rec record;
    v_old_debit bigint;
    v_old_credit bigint;
    v_new_debit numeric;
    v_new_credit numeric;
BEGIN
    IF p_dry_run IS NULL THEN
        RAISE EXCEPTION 'p_dry_run no puede ser nulo' USING ERRCODE = '22004';
    END IF;

    v_run_setting := pg_catalog.current_setting('amuniva.ledger_balance_rebuild_run_id', true);
    IF v_run_setting IS NULL OR v_run_setting = '' THEN
        v_run_id := uuidv7();
    ELSE
        BEGIN
            v_run_id := v_run_setting::uuid;
        EXCEPTION WHEN invalid_text_representation THEN
            v_run_id := uuidv7();
        END;
    END IF;

    IF p_space_id IS NOT NULL AND NOT EXISTS (
        SELECT 1 FROM amuniva.spaces AS s
        WHERE s.id = p_space_id AND s.kind = 'PERSONAL'
    ) THEN
        RAISE EXCEPTION 'El espacio personal no existe' USING ERRCODE = 'AM107';
    END IF;

    FOR v_space_id IN
        SELECT s.id FROM amuniva.spaces AS s
        WHERE s.kind = 'PERSONAL' AND (p_space_id IS NULL OR s.id = p_space_id)
        ORDER BY s.id
    LOOP
        v_spaces_processed := v_spaces_processed + 1;

        IF NOT p_dry_run THEN
            WITH inserted AS (
                INSERT INTO amuniva.ledger_account_balances (ledger_account_id, space_id, currency_code)
                SELECT a.id, a.space_id, a.currency_code
                FROM amuniva.ledger_accounts AS a
                WHERE a.space_id = v_space_id
                ON CONFLICT (ledger_account_id) DO NOTHING
                RETURNING ledger_account_id
            )
            SELECT coalesce(array_agg(ledger_account_id ORDER BY ledger_account_id), ARRAY[]::bigint[])
            INTO v_missing_ids
            FROM inserted;
        ELSE
            SELECT coalesce(array_agg(a.id ORDER BY a.id), ARRAY[]::bigint[])
            INTO v_missing_ids
            FROM amuniva.ledger_accounts AS a
            LEFT JOIN amuniva.ledger_account_balances AS b
              ON b.ledger_account_id = a.id AND b.space_id = a.space_id
            WHERE a.space_id = v_space_id AND b.ledger_account_id IS NULL;
        END IF;

        -- Mismo orden ascendente que post_journal_entry/reverse_journal_entry.
        PERFORM b.ledger_account_id
        FROM amuniva.ledger_account_balances AS b
        WHERE b.space_id = v_space_id
        ORDER BY b.ledger_account_id
        FOR UPDATE;

        -- Segunda sentencia tras adquirir los bloqueos: recalcula desde las partidas.
        FOR v_rec IN
            SELECT a.id AS ledger_account_id,
                   b.ledger_account_id IS NOT NULL AS had_balance,
                   b.debit_total_minor AS old_debit,
                   b.credit_total_minor AS old_credit,
                   coalesce(t.debit_total_minor, 0) AS new_debit,
                   coalesce(t.credit_total_minor, 0) AS new_credit
            FROM amuniva.ledger_accounts AS a
            LEFT JOIN amuniva.ledger_account_balances AS b
              ON b.ledger_account_id = a.id AND b.space_id = a.space_id
            LEFT JOIN (
                SELECT p.ledger_account_id,
                       sum(p.debit_minor) AS debit_total_minor,
                       sum(p.credit_minor) AS credit_total_minor
                FROM amuniva.journal_postings AS p
                WHERE p.space_id = v_space_id
                GROUP BY p.ledger_account_id
            ) AS t ON t.ledger_account_id = a.id
            WHERE a.space_id = v_space_id
            ORDER BY a.id
        LOOP
            v_accounts_checked := v_accounts_checked + 1;
            v_old_debit := coalesce(v_rec.old_debit, 0);
            v_old_credit := coalesce(v_rec.old_credit, 0);
            v_new_debit := v_rec.new_debit;
            v_new_credit := v_rec.new_credit;

            IF v_new_debit > 9223372036854775807 OR v_new_credit > 9223372036854775807 THEN
                RAISE EXCEPTION 'El total acumulado supera el límite bigint' USING ERRCODE = 'AM109';
            END IF;

            IF v_rec.ledger_account_id = ANY(v_missing_ids)
               OR (v_rec.had_balance
                   AND (v_old_debit IS DISTINCT FROM v_new_debit::bigint
                        OR v_old_credit IS DISTINCT FROM v_new_credit::bigint)) THEN
                v_accounts_repaired := v_accounts_repaired + 1;
                IF NOT p_dry_run THEN
                    UPDATE amuniva.ledger_account_balances AS b
                    SET debit_total_minor = v_new_debit::bigint,
                        credit_total_minor = v_new_credit::bigint,
                        updated_at = now()
                    WHERE b.ledger_account_id = v_rec.ledger_account_id;
                    INSERT INTO amuniva.ledger_balance_repairs (
                        run_id, ledger_account_id, space_id,
                        previous_debit_total_minor, previous_credit_total_minor,
                        new_debit_total_minor, new_credit_total_minor
                    ) VALUES (
                        v_run_id, v_rec.ledger_account_id, v_space_id,
                        v_old_debit, v_old_credit, v_new_debit::bigint, v_new_credit::bigint
                    );
                END IF;
            END IF;
        END LOOP;
    END LOOP;

    RETURN QUERY SELECT v_run_id, v_spaces_processed, v_accounts_checked, v_accounts_repaired;
END;
$$;
-- +goose StatementEnd

REVOKE ALL ON FUNCTION amuniva.verify_ledger_balances() FROM PUBLIC;
REVOKE ALL ON FUNCTION amuniva.rebuild_ledger_balances(uuid, boolean) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION amuniva.verify_ledger_balances() TO app_worker, app_migrator;
GRANT EXECUTE ON FUNCTION amuniva.rebuild_ledger_balances(uuid, boolean) TO app_migrator;

-- +goose Down
SET lock_timeout = '5s';

-- +goose StatementBegin
DO $$
BEGIN
    LOCK TABLE amuniva.ledger_balance_repairs IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM amuniva.ledger_balance_repairs) THEN
        RAISE EXCEPTION 'Existen reparaciones de saldo registradas; corrige con una migración nueva';
    END IF;
END;
$$;
-- +goose StatementEnd

DROP FUNCTION amuniva.rebuild_ledger_balances(uuid, boolean);
DROP FUNCTION amuniva.verify_ledger_balances();
DROP TRIGGER ledger_balance_repairs_reject_truncate ON amuniva.ledger_balance_repairs;
DROP TRIGGER ledger_balance_repairs_reject_mutation ON amuniva.ledger_balance_repairs;
DROP TABLE amuniva.ledger_balance_repairs;
