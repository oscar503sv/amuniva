-- +goose Up
SET LOCAL lock_timeout = '5s';

-- A strictly increasing edge between immutable identities cannot form a cycle.
CREATE TABLE amuniva.shared_expense_replacements (
    original_id bigint PRIMARY KEY,
    replacement_id bigint NOT NULL UNIQUE,
    space_id uuid NOT NULL,
    CHECK (original_id < replacement_id),
    FOREIGN KEY (original_id, space_id) REFERENCES amuniva.shared_expenses(id, space_id),
    FOREIGN KEY (replacement_id, space_id) REFERENCES amuniva.shared_expenses(id, space_id)
);
CREATE TRIGGER shared_expense_replacements_immutable BEFORE UPDATE OR DELETE ON amuniva.shared_expense_replacements
    FOR EACH ROW EXECUTE FUNCTION amuniva.prevent_event_mutation();
CREATE TRIGGER shared_expense_replacements_no_truncate BEFORE TRUNCATE ON amuniva.shared_expense_replacements
    FOR EACH STATEMENT EXECUTE FUNCTION amuniva.prevent_event_mutation();
GRANT SELECT ON amuniva.shared_expense_replacements TO app_runtime;

-- Private prefill. Never join these columns into a household projection.
-- +goose StatementBegin
CREATE FUNCTION amuniva.read_shared_expense_funding(p_space uuid, p_actor uuid, p_expense uuid)
RETURNS jsonb LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
    SELECT jsonb_build_object('accountId', funding.id, 'categoryId', category.public_id)
    FROM amuniva.shared_expenses e
    JOIN amuniva.space_memberships home ON home.space_id = e.space_id AND home.user_id = p_actor AND home.status = 'ACTIVE'
    JOIN amuniva.space_memberships owner ON owner.space_id = p_space AND owner.user_id = p_actor
        AND owner.space_kind = 'PERSONAL' AND owner.role = 'OWNER' AND owner.status = 'ACTIVE'
    LEFT JOIN amuniva.shared_expense_postings link ON link.expense_id = e.id
        AND link.personal_space_id = p_space AND link.actor_user_id = p_actor
    LEFT JOIN amuniva.transaction_categories category ON category.id = link.category_id AND category.space_id = p_space
    LEFT JOIN LATERAL (
        SELECT a.id FROM amuniva.journal_postings posting
        JOIN amuniva.financial_accounts a ON a.ledger_account_id = posting.ledger_account_id AND a.space_id = p_space
        WHERE posting.journal_entry_id = link.journal_entry_id
    ) funding ON true
    WHERE e.public_id = p_expense AND e.payer_user_id = p_actor;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION amuniva.read_shared_expense_funding(uuid, uuid, uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION amuniva.read_shared_expense_funding(uuid, uuid, uuid) TO app_runtime;

-- Reuse the full EP-08 command including its events, guards and exact reversals.
ALTER FUNCTION amuniva.command_shared_expense RENAME TO command_shared_expense_core;
REVOKE EXECUTE ON FUNCTION amuniva.command_shared_expense_core FROM app_runtime;
ALTER FUNCTION amuniva.command_shared_expense_core SECURITY INVOKER;

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION amuniva.command_shared_expense(
    p_household uuid, p_actor uuid, p_expense uuid, p_action text,
    p_account uuid, p_category uuid,
    p_payer uuid, p_description text, p_date date, p_total bigint, p_method text,
    p_members uuid[], p_parameters bigint[], p_amounts bigint[]
) RETURNS uuid
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    target amuniva.shared_expenses%ROWTYPE;
    prior amuniva.shared_expenses%ROWTYPE;
    result uuid;
    personal uuid;
    funding_ids bigint[];
    posting_ids bigint[];
BEGIN
    IF p_action IN ('EDIT', 'ACCEPT_EDIT', 'REJECT_EDIT', 'ACCEPT', 'REJECT', 'CONFIRM_VOID') THEN
        PERFORM amuniva.lock_household(p_household);
        IF NOT EXISTS (SELECT 1 FROM amuniva.space_memberships
                       WHERE space_id = p_household AND user_id = p_actor AND status = 'ACTIVE' AND space_kind = 'HOUSEHOLD') THEN
            RAISE EXCEPTION 'Household unavailable' USING ERRCODE = 'AM130';
        END IF;
        SELECT * INTO target FROM amuniva.shared_expenses WHERE public_id = p_expense AND space_id = p_household;
        IF NOT FOUND THEN
            RAISE EXCEPTION 'Expense unavailable' USING ERRCODE = 'AM130';
        END IF;
        SELECT e.* INTO prior FROM amuniva.shared_expense_replacements r
        JOIN amuniva.shared_expenses e ON e.id = r.original_id WHERE r.replacement_id = target.id;
        PERFORM id FROM amuniva.shared_expenses WHERE id IN (prior.id, target.id) ORDER BY id FOR UPDATE;
    END IF;

    IF p_action = 'EDIT' THEN
        IF p_actor <> target.payer_user_id AND (p_actor <> target.registered_by_user_id OR target.status <> 'PENDING_PAYER') THEN
            RAISE EXCEPTION 'Expense unavailable' USING ERRCODE = 'AM130';
        END IF;
        IF target.payer_user_id IS DISTINCT FROM p_payer THEN
            RAISE EXCEPTION 'Payer cannot change' USING ERRCODE = 'AM132';
        END IF;
        IF amuniva.shared_expense_has_reimbursement(target.id) THEN
            RAISE EXCEPTION 'Payment applied' USING ERRCODE = 'AM162';
        END IF;
        IF target.status NOT IN ('PENDING_PAYER','CONFIRMED','DISPUTED')
           OR EXISTS (SELECT 1 FROM amuniva.shared_expense_gifts WHERE expense_id = target.id)
           OR EXISTS (SELECT 1 FROM amuniva.shared_expense_adjustments WHERE expense_id = target.id) THEN
            RAISE EXCEPTION 'Edit unavailable' USING ERRCODE = 'AM133';
        END IF;
        IF prior.status = 'VOIDING' OR EXISTS (SELECT 1 FROM amuniva.shared_expense_admin_reversals
                                              WHERE expense_id = prior.id AND confirmed_at IS NULL) THEN
            RAISE EXCEPTION 'Previous reversal pending' USING ERRCODE = 'AM163';
        END IF;
        PERFORM user_id FROM amuniva.shared_expense_allocations WHERE expense_id = target.id ORDER BY user_id FOR UPDATE;
        IF p_actor = p_payer THEN
            -- Lock the union of both postings before the first reversal, even on a funding change.
            SELECT id INTO personal FROM amuniva.spaces WHERE personal_owner_user_id = p_actor;
            SELECT array_agg(f.ledger_account_id) INTO funding_ids FROM (
                SELECT a.ledger_account_id FROM amuniva.financial_accounts a
                WHERE a.space_id = personal AND (a.id = p_account OR EXISTS (
                    SELECT 1 FROM amuniva.shared_expense_postings link
                    JOIN amuniva.journal_postings j ON j.journal_entry_id = link.journal_entry_id
                    WHERE link.expense_id = target.id AND link.actor_user_id = p_actor AND j.ledger_account_id = a.ledger_account_id
                )) ORDER BY a.id FOR SHARE
            ) f;
            SELECT array_agg(locked.id) INTO posting_ids FROM (
                SELECT l.id FROM amuniva.ledger_accounts l WHERE l.space_id = personal AND
                    (l.id = ANY(funding_ids) OR l.system_key = 'EXPENSE'
                     OR (l.system_key = 'HOUSEHOLD_RECEIVABLE' AND l.counterparty_space_id = p_household))
                    ORDER BY l.id FOR SHARE
            ) locked;
            PERFORM b.ledger_account_id FROM amuniva.ledger_account_balances b
            WHERE b.ledger_account_id = ANY(posting_ids) ORDER BY b.ledger_account_id FOR UPDATE;
        END IF;
        PERFORM amuniva.command_shared_expense_core(p_household,p_actor,p_expense,'VOID',
            NULL,NULL,NULL,NULL,NULL,NULL,NULL,NULL,NULL,NULL);
        result := amuniva.command_shared_expense_core(p_household,p_actor,NULL,'REGISTER',
            p_account,p_category,p_payer,p_description,p_date,p_total,p_method,p_members,p_parameters,p_amounts);
        INSERT INTO amuniva.shared_expense_replacements (original_id,replacement_id,space_id)
        SELECT target.id,id,p_household FROM amuniva.shared_expenses WHERE public_id = result;
        INSERT INTO amuniva.household_expense_categories (expense_id,space_id,category_id)
        SELECT r.replacement_id,r.space_id,c.category_id FROM amuniva.shared_expense_replacements r
        JOIN amuniva.household_expense_categories c ON c.expense_id = r.original_id WHERE r.original_id = target.id;
        RETURN result;
    ELSIF p_action IN ('ACCEPT_EDIT','REJECT_EDIT') THEN
        IF prior.id IS NULL OR target.status <> 'CONFIRMED' THEN
            RAISE EXCEPTION 'No actionable replacement' USING ERRCODE = 'AM133';
        END IF;
        PERFORM expense_id FROM amuniva.shared_expense_allocations
        WHERE expense_id IN (prior.id,target.id) AND user_id = p_actor ORDER BY expense_id FOR UPDATE;
        IF EXISTS (SELECT 1 FROM amuniva.shared_expense_allocations
                   WHERE expense_id = prior.id AND user_id = p_actor AND status = 'VOID_PENDING') THEN
            PERFORM amuniva.command_shared_expense_core(p_household,p_actor,prior.public_id,'CONFIRM_VOID',
                NULL,NULL,NULL,NULL,NULL,NULL,NULL,NULL,NULL,NULL);
        ELSIF EXISTS (SELECT 1 FROM amuniva.shared_expense_admin_reversals
                      WHERE expense_id = prior.id AND participant_id = p_actor AND confirmed_at IS NULL) THEN
            PERFORM amuniva.command_shared_expense_admin_closure(p_household,p_actor,prior.public_id,true);
        END IF;
        p_action := CASE WHEN p_action = 'ACCEPT_EDIT' THEN 'ACCEPT' ELSE 'REJECT' END;
    ELSIF (p_action IN ('ACCEPT','REJECT') AND prior.id IS NOT NULL) OR
          (p_action = 'CONFIRM_VOID' AND EXISTS (
              SELECT 1 FROM amuniva.shared_expense_replacements r
              JOIN amuniva.shared_expenses e ON e.id = r.replacement_id AND e.status = 'CONFIRMED'
              JOIN amuniva.shared_expense_allocations a ON a.expense_id = e.id AND a.user_id = p_actor AND a.status = 'PENDING'
              WHERE r.original_id = target.id AND NOT EXISTS (SELECT 1 FROM amuniva.shared_expense_gifts g
                  WHERE g.expense_id = e.id AND g.participant_id = p_actor)
          )) THEN
        RAISE EXCEPTION 'Respond to the replacement' USING ERRCODE = 'AM163';
    END IF;
    RETURN amuniva.command_shared_expense_core(p_household,p_actor,p_expense,p_action,
        p_account,p_category,p_payer,p_description,p_date,p_total,p_method,p_members,p_parameters,p_amounts);
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION amuniva.command_shared_expense FROM PUBLIC;
GRANT EXECUTE ON FUNCTION amuniva.command_shared_expense TO app_runtime;

-- +goose Down
SET LOCAL lock_timeout = '5s';
-- +goose StatementBegin
DO $$
BEGIN
    LOCK TABLE amuniva.shared_expense_replacements IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM amuniva.shared_expense_replacements) THEN
        RAISE EXCEPTION 'Replacement history exists, use a forward migration';
    END IF;
END;
$$;
-- +goose StatementEnd
DROP FUNCTION amuniva.command_shared_expense;
ALTER FUNCTION amuniva.command_shared_expense_core RENAME TO command_shared_expense;
ALTER FUNCTION amuniva.command_shared_expense SECURITY DEFINER;
GRANT EXECUTE ON FUNCTION amuniva.command_shared_expense TO app_runtime;
DROP FUNCTION amuniva.read_shared_expense_funding;
DROP TABLE amuniva.shared_expense_replacements;
