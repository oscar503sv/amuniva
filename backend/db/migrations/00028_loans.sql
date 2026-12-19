-- +goose Up
SET LOCAL lock_timeout = '5s';

-- ADR-041: préstamos y otras deudas personales.
ALTER TABLE amuniva.financial_accounts
    DROP CONSTRAINT financial_accounts_kind_ledger_class_check,
    ADD CONSTRAINT financial_accounts_kind_ledger_class_check CHECK (
        (kind IN ('CASH', 'BANK', 'OTHER_ASSET') AND ledger_class = 'ASSET') OR
        (kind IN ('CREDIT_CARD', 'OTHER_LIABILITY', 'LOAN', 'INFORMAL_DEBT') AND ledger_class = 'LIABILITY')
    ),
    ADD CONSTRAINT financial_accounts_id_space_id_key UNIQUE (id, space_id);

ALTER TABLE amuniva.financial_transactions
    ADD CONSTRAINT financial_transactions_id_space_id_key UNIQUE (id, space_id);

ALTER TABLE amuniva.journal_entries
    DROP CONSTRAINT journal_entries_kind_check,
    ADD CONSTRAINT journal_entries_kind_check CHECK (kind IN (
        'OPENING', 'INCOME', 'EXPENSE', 'TRANSFER', 'CARD_PAYMENT', 'REVERSAL',
        'ADJUSTMENT', 'LOAN_PAYMENT', 'LOAN_DISBURSEMENT'
    ));

ALTER TABLE amuniva.financial_transactions
    DROP CONSTRAINT financial_transactions_kind_check,
    ADD CONSTRAINT financial_transactions_kind_check CHECK (kind IN (
        'OPENING', 'INCOME', 'EXPENSE', 'TRANSFER', 'CARD_PAYMENT', 'REVERSAL',
        'ADJUSTMENT', 'LOAN_PAYMENT', 'LOAN_DISBURSEMENT'
    )),
    DROP CONSTRAINT financial_transactions_other_account_id_kind_check,
    ADD CONSTRAINT financial_transactions_other_account_id_kind_check CHECK (
        kind = 'REVERSAL'
        OR (other_account_id IS NOT NULL) = (kind IN ('TRANSFER', 'CARD_PAYMENT', 'LOAN_PAYMENT', 'LOAN_DISBURSEMENT'))
    );

CREATE TABLE amuniva.loan_details (
    financial_account_id uuid CONSTRAINT loan_details_pkey PRIMARY KEY,
    space_id uuid NOT NULL,
    account_kind text NOT NULL,
    creditor text NOT NULL,
    original_minor bigint NOT NULL,
    annual_rate_e4 integer,
    term_months smallint,
    installment_minor bigint,
    payment_day smallint,
    start_date date,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT loan_details_account_kind_check CHECK (account_kind IN ('LOAN', 'INFORMAL_DEBT')),
    CONSTRAINT loan_details_creditor_check CHECK (char_length(creditor) BETWEEN 1 AND 120 AND btrim(creditor) <> ''),
    CONSTRAINT loan_details_original_minor_check CHECK (original_minor BETWEEN 1 AND 100000000000000),
    CONSTRAINT loan_details_rate_check CHECK (annual_rate_e4 BETWEEN 0 AND 9999999),
    CONSTRAINT loan_details_term_check CHECK (term_months BETWEEN 1 AND 600),
    CONSTRAINT loan_details_installment_check CHECK (installment_minor BETWEEN 1 AND 100000000000000),
    CONSTRAINT loan_details_payment_day_check CHECK (payment_day BETWEEN 1 AND 31),
    CONSTRAINT loan_details_start_date_check CHECK (
        start_date IS NULL OR (isfinite(start_date) AND start_date BETWEEN DATE '1900-01-01' AND DATE '9999-12-31')
    ),
    CONSTRAINT loan_details_required_fields_check CHECK (
        account_kind = 'INFORMAL_DEBT' OR (
            annual_rate_e4 IS NOT NULL AND term_months IS NOT NULL
            AND payment_day IS NOT NULL AND start_date IS NOT NULL
        )
    ),
    CONSTRAINT loan_details_account_kind_fkey FOREIGN KEY (financial_account_id, account_kind)
        REFERENCES amuniva.financial_accounts (id, kind) ON DELETE RESTRICT,
    CONSTRAINT loan_details_financial_account_fkey FOREIGN KEY (financial_account_id, space_id)
        REFERENCES amuniva.financial_accounts (id, space_id) ON DELETE RESTRICT
);

CREATE TRIGGER loan_details_prevent_immutable_columns BEFORE UPDATE ON amuniva.loan_details
    FOR EACH ROW EXECUTE FUNCTION amuniva.prevent_immutable_columns(
        'financial_account_id', 'space_id', 'account_kind', 'created_at'
    );

CREATE TABLE amuniva.loan_payment_details (
    transaction_id bigint CONSTRAINT loan_payment_details_pkey PRIMARY KEY,
    space_id uuid NOT NULL,
    principal_minor bigint NOT NULL,
    interest_minor bigint NOT NULL,
    fees_minor bigint NOT NULL,
    category_id bigint,
    category_kind text NOT NULL DEFAULT 'EXPENSE',
    CONSTRAINT loan_payment_details_amounts_check CHECK (
        principal_minor BETWEEN 0 AND 100000000000000
        AND interest_minor BETWEEN 0 AND 100000000000000
        AND fees_minor BETWEEN 0 AND 100000000000000
    ),
    CONSTRAINT loan_payment_details_total_check CHECK (
        (principal_minor::numeric + interest_minor::numeric + fees_minor::numeric)
            BETWEEN 1 AND 100000000000000
    ),
    CONSTRAINT loan_payment_details_category_kind_check CHECK (category_kind = 'EXPENSE'),
    CONSTRAINT loan_payment_details_transaction_fkey FOREIGN KEY (transaction_id, space_id)
        REFERENCES amuniva.financial_transactions (id, space_id) ON DELETE RESTRICT,
    CONSTRAINT loan_payment_details_category_fkey FOREIGN KEY (category_id, space_id, category_kind)
        REFERENCES amuniva.transaction_categories (id, space_id, kind) ON DELETE RESTRICT
);

CREATE INDEX loan_payment_details_category_idx ON amuniva.loan_payment_details (category_id, space_id)
    WHERE category_id IS NOT NULL;

CREATE TRIGGER loan_payment_details_reject_mutation BEFORE UPDATE OR DELETE ON amuniva.loan_payment_details
    FOR EACH ROW EXECUTE FUNCTION amuniva.prevent_event_mutation();
CREATE TRIGGER loan_payment_details_reject_truncate BEFORE TRUNCATE ON amuniva.loan_payment_details
    FOR EACH STATEMENT EXECUTE FUNCTION amuniva.prevent_event_mutation();

GRANT SELECT, INSERT ON amuniva.loan_details TO app_runtime;
GRANT UPDATE (creditor, original_minor, annual_rate_e4, term_months, installment_minor, payment_day, start_date, updated_at)
    ON amuniva.loan_details TO app_runtime;
GRANT SELECT ON amuniva.loan_payment_details TO app_runtime;

ALTER TABLE amuniva.obligations
    ADD COLUMN loan_account_id uuid,
    ADD CONSTRAINT obligations_loan_account_fkey FOREIGN KEY (loan_account_id, space_id)
        REFERENCES amuniva.financial_accounts (id, space_id) ON DELETE RESTRICT;
CREATE INDEX obligations_loan_account_idx ON amuniva.obligations (loan_account_id)
    WHERE loan_account_id IS NOT NULL;
GRANT SELECT (loan_account_id), INSERT (loan_account_id), UPDATE (loan_account_id)
    ON amuniva.obligations TO app_runtime;

-- +goose StatementBegin
CREATE FUNCTION amuniva.validate_obligation_loan_account() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    IF NEW.loan_account_id IS NULL THEN
        RETURN NEW;
    END IF;
    PERFORM 1
    FROM amuniva.financial_accounts AS f
    WHERE f.id = NEW.loan_account_id AND f.space_id = NEW.space_id
        AND f.kind IN ('LOAN', 'INFORMAL_DEBT');
    IF NOT FOUND THEN
        RAISE EXCEPTION 'La obligación solo admite un préstamo del mismo espacio'
            USING ERRCODE = '23514', CONSTRAINT = 'obligations_loan_account_kind_check';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION amuniva.validate_obligation_loan_account() FROM PUBLIC;
CREATE TRIGGER obligations_validate_loan_account
    BEFORE INSERT OR UPDATE OF loan_account_id, space_id ON amuniva.obligations
    FOR EACH ROW EXECUTE FUNCTION amuniva.validate_obligation_loan_account();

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
        'LOAN_DETAILS_UPDATED',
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
       OR p_kind NOT IN ('OPENING', 'INCOME', 'EXPENSE', 'TRANSFER', 'CARD_PAYMENT', 'REVERSAL', 'ADJUSTMENT',
           'LOAN_PAYMENT', 'LOAN_DISBURSEMENT')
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

-- +goose StatementBegin
CREATE FUNCTION amuniva.record_loan_movement(
    p_space_id uuid, p_actor_user_id uuid, p_kind text,
    p_asset_account_id uuid, p_loan_account_id uuid,
    p_principal bigint, p_interest bigint, p_fees bigint,
    p_category_public_id uuid, p_description text, p_effective_date date
) RETURNS TABLE (transaction_public_id uuid, journal_entry_public_id uuid)
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    space_currency character(3);
    account_row amuniva.financial_accounts%ROWTYPE;
    asset_account amuniva.financial_accounts%ROWTYPE;
    loan_account amuniva.financial_accounts%ROWTYPE;
    selected_category_id bigint;
    expense_system_id bigint;
    total numeric;
    total_minor bigint;
    fee_interest bigint;
    account_ids bigint[] := ARRAY[]::bigint[];
    debits bigint[] := ARRAY[]::bigint[];
    credits bigint[] := ARRAY[]::bigint[];
    journal record;
    movement_id uuid;
    movement_internal_id bigint;
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM amuniva.spaces AS s
        WHERE s.id = p_space_id AND s.kind = 'PERSONAL' AND s.personal_owner_user_id = p_actor_user_id
    ) THEN
        RAISE EXCEPTION 'El actor debe ser titular del espacio personal' USING ERRCODE = 'AM107';
    END IF;

    IF p_kind IS NULL OR p_kind NOT IN ('LOAN_PAYMENT', 'LOAN_DISBURSEMENT') THEN
        RAISE EXCEPTION 'El tipo de movimiento no se admite en esta ruta' USING ERRCODE = 'AM112';
    END IF;
    IF p_principal IS NULL OR p_interest IS NULL OR p_fees IS NULL
       OR p_principal < 0 OR p_interest < 0 OR p_fees < 0
       OR p_principal > 100000000000000 OR p_interest > 100000000000000 OR p_fees > 100000000000000 THEN
        RAISE EXCEPTION 'Los importes deben ser no negativos y estar dentro del límite' USING ERRCODE = 'AM102';
    END IF;
    total := p_principal::numeric + p_interest::numeric + p_fees::numeric;
    IF total < 1 OR total > 100000000000000 THEN
        RAISE EXCEPTION 'El total debe ser positivo y estar dentro del límite' USING ERRCODE = 'AM102';
    END IF;
    total_minor := total::bigint;
    IF p_kind = 'LOAN_DISBURSEMENT' AND (p_principal <= 0 OR p_interest <> 0 OR p_fees <> 0) THEN
        RAISE EXCEPTION 'El desembolso solo admite capital positivo' USING ERRCODE = 'AM102';
    END IF;
    IF char_length(p_description) > 500 THEN
        RAISE EXCEPTION 'La descripción excede el límite' USING ERRCODE = 'AM115';
    END IF;
    IF p_effective_date IS NULL OR NOT pg_catalog.isfinite(p_effective_date)
       OR p_effective_date NOT BETWEEN DATE '1900-01-01' AND DATE '9999-12-31' THEN
        RAISE EXCEPTION 'La fecha efectiva es inválida' USING ERRCODE = 'AM111';
    END IF;
    IF p_asset_account_id IS NULL OR p_loan_account_id IS NULL OR p_asset_account_id = p_loan_account_id THEN
        RAISE EXCEPTION 'La combinación de cuentas no corresponde al movimiento' USING ERRCODE = 'AM113';
    END IF;
    IF p_kind = 'LOAN_DISBURSEMENT' AND p_category_public_id IS NOT NULL THEN
        RAISE EXCEPTION 'El desembolso no admite categoría' USING ERRCODE = 'AM114';
    END IF;

    SELECT s.currency_code INTO space_currency
    FROM amuniva.spaces AS s
    WHERE s.id = p_space_id AND s.kind = 'PERSONAL' AND s.personal_owner_user_id = p_actor_user_id;

    -- Bloqueos compartidos y ordenados: fijan el estado hasta confirmar.
    FOR account_row IN
        SELECT a.* FROM amuniva.financial_accounts AS a
        WHERE a.space_id = p_space_id AND a.id IN (p_asset_account_id, p_loan_account_id)
        ORDER BY a.id FOR SHARE OF a
    LOOP
        IF account_row.currency_code IS DISTINCT FROM space_currency THEN
            RAISE EXCEPTION 'La moneda debe coincidir con la del espacio' USING ERRCODE = 'AM105';
        END IF;
        IF account_row.status <> 'ACTIVE' THEN
            RAISE EXCEPTION 'La cuenta debe estar activa' USING ERRCODE = 'AM106';
        END IF;
        IF account_row.id = p_asset_account_id THEN
            asset_account := account_row;
        ELSE
            loan_account := account_row;
        END IF;
    END LOOP;
    IF asset_account.id IS NULL OR loan_account.id IS NULL THEN
        RAISE EXCEPTION 'Todas las cuentas deben existir en el espacio' USING ERRCODE = 'AM104';
    END IF;
    IF asset_account.ledger_class <> 'ASSET'
       OR loan_account.ledger_class <> 'LIABILITY'
       OR loan_account.kind NOT IN ('LOAN', 'INFORMAL_DEBT') THEN
        RAISE EXCEPTION 'La clase de cuenta no corresponde al movimiento' USING ERRCODE = 'AM113';
    END IF;

    IF p_kind = 'LOAN_PAYMENT' THEN
        IF p_category_public_id IS NOT NULL THEN
            SELECT c.id INTO selected_category_id FROM amuniva.transaction_categories AS c
            WHERE c.public_id = p_category_public_id
                AND c.space_id = p_space_id AND c.kind = 'EXPENSE' AND c.active
            FOR SHARE OF c;
            IF NOT FOUND THEN
                RAISE EXCEPTION 'La categoría no está disponible para el movimiento' USING ERRCODE = 'AM114';
            END IF;
        END IF;

        SELECT a.id INTO expense_system_id FROM amuniva.ledger_accounts AS a
        WHERE a.space_id = p_space_id AND a.counterparty_space_id IS NULL AND a.system_key = 'EXPENSE';
        IF NOT FOUND THEN
            RAISE EXCEPTION 'Falta la cuenta de sistema' USING ERRCODE = 'AM104';
        END IF;

        IF p_principal > 0 THEN
            account_ids := array_append(account_ids, loan_account.ledger_account_id);
            debits := array_append(debits, p_principal);
            credits := array_append(credits, 0::bigint);
        END IF;
        fee_interest := p_interest + p_fees;
        IF fee_interest > 0 THEN
            account_ids := array_append(account_ids, expense_system_id);
            debits := array_append(debits, fee_interest);
            credits := array_append(credits, 0::bigint);
        END IF;
        account_ids := array_append(account_ids, asset_account.ledger_account_id);
        debits := array_append(debits, 0::bigint);
        credits := array_append(credits, total_minor);
    ELSE
        account_ids := ARRAY[asset_account.ledger_account_id, loan_account.ledger_account_id];
        debits := ARRAY[p_principal, 0::bigint];
        credits := ARRAY[0::bigint, p_principal];
    END IF;

    SELECT e.* INTO journal FROM amuniva.write_journal_entry(
        p_space_id, space_currency, p_kind, p_effective_date, p_actor_user_id,
        account_ids, debits, credits, NULL
    ) AS e;

    INSERT INTO amuniva.financial_transactions
        (space_id, currency_code, journal_entry_id, kind, primary_account_id, other_account_id,
         category_id, amount_minor, description, effective_date)
    VALUES (p_space_id, space_currency, journal.id, p_kind, p_asset_account_id, p_loan_account_id,
            NULL, total_minor, p_description, p_effective_date)
    RETURNING id, public_id INTO movement_internal_id, movement_id;

    IF p_kind = 'LOAN_PAYMENT' THEN
        INSERT INTO amuniva.loan_payment_details
            (transaction_id, space_id, principal_minor, interest_minor, fees_minor, category_id)
        VALUES (movement_internal_id, p_space_id, p_principal, p_interest, p_fees, selected_category_id);
    END IF;

    RETURN QUERY SELECT movement_id, journal.public_id;
END;
$$;
-- +goose StatementEnd

REVOKE ALL ON FUNCTION amuniva.record_loan_movement(
    uuid, uuid, text, uuid, uuid, bigint, bigint, bigint, uuid, text, date
) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION amuniva.record_loan_movement(
    uuid, uuid, text, uuid, uuid, bigint, bigint, bigint, uuid, text, date
) TO app_runtime;

-- +goose Down
-- Solo para desarrollo/CI vacíos. En despliegues con datos se corrige hacia adelante.
SET LOCAL lock_timeout = '5s';

-- +goose StatementBegin
DO $$
BEGIN
    LOCK TABLE amuniva.loan_details, amuniva.loan_payment_details, amuniva.financial_accounts,
        amuniva.financial_transactions, amuniva.obligations IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM amuniva.loan_details)
        OR EXISTS (SELECT 1 FROM amuniva.loan_payment_details)
        OR EXISTS (SELECT 1 FROM amuniva.financial_accounts WHERE kind IN ('LOAN', 'INFORMAL_DEBT'))
        OR EXISTS (SELECT 1 FROM amuniva.financial_transactions WHERE kind IN ('LOAN_PAYMENT', 'LOAN_DISBURSEMENT'))
        OR EXISTS (SELECT 1 FROM amuniva.journal_entries WHERE kind IN ('LOAN_PAYMENT', 'LOAN_DISBURSEMENT'))
        OR EXISTS (SELECT 1 FROM amuniva.obligations WHERE loan_account_id IS NOT NULL)
        OR EXISTS (SELECT 1 FROM amuniva.audit_events WHERE action = 'LOAN_DETAILS_UPDATED') THEN
        RAISE EXCEPTION 'Existen datos de préstamos; corrige con una migración nueva';
    END IF;
END;
$$;
-- +goose StatementEnd

DROP TRIGGER obligations_validate_loan_account ON amuniva.obligations;
DROP FUNCTION amuniva.validate_obligation_loan_account();
DROP INDEX amuniva.obligations_loan_account_idx;
ALTER TABLE amuniva.obligations DROP CONSTRAINT obligations_loan_account_fkey;
ALTER TABLE amuniva.obligations DROP COLUMN loan_account_id;

DROP FUNCTION amuniva.record_loan_movement(
    uuid, uuid, text, uuid, uuid, bigint, bigint, bigint, uuid, text, date
);

DROP TABLE amuniva.loan_payment_details;
DROP TABLE amuniva.loan_details;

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

ALTER TABLE amuniva.financial_transactions
    DROP CONSTRAINT financial_transactions_kind_check,
    ADD CONSTRAINT financial_transactions_kind_check CHECK (kind IN (
        'OPENING', 'INCOME', 'EXPENSE', 'TRANSFER', 'CARD_PAYMENT', 'REVERSAL', 'ADJUSTMENT'
    )),
    DROP CONSTRAINT financial_transactions_other_account_id_kind_check,
    ADD CONSTRAINT financial_transactions_other_account_id_kind_check CHECK (
        kind = 'REVERSAL' OR (other_account_id IS NOT NULL) = (kind IN ('TRANSFER', 'CARD_PAYMENT'))
    ),
    DROP CONSTRAINT financial_transactions_id_space_id_key;

ALTER TABLE amuniva.journal_entries
    DROP CONSTRAINT journal_entries_kind_check,
    ADD CONSTRAINT journal_entries_kind_check CHECK (kind IN (
        'OPENING', 'INCOME', 'EXPENSE', 'TRANSFER', 'CARD_PAYMENT', 'REVERSAL', 'ADJUSTMENT'
    ));

ALTER TABLE amuniva.financial_accounts
    DROP CONSTRAINT financial_accounts_kind_ledger_class_check,
    ADD CONSTRAINT financial_accounts_kind_ledger_class_check CHECK (
        (kind IN ('CASH', 'BANK', 'OTHER_ASSET') AND ledger_class = 'ASSET') OR
        (kind IN ('CREDIT_CARD', 'OTHER_LIABILITY') AND ledger_class = 'LIABILITY')
    ),
    DROP CONSTRAINT financial_accounts_id_space_id_key;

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
