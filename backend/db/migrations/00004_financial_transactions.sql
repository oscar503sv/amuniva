-- Down elimina movimientos visibles, categorías, reservas y eventos, pero conserva el libro mayor.
-- Solo para desarrollo y CI. En producción, corregir con otra migración y restaurar
-- desde un respaldo verificado en un entorno aislado si se necesita recuperar datos.
-- +goose Up
SET lock_timeout = '5s';

ALTER TABLE amuniva.financial_accounts ADD UNIQUE (id, space_id, currency_code);
ALTER TABLE amuniva.journal_entries ADD CONSTRAINT journal_entries_movement_key UNIQUE (id, space_id, currency_code, kind, effective_date);

CREATE TABLE amuniva.transaction_categories (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    public_id uuid NOT NULL DEFAULT uuidv7() UNIQUE,
    space_id uuid NOT NULL,
    space_kind text NOT NULL DEFAULT 'PERSONAL' CHECK (space_kind = 'PERSONAL'),
    kind text NOT NULL CHECK (kind IN ('INCOME', 'EXPENSE')),
    name text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 80 AND btrim(name) <> ''),
    active boolean NOT NULL DEFAULT true,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (id, space_id, kind),
    FOREIGN KEY (space_id, space_kind) REFERENCES amuniva.spaces (id, kind) ON DELETE RESTRICT
);

CREATE UNIQUE INDEX transaction_categories_name_key
    ON amuniva.transaction_categories (space_id, kind, lower(name));

CREATE TABLE amuniva.financial_transactions (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    public_id uuid NOT NULL DEFAULT uuidv7() UNIQUE,
    space_id uuid NOT NULL,
    currency_code char(3) NOT NULL,
    journal_entry_id bigint NOT NULL UNIQUE,
    kind text NOT NULL CHECK (kind IN ('OPENING', 'INCOME', 'EXPENSE', 'TRANSFER', 'CARD_PAYMENT', 'REVERSAL')),
    primary_account_id uuid NOT NULL,
    other_account_id uuid,
    category_id bigint,
    amount_minor bigint NOT NULL CHECK (amount_minor BETWEEN 1 AND 100000000000000),
    description text CHECK (char_length(description) <= 500),
    effective_date date NOT NULL,
    reversal_of_transaction_id bigint,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (id, space_id, currency_code),
    CHECK (kind = 'REVERSAL' OR (other_account_id IS NOT NULL) = (kind IN ('TRANSFER', 'CARD_PAYMENT'))),
    CHECK (other_account_id IS DISTINCT FROM primary_account_id),
    CHECK (category_id IS NULL OR kind IN ('INCOME', 'EXPENSE')),
    CHECK ((kind = 'REVERSAL') = (reversal_of_transaction_id IS NOT NULL)
        AND reversal_of_transaction_id IS DISTINCT FROM id),
    FOREIGN KEY (journal_entry_id, space_id, currency_code, kind, effective_date)
        REFERENCES amuniva.journal_entries (id, space_id, currency_code, kind, effective_date) ON DELETE RESTRICT,
    FOREIGN KEY (primary_account_id, space_id, currency_code)
        REFERENCES amuniva.financial_accounts (id, space_id, currency_code) ON DELETE RESTRICT,
    FOREIGN KEY (other_account_id, space_id, currency_code)
        REFERENCES amuniva.financial_accounts (id, space_id, currency_code) ON DELETE RESTRICT,
    FOREIGN KEY (category_id, space_id, kind)
        REFERENCES amuniva.transaction_categories (id, space_id, kind) ON DELETE RESTRICT,
    FOREIGN KEY (reversal_of_transaction_id, space_id, currency_code)
        REFERENCES amuniva.financial_transactions (id, space_id, currency_code) ON DELETE RESTRICT
);

CREATE INDEX financial_transactions_history_idx ON amuniva.financial_transactions (space_id, effective_date DESC, id DESC);
CREATE INDEX financial_transactions_primary_account_idx ON amuniva.financial_transactions (primary_account_id);
CREATE INDEX financial_transactions_other_account_idx ON amuniva.financial_transactions (other_account_id)
    WHERE other_account_id IS NOT NULL;
CREATE INDEX financial_transactions_category_idx ON amuniva.financial_transactions (category_id)
    WHERE category_id IS NOT NULL;
CREATE UNIQUE INDEX financial_transactions_reversal_key ON amuniva.financial_transactions (reversal_of_transaction_id)
    WHERE reversal_of_transaction_id IS NOT NULL;

CREATE TABLE amuniva.idempotency_records (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    actor_user_id uuid NOT NULL REFERENCES amuniva.users (id) ON DELETE RESTRICT,
    operation text NOT NULL CHECK (char_length(operation) BETWEEN 1 AND 80 AND btrim(operation) <> ''),
    idempotency_key text NOT NULL CHECK (char_length(idempotency_key) BETWEEN 1 AND 180),
    request_hash bytea NOT NULL CHECK (octet_length(request_hash) = 32),
    resource_type text CHECK (char_length(resource_type) BETWEEN 1 AND 80 AND btrim(resource_type) <> ''),
    resource_public_id uuid,
    response_code smallint CHECK (response_code BETWEEN 200 AND 299),
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL DEFAULT (now() + interval '7 days'),
    UNIQUE (actor_user_id, operation, idempotency_key),
    CHECK (num_nonnulls(resource_type, resource_public_id, response_code) IN (0, 3))
);

CREATE INDEX idempotency_records_expiry_idx ON amuniva.idempotency_records (expires_at, id);

CREATE TABLE amuniva.outbox_events (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    event_id uuid NOT NULL DEFAULT uuidv7() UNIQUE,
    event_type text NOT NULL CHECK (char_length(event_type) BETWEEN 1 AND 80 AND btrim(event_type) <> ''),
    aggregate_type text NOT NULL CHECK (char_length(aggregate_type) BETWEEN 1 AND 80 AND btrim(aggregate_type) <> ''),
    aggregate_public_id uuid NOT NULL,
    -- Objeto plano con valores UUID; las claves deben nombrar identificadores.
    payload jsonb NOT NULL CHECK (
        jsonb_typeof(payload) = 'object'
        AND NOT jsonb_path_exists(payload, '$.keyvalue() ? (
            !(@.key like_regex "^[a-z][a-z0-9_]*_id$") ||
            @.value.type() != "string" ||
            !(@.value like_regex "^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$")
        )')
    ),
    created_at timestamptz NOT NULL DEFAULT now(),
    available_at timestamptz NOT NULL DEFAULT now(),
    attempts integer NOT NULL DEFAULT 0 CHECK (attempts BETWEEN 0 AND 10),
    last_error text CHECK (char_length(last_error) <= 500),
    claimed_until timestamptz,
    claim_token uuid,
    processed_at timestamptz,
    dead_at timestamptz,
    CHECK ((claim_token IS NULL) = (claimed_until IS NULL)),
    CHECK ((dead_at IS NOT NULL) = (attempts = 10)),
    CHECK (num_nonnulls(claim_token, processed_at, dead_at) <= 1)
);

CREATE INDEX outbox_events_pending_idx ON amuniva.outbox_events (id) INCLUDE (available_at, claimed_until)
    WHERE processed_at IS NULL AND dead_at IS NULL;
CREATE INDEX outbox_events_processed_idx ON amuniva.outbox_events (processed_at, id)
    WHERE processed_at IS NOT NULL;

CREATE TRIGGER transaction_categories_prevent_immutable_columns BEFORE UPDATE ON amuniva.transaction_categories
    FOR EACH ROW EXECUTE FUNCTION amuniva.prevent_immutable_columns('id', 'public_id', 'space_id', 'space_kind', 'kind', 'created_at');
CREATE TRIGGER financial_transactions_prevent_immutable_columns BEFORE UPDATE ON amuniva.financial_transactions
    FOR EACH ROW EXECUTE FUNCTION amuniva.prevent_immutable_columns(
        'id', 'public_id', 'space_id', 'currency_code', 'journal_entry_id', 'kind', 'primary_account_id',
        'other_account_id', 'category_id', 'amount_minor', 'description', 'effective_date',
        'reversal_of_transaction_id', 'created_at'
    );
CREATE TRIGGER financial_transactions_reject_mutation BEFORE UPDATE OR DELETE ON amuniva.financial_transactions
    FOR EACH ROW EXECUTE FUNCTION amuniva.prevent_event_mutation();
CREATE TRIGGER financial_transactions_reject_truncate BEFORE TRUNCATE ON amuniva.financial_transactions
    FOR EACH STATEMENT EXECUTE FUNCTION amuniva.prevent_event_mutation();
CREATE TRIGGER idempotency_records_prevent_immutable_columns BEFORE UPDATE ON amuniva.idempotency_records
    FOR EACH ROW EXECUTE FUNCTION amuniva.prevent_immutable_columns(
        'id', 'actor_user_id', 'operation', 'idempotency_key', 'request_hash', 'created_at', 'expires_at'
    );
CREATE TRIGGER outbox_events_prevent_immutable_columns BEFORE UPDATE ON amuniva.outbox_events
    FOR EACH ROW EXECUTE FUNCTION amuniva.prevent_immutable_columns(
        'id', 'event_id', 'event_type', 'aggregate_type', 'aggregate_public_id', 'payload', 'created_at'
    );

-- +goose StatementBegin
CREATE FUNCTION amuniva.prevent_idempotency_result_mutation() RETURNS trigger
LANGUAGE plpgsql SECURITY INVOKER SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    IF OLD.resource_public_id IS NOT NULL
        OR num_nonnulls(NEW.resource_type, NEW.resource_public_id, NEW.response_code) <> 3 THEN
        RAISE EXCEPTION 'La referencia de idempotencia debe completarse una sola vez' USING ERRCODE = 'AM003';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd

CREATE TRIGGER idempotency_records_validate_completion BEFORE UPDATE ON amuniva.idempotency_records
    FOR EACH ROW EXECUTE FUNCTION amuniva.prevent_idempotency_result_mutation();

-- +goose StatementBegin
CREATE FUNCTION amuniva.record_financial_transaction(
    p_space_id uuid, p_actor_user_id uuid, p_kind text, p_primary_account_id uuid,
    p_other_account_id uuid, p_category_public_id uuid, p_amount_minor bigint,
    p_description text, p_effective_date date
) RETURNS TABLE (transaction_public_id uuid, journal_entry_public_id uuid)
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    space_currency character(3);
    account_row amuniva.financial_accounts%ROWTYPE;
    primary_account amuniva.financial_accounts%ROWTYPE;
    other_account amuniva.financial_accounts%ROWTYPE;
    selected_category_id bigint;
    system_account_id bigint;
    debit_account_id bigint;
    credit_account_id bigint;
    journal record;
    movement_id uuid;
BEGIN
    -- Validar titularidad también aquí protege las lecturas previas a la escritura del asiento.
    SELECT s.currency_code INTO space_currency FROM amuniva.spaces AS s
    WHERE s.id = p_space_id AND s.kind = 'PERSONAL' AND s.personal_owner_user_id = p_actor_user_id;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'El actor debe ser titular del espacio personal' USING ERRCODE = 'AM107';
    END IF;

    IF p_kind IS NULL OR p_kind NOT IN ('OPENING', 'INCOME', 'EXPENSE', 'TRANSFER', 'CARD_PAYMENT') THEN
        RAISE EXCEPTION 'El tipo de movimiento no se admite en esta ruta' USING ERRCODE = 'AM112';
    END IF;
    IF p_amount_minor IS NULL OR p_amount_minor NOT BETWEEN 1 AND 100000000000000 THEN
        RAISE EXCEPTION 'El importe debe ser positivo y estar dentro del límite' USING ERRCODE = 'AM102';
    END IF;
    IF char_length(p_description) > 500 THEN
        RAISE EXCEPTION 'La descripción excede el límite' USING ERRCODE = 'AM115';
    END IF;
    IF (p_other_account_id IS NOT NULL) <> (p_kind IN ('TRANSFER', 'CARD_PAYMENT'))
        OR (p_other_account_id IS NOT NULL AND p_other_account_id = p_primary_account_id) THEN
        RAISE EXCEPTION 'La combinación de cuentas no corresponde al movimiento' USING ERRCODE = 'AM113';
    END IF;

    -- Bloqueos compartidos y ordenados: fijan el estado hasta confirmar.
    FOR account_row IN
        SELECT a.* FROM amuniva.financial_accounts AS a
        WHERE a.space_id = p_space_id AND a.id IN (p_primary_account_id, p_other_account_id)
        ORDER BY a.id FOR SHARE OF a
    LOOP
        IF account_row.currency_code IS DISTINCT FROM space_currency THEN
            RAISE EXCEPTION 'La moneda debe coincidir con la del espacio' USING ERRCODE = 'AM105';
        END IF;
        IF account_row.status <> 'ACTIVE' THEN
            RAISE EXCEPTION 'La cuenta debe estar activa' USING ERRCODE = 'AM106';
        END IF;
        IF account_row.id = p_primary_account_id THEN
            primary_account := account_row;
        ELSE
            other_account := account_row;
        END IF;
    END LOOP;
    IF primary_account.id IS NULL OR (p_other_account_id IS NOT NULL AND other_account.id IS NULL) THEN
        RAISE EXCEPTION 'Todas las cuentas deben existir en el espacio' USING ERRCODE = 'AM104';
    END IF;

    IF (p_kind IN ('INCOME', 'TRANSFER', 'CARD_PAYMENT') AND primary_account.ledger_class <> 'ASSET')
        OR (p_kind = 'TRANSFER' AND other_account.ledger_class <> 'ASSET')
        OR (p_kind = 'CARD_PAYMENT' AND other_account.kind <> 'CREDIT_CARD') THEN
        RAISE EXCEPTION 'La clase de cuenta no corresponde al movimiento' USING ERRCODE = 'AM113';
    END IF;

    IF p_category_public_id IS NOT NULL THEN
        SELECT c.id INTO selected_category_id FROM amuniva.transaction_categories AS c
        WHERE c.public_id = p_category_public_id
            AND c.space_id = p_space_id AND c.kind = p_kind AND c.active
        FOR SHARE OF c;
        IF NOT FOUND THEN
            RAISE EXCEPTION 'La categoría no está disponible para el movimiento' USING ERRCODE = 'AM114';
        END IF;
    END IF;

    IF p_kind IN ('OPENING', 'INCOME', 'EXPENSE') THEN
        SELECT a.id INTO system_account_id FROM amuniva.ledger_accounts AS a
        WHERE a.space_id = p_space_id AND a.counterparty_space_id IS NULL
            AND a.system_key = CASE WHEN p_kind = 'OPENING' THEN 'OPENING_EQUITY' ELSE p_kind END;
        IF NOT FOUND THEN
            RAISE EXCEPTION 'Falta la cuenta de sistema' USING ERRCODE = 'AM104';
        END IF;
    END IF;

    CASE
        WHEN p_kind IN ('TRANSFER', 'CARD_PAYMENT') THEN
            debit_account_id := other_account.ledger_account_id;
            credit_account_id := primary_account.ledger_account_id;
        WHEN p_kind = 'EXPENSE' OR (p_kind = 'OPENING' AND primary_account.ledger_class = 'LIABILITY') THEN
            debit_account_id := system_account_id;
            credit_account_id := primary_account.ledger_account_id;
        ELSE
            debit_account_id := primary_account.ledger_account_id;
            credit_account_id := system_account_id;
    END CASE;

    SELECT e.* INTO journal FROM amuniva.write_journal_entry(
        p_space_id, space_currency, p_kind, p_effective_date, p_actor_user_id,
        ARRAY[debit_account_id, credit_account_id], ARRAY[p_amount_minor, 0::bigint],
        ARRAY[0::bigint, p_amount_minor], NULL
    ) AS e;

    INSERT INTO amuniva.financial_transactions
        (space_id, currency_code, journal_entry_id, kind, primary_account_id, other_account_id,
         category_id, amount_minor, description, effective_date)
    VALUES (p_space_id, space_currency, journal.id, p_kind, p_primary_account_id, p_other_account_id,
            selected_category_id, p_amount_minor, p_description, p_effective_date)
    RETURNING public_id INTO movement_id;

    RETURN QUERY SELECT movement_id, journal.public_id;
END;
$$;

CREATE FUNCTION amuniva.reverse_financial_transaction(
    p_space_id uuid, p_transaction_public_id uuid, p_actor_user_id uuid, p_effective_date date
) RETURNS TABLE (transaction_public_id uuid, journal_entry_public_id uuid)
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    original amuniva.financial_transactions%ROWTYPE;
    original_entry_public_id uuid;
    journal record;
    movement_id uuid;
BEGIN
    -- Repetir titularidad y tipo antes de delegar protege la lectura y reversión del movimiento visible.
    IF NOT EXISTS (
        SELECT 1 FROM amuniva.spaces AS s
        WHERE s.id = p_space_id AND s.kind = 'PERSONAL' AND s.personal_owner_user_id = p_actor_user_id
    ) THEN
        RAISE EXCEPTION 'El actor debe ser titular del espacio personal' USING ERRCODE = 'AM107';
    END IF;

    SELECT t.* INTO original FROM amuniva.financial_transactions AS t
    WHERE t.public_id = p_transaction_public_id AND t.space_id = p_space_id AND t.kind <> 'REVERSAL';
    IF NOT FOUND THEN
        RAISE EXCEPTION 'El movimiento no admite reversión' USING ERRCODE = 'AM108';
    END IF;

    SELECT e.public_id INTO original_entry_public_id FROM amuniva.journal_entries AS e
    WHERE e.id = original.journal_entry_id;
    -- La ruta del libro mayor serializa las reversiones del mismo asiento.
    SELECT e.* INTO journal FROM amuniva.reverse_journal_entry(
        p_space_id, original_entry_public_id, p_actor_user_id, p_effective_date
    ) AS e;

    INSERT INTO amuniva.financial_transactions
        (space_id, currency_code, journal_entry_id, kind, primary_account_id, other_account_id,
         amount_minor, effective_date, reversal_of_transaction_id)
    VALUES (p_space_id, original.currency_code, journal.id, 'REVERSAL', original.primary_account_id,
            original.other_account_id, original.amount_minor, p_effective_date, original.id)
    RETURNING public_id INTO movement_id;

    RETURN QUERY SELECT movement_id, journal.public_id;
END;
$$;
-- +goose StatementEnd

-- El worker solo modifica las filas que cumplen las reglas de arrendamiento o retención.
-- +goose StatementBegin
CREATE FUNCTION amuniva.claim_outbox_events(p_batch_size integer)
RETURNS TABLE (id bigint, event_id uuid, event_type text, aggregate_type text,
    aggregate_public_id uuid, payload jsonb, attempts integer, claim_token uuid, claimed_until timestamptz)
LANGUAGE sql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
    WITH pending AS (
        SELECT e.id FROM amuniva.outbox_events AS e
        WHERE e.processed_at IS NULL AND e.dead_at IS NULL AND e.available_at <= now()
            AND (e.claimed_until IS NULL OR e.claimed_until < now())
        ORDER BY e.id LIMIT least(greatest(p_batch_size, 0), 1000)
        FOR UPDATE SKIP LOCKED
    ), claimed AS (
        UPDATE amuniva.outbox_events AS e
        SET claim_token = uuidv7(), claimed_until = now() + interval '5 minutes'
        FROM pending WHERE e.id = pending.id
        RETURNING e.id, e.event_id, e.event_type, e.aggregate_type, e.aggregate_public_id,
            e.payload, e.attempts, e.claim_token, e.claimed_until
    )
    SELECT * FROM claimed ORDER BY id;
$$;

CREATE FUNCTION amuniva.ack_outbox_event(p_id bigint, p_claim_token uuid) RETURNS boolean
LANGUAGE sql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
    WITH acknowledged AS (
        UPDATE amuniva.outbox_events AS e
        SET processed_at = now(), claim_token = NULL, claimed_until = NULL
        WHERE e.id = p_id AND e.claim_token = p_claim_token AND e.claimed_until >= now()
        RETURNING 1
    )
    SELECT EXISTS (SELECT 1 FROM acknowledged);
$$;

CREATE FUNCTION amuniva.retry_outbox_event(p_id bigint, p_claim_token uuid, p_last_error text) RETURNS boolean
LANGUAGE sql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
    WITH failed AS (
        UPDATE amuniva.outbox_events AS e
        SET attempts = e.attempts + 1,
            available_at = now() + interval '1 minute' * least(1 << e.attempts, 60),
            last_error = left(p_last_error, 500),
            claim_token = NULL,
            claimed_until = NULL,
            dead_at = CASE WHEN e.attempts = 9 THEN now() END
        WHERE e.id = p_id AND e.claim_token = p_claim_token AND e.claimed_until >= now()
        RETURNING 1
    )
    SELECT EXISTS (SELECT 1 FROM failed);
$$;

CREATE FUNCTION amuniva.purge_idempotency_records(p_batch_size integer) RETURNS bigint
LANGUAGE sql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
    WITH expired AS (
        SELECT r.id FROM amuniva.idempotency_records AS r
        WHERE r.expires_at <= now()
        ORDER BY r.expires_at, r.id LIMIT least(greatest(p_batch_size, 0), 1000)
        FOR UPDATE SKIP LOCKED
    ), removed AS (
        DELETE FROM amuniva.idempotency_records AS r USING expired WHERE r.id = expired.id RETURNING 1
    )
    SELECT count(*) FROM removed;
$$;

CREATE FUNCTION amuniva.purge_processed_outbox_events(p_batch_size integer) RETURNS bigint
LANGUAGE sql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
    WITH expired AS (
        SELECT e.id FROM amuniva.outbox_events AS e
        WHERE e.processed_at < now() - interval '30 days'
        ORDER BY e.processed_at, e.id LIMIT least(greatest(p_batch_size, 0), 1000)
        FOR UPDATE SKIP LOCKED
    ), removed AS (
        DELETE FROM amuniva.outbox_events AS e USING expired WHERE e.id = expired.id RETURNING 1
    )
    SELECT count(*) FROM removed;
$$;
-- +goose StatementEnd

REVOKE EXECUTE ON FUNCTION
    amuniva.post_journal_entry(uuid, character, text, date, uuid, bigint[], bigint[], bigint[]),
    amuniva.reverse_journal_entry(uuid, uuid, uuid, date) FROM app_runtime;

REVOKE EXECUTE ON FUNCTION
    amuniva.prevent_idempotency_result_mutation(),
    amuniva.record_financial_transaction(uuid, uuid, text, uuid, uuid, uuid, bigint, text, date),
    amuniva.reverse_financial_transaction(uuid, uuid, uuid, date),
    amuniva.claim_outbox_events(integer), amuniva.ack_outbox_event(bigint, uuid),
    amuniva.retry_outbox_event(bigint, uuid, text), amuniva.purge_idempotency_records(integer),
    amuniva.purge_processed_outbox_events(integer) FROM PUBLIC;

GRANT EXECUTE ON FUNCTION
    amuniva.record_financial_transaction(uuid, uuid, text, uuid, uuid, uuid, bigint, text, date),
    amuniva.reverse_financial_transaction(uuid, uuid, uuid, date) TO app_runtime;
GRANT EXECUTE ON FUNCTION amuniva.claim_outbox_events(integer),
    amuniva.ack_outbox_event(bigint, uuid), amuniva.retry_outbox_event(bigint, uuid, text),
    amuniva.purge_idempotency_records(integer), amuniva.purge_processed_outbox_events(integer) TO app_worker;

GRANT SELECT, INSERT (space_id, kind, name), UPDATE (name, active) ON amuniva.transaction_categories TO app_runtime;
GRANT SELECT ON amuniva.financial_transactions TO app_runtime;
GRANT SELECT, INSERT (actor_user_id, operation, idempotency_key, request_hash),
    UPDATE (resource_type, resource_public_id, response_code) ON amuniva.idempotency_records TO app_runtime;
GRANT INSERT (event_type, aggregate_type, aggregate_public_id, payload) ON amuniva.outbox_events TO app_runtime;

-- +goose Down
SET lock_timeout = '5s';

DROP FUNCTION amuniva.purge_processed_outbox_events(integer);
DROP FUNCTION amuniva.purge_idempotency_records(integer);
DROP FUNCTION amuniva.retry_outbox_event(bigint, uuid, text);
DROP FUNCTION amuniva.ack_outbox_event(bigint, uuid);
DROP FUNCTION amuniva.claim_outbox_events(integer);
DROP FUNCTION amuniva.reverse_financial_transaction(uuid, uuid, uuid, date);
DROP FUNCTION amuniva.record_financial_transaction(uuid, uuid, text, uuid, uuid, uuid, bigint, text, date);

DROP TABLE amuniva.outbox_events;
DROP TABLE amuniva.idempotency_records;
-- La revisión local anterior de 00004 aún no tenía este trigger.
DROP FUNCTION IF EXISTS amuniva.prevent_idempotency_result_mutation();
DROP TABLE amuniva.financial_transactions;
DROP TABLE amuniva.transaction_categories;
ALTER TABLE amuniva.journal_entries DROP CONSTRAINT journal_entries_movement_key;
ALTER TABLE amuniva.financial_accounts DROP CONSTRAINT financial_accounts_id_space_id_currency_code_key;

GRANT EXECUTE ON FUNCTION
    amuniva.post_journal_entry(uuid, character, text, date, uuid, bigint[], bigint[], bigint[]),
    amuniva.reverse_journal_entry(uuid, uuid, uuid, date) TO app_runtime;
