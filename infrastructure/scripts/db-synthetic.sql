-- db-synthetic.sql · DB-10: datos sintéticos SOLO para postgres_test.
--
-- Se ejecuta como amuniva_owner (app_migrator asume el rol al conectar) a
-- través de infrastructure/scripts/db-synthetic.sh, que exige la URL de
-- postgres_test y se niega si la base ya tiene usuarios.
--
-- Enfoque (regla de DB-10: no desactiva triggers ni constraints):
--  * El volumen de movimientos se genera llamando a la fachada
--    amuniva.record_financial_transaction una vez por movimiento, dentro de
--    bloques DO. Así cada asiento pasa por write_journal_entry: la marca
--    transaccional amuniva.open_journal_entry, el trigger diferido de balance
--    y la actualización de saldos materializados se ejercitan igual que en
--    producción. Los bloques son autocommit: un bloque por espacio pesado
--    mantiene las transacciones acotadas.
--  * Los asientos NO se insertan a mano: insertar partidas directamente
--    exigiría saltarse journal_postings_prevent_late_insert, y eso está
--    prohibido (AM002/AM001 siguen activos durante toda la generación).
--  * idempotency_records y outbox_events se rellenan con INSERT directos del
--    dueño respetando sus CHECK (hashes de 32 bytes reales, payloads con
--    claves *_id y valores UUID) para poder medir sus consultas con volumen.
--
-- Parámetros (psql -v): synth_users, synth_light_per_space, synth_heavy_1,
-- synth_heavy_2, synth_idempotency, synth_outbox_processed,
-- synth_outbox_pending, synth_outbox_leased. Los valores viven en variables
-- de sesión personalizadas porque psql no interpola :var dentro de bloques
-- dollar-quoted.

\set ON_ERROR_STOP on

SET synth.heavy_1 = :'synth_heavy_1';
SET synth.heavy_2 = :'synth_heavy_2';
SET synth.light_per_space = :'synth_light_per_space';

-- Guarda: la base debe estar migrada y vacía (db:reset-test + migración).
DO $$
BEGIN
    IF (SELECT count(*) FROM amuniva.users) <> 0 THEN
        RAISE EXCEPTION 'la base de pruebas no está vacía: usa task db:reset-test --yes y migra antes de generar datos sintéticos';
    END IF;
    IF current_database() <> 'amuniva' OR to_regclass('amuniva.users') IS NULL THEN
        RAISE EXCEPTION 'el esquema amuniva no existe: migra primero';
    END IF;
END $$;

-- Identidad y espacios personales.
INSERT INTO amuniva.users (email)
SELECT 'synthetic-' || g || '@synthetic.test'
FROM generate_series(1, :synth_users) AS g;

INSERT INTO amuniva.spaces (kind, currency_code, name, personal_owner_user_id)
SELECT 'PERSONAL', 'USD', 'Espacio sintético ' || g, id
FROM (
    SELECT id, row_number() OVER (ORDER BY email) AS g
    FROM amuniva.users WHERE email LIKE 'synthetic-%@synthetic.test'
) AS synthetic_users;

INSERT INTO amuniva.space_memberships (space_id, space_kind, user_id, role)
SELECT s.id, 'PERSONAL', s.personal_owner_user_id, 'OWNER'
FROM amuniva.spaces AS s
WHERE s.name LIKE 'Espacio sintético %';

-- Cuentas de sistema (misma sentencia que ProvisionSystemLedgerAccounts).
INSERT INTO amuniva.ledger_accounts (space_id, currency_code, name, class, system_key)
SELECT s.id, s.currency_code, a.name, a.class, a.system_key
FROM amuniva.spaces AS s
CROSS JOIN (VALUES
    ('Patrimonio de apertura', 'EQUITY', 'OPENING_EQUITY'),
    ('Ingresos', 'INCOME', 'INCOME'),
    ('Gastos', 'EXPENSE', 'EXPENSE')
) AS a (name, class, system_key)
WHERE s.kind = 'PERSONAL' AND s.name LIKE 'Espacio sintético %'
ON CONFLICT (space_id, system_key, counterparty_space_id) WHERE system_key IS NOT NULL DO NOTHING;

-- Ledger operativo por espacio: banco y efectivo (ASSET), tarjeta (LIABILITY).
INSERT INTO amuniva.ledger_accounts (space_id, currency_code, name, class)
SELECT s.id, 'USD', n.name, n.class
FROM amuniva.spaces AS s
CROSS JOIN (VALUES
    ('Banco sintético', 'ASSET'),
    ('Efectivo sintético', 'ASSET'),
    ('Tarjeta sintética', 'LIABILITY')
) AS n (name, class)
WHERE s.name LIKE 'Espacio sintético %';

INSERT INTO amuniva.financial_accounts (space_id, currency_code, ledger_account_id, ledger_class, name, kind)
SELECT l.space_id, 'USD', l.id, l.class,
       'Cuenta ' || l.name,
       CASE l.name WHEN 'Tarjeta sintética' THEN 'CREDIT_CARD' WHEN 'Efectivo sintético' THEN 'CASH' ELSE 'BANK' END
FROM amuniva.ledger_accounts AS l
WHERE l.name IN ('Banco sintético', 'Efectivo sintético', 'Tarjeta sintética');

INSERT INTO amuniva.credit_card_details (financial_account_id, credit_limit_minor, statement_day, due_day)
SELECT fa.id, 500000, 5, 20
FROM amuniva.financial_accounts AS fa
WHERE fa.kind = 'CREDIT_CARD' AND fa.name = 'Cuenta Tarjeta sintética';

-- Categorías de clasificación (ADR-023: dimensión, no cuenta contable).
INSERT INTO amuniva.transaction_categories (space_id, kind, name)
SELECT s.id, k.kind, k.name
FROM amuniva.spaces AS s
CROSS JOIN (VALUES
    ('INCOME', 'Sueldo sintético'),
    ('EXPENSE', 'Alimentos sintéticos')
) AS k (kind, name)
WHERE s.name LIKE 'Espacio sintético %';

-- Movimientos ligeros: todos los espacios, pocos movimientos cada uno.
DO $$
DECLARE
    space_rec record;
    space uuid;
    actor uuid;
    bank uuid;
    cash uuid;
    card uuid;
    income_category uuid;
    expense_category uuid;
    movement_kind text;
    amount bigint;
    effective_day date;
    per_space integer;
BEGIN
    SELECT light_per_space::int INTO per_space FROM (SELECT current_setting('synth.light_per_space') AS light_per_space) AS cfg;
    FOR space_rec IN
        SELECT s.id, s.personal_owner_user_id
        FROM amuniva.spaces AS s
        WHERE s.name LIKE 'Espacio sintético %'
        ORDER BY s.name
    LOOP
        space := space_rec.id;
        actor := space_rec.personal_owner_user_id;
        SELECT id INTO bank FROM amuniva.financial_accounts WHERE space_id = space AND kind = 'BANK';
        SELECT id INTO cash FROM amuniva.financial_accounts WHERE space_id = space AND kind = 'CASH';
        SELECT id INTO card FROM amuniva.financial_accounts WHERE space_id = space AND kind = 'CREDIT_CARD';
        SELECT public_id INTO income_category FROM amuniva.transaction_categories WHERE space_id = space AND kind = 'INCOME';
        SELECT public_id INTO expense_category FROM amuniva.transaction_categories WHERE space_id = space AND kind = 'EXPENSE';
        FOR g IN 1..per_space LOOP
            movement_kind := CASE g % 4
                WHEN 0 THEN 'INCOME' WHEN 1 THEN 'EXPENSE' WHEN 2 THEN 'TRANSFER' ELSE 'CARD_PAYMENT' END;
            amount := 100 + (g::bigint * 7919) % 900000;
            effective_day := DATE '2025-01-01' + (g * 13) % 730;
            PERFORM amuniva.record_financial_transaction(
                space, actor, movement_kind, bank,
                CASE WHEN movement_kind = 'TRANSFER' THEN cash WHEN movement_kind = 'CARD_PAYMENT' THEN card END,
                CASE WHEN movement_kind = 'INCOME' THEN income_category
                     WHEN movement_kind = 'EXPENSE' THEN expense_category END,
                amount, 'Movimiento sintético', effective_day);
        END LOOP;
    END LOOP;
END $$;

-- Espacio pesado 1: mezcla alta de movimientos para EXPLAIN.
DO $$
DECLARE
    space uuid;
    actor uuid;
    bank uuid;
    cash uuid;
    card uuid;
    income_category uuid;
    expense_category uuid;
    movement_kind text;
    amount bigint;
    effective_day date;
    total integer;
BEGIN
    SELECT heavy_1::int INTO total FROM (SELECT current_setting('synth.heavy_1') AS heavy_1) AS cfg;
    SELECT s.id, s.personal_owner_user_id INTO space, actor FROM amuniva.spaces AS s WHERE s.name = 'Espacio sintético 1';
    SELECT id INTO bank FROM amuniva.financial_accounts WHERE space_id = space AND kind = 'BANK';
    SELECT id INTO cash FROM amuniva.financial_accounts WHERE space_id = space AND kind = 'CASH';
    SELECT id INTO card FROM amuniva.financial_accounts WHERE space_id = space AND kind = 'CREDIT_CARD';
    SELECT public_id INTO income_category FROM amuniva.transaction_categories WHERE space_id = space AND kind = 'INCOME';
    SELECT public_id INTO expense_category FROM amuniva.transaction_categories WHERE space_id = space AND kind = 'EXPENSE';
    FOR g IN 1..total LOOP
        movement_kind := CASE g % 4
            WHEN 0 THEN 'INCOME' WHEN 1 THEN 'EXPENSE' WHEN 2 THEN 'TRANSFER' ELSE 'CARD_PAYMENT' END;
        amount := 100 + (g::bigint * 7919) % 900000;
        effective_day := DATE '2025-01-01' + (g * 13) % 730;
        PERFORM amuniva.record_financial_transaction(
            space, actor, movement_kind, bank,
            CASE WHEN movement_kind = 'TRANSFER' THEN cash WHEN movement_kind = 'CARD_PAYMENT' THEN card END,
            CASE WHEN movement_kind = 'INCOME' THEN income_category
                 WHEN movement_kind = 'EXPENSE' THEN expense_category END,
            amount, 'Movimiento sintético', effective_day);
    END LOOP;
END $$;

-- Espacio pesado 2: mayor volumen (historial profundo).
DO $$
DECLARE
    space uuid;
    actor uuid;
    bank uuid;
    cash uuid;
    card uuid;
    income_category uuid;
    expense_category uuid;
    movement_kind text;
    amount bigint;
    effective_day date;
    total integer;
BEGIN
    SELECT heavy_2::int INTO total FROM (SELECT current_setting('synth.heavy_2') AS heavy_2) AS cfg;
    SELECT s.id, s.personal_owner_user_id INTO space, actor FROM amuniva.spaces AS s WHERE s.name = 'Espacio sintético 2';
    SELECT id INTO bank FROM amuniva.financial_accounts WHERE space_id = space AND kind = 'BANK';
    SELECT id INTO cash FROM amuniva.financial_accounts WHERE space_id = space AND kind = 'CASH';
    SELECT id INTO card FROM amuniva.financial_accounts WHERE space_id = space AND kind = 'CREDIT_CARD';
    SELECT public_id INTO income_category FROM amuniva.transaction_categories WHERE space_id = space AND kind = 'INCOME';
    SELECT public_id INTO expense_category FROM amuniva.transaction_categories WHERE space_id = space AND kind = 'EXPENSE';
    FOR g IN 1..total LOOP
        movement_kind := CASE g % 4
            WHEN 0 THEN 'INCOME' WHEN 1 THEN 'EXPENSE' WHEN 2 THEN 'TRANSFER' ELSE 'CARD_PAYMENT' END;
        amount := 100 + (g::bigint * 104729) % 900000;
        effective_day := DATE '2024-01-01' + (g * 7) % 1095;
        PERFORM amuniva.record_financial_transaction(
            space, actor, movement_kind, bank,
            CASE WHEN movement_kind = 'TRANSFER' THEN cash WHEN movement_kind = 'CARD_PAYMENT' THEN card END,
            CASE WHEN movement_kind = 'INCOME' THEN income_category
                 WHEN movement_kind = 'EXPENSE' THEN expense_category END,
            amount, 'Movimiento sintético', effective_day);
    END LOOP;
END $$;

-- Idempotencia sintética: hashes reales de 32 bytes y referencias completas.
INSERT INTO amuniva.idempotency_records
    (actor_user_id, operation, idempotency_key, request_hash, resource_type, resource_public_id, response_code)
SELECT u.id, 'record_movement', 'synthetic-' || g,
       decode(repeat(md5(g::text), 2), 'hex'),
       'financial_transaction', uuidv7(), 201
FROM generate_series(1, :synth_idempotency) AS g
CROSS JOIN (SELECT id FROM amuniva.users WHERE email = 'synthetic-1@synthetic.test') AS u;

-- Outbox sintético: mayoría procesada, cola pendiente pequeña y arriendos vivos.
INSERT INTO amuniva.outbox_events (event_type, aggregate_type, aggregate_public_id, payload, processed_at)
SELECT 'financial_transaction.recorded', 'financial_transaction', uuidv7(),
       jsonb_build_object('transaction_id', uuidv7(), 'space_id', s.id),
       now() - interval '31 days'
FROM generate_series(1, :synth_outbox_processed) AS g
CROSS JOIN (SELECT id FROM amuniva.spaces WHERE name = 'Espacio sintético 1') AS s;

INSERT INTO amuniva.outbox_events (event_type, aggregate_type, aggregate_public_id, payload)
SELECT 'financial_transaction.recorded', 'financial_transaction', uuidv7(),
       jsonb_build_object('transaction_id', uuidv7(), 'space_id', s.id)
FROM generate_series(1, :synth_outbox_pending) AS g
CROSS JOIN (SELECT id FROM amuniva.spaces WHERE name = 'Espacio sintético 1') AS s;

INSERT INTO amuniva.outbox_events
    (event_type, aggregate_type, aggregate_public_id, payload, claim_token, claimed_until)
SELECT 'financial_transaction.recorded', 'financial_transaction', uuidv7(),
       jsonb_build_object('transaction_id', uuidv7(), 'space_id', s.id),
       uuidv7(), now() + interval '5 minutes'
FROM generate_series(1, :synth_outbox_leased) AS g
CROSS JOIN (SELECT id FROM amuniva.spaces WHERE name = 'Espacio sintético 1') AS s;

-- Resumen para verificar volúmenes generados.
SELECT 'synthetic_summary' AS metric, 'usuarios' AS entity, count(*) AS rows FROM amuniva.users
UNION ALL SELECT 'synthetic_summary', 'espacios', count(*) FROM amuniva.spaces
UNION ALL SELECT 'synthetic_summary', 'cuentas_ledger', count(*) FROM amuniva.ledger_accounts
UNION ALL SELECT 'synthetic_summary', 'cuentas_financieras', count(*) FROM amuniva.financial_accounts
UNION ALL SELECT 'synthetic_summary', 'asientos', count(*) FROM amuniva.journal_entries
UNION ALL SELECT 'synthetic_summary', 'partidas', count(*) FROM amuniva.journal_postings
UNION ALL SELECT 'synthetic_summary', 'movimientos', count(*) FROM amuniva.financial_transactions
UNION ALL SELECT 'synthetic_summary', 'idempotencia', count(*) FROM amuniva.idempotency_records
UNION ALL SELECT 'synthetic_summary', 'outbox', count(*) FROM amuniva.outbox_events;
