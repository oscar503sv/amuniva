-- +goose Up
SET lock_timeout = '5s';

ALTER TABLE amuniva.audit_events
    DROP CONSTRAINT audit_events_action_check,
    ADD CONSTRAINT audit_events_action_check CHECK (action IN (
        'PROFILE_DISPLAY_NAME_CHANGED', 'PROFILE_LOCALE_CHANGED', 'PROFILE_TIME_ZONE_CHANGED',
        'FINANCIAL_ACCOUNT_CREATED', 'FINANCIAL_ACCOUNT_UPDATED',
        'FINANCIAL_ACCOUNT_ARCHIVED', 'FINANCIAL_ACCOUNT_REACTIVATED',
        'FINANCIAL_TRANSACTION_RECORDED', 'FINANCIAL_TRANSACTION_REVERSED'
    ));

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION amuniva.reverse_financial_transaction(
    p_space_id uuid, p_transaction_public_id uuid, p_actor_user_id uuid, p_effective_date date
) RETURNS TABLE (transaction_public_id uuid, journal_entry_public_id uuid)
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    original amuniva.financial_transactions%ROWTYPE;
    original_entry_public_id uuid;
    account_status text;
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

    -- Bloquear en el mismo orden que el alta antes de tocar el libro mayor.
    FOR account_status IN
        SELECT a.status FROM amuniva.financial_accounts AS a
        WHERE a.space_id = p_space_id AND a.id IN (original.primary_account_id, original.other_account_id)
        ORDER BY a.id FOR SHARE OF a
    LOOP
        IF account_status <> 'ACTIVE' THEN
            RAISE EXCEPTION 'La cuenta debe estar activa' USING ERRCODE = 'AM106';
        END IF;
    END LOOP;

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

-- +goose Down
-- Refuse rollback atomically if account-management audit events exist.
SET lock_timeout = '5s';

ALTER TABLE amuniva.audit_events
    DROP CONSTRAINT audit_events_action_check,
    ADD CONSTRAINT audit_events_action_check CHECK (action IN (
        'PROFILE_DISPLAY_NAME_CHANGED', 'PROFILE_LOCALE_CHANGED', 'PROFILE_TIME_ZONE_CHANGED',
        'FINANCIAL_ACCOUNT_CREATED',
        'FINANCIAL_TRANSACTION_RECORDED', 'FINANCIAL_TRANSACTION_REVERSED'
    ));

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION amuniva.reverse_financial_transaction(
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
