-- AMUNIVA | Esquema relacional inicial (PostgreSQL 18)
-- Versión: diseño técnico v1.0; aplicar en base nueva.
-- Nota: esquema MVP, no incorpora tablas de autenticación propias del proveedor.
-- Debe acompañarse con políticas de autorización, backups, migraciones, pruebas y roles de menor privilegio.
BEGIN;

CREATE SCHEMA IF NOT EXISTS amuniva;
SET search_path TO amuniva, public;

-- 1. Catálogos y usuarios
CREATE TABLE currencies (
  code char(3) PRIMARY KEY,
  name text NOT NULL,
  minor_units smallint NOT NULL CHECK (minor_units BETWEEN 0 AND 4)
);
INSERT INTO currencies (code, name, minor_units) VALUES
 ('USD', 'US Dollar', 2), ('EUR', 'Euro', 2), ('JPY', 'Japanese Yen', 0);

CREATE TABLE users (
  id uuid PRIMARY KEY DEFAULT uuidv7(),
  email text NOT NULL,
  display_name varchar(120),
  preferred_locale varchar(12) NOT NULL DEFAULT 'es',
  status varchar(16) NOT NULL DEFAULT 'ACTIVE' CHECK (status IN ('ACTIVE','SUSPENDED','CLOSED')),
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX users_email_unique_ci ON users (lower(email));

CREATE TABLE spaces (
  id uuid PRIMARY KEY DEFAULT uuidv7(),
  kind varchar(12) NOT NULL CHECK (kind IN ('PERSONAL','HOUSEHOLD')),
  owner_user_id uuid REFERENCES users(id) ON DELETE RESTRICT,
  name varchar(120) NOT NULL,
  currency_code char(3) NOT NULL REFERENCES currencies(code),
  status varchar(16) NOT NULL DEFAULT 'ACTIVE' CHECK (status IN ('ACTIVE','ARCHIVED')),
  created_at timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT space_kind_owner CHECK (
    (kind = 'PERSONAL' AND owner_user_id IS NOT NULL) OR
    (kind = 'HOUSEHOLD' AND owner_user_id IS NULL)
  ),
  UNIQUE (id, currency_code)
);
CREATE UNIQUE INDEX one_personal_space_per_user ON spaces(owner_user_id) WHERE kind = 'PERSONAL';

CREATE TABLE households (
  space_id uuid PRIMARY KEY REFERENCES spaces(id) ON DELETE RESTRICT,
  created_by_user_id uuid NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
  created_at timestamptz NOT NULL DEFAULT now()
);
-- La correspondencia households.space_id -> spaces.kind='HOUSEHOLD' requiere trigger de dominio.

CREATE TABLE space_memberships (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  space_id uuid NOT NULL REFERENCES spaces(id) ON DELETE RESTRICT,
  user_id uuid NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
  role varchar(12) NOT NULL CHECK (role IN ('OWNER','ADMIN','MEMBER')),
  status varchar(12) NOT NULL DEFAULT 'ACTIVE' CHECK (status IN ('INVITED','ACTIVE','LEFT','REMOVED')),
  joined_at timestamptz,
  left_at timestamptz,
  created_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (space_id, user_id),
  UNIQUE (id, space_id, user_id)
);
CREATE INDEX memberships_user_status_idx ON space_memberships(user_id, status);

CREATE TABLE household_invitations (
  id uuid PRIMARY KEY DEFAULT uuidv7(),
  household_space_id uuid NOT NULL REFERENCES households(space_id) ON DELETE RESTRICT,
  invited_email text NOT NULL,
  invited_by_user_id uuid NOT NULL REFERENCES users(id),
  token_hash bytea NOT NULL UNIQUE,
  expires_at timestamptz NOT NULL,
  status varchar(12) NOT NULL DEFAULT 'PENDING' CHECK (status IN ('PENDING','ACCEPTED','REVOKED','EXPIRED')),
  created_at timestamptz NOT NULL DEFAULT now(),
  accepted_at timestamptz
);

-- 2. Cuentas y libro mayor
CREATE TABLE ledger_accounts (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  space_id uuid NOT NULL,
  currency_code char(3) NOT NULL,
  name varchar(120) NOT NULL,
  class varchar(12) NOT NULL CHECK (class IN ('ASSET','LIABILITY','EQUITY','INCOME','EXPENSE')),
  status varchar(12) NOT NULL DEFAULT 'ACTIVE' CHECK (status IN ('ACTIVE','ARCHIVED')),
  created_at timestamptz NOT NULL DEFAULT now(),
  FOREIGN KEY (space_id, currency_code) REFERENCES spaces(id, currency_code) ON DELETE RESTRICT,
  UNIQUE (id, space_id, currency_code),
  UNIQUE (id, space_id)
);
CREATE INDEX ledger_accounts_space_class_idx ON ledger_accounts(space_id, class);

CREATE TABLE financial_accounts (
  id uuid PRIMARY KEY DEFAULT uuidv7(),
  space_id uuid NOT NULL REFERENCES spaces(id) ON DELETE RESTRICT,
  ledger_account_id bigint NOT NULL UNIQUE,
  name varchar(120) NOT NULL,
  kind varchar(16) NOT NULL CHECK (kind IN ('CASH','BANK','CREDIT_CARD','OTHER_ASSET','OTHER_LIABILITY')),
  status varchar(12) NOT NULL DEFAULT 'ACTIVE' CHECK (status IN ('ACTIVE','ARCHIVED')),
  include_in_overview boolean NOT NULL DEFAULT true,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  FOREIGN KEY (ledger_account_id, space_id) REFERENCES ledger_accounts(id, space_id) ON DELETE RESTRICT,
  UNIQUE (id, space_id)
);
CREATE INDEX financial_accounts_space_status_idx ON financial_accounts(space_id, status);

CREATE TABLE credit_card_details (
  financial_account_id uuid PRIMARY KEY REFERENCES financial_accounts(id) ON DELETE RESTRICT,
  credit_limit_minor bigint CHECK (credit_limit_minor IS NULL OR credit_limit_minor >= 0),
  statement_day smallint CHECK (statement_day BETWEEN 1 AND 28),
  due_day smallint CHECK (due_day BETWEEN 1 AND 28)
);

CREATE TABLE transaction_categories (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  space_id uuid NOT NULL REFERENCES spaces(id) ON DELETE RESTRICT,
  name varchar(80) NOT NULL,
  kind varchar(8) NOT NULL CHECK (kind IN ('INCOME','EXPENSE')),
  parent_id bigint,
  active boolean NOT NULL DEFAULT true,
  UNIQUE(id,space_id),
  UNIQUE(space_id, kind, name),
  FOREIGN KEY (parent_id, space_id) REFERENCES transaction_categories(id, space_id) ON DELETE RESTRICT
);

CREATE TABLE journal_entries (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  public_id uuid NOT NULL DEFAULT uuidv7() UNIQUE,
  space_id uuid NOT NULL,
  currency_code char(3) NOT NULL,
  kind varchar(24) NOT NULL CHECK (kind IN ('OPENING','INCOME','EXPENSE','TRANSFER','CARD_PAYMENT','REVERSAL','ADJUSTMENT')),
  effective_date date NOT NULL,
  reversal_of_id bigint REFERENCES journal_entries(id) ON DELETE RESTRICT,
  created_by_user_id uuid NOT NULL REFERENCES users(id),
  created_at timestamptz NOT NULL DEFAULT now(),
  FOREIGN KEY (space_id, currency_code) REFERENCES spaces(id, currency_code) ON DELETE RESTRICT,
  UNIQUE(id,space_id),
  UNIQUE(id,space_id,currency_code),
  CHECK (reversal_of_id IS NULL OR kind = 'REVERSAL'),
  CHECK (kind <> 'REVERSAL' OR reversal_of_id IS NOT NULL),
  CHECK (reversal_of_id IS NULL OR reversal_of_id <> id)
);
CREATE UNIQUE INDEX journal_one_reversal_per_entry_idx ON journal_entries(reversal_of_id) WHERE reversal_of_id IS NOT NULL;
CREATE INDEX journal_space_date_idx ON journal_entries(space_id, effective_date DESC, id DESC);

CREATE TABLE journal_postings (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  journal_entry_id bigint NOT NULL,
  ledger_account_id bigint NOT NULL,
  space_id uuid NOT NULL,
  currency_code char(3) NOT NULL,
  debit_minor bigint NOT NULL DEFAULT 0,
  credit_minor bigint NOT NULL DEFAULT 0,
  created_at timestamptz NOT NULL DEFAULT now(),
  CHECK ((debit_minor > 0 AND credit_minor = 0) OR (credit_minor > 0 AND debit_minor = 0)),
  FOREIGN KEY (journal_entry_id,space_id,currency_code) REFERENCES journal_entries(id,space_id,currency_code) ON DELETE RESTRICT,
  FOREIGN KEY (ledger_account_id,space_id,currency_code) REFERENCES ledger_accounts(id,space_id,currency_code) ON DELETE RESTRICT
);
CREATE INDEX postings_journal_idx ON journal_postings(journal_entry_id);
CREATE INDEX postings_account_idx ON journal_postings(ledger_account_id,id);

-- 3. Transacciones visibles y referencias de cuenta
CREATE TABLE financial_transactions (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  public_id uuid NOT NULL DEFAULT uuidv7() UNIQUE,
  space_id uuid NOT NULL REFERENCES spaces(id) ON DELETE RESTRICT,
  journal_entry_id bigint NOT NULL UNIQUE,
  kind varchar(16) NOT NULL CHECK (kind IN ('INCOME','EXPENSE','TRANSFER','CARD_PAYMENT','OPENING','ADJUSTMENT')),
  primary_account_id uuid NOT NULL,
  other_account_id uuid,
  category_id bigint,
  description varchar(500),
  created_at timestamptz NOT NULL DEFAULT now(),
  FOREIGN KEY (journal_entry_id, space_id) REFERENCES journal_entries(id,space_id),
  FOREIGN KEY (primary_account_id,space_id) REFERENCES financial_accounts(id,space_id),
  FOREIGN KEY (other_account_id,space_id) REFERENCES financial_accounts(id,space_id),
  FOREIGN KEY (category_id,space_id) REFERENCES transaction_categories(id,space_id),
  UNIQUE(id,space_id),
  CHECK (other_account_id IS NULL OR other_account_id <> primary_account_id),
  CHECK ((kind IN ('TRANSFER','CARD_PAYMENT') AND other_account_id IS NOT NULL)
    OR (kind NOT IN ('TRANSFER','CARD_PAYMENT') AND other_account_id IS NULL))
);
CREATE INDEX transactions_space_id_idx ON financial_transactions(space_id,id DESC);

-- 4. Gastos compartidos (los movimientos pagados permanecen privados)
CREATE TABLE shared_expenses (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  public_id uuid NOT NULL DEFAULT uuidv7() UNIQUE,
  household_space_id uuid NOT NULL REFERENCES households(space_id) ON DELETE RESTRICT,
  created_by_user_id uuid NOT NULL REFERENCES users(id),
  title varchar(180) NOT NULL,
  total_minor bigint NOT NULL CHECK(total_minor > 0),
  effective_date date NOT NULL,
  settlement_policy varchar(24) NOT NULL CHECK(settlement_policy IN ('TRACK_REIMBURSEMENT','NO_REIMBURSEMENT')),
  status varchar(12) NOT NULL DEFAULT 'DRAFT' CHECK(status IN ('DRAFT','CONFIRMED','VOIDED')),
  created_at timestamptz NOT NULL DEFAULT now(),
  confirmed_at timestamptz,
  UNIQUE(id,household_space_id)
);
CREATE INDEX shared_expenses_household_date_idx ON shared_expenses(household_space_id,effective_date DESC,id DESC);

CREATE TABLE shared_expense_allocations (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  shared_expense_id bigint NOT NULL,
  household_space_id uuid NOT NULL,
  participant_user_id uuid NOT NULL,
  amount_minor bigint NOT NULL CHECK(amount_minor >= 0),
  FOREIGN KEY (shared_expense_id,household_space_id) REFERENCES shared_expenses(id,household_space_id),
  FOREIGN KEY (household_space_id,participant_user_id) REFERENCES space_memberships(space_id,user_id),
  UNIQUE(shared_expense_id,participant_user_id)
);

CREATE TABLE shared_expense_payments (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  shared_expense_id bigint NOT NULL,
  household_space_id uuid NOT NULL,
  payer_user_id uuid NOT NULL,
  amount_minor bigint NOT NULL CHECK(amount_minor > 0),
  source_kind varchar(12) NOT NULL CHECK(source_kind IN ('EXTERNAL','ACCOUNT')),
  source_space_id uuid,
  source_transaction_id bigint,
  FOREIGN KEY(shared_expense_id,household_space_id) REFERENCES shared_expenses(id,household_space_id),
  FOREIGN KEY(household_space_id,payer_user_id) REFERENCES space_memberships(space_id,user_id),
  FOREIGN KEY(source_transaction_id,source_space_id) REFERENCES financial_transactions(id,space_id),
  CHECK ((source_kind='EXTERNAL' AND source_space_id IS NULL AND source_transaction_id IS NULL)
      OR (source_kind='ACCOUNT' AND source_space_id IS NOT NULL AND source_transaction_id IS NOT NULL)),
  UNIQUE (source_transaction_id)
);
CREATE INDEX shared_allocations_participant_idx ON shared_expense_allocations(participant_user_id);
CREATE INDEX shared_payments_payer_idx ON shared_expense_payments(payer_user_id);

CREATE TABLE settlements (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  public_id uuid NOT NULL DEFAULT uuidv7() UNIQUE,
  household_space_id uuid NOT NULL REFERENCES households(space_id),
  from_user_id uuid NOT NULL,
  to_user_id uuid NOT NULL,
  amount_minor bigint NOT NULL CHECK (amount_minor > 0),
  status varchar(16) NOT NULL DEFAULT 'PENDING' CHECK(status IN ('PENDING','PARTIAL','SETTLED','CANCELLED','DISPUTED')),
  created_at timestamptz NOT NULL DEFAULT now(),
  FOREIGN KEY(household_space_id,from_user_id) REFERENCES space_memberships(space_id,user_id),
  FOREIGN KEY(household_space_id,to_user_id) REFERENCES space_memberships(space_id,user_id),
  CHECK(from_user_id <> to_user_id),
  UNIQUE(id,household_space_id)
);

CREATE TABLE settlement_expenses (
  settlement_id bigint NOT NULL REFERENCES settlements(id),
  shared_expense_id bigint NOT NULL REFERENCES shared_expenses(id),
  allocated_minor bigint NOT NULL CHECK (allocated_minor > 0),
  PRIMARY KEY(settlement_id,shared_expense_id)
);
-- settlement_expenses debe verificar misma pertenencia al hogar mediante trigger/servicio.

CREATE TABLE settlement_payments (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  settlement_id bigint NOT NULL REFERENCES settlements(id),
  amount_minor bigint NOT NULL CHECK(amount_minor > 0),
  status varchar(12) NOT NULL DEFAULT 'REPORTED' CHECK(status IN ('REPORTED','CONFIRMED','REJECTED')),
  paid_at timestamptz,
  confirmed_at timestamptz,
  reported_by_user_id uuid NOT NULL REFERENCES users(id),
  confirmed_by_user_id uuid REFERENCES users(id)
);
CREATE INDEX settlements_household_idx ON settlements(household_space_id,id DESC);
CREATE INDEX settlement_payments_settlement_idx ON settlement_payments(settlement_id);

-- 5. Planificación: metas, presupuestos, obligaciones
CREATE TABLE budgets (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  public_id uuid NOT NULL DEFAULT uuidv7() UNIQUE,
  space_id uuid NOT NULL REFERENCES spaces(id),
  name varchar(120) NOT NULL,
  period_start date NOT NULL,
  period_end date NOT NULL,
  CHECK(period_end >= period_start),
  UNIQUE(id,space_id)
);
CREATE TABLE budget_allocations (
  budget_id bigint NOT NULL,
  space_id uuid NOT NULL,
  category_id bigint NOT NULL,
  planned_minor bigint NOT NULL CHECK(planned_minor >= 0),
  PRIMARY KEY(budget_id,category_id),
  FOREIGN KEY(budget_id,space_id) REFERENCES budgets(id,space_id),
  FOREIGN KEY(category_id,space_id) REFERENCES transaction_categories(id,space_id)
);

CREATE TABLE recurring_obligations (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  public_id uuid NOT NULL DEFAULT uuidv7() UNIQUE,
  space_id uuid NOT NULL REFERENCES spaces(id),
  title varchar(180) NOT NULL,
  expected_minor bigint NOT NULL CHECK(expected_minor >= 0),
  frequency varchar(12) NOT NULL CHECK(frequency IN ('WEEKLY','MONTHLY','YEARLY')),
  start_date date NOT NULL,
  status varchar(12) NOT NULL DEFAULT 'ACTIVE' CHECK(status IN ('ACTIVE','PAUSED','ARCHIVED')),
  UNIQUE(id,space_id)
);
CREATE TABLE obligation_occurrences (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  obligation_id bigint NOT NULL REFERENCES recurring_obligations(id),
  due_date date NOT NULL,
  expected_minor bigint NOT NULL CHECK(expected_minor >= 0),
  status varchar(12) NOT NULL DEFAULT 'UPCOMING' CHECK(status IN ('UPCOMING','PAID','SKIPPED')),
  payment_transaction_id bigint UNIQUE REFERENCES financial_transactions(id),
  UNIQUE(obligation_id,due_date)
);
-- Coincidencia de espacio de payment_transaction_id y obligación: trigger/servicio.

CREATE TABLE financial_goals (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  public_id uuid NOT NULL DEFAULT uuidv7() UNIQUE,
  space_id uuid NOT NULL REFERENCES spaces(id),
  name varchar(140) NOT NULL,
  target_minor bigint NOT NULL CHECK(target_minor > 0),
  target_date date,
  status varchar(12) NOT NULL DEFAULT 'ACTIVE' CHECK(status IN ('ACTIVE','COMPLETED','ARCHIVED')),
  UNIQUE(id,space_id)
);
CREATE TABLE goal_contributions (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  goal_id bigint NOT NULL REFERENCES financial_goals(id),
  contributed_by_user_id uuid NOT NULL REFERENCES users(id),
  amount_minor bigint NOT NULL CHECK(amount_minor > 0),
  contributed_on date NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now()
);

-- 6. Monetización y administración
CREATE TABLE plans (
  id smallint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  code varchar(20) NOT NULL UNIQUE,
  name varchar(80) NOT NULL,
  active boolean NOT NULL DEFAULT true
);
CREATE TABLE plan_entitlements (
  plan_id smallint NOT NULL REFERENCES plans(id),
  capability varchar(60) NOT NULL,
  limit_value integer CHECK(limit_value IS NULL OR limit_value >= 0),
  PRIMARY KEY(plan_id,capability)
);
CREATE TABLE billing_customers (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  user_id uuid NOT NULL UNIQUE REFERENCES users(id),
  provider varchar(24) NOT NULL,
  provider_customer_id text NOT NULL,
  UNIQUE(provider,provider_customer_id)
);
CREATE TABLE subscriptions (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  public_id uuid NOT NULL DEFAULT uuidv7() UNIQUE,
  beneficiary_space_id uuid NOT NULL REFERENCES spaces(id),
  billing_customer_id bigint NOT NULL REFERENCES billing_customers(id),
  plan_id smallint NOT NULL REFERENCES plans(id),
  provider_subscription_id text UNIQUE,
  status varchar(16) NOT NULL CHECK(status IN ('TRIALING','ACTIVE','PAST_DUE','CANCELLED','EXPIRED')),
  current_period_start timestamptz,
  current_period_end timestamptz,
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX subscriptions_beneficiary_idx ON subscriptions(beneficiary_space_id,status);

CREATE TABLE platform_admins (
  user_id uuid PRIMARY KEY REFERENCES users(id),
  role varchar(24) NOT NULL CHECK(role IN ('OWNER','ADMIN','SUPPORT','BILLING','VIEWER')),
  active boolean NOT NULL DEFAULT true,
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE platform_audit_events (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  actor_user_id uuid NOT NULL REFERENCES users(id),
  action varchar(100) NOT NULL,
  subject_type varchar(60) NOT NULL,
  subject_ref text NOT NULL,
  occurred_at timestamptz NOT NULL DEFAULT now()
);

-- 7. Control transaccional y publicación de eventos
CREATE TABLE idempotency_records (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  actor_user_id uuid NOT NULL REFERENCES users(id),
  operation varchar(80) NOT NULL,
  idempotency_key varchar(180) NOT NULL,
  request_hash bytea NOT NULL,
  status varchar(16) NOT NULL CHECK(status IN ('IN_PROGRESS','SUCCEEDED','FAILED')),
  response_code smallint,
  response_body jsonb,
  created_at timestamptz NOT NULL DEFAULT now(),
  expires_at timestamptz,
  UNIQUE(actor_user_id,operation,idempotency_key)
);
CREATE TABLE outbox_events (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  event_type varchar(100) NOT NULL,
  aggregate_type varchar(60) NOT NULL,
  aggregate_ref text NOT NULL,
  payload jsonb NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  processed_at timestamptz,
  attempts integer NOT NULL DEFAULT 0 CHECK(attempts >= 0)
);
CREATE INDEX outbox_pending_idx ON outbox_events(id) WHERE processed_at IS NULL;

-- 8. Triggers de integridad del libro mayor
-- Un asiento debe tener >=2 partidas y suma débitos = suma créditos.
-- Disparadores diferidos permiten crear encabezado y partidas en una sola transacción.
CREATE FUNCTION assert_journal_balanced() RETURNS trigger
LANGUAGE plpgsql SET search_path = amuniva, pg_temp AS $$
DECLARE
  target_id bigint;
  count_postings bigint;
  debit_total numeric;
  credit_total numeric;
BEGIN
  IF TG_TABLE_NAME = 'journal_entries' THEN
    target_id := NEW.id;
  ELSE
    target_id := NEW.journal_entry_id;
  END IF;
  SELECT count(*), coalesce(sum(debit_minor),0), coalesce(sum(credit_minor),0)
    INTO count_postings, debit_total, credit_total
    FROM journal_postings WHERE journal_entry_id = target_id;
  IF count_postings < 2 OR debit_total <> credit_total THEN
    RAISE EXCEPTION 'Unbalanced journal entry % (postings %, debit %, credit %)',
      target_id, count_postings, debit_total, credit_total USING ERRCODE = '23514';
  END IF;
  RETURN NULL;
END $$;

CREATE CONSTRAINT TRIGGER check_journal_after_entry
  AFTER INSERT ON journal_entries DEFERRABLE INITIALLY DEFERRED
  FOR EACH ROW EXECUTE FUNCTION assert_journal_balanced();
CREATE CONSTRAINT TRIGGER check_journal_after_posting
  AFTER INSERT ON journal_postings DEFERRABLE INITIALLY DEFERRED
  FOR EACH ROW EXECUTE FUNCTION assert_journal_balanced();

-- La aplicación operará usando un rol sin UPDATE/DELETE sobre journal_entries/postings.
-- El siguiente trigger añade defensa adicional a nivel de BD.
CREATE FUNCTION reject_journal_mutation() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  RAISE EXCEPTION 'Posted journal is immutable' USING ERRCODE='55000';
END $$;
CREATE TRIGGER journal_entries_immutable
  BEFORE UPDATE OR DELETE ON journal_entries
  FOR EACH ROW EXECUTE FUNCTION reject_journal_mutation();
CREATE TRIGGER journal_postings_immutable
  BEFORE UPDATE OR DELETE ON journal_postings
  FOR EACH ROW EXECUTE FUNCTION reject_journal_mutation();

COMMIT;
