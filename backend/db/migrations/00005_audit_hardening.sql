-- Down revierte el endurecimiento posterior a la auditoría DB-10: restaura los
-- nombres automáticos de 00004, la lista AM001 original de space_memberships y
-- elimina los triggers AM001 de credenciales/MFA y los índices de retención.
-- Solo para desarrollo y CI. En producción se corrige con otra migración hacia
-- delante; restaurar desde un respaldo verificado en un entorno aislado solo si
-- hace falta recuperar datos.
-- +goose Up
SET lock_timeout = '5s';

-- H-03: nombres explícitos para las constraints que 00004 dejó a PostgreSQL.
-- Convención: <tabla>_<columnas o concepto>_<tipo>; los nombres de FK siguen el
-- estilo semántico de 00002 (por ejemplo journal_entries_reversal_of_fkey) para
-- no exceder el límite de 63 bytes de PostgreSQL.
ALTER TABLE amuniva.financial_transactions
    RENAME CONSTRAINT financial_transactions_check TO financial_transactions_other_account_id_kind_check;
ALTER TABLE amuniva.financial_transactions
    RENAME CONSTRAINT financial_transactions_check1 TO financial_transactions_other_account_id_distinct_check;
ALTER TABLE amuniva.financial_transactions
    RENAME CONSTRAINT financial_transactions_check2 TO financial_transactions_category_id_kind_check;
ALTER TABLE amuniva.financial_transactions
    RENAME CONSTRAINT financial_transactions_check3 TO financial_transactions_reversal_of_transaction_id_check;
ALTER TABLE amuniva.financial_transactions
    RENAME CONSTRAINT financial_transactions_journal_entry_id_space_id_currency__fkey
    TO financial_transactions_journal_entry_fkey;
ALTER TABLE amuniva.financial_transactions
    RENAME CONSTRAINT financial_transactions_primary_account_id_space_id_currenc_fkey
    TO financial_transactions_primary_account_fkey;
ALTER TABLE amuniva.financial_transactions
    RENAME CONSTRAINT financial_transactions_other_account_id_space_id_currency__fkey
    TO financial_transactions_other_account_fkey;
ALTER TABLE amuniva.financial_transactions
    RENAME CONSTRAINT financial_transactions_reversal_of_transaction_id_space_id_fkey
    TO financial_transactions_reversal_of_fkey;

ALTER TABLE amuniva.outbox_events
    RENAME CONSTRAINT outbox_events_check TO outbox_events_claim_token_claimed_until_check;
ALTER TABLE amuniva.outbox_events
    RENAME CONSTRAINT outbox_events_check1 TO outbox_events_dead_at_attempts_check;
ALTER TABLE amuniva.outbox_events
    RENAME CONSTRAINT outbox_events_check2 TO outbox_events_claim_token_processed_at_dead_at_check;

ALTER TABLE amuniva.idempotency_records
    RENAME CONSTRAINT idempotency_records_check TO idempotency_records_result_reference_check;

-- H-04: joined_at es una marca de auditoría que el runtime no puede actualizar
-- (grant de 00001:328 solo cubre role, status, left_at y updated_at). Se añade a
-- AM001 para que ni el dueño reescriba la fecha de alta.
DROP TRIGGER space_memberships_prevent_immutable_columns ON amuniva.space_memberships;
CREATE TRIGGER space_memberships_prevent_immutable_columns BEFORE UPDATE ON amuniva.space_memberships
    FOR EACH ROW EXECUTE FUNCTION amuniva.prevent_immutable_columns(
        'id', 'space_id', 'space_kind', 'user_id', 'joined_at'
    );

-- H-05: AM001 en las tablas de credenciales y MFA. Las columnas que quedan fuera
-- son exactamente las que el grant de UPDATE de app_runtime permite modificar de
-- forma legítima (00001:319-324):
--   * user_credentials: el hash de contraseña se rota en el cambio de clave.
--   * mfa_totp_factors: confirmar, registrar el último paso usado y deshabilitar
--     son transiciones normales; un secreto nuevo se inserta como factor nuevo.
--   * mfa_recovery_codes: used_at lo gobiernan el grant y AM003
--     (mfa_recovery_codes_prevent_used_at_mutation), que se conserva.
CREATE TRIGGER user_credentials_prevent_immutable_columns BEFORE UPDATE ON amuniva.user_credentials
    FOR EACH ROW EXECUTE FUNCTION amuniva.prevent_immutable_columns('user_id', 'created_at');
CREATE TRIGGER mfa_totp_factors_prevent_immutable_columns BEFORE UPDATE ON amuniva.mfa_totp_factors
    FOR EACH ROW EXECUTE FUNCTION amuniva.prevent_immutable_columns(
        'id', 'user_id', 'secret_ciphertext', 'key_id', 'created_at'
    );
CREATE TRIGGER mfa_recovery_codes_prevent_immutable_columns BEFORE UPDATE ON amuniva.mfa_recovery_codes
    FOR EACH ROW EXECUTE FUNCTION amuniva.prevent_immutable_columns(
        'id', 'user_id', 'code_hash', 'created_at'
    );

-- H-06: índices de retención para las purgas por lotes del worker.
-- auth_events registra la marca temporal en occurred_at (00001:106).
CREATE INDEX auth_events_occurred_at_idx ON amuniva.auth_events (occurred_at);
-- El CHECK idle_expires_at <= absolute_expires_at garantiza que toda sesión vencida
-- por tiempo absoluto también lo está por inactividad; un índice sobre
-- idle_expires_at cubre la purga de ambos supuestos sin duplicar índices.
CREATE INDEX user_sessions_idle_expires_at_idx ON amuniva.user_sessions (idle_expires_at);
CREATE INDEX user_tokens_expires_at_idx ON amuniva.user_tokens (expires_at);

-- +goose Down
SET lock_timeout = '5s';

DROP INDEX amuniva.user_tokens_expires_at_idx;
DROP INDEX amuniva.user_sessions_idle_expires_at_idx;
DROP INDEX amuniva.auth_events_occurred_at_idx;

DROP TRIGGER mfa_recovery_codes_prevent_immutable_columns ON amuniva.mfa_recovery_codes;
DROP TRIGGER mfa_totp_factors_prevent_immutable_columns ON amuniva.mfa_totp_factors;
DROP TRIGGER user_credentials_prevent_immutable_columns ON amuniva.user_credentials;

DROP TRIGGER space_memberships_prevent_immutable_columns ON amuniva.space_memberships;
CREATE TRIGGER space_memberships_prevent_immutable_columns BEFORE UPDATE ON amuniva.space_memberships
    FOR EACH ROW EXECUTE FUNCTION amuniva.prevent_immutable_columns('id', 'space_id', 'space_kind', 'user_id');

ALTER TABLE amuniva.idempotency_records
    RENAME CONSTRAINT idempotency_records_result_reference_check TO idempotency_records_check;

ALTER TABLE amuniva.outbox_events
    RENAME CONSTRAINT outbox_events_claim_token_processed_at_dead_at_check TO outbox_events_check2;
ALTER TABLE amuniva.outbox_events
    RENAME CONSTRAINT outbox_events_dead_at_attempts_check TO outbox_events_check1;
ALTER TABLE amuniva.outbox_events
    RENAME CONSTRAINT outbox_events_claim_token_claimed_until_check TO outbox_events_check;

ALTER TABLE amuniva.financial_transactions
    RENAME CONSTRAINT financial_transactions_reversal_of_fkey
    TO financial_transactions_reversal_of_transaction_id_space_id_fkey;
ALTER TABLE amuniva.financial_transactions
    RENAME CONSTRAINT financial_transactions_other_account_fkey
    TO financial_transactions_other_account_id_space_id_currency__fkey;
ALTER TABLE amuniva.financial_transactions
    RENAME CONSTRAINT financial_transactions_primary_account_fkey
    TO financial_transactions_primary_account_id_space_id_currenc_fkey;
ALTER TABLE amuniva.financial_transactions
    RENAME CONSTRAINT financial_transactions_journal_entry_fkey
    TO financial_transactions_journal_entry_id_space_id_currency__fkey;
ALTER TABLE amuniva.financial_transactions
    RENAME CONSTRAINT financial_transactions_reversal_of_transaction_id_check TO financial_transactions_check3;
ALTER TABLE amuniva.financial_transactions
    RENAME CONSTRAINT financial_transactions_category_id_kind_check TO financial_transactions_check2;
ALTER TABLE amuniva.financial_transactions
    RENAME CONSTRAINT financial_transactions_other_account_id_distinct_check TO financial_transactions_check1;
ALTER TABLE amuniva.financial_transactions
    RENAME CONSTRAINT financial_transactions_other_account_id_kind_check TO financial_transactions_check;
