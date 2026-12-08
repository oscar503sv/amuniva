-- Down elimina las tablas de DB-04 y sus datos. Úsalo solo en desarrollo y CI.
-- En producción, corrige con una migración nueva y ensaya la restauración de respaldo
-- en un entorno aislado antes de recuperar datos.
-- +goose Up
SET lock_timeout = '5s';

INSERT INTO amuniva.currencies (code, minor_units, name)
VALUES ('GTQ', 2, 'Quetzal'), ('MXN', 2, 'Mexican Peso'), ('HNL', 2, 'Lempira');

CREATE TABLE amuniva.ledger_accounts (
    id bigint GENERATED ALWAYS AS IDENTITY CONSTRAINT ledger_accounts_pkey PRIMARY KEY,
    space_id uuid NOT NULL,
    space_kind text NOT NULL DEFAULT 'PERSONAL',
    currency_code char(3) NOT NULL,
    name text NOT NULL,
    class text NOT NULL,
    system_key text,
    counterparty_space_id uuid,
    counterparty_space_kind text NOT NULL DEFAULT 'HOUSEHOLD',
    status text NOT NULL DEFAULT 'ACTIVE',
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ledger_accounts_space_kind_check CHECK (space_kind = 'PERSONAL'),
    CONSTRAINT ledger_accounts_counterparty_space_kind_check CHECK (counterparty_space_kind = 'HOUSEHOLD'),
    CONSTRAINT ledger_accounts_name_check CHECK (char_length(name) BETWEEN 1 AND 80 AND btrim(name) <> ''),
    CONSTRAINT ledger_accounts_class_check CHECK (class IN ('ASSET', 'LIABILITY', 'EQUITY', 'INCOME', 'EXPENSE')),
    CONSTRAINT ledger_accounts_status_check CHECK (status IN ('ACTIVE', 'ARCHIVED')),
    -- Las cuentas de sistema no se archivan: el aprovisionamiento idempotente no las repararía.
    CONSTRAINT ledger_accounts_system_key_active_check CHECK (system_key IS NULL OR status = 'ACTIVE'),
    CONSTRAINT ledger_accounts_system_key_check CHECK (
        CASE system_key
            WHEN 'OPENING_EQUITY' THEN class = 'EQUITY' AND counterparty_space_id IS NULL
            WHEN 'INCOME' THEN class = 'INCOME' AND counterparty_space_id IS NULL
            WHEN 'EXPENSE' THEN class = 'EXPENSE' AND counterparty_space_id IS NULL
            WHEN 'HOUSEHOLD_RECEIVABLE' THEN class = 'ASSET' AND counterparty_space_id IS NOT NULL
            WHEN 'HOUSEHOLD_PAYABLE' THEN class = 'LIABILITY' AND counterparty_space_id IS NOT NULL
            ELSE system_key IS NULL AND counterparty_space_id IS NULL
        END
    ),
    CONSTRAINT ledger_accounts_space_fkey FOREIGN KEY (space_id, space_kind, currency_code)
        REFERENCES amuniva.spaces (id, kind, currency_code) ON DELETE RESTRICT,
    CONSTRAINT ledger_accounts_counterparty_space_fkey FOREIGN KEY (counterparty_space_id, counterparty_space_kind)
        REFERENCES amuniva.spaces (id, kind) ON DELETE RESTRICT,
    CONSTRAINT ledger_accounts_id_space_id_currency_code_key UNIQUE (id, space_id, currency_code),
    CONSTRAINT ledger_accounts_id_space_id_currency_code_class_key UNIQUE (id, space_id, currency_code, class)
);

CREATE INDEX ledger_accounts_space_id_idx ON amuniva.ledger_accounts (space_id);
CREATE INDEX ledger_accounts_counterparty_space_id_idx ON amuniva.ledger_accounts (counterparty_space_id);
-- Una cuenta de sistema por espacio y clave; las claves HOUSEHOLD_* admiten una por hogar contraparte.
CREATE UNIQUE INDEX ledger_accounts_space_id_system_key_key
    ON amuniva.ledger_accounts (space_id, system_key, counterparty_space_id) NULLS NOT DISTINCT
    WHERE system_key IS NOT NULL;

CREATE TABLE amuniva.ledger_account_balances (
    ledger_account_id bigint CONSTRAINT ledger_account_balances_pkey PRIMARY KEY,
    space_id uuid NOT NULL,
    currency_code char(3) NOT NULL,
    debit_total_minor bigint NOT NULL DEFAULT 0,
    credit_total_minor bigint NOT NULL DEFAULT 0,
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ledger_account_balances_totals_check CHECK (debit_total_minor >= 0 AND credit_total_minor >= 0),
    CONSTRAINT ledger_account_balances_ledger_account_fkey FOREIGN KEY (ledger_account_id, space_id, currency_code)
        REFERENCES amuniva.ledger_accounts (id, space_id, currency_code) ON DELETE RESTRICT
);

CREATE TABLE amuniva.financial_accounts (
    id uuid DEFAULT uuidv7() CONSTRAINT financial_accounts_pkey PRIMARY KEY,
    space_id uuid NOT NULL,
    currency_code char(3) NOT NULL,
    ledger_account_id bigint NOT NULL CONSTRAINT financial_accounts_ledger_account_id_key UNIQUE,
    ledger_class text NOT NULL,
    name text NOT NULL,
    kind text NOT NULL,
    status text NOT NULL DEFAULT 'ACTIVE',
    include_in_overview boolean NOT NULL DEFAULT true,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT financial_accounts_name_check CHECK (char_length(name) BETWEEN 1 AND 80 AND btrim(name) <> ''),
    CONSTRAINT financial_accounts_status_check CHECK (status IN ('ACTIVE', 'ARCHIVED')),
    CONSTRAINT financial_accounts_kind_ledger_class_check CHECK (
        (kind IN ('CASH', 'BANK', 'OTHER_ASSET') AND ledger_class = 'ASSET') OR
        (kind IN ('CREDIT_CARD', 'OTHER_LIABILITY') AND ledger_class = 'LIABILITY')
    ),
    CONSTRAINT financial_accounts_ledger_account_fkey FOREIGN KEY (ledger_account_id, space_id, currency_code, ledger_class)
        REFERENCES amuniva.ledger_accounts (id, space_id, currency_code, class) ON DELETE RESTRICT,
    CONSTRAINT financial_accounts_id_kind_key UNIQUE (id, kind)
);

CREATE INDEX financial_accounts_space_id_idx ON amuniva.financial_accounts (space_id);

CREATE TABLE amuniva.credit_card_details (
    financial_account_id uuid CONSTRAINT credit_card_details_pkey PRIMARY KEY,
    account_kind text NOT NULL DEFAULT 'CREDIT_CARD',
    credit_limit_minor bigint,
    statement_day smallint,
    due_day smallint,
    CONSTRAINT credit_card_details_account_kind_check CHECK (account_kind = 'CREDIT_CARD'),
    CONSTRAINT credit_card_details_credit_limit_minor_check CHECK (credit_limit_minor BETWEEN 0 AND 100000000000000),
    CONSTRAINT credit_card_details_statement_day_check CHECK (statement_day BETWEEN 1 AND 28),
    CONSTRAINT credit_card_details_due_day_check CHECK (due_day BETWEEN 1 AND 28),
    CONSTRAINT credit_card_details_financial_account_fkey FOREIGN KEY (financial_account_id, account_kind)
        REFERENCES amuniva.financial_accounts (id, kind) ON DELETE RESTRICT
);

CREATE TABLE amuniva.journal_entries (
    id bigint GENERATED ALWAYS AS IDENTITY CONSTRAINT journal_entries_pkey PRIMARY KEY,
    public_id uuid NOT NULL DEFAULT uuidv7() CONSTRAINT journal_entries_public_id_key UNIQUE,
    space_id uuid NOT NULL,
    space_kind text NOT NULL DEFAULT 'PERSONAL',
    currency_code char(3) NOT NULL,
    kind text NOT NULL,
    effective_date date NOT NULL,
    reversal_of_id bigint,
    created_by_user_id uuid NOT NULL
        CONSTRAINT journal_entries_created_by_user_id_fkey REFERENCES amuniva.users (id) ON DELETE RESTRICT,
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT journal_entries_space_kind_check CHECK (space_kind = 'PERSONAL'),
    CONSTRAINT journal_entries_kind_check CHECK (kind IN ('OPENING', 'INCOME', 'EXPENSE', 'TRANSFER', 'CARD_PAYMENT', 'REVERSAL', 'ADJUSTMENT')),
    CONSTRAINT journal_entries_reversal_of_id_check CHECK (
        (kind = 'REVERSAL') = (reversal_of_id IS NOT NULL) AND reversal_of_id IS DISTINCT FROM id
    ),
    CONSTRAINT journal_entries_space_fkey FOREIGN KEY (space_id, space_kind, currency_code)
        REFERENCES amuniva.spaces (id, kind, currency_code) ON DELETE RESTRICT,
    -- El asiento de un espacio personal se atribuye siempre a su titular.
    CONSTRAINT journal_entries_space_owner_fkey FOREIGN KEY (space_id, created_by_user_id)
        REFERENCES amuniva.spaces (id, personal_owner_user_id) ON DELETE RESTRICT,
    CONSTRAINT journal_entries_reversal_of_fkey FOREIGN KEY (reversal_of_id, space_id, currency_code)
        REFERENCES amuniva.journal_entries (id, space_id, currency_code) ON DELETE RESTRICT,
    CONSTRAINT journal_entries_id_space_id_currency_code_key UNIQUE (id, space_id, currency_code)
);

CREATE INDEX journal_entries_space_id_effective_date_idx ON amuniva.journal_entries (space_id, effective_date DESC, id DESC);
CREATE INDEX journal_entries_created_by_user_id_idx ON amuniva.journal_entries (created_by_user_id);
CREATE INDEX journal_entries_space_id_created_by_user_id_idx ON amuniva.journal_entries (space_id, created_by_user_id);
CREATE UNIQUE INDEX journal_entries_reversal_of_id_key ON amuniva.journal_entries (reversal_of_id)
    WHERE reversal_of_id IS NOT NULL;

CREATE TABLE amuniva.journal_postings (
    id bigint GENERATED ALWAYS AS IDENTITY CONSTRAINT journal_postings_pkey PRIMARY KEY,
    journal_entry_id bigint NOT NULL,
    ledger_account_id bigint NOT NULL,
    space_id uuid NOT NULL,
    currency_code char(3) NOT NULL,
    debit_minor bigint NOT NULL DEFAULT 0,
    credit_minor bigint NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT journal_postings_amount_check CHECK (
        (debit_minor BETWEEN 1 AND 100000000000000 AND credit_minor = 0) OR
        (credit_minor BETWEEN 1 AND 100000000000000 AND debit_minor = 0)
    ),
    CONSTRAINT journal_postings_journal_entry_fkey FOREIGN KEY (journal_entry_id, space_id, currency_code)
        REFERENCES amuniva.journal_entries (id, space_id, currency_code) ON DELETE RESTRICT,
    CONSTRAINT journal_postings_ledger_account_fkey FOREIGN KEY (ledger_account_id, space_id, currency_code)
        REFERENCES amuniva.ledger_accounts (id, space_id, currency_code) ON DELETE RESTRICT
);

CREATE INDEX journal_postings_journal_entry_id_idx ON amuniva.journal_postings (journal_entry_id);
CREATE INDEX journal_postings_ledger_account_id_idx ON amuniva.journal_postings (ledger_account_id, id);

-- +goose StatementBegin
CREATE FUNCTION amuniva.initialize_ledger_account_balance() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    INSERT INTO amuniva.ledger_account_balances (ledger_account_id, space_id, currency_code)
    VALUES (NEW.id, NEW.space_id, NEW.currency_code);
    RETURN NEW;
END;
$$;
-- +goose StatementEnd

REVOKE EXECUTE ON FUNCTION amuniva.initialize_ledger_account_balance() FROM PUBLIC;

CREATE TRIGGER ledger_accounts_initialize_balance AFTER INSERT ON amuniva.ledger_accounts
    FOR EACH ROW EXECUTE FUNCTION amuniva.initialize_ledger_account_balance();

CREATE TRIGGER ledger_accounts_prevent_immutable_columns BEFORE UPDATE ON amuniva.ledger_accounts
    FOR EACH ROW EXECUTE FUNCTION amuniva.prevent_immutable_columns(
        'id', 'space_id', 'space_kind', 'currency_code', 'class', 'system_key',
        'counterparty_space_id', 'counterparty_space_kind', 'created_at'
    );
CREATE TRIGGER financial_accounts_prevent_immutable_columns BEFORE UPDATE ON amuniva.financial_accounts
    FOR EACH ROW EXECUTE FUNCTION amuniva.prevent_immutable_columns(
        'id', 'space_id', 'currency_code', 'ledger_account_id', 'ledger_class', 'kind', 'created_at'
    );
CREATE TRIGGER credit_card_details_prevent_immutable_columns BEFORE UPDATE ON amuniva.credit_card_details
    FOR EACH ROW EXECUTE FUNCTION amuniva.prevent_immutable_columns('financial_account_id', 'account_kind');
CREATE TRIGGER journal_entries_prevent_immutable_columns BEFORE UPDATE ON amuniva.journal_entries
    FOR EACH ROW EXECUTE FUNCTION amuniva.prevent_immutable_columns(
        'id', 'public_id', 'space_id', 'space_kind', 'currency_code', 'kind',
        'effective_date', 'reversal_of_id', 'created_by_user_id', 'created_at'
    );
CREATE TRIGGER journal_postings_prevent_immutable_columns BEFORE UPDATE ON amuniva.journal_postings
    FOR EACH ROW EXECUTE FUNCTION amuniva.prevent_immutable_columns(
        'id', 'journal_entry_id', 'ledger_account_id', 'space_id', 'currency_code',
        'debit_minor', 'credit_minor', 'created_at'
    );

GRANT SELECT, INSERT, UPDATE (name, status) ON amuniva.ledger_accounts TO app_runtime;
GRANT SELECT, INSERT, UPDATE (name, status, include_in_overview, updated_at) ON amuniva.financial_accounts TO app_runtime;
GRANT SELECT, INSERT, UPDATE (credit_limit_minor, statement_day, due_day) ON amuniva.credit_card_details TO app_runtime;
GRANT SELECT ON amuniva.ledger_account_balances, amuniva.journal_entries, amuniva.journal_postings TO app_runtime;

-- +goose Down
SET lock_timeout = '5s';

DROP TABLE amuniva.journal_postings;
DROP TABLE amuniva.journal_entries;
DROP TABLE amuniva.credit_card_details;
DROP TABLE amuniva.financial_accounts;
DROP TABLE amuniva.ledger_account_balances;
DROP TABLE amuniva.ledger_accounts;
DROP FUNCTION amuniva.initialize_ledger_account_balance();

DELETE FROM amuniva.currencies WHERE code IN ('GTQ', 'MXN', 'HNL');
