-- +goose Up
SET LOCAL lock_timeout = '5s';

CREATE TABLE amuniva.shared_expense_admin_closures (
    expense_id bigint PRIMARY KEY REFERENCES amuniva.shared_expenses(id),
    admin_id uuid NOT NULL REFERENCES amuniva.users(id),
    prior_status text NOT NULL CHECK (prior_status IN ('PENDING_PAYER', 'VOIDING')),
    closed_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX shared_expense_admin_closures_admin_idx ON amuniva.shared_expense_admin_closures (admin_id);
CREATE TRIGGER shared_expense_admin_closures_immutable
    BEFORE UPDATE OR DELETE ON amuniva.shared_expense_admin_closures
    FOR EACH ROW EXECUTE FUNCTION amuniva.prevent_event_mutation();
CREATE TRIGGER shared_expense_admin_closures_no_truncate
    BEFORE TRUNCATE ON amuniva.shared_expense_admin_closures
    FOR EACH STATEMENT EXECUTE FUNCTION amuniva.prevent_event_mutation();

CREATE TABLE amuniva.shared_expense_admin_reversals (
    expense_id bigint NOT NULL REFERENCES amuniva.shared_expense_admin_closures(expense_id),
    participant_id uuid NOT NULL,
    confirmed_at timestamptz,
    PRIMARY KEY (expense_id, participant_id),
    FOREIGN KEY (expense_id, participant_id) REFERENCES amuniva.shared_expense_allocations(expense_id, user_id)
);
CREATE INDEX shared_expense_admin_reversals_actor_idx ON amuniva.shared_expense_admin_reversals (participant_id, expense_id);
GRANT SELECT ON amuniva.shared_expense_admin_reversals TO app_runtime;

-- +goose StatementBegin
CREATE FUNCTION amuniva.command_shared_expense_admin_closure(
    p_household uuid, p_actor uuid, p_expense uuid, p_confirm boolean
) RETURNS uuid
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    actor_role text;
    expense amuniva.shared_expenses%ROWTYPE;
BEGIN
    PERFORM amuniva.lock_household(p_household);
    SELECT role INTO actor_role FROM amuniva.space_memberships
    WHERE space_id = p_household AND user_id = p_actor AND (p_confirm OR status = 'ACTIVE');
    IF NOT FOUND THEN
        RAISE EXCEPTION 'Household unavailable' USING ERRCODE = 'AM130';
    END IF;
    IF NOT p_confirm AND actor_role <> 'ADMIN' THEN
        RAISE EXCEPTION 'Administrator required' USING ERRCODE = 'AM134';
    END IF;
    SELECT * INTO expense FROM amuniva.shared_expenses
    WHERE space_id = p_household AND public_id = p_expense FOR UPDATE;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'Expense unavailable' USING ERRCODE = 'AM130';
    END IF;

    IF p_confirm THEN
        IF NOT EXISTS (
            SELECT 1 FROM amuniva.shared_expense_admin_reversals
            WHERE expense_id = expense.id AND participant_id = p_actor
        ) THEN
            RAISE EXCEPTION 'Confirmation unavailable' USING ERRCODE = 'AM130';
        END IF;
        UPDATE amuniva.shared_expense_admin_reversals SET confirmed_at = statement_timestamp()
        WHERE expense_id = expense.id AND participant_id = p_actor AND confirmed_at IS NULL;
        IF NOT FOUND THEN
            RAISE EXCEPTION 'Already confirmed' USING ERRCODE = 'AM133';
        END IF;
        PERFORM amuniva.shared_expense_reverse(expense.id, p_actor);
    ELSE
        IF NOT (
            (expense.status = 'PENDING_PAYER' AND EXISTS (
                SELECT 1 FROM amuniva.space_memberships
                WHERE space_id = p_household AND user_id = expense.payer_user_id AND status <> 'ACTIVE'
            )) OR (expense.status = 'VOIDING' AND EXISTS (
                SELECT 1 FROM amuniva.shared_expense_allocations AS a
                JOIN amuniva.space_memberships AS m ON m.space_id = a.space_id AND m.user_id = a.user_id
                WHERE a.expense_id = expense.id AND a.status = 'VOID_PENDING' AND m.status <> 'ACTIVE'
            ))
        ) THEN
            RAISE EXCEPTION 'Administrative closure unavailable' USING ERRCODE = 'AM133';
        END IF;
        INSERT INTO amuniva.shared_expense_admin_closures (expense_id, admin_id, prior_status)
        VALUES (expense.id, p_actor, expense.status);
        INSERT INTO amuniva.shared_expense_admin_reversals (expense_id, participant_id)
        SELECT expense.id, user_id FROM amuniva.shared_expense_allocations
        WHERE expense_id = expense.id AND status = 'VOID_PENDING';
        UPDATE amuniva.shared_expense_allocations SET status = 'CLOSED'
        WHERE expense_id = expense.id AND status IN ('PENDING', 'VOID_PENDING');
        UPDATE amuniva.shared_expenses SET status = CASE expense.status
            WHEN 'PENDING_PAYER' THEN 'REJECTED' ELSE 'VOIDED' END
        WHERE id = expense.id;
    END IF;

    INSERT INTO amuniva.outbox_events (event_type, aggregate_type, aggregate_public_id, payload)
    VALUES ('household.shared_expense.admin_closure_changed', 'shared_expense', p_expense,
            jsonb_build_object('household_id', p_household, 'expense_id', p_expense));
    RETURN p_expense;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION amuniva.command_shared_expense_admin_closure(uuid, uuid, uuid, boolean) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION amuniva.command_shared_expense_admin_closure(uuid, uuid, uuid, boolean) TO app_runtime;

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION amuniva.guard_shared_expense_reversal() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    IF EXISTS (
        SELECT 1 FROM amuniva.shared_expense_postings AS p
        JOIN amuniva.shared_expenses AS e ON e.id = p.expense_id
        LEFT JOIN amuniva.shared_expense_allocations AS a
            ON a.expense_id = p.expense_id AND a.user_id = p.actor_user_id
        WHERE p.journal_entry_id = NEW.reversal_of_id
          AND NOT EXISTS (
              SELECT 1 FROM amuniva.shared_expense_gifts AS gift
              WHERE gift.expense_id = p.expense_id AND gift.participant_id = p.actor_user_id
                AND gift.confirmed_at IS NOT NULL
          )
          AND NOT EXISTS (
              SELECT 1 FROM amuniva.shared_expense_admin_reversals AS pending
              WHERE pending.expense_id = p.expense_id AND pending.participant_id = p.actor_user_id
                AND pending.confirmed_at IS NOT NULL
          )
          AND NOT (e.status IN ('VOIDING', 'VOIDED')
              AND (p.actor_user_id = e.payer_user_id OR a.status IS NOT DISTINCT FROM 'VOIDED'))
    ) THEN
        RAISE EXCEPTION 'Use shared expense cancellation to reverse this entry' USING ERRCODE = 'AM131';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION amuniva.shared_expense_reverse(p_expense_id bigint, p_actor uuid) RETURNS void
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    original record;
    gift_entry record;
BEGIN
    SELECT p.personal_space_id, j.public_id, j.effective_date INTO original
    FROM amuniva.shared_expense_postings AS p
    JOIN amuniva.journal_entries AS j ON j.id = p.journal_entry_id
    JOIN amuniva.space_memberships AS m ON m.space_id = p.personal_space_id AND m.user_id = p_actor
    WHERE p.expense_id = p_expense_id AND p.actor_user_id = p_actor
      AND NOT EXISTS (SELECT 1 FROM amuniva.journal_entries AS r WHERE r.reversal_of_id = j.id)
      AND m.status = 'ACTIVE' AND m.role = 'OWNER'
    FOR SHARE OF m;
    IF FOUND THEN
        FOR gift_entry IN
            SELECT j.public_id, j.effective_date
            FROM amuniva.shared_expense_gifts AS g
            JOIN amuniva.journal_entries AS j ON j.id = g.payer_entry_id
            WHERE g.expense_id = p_expense_id AND j.created_by_user_id = p_actor
            ORDER BY j.id
        LOOP
            PERFORM amuniva.reverse_journal_entry(original.personal_space_id, gift_entry.public_id, p_actor, gift_entry.effective_date);
        END LOOP;
        PERFORM amuniva.reverse_journal_entry(original.personal_space_id, original.public_id, p_actor, original.effective_date);
        UPDATE amuniva.shared_expense_gifts SET confirmed_at = statement_timestamp()
        WHERE expense_id = p_expense_id AND participant_id = p_actor
          AND requires_confirmation AND confirmed_at IS NULL;
        UPDATE amuniva.shared_expense_admin_reversals SET confirmed_at = statement_timestamp()
        WHERE expense_id = p_expense_id AND participant_id = p_actor AND confirmed_at IS NULL;
    ELSIF EXISTS (
        SELECT 1 FROM amuniva.shared_expense_postings WHERE expense_id = p_expense_id AND actor_user_id = p_actor
          AND NOT EXISTS (SELECT 1 FROM amuniva.journal_entries AS r WHERE r.reversal_of_id = journal_entry_id)
    ) THEN
        RAISE EXCEPTION 'Personal space unavailable' USING ERRCODE = 'AM107';
    END IF;
END;
$$;
-- +goose StatementEnd

-- +goose Down
SET LOCAL lock_timeout = '5s';
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM amuniva.shared_expense_admin_closures) THEN
        RAISE EXCEPTION 'Administrative closure history exists; use a forward migration';
    END IF;
END;
$$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION amuniva.guard_shared_expense_reversal() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    IF EXISTS (
        SELECT 1 FROM amuniva.shared_expense_postings AS p
        JOIN amuniva.shared_expenses AS e ON e.id = p.expense_id
        LEFT JOIN amuniva.shared_expense_allocations AS a
            ON a.expense_id = p.expense_id AND a.user_id = p.actor_user_id
        WHERE p.journal_entry_id = NEW.reversal_of_id
          AND NOT EXISTS (
              SELECT 1 FROM amuniva.shared_expense_gifts AS gift
              WHERE gift.expense_id = p.expense_id AND gift.participant_id = p.actor_user_id
                AND gift.confirmed_at IS NOT NULL
          )
          AND NOT (e.status IN ('VOIDING', 'VOIDED')
              AND (p.actor_user_id = e.payer_user_id OR a.status IS NOT DISTINCT FROM 'VOIDED'))
    ) THEN
        RAISE EXCEPTION 'Use shared expense cancellation to reverse this entry' USING ERRCODE = 'AM131';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
DROP FUNCTION amuniva.command_shared_expense_admin_closure(uuid, uuid, uuid, boolean);
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION amuniva.shared_expense_reverse(p_expense_id bigint, p_actor uuid) RETURNS void
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    original record;
    gift_entry record;
BEGIN
    SELECT p.personal_space_id, j.public_id, j.effective_date INTO original
    FROM amuniva.shared_expense_postings AS p
    JOIN amuniva.journal_entries AS j ON j.id = p.journal_entry_id
    JOIN amuniva.space_memberships AS m ON m.space_id = p.personal_space_id AND m.user_id = p_actor
    WHERE p.expense_id = p_expense_id AND p.actor_user_id = p_actor
      AND NOT EXISTS (SELECT 1 FROM amuniva.journal_entries AS r WHERE r.reversal_of_id = j.id)
      AND m.status = 'ACTIVE' AND m.role = 'OWNER'
    FOR SHARE OF m;
    IF FOUND THEN
        FOR gift_entry IN
            SELECT j.public_id, j.effective_date
            FROM amuniva.shared_expense_gifts AS g
            JOIN amuniva.journal_entries AS j ON j.id = g.payer_entry_id
            WHERE g.expense_id = p_expense_id AND j.created_by_user_id = p_actor
            ORDER BY j.id
        LOOP
            PERFORM amuniva.reverse_journal_entry(original.personal_space_id, gift_entry.public_id, p_actor, gift_entry.effective_date);
        END LOOP;
        PERFORM amuniva.reverse_journal_entry(original.personal_space_id, original.public_id, p_actor, original.effective_date);
        UPDATE amuniva.shared_expense_gifts SET confirmed_at = statement_timestamp()
        WHERE expense_id = p_expense_id AND participant_id = p_actor
          AND requires_confirmation AND confirmed_at IS NULL;
    ELSIF EXISTS (
        SELECT 1 FROM amuniva.shared_expense_postings WHERE expense_id = p_expense_id AND actor_user_id = p_actor
          AND NOT EXISTS (SELECT 1 FROM amuniva.journal_entries AS r WHERE r.reversal_of_id = journal_entry_id)
    ) THEN
        RAISE EXCEPTION 'Personal space unavailable' USING ERRCODE = 'AM107';
    END IF;
END;
$$;
-- +goose StatementEnd

DROP TABLE amuniva.shared_expense_admin_reversals;
DROP TABLE amuniva.shared_expense_admin_closures;
