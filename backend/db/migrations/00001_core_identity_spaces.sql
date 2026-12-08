-- Down elimina el esquema de DB-03 y sus datos. Úsalo solo en desarrollo y CI.
-- En producción, corrige con una migración nueva y ensaya la restauración de respaldo
-- en un entorno aislado antes de recuperar datos.
-- +goose Up
SET lock_timeout = '5s';

CREATE TABLE amuniva.currencies (
    code char(3) CONSTRAINT currencies_pkey PRIMARY KEY,
    minor_units smallint NOT NULL,
    name text NOT NULL,
    CONSTRAINT currencies_code_check CHECK (code ~ '^[A-Z]{3}$'),
    CONSTRAINT currencies_minor_units_check CHECK (minor_units BETWEEN 0 AND 4)
);

INSERT INTO amuniva.currencies (code, minor_units, name)
VALUES ('USD', 2, 'US Dollar');

CREATE TABLE amuniva.users (
    id uuid DEFAULT uuidv7() CONSTRAINT users_pkey PRIMARY KEY,
    email text NOT NULL CONSTRAINT users_email_key UNIQUE,
    email_verified_at timestamptz,
    preferred_locale text NOT NULL DEFAULT 'es',
    time_zone text NOT NULL DEFAULT 'America/El_Salvador',
    status text NOT NULL DEFAULT 'ACTIVE',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT users_email_check CHECK (
        email = lower(btrim(email)) AND char_length(email) <= 254 AND strpos(email, '@') > 0
    ),
    CONSTRAINT users_preferred_locale_check CHECK (preferred_locale IN ('es', 'en')),
    CONSTRAINT users_status_check CHECK (status IN ('ACTIVE', 'SUSPENDED', 'CLOSED'))
);

CREATE TABLE amuniva.user_credentials (
    user_id uuid CONSTRAINT user_credentials_pkey PRIMARY KEY
        CONSTRAINT user_credentials_user_id_fkey REFERENCES amuniva.users (id) ON DELETE RESTRICT,
    password_hash text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT user_credentials_password_hash_check CHECK (password_hash LIKE '$argon2id$%')
);

CREATE TABLE amuniva.user_sessions (
    id bigint GENERATED ALWAYS AS IDENTITY CONSTRAINT user_sessions_pkey PRIMARY KEY,
    user_id uuid NOT NULL CONSTRAINT user_sessions_user_id_fkey REFERENCES amuniva.users (id) ON DELETE CASCADE,
    token_hash bytea NOT NULL CONSTRAINT user_sessions_token_hash_key UNIQUE,
    kind text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    last_seen_at timestamptz NOT NULL DEFAULT now(),
    idle_expires_at timestamptz NOT NULL,
    absolute_expires_at timestamptz NOT NULL,
    mfa_verified_at timestamptz,
    revoked_at timestamptz,
    CONSTRAINT user_sessions_token_hash_check CHECK (octet_length(token_hash) = 32),
    CONSTRAINT user_sessions_kind_check CHECK (kind IN ('USER', 'CONSOLE')),
    CONSTRAINT user_sessions_expires_at_check CHECK (idle_expires_at <= absolute_expires_at)
);

CREATE INDEX user_sessions_user_id_idx ON amuniva.user_sessions (user_id);
CREATE INDEX user_sessions_active_user_id_idx ON amuniva.user_sessions (user_id) WHERE revoked_at IS NULL;

CREATE TABLE amuniva.user_tokens (
    id bigint GENERATED ALWAYS AS IDENTITY CONSTRAINT user_tokens_pkey PRIMARY KEY,
    user_id uuid NOT NULL CONSTRAINT user_tokens_user_id_fkey REFERENCES amuniva.users (id) ON DELETE CASCADE,
    purpose text NOT NULL,
    token_hash bytea NOT NULL CONSTRAINT user_tokens_token_hash_key UNIQUE,
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL,
    consumed_at timestamptz,
    CONSTRAINT user_tokens_purpose_check CHECK (purpose IN ('EMAIL_VERIFY', 'PASSWORD_RESET')),
    CONSTRAINT user_tokens_token_hash_check CHECK (octet_length(token_hash) = 32),
    CONSTRAINT user_tokens_expires_at_check CHECK (expires_at > created_at)
);

CREATE INDEX user_tokens_user_id_idx ON amuniva.user_tokens (user_id);

CREATE TABLE amuniva.mfa_totp_factors (
    id bigint GENERATED ALWAYS AS IDENTITY CONSTRAINT mfa_totp_factors_pkey PRIMARY KEY,
    user_id uuid NOT NULL CONSTRAINT mfa_totp_factors_user_id_fkey REFERENCES amuniva.users (id) ON DELETE RESTRICT,
    secret_ciphertext bytea NOT NULL,
    key_id text NOT NULL,
    confirmed_at timestamptz,
    last_used_step bigint,
    disabled_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX mfa_totp_factors_user_id_idx ON amuniva.mfa_totp_factors (user_id);
CREATE UNIQUE INDEX mfa_totp_factors_active_user_id_key ON amuniva.mfa_totp_factors (user_id) WHERE disabled_at IS NULL;

CREATE TABLE amuniva.mfa_recovery_codes (
    id bigint GENERATED ALWAYS AS IDENTITY CONSTRAINT mfa_recovery_codes_pkey PRIMARY KEY,
    user_id uuid NOT NULL CONSTRAINT mfa_recovery_codes_user_id_fkey REFERENCES amuniva.users (id) ON DELETE RESTRICT,
    code_hash bytea NOT NULL CONSTRAINT mfa_recovery_codes_code_hash_key UNIQUE,
    created_at timestamptz NOT NULL DEFAULT now(),
    used_at timestamptz,
    CONSTRAINT mfa_recovery_codes_code_hash_check CHECK (octet_length(code_hash) = 32)
);

CREATE INDEX mfa_recovery_codes_user_id_idx ON amuniva.mfa_recovery_codes (user_id);

CREATE TABLE amuniva.auth_events (
    id bigint GENERATED ALWAYS AS IDENTITY CONSTRAINT auth_events_pkey PRIMARY KEY,
    user_id uuid CONSTRAINT auth_events_user_id_fkey REFERENCES amuniva.users (id) ON DELETE RESTRICT,
    event_type text NOT NULL,
    occurred_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT auth_events_event_type_check CHECK (event_type IN (
        'LOGIN_SUCCEEDED', 'LOGIN_FAILED', 'LOGOUT', 'PASSWORD_CHANGED', 'SESSION_REVOKED',
        'MFA_ENABLED', 'MFA_DISABLED', 'MFA_FAILED', 'EMAIL_VERIFIED', 'PASSWORD_RESET_REQUESTED',
        'PASSWORD_RESET_COMPLETED'
    ))
);

CREATE INDEX auth_events_user_id_idx ON amuniva.auth_events (user_id);

CREATE TABLE amuniva.spaces (
    id uuid DEFAULT uuidv7() CONSTRAINT spaces_pkey PRIMARY KEY,
    kind text NOT NULL,
    currency_code char(3) NOT NULL CONSTRAINT spaces_currency_code_fkey REFERENCES amuniva.currencies (code) ON DELETE RESTRICT,
    name text NOT NULL,
    personal_owner_user_id uuid
        CONSTRAINT spaces_personal_owner_user_id_key UNIQUE
        CONSTRAINT spaces_personal_owner_user_id_fkey REFERENCES amuniva.users (id) ON DELETE RESTRICT,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT spaces_kind_check CHECK (kind IN ('PERSONAL', 'HOUSEHOLD')),
    CONSTRAINT spaces_name_check CHECK (char_length(name) BETWEEN 1 AND 80 AND btrim(name) <> ''),
    CONSTRAINT spaces_personal_owner_user_id_check CHECK ((kind = 'PERSONAL') = (personal_owner_user_id IS NOT NULL)),
    CONSTRAINT spaces_id_kind_key UNIQUE (id, kind),
    CONSTRAINT spaces_id_kind_currency_code_key UNIQUE (id, kind, currency_code),
    CONSTRAINT spaces_id_personal_owner_user_id_key UNIQUE (id, personal_owner_user_id)
);

CREATE INDEX spaces_currency_code_idx ON amuniva.spaces (currency_code);

CREATE TABLE amuniva.households (
    space_id uuid CONSTRAINT households_pkey PRIMARY KEY,
    space_kind text NOT NULL DEFAULT 'HOUSEHOLD',
    created_by_user_id uuid NOT NULL
        CONSTRAINT households_created_by_user_id_fkey REFERENCES amuniva.users (id) ON DELETE RESTRICT,
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT households_space_kind_check CHECK (space_kind = 'HOUSEHOLD'),
    CONSTRAINT households_space_id_space_kind_fkey FOREIGN KEY (space_id, space_kind)
        REFERENCES amuniva.spaces (id, kind) ON DELETE RESTRICT
);

CREATE INDEX households_created_by_user_id_idx ON amuniva.households (created_by_user_id);

CREATE TABLE amuniva.space_memberships (
    id bigint GENERATED ALWAYS AS IDENTITY CONSTRAINT space_memberships_pkey PRIMARY KEY,
    space_id uuid NOT NULL,
    space_kind text NOT NULL,
    user_id uuid NOT NULL CONSTRAINT space_memberships_user_id_fkey REFERENCES amuniva.users (id) ON DELETE RESTRICT,
    role text NOT NULL,
    status text NOT NULL DEFAULT 'ACTIVE',
    joined_at timestamptz NOT NULL DEFAULT now(),
    left_at timestamptz,
    updated_at timestamptz NOT NULL DEFAULT now(),
    personal_member_user_id uuid GENERATED ALWAYS AS (
        CASE WHEN space_kind = 'PERSONAL' THEN user_id END
    ) STORED,
    CONSTRAINT space_memberships_space_id_user_id_key UNIQUE (space_id, user_id),
    CONSTRAINT space_memberships_id_space_id_user_id_key UNIQUE (id, space_id, user_id),
    CONSTRAINT space_memberships_space_id_space_kind_fkey FOREIGN KEY (space_id, space_kind)
        REFERENCES amuniva.spaces (id, kind) ON DELETE RESTRICT,
    -- La FK se aplica a membresías personales; en un hogar la columna generada es NULL.
    CONSTRAINT space_memberships_personal_owner_fkey FOREIGN KEY (space_id, personal_member_user_id)
        REFERENCES amuniva.spaces (id, personal_owner_user_id) ON DELETE RESTRICT,
    CONSTRAINT space_memberships_role_check CHECK (
        (space_kind = 'PERSONAL' AND role = 'OWNER') OR
        (space_kind = 'HOUSEHOLD' AND role IN ('ADMIN', 'MEMBER'))
    ),
    CONSTRAINT space_memberships_status_check CHECK (status IN ('ACTIVE', 'LEFT', 'REMOVED')),
    CONSTRAINT space_memberships_left_at_check CHECK ((status = 'ACTIVE') = (left_at IS NULL))
);

CREATE INDEX space_memberships_user_id_idx ON amuniva.space_memberships (user_id);
CREATE INDEX space_memberships_space_id_space_kind_idx ON amuniva.space_memberships (space_id, space_kind);
CREATE INDEX space_memberships_personal_owner_idx ON amuniva.space_memberships (space_id, personal_member_user_id);
CREATE UNIQUE INDEX space_memberships_personal_space_id_key ON amuniva.space_memberships (space_id)
    WHERE space_kind = 'PERSONAL';

CREATE TABLE amuniva.space_membership_events (
    id bigint GENERATED ALWAYS AS IDENTITY CONSTRAINT space_membership_events_pkey PRIMARY KEY,
    membership_id bigint NOT NULL,
    space_id uuid NOT NULL,
    user_id uuid NOT NULL,
    actor_user_id uuid
        CONSTRAINT space_membership_events_actor_user_id_fkey REFERENCES amuniva.users (id) ON DELETE RESTRICT,
    event_type text NOT NULL,
    occurred_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT space_membership_events_membership_fkey FOREIGN KEY (membership_id, space_id, user_id)
        REFERENCES amuniva.space_memberships (id, space_id, user_id) ON DELETE RESTRICT,
    CONSTRAINT space_membership_events_event_type_check CHECK (
        event_type IN ('JOINED', 'LEFT', 'REMOVED', 'ROLE_CHANGED', 'REJOINED')
    )
);

CREATE INDEX space_membership_events_membership_idx ON amuniva.space_membership_events (membership_id, space_id, user_id);
CREATE INDEX space_membership_events_actor_user_id_idx ON amuniva.space_membership_events (actor_user_id);

CREATE TABLE amuniva.household_invitations (
    id uuid DEFAULT uuidv7() CONSTRAINT household_invitations_pkey PRIMARY KEY,
    household_space_id uuid NOT NULL
        CONSTRAINT household_invitations_household_space_id_fkey REFERENCES amuniva.households (space_id) ON DELETE RESTRICT,
    email text NOT NULL,
    invited_by_user_id uuid NOT NULL
        CONSTRAINT household_invitations_invited_by_user_id_fkey REFERENCES amuniva.users (id) ON DELETE RESTRICT,
    token_hash bytea NOT NULL CONSTRAINT household_invitations_token_hash_key UNIQUE,
    status text NOT NULL DEFAULT 'PENDING',
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL,
    responded_at timestamptz,
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT household_invitations_email_check CHECK (
        email = lower(btrim(email)) AND char_length(email) <= 254 AND strpos(email, '@') > 0
    ),
    CONSTRAINT household_invitations_token_hash_check CHECK (octet_length(token_hash) = 32),
    CONSTRAINT household_invitations_status_check CHECK (
        status IN ('PENDING', 'ACCEPTED', 'DECLINED', 'REVOKED', 'EXPIRED')
    ),
    CONSTRAINT household_invitations_responded_at_check CHECK (
        (status IN ('PENDING', 'EXPIRED')) = (responded_at IS NULL)
    ),
    CONSTRAINT household_invitations_expires_at_check CHECK (expires_at > created_at)
);

CREATE INDEX household_invitations_household_space_id_idx ON amuniva.household_invitations (household_space_id);
CREATE INDEX household_invitations_invited_by_user_id_idx ON amuniva.household_invitations (invited_by_user_id);
CREATE UNIQUE INDEX household_invitations_pending_email_key ON amuniva.household_invitations (household_space_id, email)
    WHERE status = 'PENDING';

-- +goose StatementBegin
CREATE FUNCTION amuniva.prevent_immutable_columns() RETURNS trigger
LANGUAGE plpgsql SECURITY INVOKER SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    old_row jsonb := to_jsonb(OLD);
    new_row jsonb := to_jsonb(NEW);
    column_name text;
BEGIN
    FOREACH column_name IN ARRAY TG_ARGV LOOP
        IF (old_row -> column_name) IS DISTINCT FROM (new_row -> column_name) THEN
            RAISE EXCEPTION 'immutable column %.%', TG_TABLE_NAME, column_name USING ERRCODE = 'AM001';
        END IF;
    END LOOP;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION amuniva.prevent_event_mutation() RETURNS trigger
LANGUAGE plpgsql SECURITY INVOKER SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    RAISE EXCEPTION '% is append-only', TG_TABLE_NAME USING ERRCODE = 'AM002';
END;
$$;
-- +goose StatementEnd

REVOKE EXECUTE ON FUNCTION amuniva.prevent_immutable_columns(), amuniva.prevent_event_mutation() FROM PUBLIC;

-- +goose StatementBegin
CREATE FUNCTION amuniva.prevent_finalized_timestamp_mutation() RETURNS trigger
LANGUAGE plpgsql SECURITY INVOKER SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    RAISE EXCEPTION 'finalized timestamp cannot be changed' USING ERRCODE = 'AM003';
END;
$$;
-- +goose StatementEnd

REVOKE EXECUTE ON FUNCTION amuniva.prevent_finalized_timestamp_mutation() FROM PUBLIC;

CREATE TRIGGER users_prevent_immutable_columns BEFORE UPDATE ON amuniva.users
    FOR EACH ROW EXECUTE FUNCTION amuniva.prevent_immutable_columns('id', 'created_at');
CREATE TRIGGER user_sessions_prevent_immutable_columns BEFORE UPDATE ON amuniva.user_sessions
    FOR EACH ROW EXECUTE FUNCTION amuniva.prevent_immutable_columns(
        'id', 'user_id', 'token_hash', 'kind', 'created_at', 'absolute_expires_at'
    );
CREATE TRIGGER user_tokens_prevent_immutable_columns BEFORE UPDATE ON amuniva.user_tokens
    FOR EACH ROW EXECUTE FUNCTION amuniva.prevent_immutable_columns(
        'id', 'user_id', 'purpose', 'token_hash', 'created_at', 'expires_at'
    );
CREATE TRIGGER spaces_prevent_immutable_columns BEFORE UPDATE ON amuniva.spaces
    FOR EACH ROW EXECUTE FUNCTION amuniva.prevent_immutable_columns(
        'id', 'kind', 'currency_code', 'personal_owner_user_id', 'created_at'
    );
CREATE TRIGGER households_prevent_immutable_columns BEFORE UPDATE ON amuniva.households
    FOR EACH ROW EXECUTE FUNCTION amuniva.prevent_immutable_columns(
        'space_id', 'space_kind', 'created_by_user_id', 'created_at'
    );
CREATE TRIGGER space_memberships_prevent_immutable_columns BEFORE UPDATE ON amuniva.space_memberships
    FOR EACH ROW EXECUTE FUNCTION amuniva.prevent_immutable_columns('id', 'space_id', 'space_kind', 'user_id');
CREATE TRIGGER household_invitations_prevent_immutable_columns BEFORE UPDATE ON amuniva.household_invitations
    FOR EACH ROW EXECUTE FUNCTION amuniva.prevent_immutable_columns(
        'id', 'household_space_id', 'email', 'invited_by_user_id', 'token_hash', 'created_at', 'expires_at'
    );

CREATE TRIGGER user_sessions_prevent_revoked_at_mutation BEFORE UPDATE ON amuniva.user_sessions
    FOR EACH ROW WHEN (OLD.revoked_at IS NOT NULL AND OLD.revoked_at IS DISTINCT FROM NEW.revoked_at)
    EXECUTE FUNCTION amuniva.prevent_finalized_timestamp_mutation();
CREATE TRIGGER user_tokens_prevent_consumed_at_mutation BEFORE UPDATE ON amuniva.user_tokens
    FOR EACH ROW WHEN (OLD.consumed_at IS NOT NULL AND OLD.consumed_at IS DISTINCT FROM NEW.consumed_at)
    EXECUTE FUNCTION amuniva.prevent_finalized_timestamp_mutation();
CREATE TRIGGER mfa_recovery_codes_prevent_used_at_mutation BEFORE UPDATE ON amuniva.mfa_recovery_codes
    FOR EACH ROW WHEN (OLD.used_at IS NOT NULL AND OLD.used_at IS DISTINCT FROM NEW.used_at)
    EXECUTE FUNCTION amuniva.prevent_finalized_timestamp_mutation();

CREATE TRIGGER auth_events_prevent_mutation BEFORE UPDATE OR DELETE ON amuniva.auth_events
    FOR EACH ROW EXECUTE FUNCTION amuniva.prevent_event_mutation();
CREATE TRIGGER space_membership_events_prevent_mutation BEFORE UPDATE OR DELETE ON amuniva.space_membership_events
    FOR EACH ROW EXECUTE FUNCTION amuniva.prevent_event_mutation();

GRANT SELECT ON amuniva.currencies TO app_runtime, app_readonly;
GRANT SELECT, INSERT, UPDATE (email, email_verified_at, preferred_locale, time_zone, status, updated_at)
    ON amuniva.users TO app_runtime;
GRANT SELECT, INSERT, UPDATE (password_hash, updated_at) ON amuniva.user_credentials TO app_runtime;
GRANT SELECT, INSERT, UPDATE (last_seen_at, idle_expires_at, mfa_verified_at, revoked_at), DELETE
    ON amuniva.user_sessions TO app_runtime;
GRANT SELECT, INSERT, UPDATE (consumed_at), DELETE ON amuniva.user_tokens TO app_runtime;
GRANT SELECT, INSERT, UPDATE (confirmed_at, last_used_step, disabled_at) ON amuniva.mfa_totp_factors TO app_runtime;
GRANT SELECT, INSERT, UPDATE (used_at), DELETE ON amuniva.mfa_recovery_codes TO app_runtime;
GRANT SELECT, INSERT ON amuniva.auth_events TO app_runtime;
GRANT SELECT, INSERT, UPDATE (name, updated_at) ON amuniva.spaces TO app_runtime;
GRANT SELECT, INSERT ON amuniva.households TO app_runtime;
GRANT SELECT, INSERT, UPDATE (role, status, left_at, updated_at) ON amuniva.space_memberships TO app_runtime;
GRANT SELECT, INSERT ON amuniva.space_membership_events TO app_runtime;
GRANT SELECT, INSERT, UPDATE (status, responded_at, updated_at)
    ON amuniva.household_invitations TO app_runtime;

GRANT SELECT ON amuniva.spaces, amuniva.households, amuniva.space_memberships, amuniva.space_membership_events
    TO app_readonly;

-- +goose Down
SET lock_timeout = '5s';

DROP TABLE amuniva.household_invitations;
DROP TABLE amuniva.space_membership_events;
DROP TABLE amuniva.space_memberships;
DROP TABLE amuniva.households;
DROP TABLE amuniva.spaces;
DROP TABLE amuniva.auth_events;
DROP TABLE amuniva.mfa_recovery_codes;
DROP TABLE amuniva.mfa_totp_factors;
DROP TABLE amuniva.user_tokens;
DROP TABLE amuniva.user_sessions;
DROP TABLE amuniva.user_credentials;
DROP TABLE amuniva.users;
DROP TABLE amuniva.currencies;

-- Permite revertir la primera versión local de 00001, anterior a esta función.
DROP FUNCTION IF EXISTS amuniva.prevent_finalized_timestamp_mutation();
DROP FUNCTION amuniva.prevent_event_mutation();
DROP FUNCTION amuniva.prevent_immutable_columns();
