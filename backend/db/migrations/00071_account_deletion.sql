-- +goose Up
SET LOCAL lock_timeout = '5s';

ALTER TABLE amuniva.users
    ADD COLUMN deletion_scheduled_at timestamptz,
    ADD COLUMN purged_at timestamptz,
    ADD COLUMN purge_attempts integer NOT NULL DEFAULT 0,
    ADD COLUMN purge_next_attempt_at timestamptz,
    ADD CONSTRAINT users_purge_retry CHECK (
        (purge_attempts=0 AND purge_next_attempt_at IS NULL) OR
        (purge_attempts>0 AND deletion_scheduled_at IS NOT NULL AND purge_next_attempt_at IS NOT NULL
         AND purge_next_attempt_at>deletion_scheduled_at)
    ),
    ADD CONSTRAINT users_deletion_state CHECK (
        (num_nonnulls(deletion_scheduled_at, purged_at) = 0 OR
         (status = 'CLOSED' AND num_nonnulls(deletion_scheduled_at, purged_at) = 1
          AND NOT reminders_enabled AND NOT household_emails AND NOT marketing_emails))
        AND (purged_at IS NULL OR (email_verified_at IS NULL AND display_name IS NULL
             AND avatar_icon IS NULL AND avatar_color IS NULL AND email LIKE '%@deleted.invalid'))
    );
CREATE INDEX users_due_for_deletion ON amuniva.users((greatest(deletion_scheduled_at,purge_next_attempt_at)), id)
    WHERE deletion_scheduled_at IS NOT NULL;
CREATE INDEX audit_events_deletion_space ON amuniva.audit_events(space_id) WHERE space_id IS NOT NULL;
CREATE INDEX auth_login_throttles_retention ON amuniva.auth_login_throttles(updated_at);
CREATE TRIGGER idempotency_deletion_retention BEFORE INSERT ON amuniva.idempotency_records
    FOR EACH ROW WHEN (NEW.operation = 'identity.delete_account')
    EXECUTE FUNCTION amuniva.limit_security_retry_retention();

-- Operator references are opaque staff and case codes. Never store correspondence.
CREATE TABLE amuniva.account_deletion_events (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id uuid REFERENCES amuniva.users(id) ON DELETE RESTRICT,
    occurred_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    action text NOT NULL CHECK (action IN ('REQUESTED','RESTORED','PURGED')),
    operator_id text CHECK (operator_id ~ '^[A-Za-z0-9_-]{3,64}$'),
    reason text CHECK (reason ~ '^(OWNER_REQUEST|UNAUTHORIZED_REQUEST)-[A-Za-z0-9_-]{1,64}$'),
    CHECK ((action = 'PURGED') = (user_id IS NULL)),
    CHECK (num_nonnulls(operator_id, reason) = CASE WHEN action = 'RESTORED' THEN 2 ELSE 0 END)
);
CREATE INDEX deletion_events_user ON amuniva.account_deletion_events(user_id);
CREATE INDEX deletion_events_retention ON amuniva.account_deletion_events(occurred_at);

-- ADR-054. Archived households cannot be held open by disabled users.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION amuniva.archive_empty_household(p_household uuid, p_actor uuid)
RETURNS void LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    PERFORM amuniva.lock_household(p_household);
    IF NOT EXISTS (SELECT FROM amuniva.space_memberships
        WHERE space_id = p_household AND user_id = p_actor AND status = 'LEFT' AND role = 'ADMIN')
       OR EXISTS (SELECT FROM amuniva.space_memberships m JOIN amuniva.users u ON u.id=m.user_id
                  WHERE m.space_id=p_household AND m.status='ACTIVE' AND u.status='ACTIVE') THEN
        RAISE EXCEPTION 'Household unavailable' USING ERRCODE = 'AM130';
    END IF;
    UPDATE amuniva.households SET archived_at = statement_timestamp()
        WHERE space_id = p_household AND archived_at IS NULL;
    UPDATE amuniva.household_invitations
        SET status = 'REVOKED', responded_at = statement_timestamp(), updated_at = statement_timestamp()
        WHERE household_space_id = p_household AND status = 'PENDING';
END;
$$;
-- +goose StatementEnd

-- Check every historical relationship, including personal settlement after departure.
-- The read path reports only blocker codes. The write path serializes with household commands.
-- +goose StatementBegin
CREATE FUNCTION amuniva.account_deletion(p_user uuid, p_apply boolean) RETURNS text[]
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
DECLARE
    problems text[] := '{}';
    home uuid;
    member amuniva.space_memberships%ROWTYPE;
    address text;
    others bigint;
    admins bigint;
BEGIN
    SELECT email INTO STRICT address FROM amuniva.users WHERE id=p_user AND status='ACTIVE' FOR NO KEY UPDATE;
    IF p_apply THEN
        FOR home IN SELECT space_id FROM amuniva.space_memberships
            WHERE user_id=p_user AND space_kind='HOUSEHOLD' ORDER BY space_id
        LOOP
            PERFORM amuniva.lock_household(home);
        END LOOP;
    END IF;
    BEGIN
        SELECT * INTO STRICT member FROM amuniva.space_memberships
            WHERE user_id=p_user AND space_kind='HOUSEHOLD' AND status='ACTIVE';
    EXCEPTION
        WHEN no_data_found THEN member := NULL;
        WHEN too_many_rows THEN RAISE EXCEPTION 'Multiple active household memberships prevent closure';
    END;
    IF member.id IS NOT NULL THEN
        SELECT count(*), count(*) FILTER (WHERE m.role='ADMIN') INTO others,admins
        FROM amuniva.space_memberships m JOIN amuniva.users u ON u.id=m.user_id
        WHERE m.space_id=member.space_id AND m.user_id<>p_user AND m.status='ACTIVE' AND u.status='ACTIVE';
        IF member.role='ADMIN' AND others>0 AND admins=0 THEN
            problems := array_append(problems,'DELETION_LAST_ADMIN');
        END IF;
    END IF;
    IF EXISTS (SELECT FROM amuniva.space_memberships m
        CROSS JOIN LATERAL amuniva.household_reimbursement_capacity(m.space_id,p_user,NULL) c
        WHERE m.user_id=p_user AND m.space_kind='HOUSEHOLD' AND c.net<>0) THEN
        problems := array_append(problems,'DELETION_BALANCE');
    END IF;
    IF EXISTS (SELECT FROM amuniva.household_reimbursements
               WHERE p_user IN (debtor_id,creditor_id) AND status IN ('PENDING_CONFIRMATION','DISPUTED')) THEN
        problems := array_append(problems,'DELETION_PAYMENT');
    END IF;
    IF EXISTS (SELECT FROM amuniva.shared_expenses e
        JOIN amuniva.shared_expense_allocations a ON a.expense_id=e.id
        LEFT JOIN amuniva.shared_expense_gifts g ON g.expense_id=e.id AND g.participant_id=a.user_id
        WHERE (p_user IN (a.user_id,e.payer_user_id) OR (e.status='PENDING_PAYER' AND e.registered_by_user_id=p_user))
          AND (e.status='PENDING_PAYER' OR (e.status='VOIDING' AND a.status='VOID_PENDING')
               OR (e.status IN ('CONFIRMED','DISPUTED') AND a.status='PENDING' AND g.expense_id IS NULL)
               OR (g.requires_confirmation AND g.confirmed_at IS NULL)))
       OR EXISTS (SELECT FROM amuniva.shared_expense_admin_reversals
                  WHERE participant_id=p_user AND confirmed_at IS NULL) THEN
        problems := array_append(problems,'DELETION_TASK');
    END IF;
    IF p_apply IS NOT TRUE OR cardinality(problems)>0 THEN RETURN problems; END IF;

    IF EXISTS (SELECT FROM amuniva.user_sessions WHERE user_id=p_user AND revoked_at IS NULL) THEN
        RAISE EXCEPTION 'Revoke sessions before closing';
    END IF;
    DELETE FROM amuniva.mfa_login_challenges WHERE user_id=p_user;
    IF member.id IS NOT NULL THEN
        UPDATE amuniva.space_memberships SET status='LEFT',left_at=clock_timestamp(),updated_at=clock_timestamp()
            WHERE id=member.id;
        WITH change AS (
            INSERT INTO amuniva.space_membership_events(membership_id,space_id,user_id,actor_user_id,event_type,notice_id)
            VALUES (member.id,member.space_id,p_user,p_user,'LEFT',uuidv7()) RETURNING notice_id
        )
        INSERT INTO amuniva.outbox_events(event_type,aggregate_type,aggregate_public_id,payload)
        SELECT 'household.membership.notice','household',member.space_id,
            jsonb_build_object('notice_id',c.notice_id,'subject_id',p_user,'recipient_id',m.user_id)
        FROM change c CROSS JOIN amuniva.space_memberships m JOIN amuniva.users u ON u.id=m.user_id
        WHERE m.space_id=member.space_id AND m.status='ACTIVE' AND u.status='ACTIVE' AND u.household_emails;
        IF others=0 THEN PERFORM amuniva.archive_empty_household(member.space_id,p_user); END IF;
    END IF;
    UPDATE amuniva.household_invitations SET status='REVOKED',responded_at=clock_timestamp(),updated_at=clock_timestamp()
        WHERE status='PENDING' AND (invited_by_user_id=p_user OR email=address);
    INSERT INTO amuniva.marketing_consent_events(user_id,granted,source,text_version)
        SELECT id,false,'profile','account-deletion-v1' FROM amuniva.users WHERE id=p_user AND marketing_emails;
    UPDATE amuniva.users SET status='CLOSED', deletion_scheduled_at=clock_timestamp()+interval '720 hours',
        household_emails=false,marketing_emails=false,reminders_enabled=false,updated_at=clock_timestamp()
        WHERE id=p_user;
    INSERT INTO amuniva.account_deletion_events(user_id,action) VALUES (p_user,'REQUESTED');
    RETURN problems;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION amuniva.account_deletion(uuid,boolean) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION amuniva.account_deletion(uuid,boolean) TO app_runtime;

-- +goose StatementBegin
CREATE FUNCTION amuniva.restore_account(p_user uuid,p_operator text,p_reason text) RETURNS boolean
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    PERFORM FROM amuniva.users WHERE id=p_user FOR UPDATE;
    UPDATE amuniva.users SET status='ACTIVE',deletion_scheduled_at=NULL,updated_at=clock_timestamp()
        WHERE id=p_user AND status='CLOSED' AND deletion_scheduled_at>clock_timestamp();
    IF NOT FOUND THEN RETURN false; END IF;
    INSERT INTO amuniva.account_deletion_events(user_id,action,operator_id,reason)
        VALUES (p_user,'RESTORED',p_operator,p_reason);
    DELETE FROM amuniva.outbox_events WHERE aggregate_public_id=p_user AND event_type='identity.deletion_requested';
    RETURN true;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION amuniva.restore_account(uuid,text,text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION amuniva.restore_account(uuid,text,text) TO app_migrator;
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION amuniva.mfa_notice(p_event uuid, p_user uuid, p_type text)
RETURNS TABLE(recipient text, locale text, remaining integer)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
    SELECT u.email, u.preferred_locale, coalesce(n.remaining,0)
    FROM amuniva.outbox_events e
    JOIN amuniva.users u ON u.id = e.aggregate_public_id
    LEFT JOIN amuniva.mfa_recovery_notices n ON n.event_id = e.event_id
    WHERE e.event_id = p_event AND e.aggregate_type = 'user'
      AND e.event_type = p_type AND u.id = p_user AND (u.status = 'ACTIVE' OR (u.deletion_scheduled_at IS NOT NULL AND p_type IN ('identity.deletion_requested','identity.recovery_used')))
      AND e.payload = jsonb_build_object('user_id', u.id::text)
      AND e.claimed_until > statement_timestamp() AND e.processed_at IS NULL AND e.dead_at IS NULL
      AND ((p_type='identity.deletion_requested' AND u.deletion_scheduled_at IS NOT NULL) OR p_type IN ('identity.totp_enabled','identity.totp_disabled','identity.codes_regenerated')
           OR (p_type = 'identity.recovery_used' AND n.remaining IS NOT NULL))
$$;
-- +goose StatementEnd

-- A later void or gift must not create a personal confirmation for a closed
-- participant. These writes already hold the same household lock as closure.
-- +goose StatementBegin
CREATE FUNCTION amuniva.guard_closed_participant() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
DECLARE participant uuid;
BEGIN
    IF TG_TABLE_NAME='shared_expense_allocations' THEN
        participant := NEW.user_id;
    ELSE
        participant := NEW.participant_id;
    END IF;
    IF EXISTS (SELECT FROM amuniva.users WHERE id=participant AND status='CLOSED') THEN
        RAISE EXCEPTION 'Confirmation unavailable' USING ERRCODE='AM133';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION amuniva.guard_closed_participant() FROM PUBLIC;
CREATE TRIGGER closed_allocation_guard BEFORE UPDATE OF status ON amuniva.shared_expense_allocations
    FOR EACH ROW WHEN (NEW.status='VOID_PENDING') EXECUTE FUNCTION amuniva.guard_closed_participant();
CREATE TRIGGER closed_gift_guard BEFORE INSERT ON amuniva.shared_expense_gifts
    FOR EACH ROW WHEN (NEW.requires_confirmation) EXECUTE FUNCTION amuniva.guard_closed_participant();

-- A payment must point either to its original entry or to proof that the debtor
-- was purged. A missing entry can never back a cancellable payment.
ALTER TABLE amuniva.users ADD CONSTRAINT users_purge_key UNIQUE(id,purged_at);
ALTER TABLE amuniva.household_reimbursements
    ADD COLUMN debtor_purged_at timestamptz,
    ADD CONSTRAINT reimbursement_erasure_fk FOREIGN KEY(debtor_id,debtor_purged_at)
        REFERENCES amuniva.users(id,purged_at) ON DELETE RESTRICT,
    ADD CONSTRAINT reimbursement_origin CHECK (
        (outbound_entry_id IS NOT NULL AND debtor_purged_at IS NULL) OR
        (outbound_entry_id IS NULL AND debtor_purged_at IS NOT NULL AND status IN ('CANCELLED','CONFIRMED'))),
    ALTER COLUMN outbound_entry_id DROP NOT NULL;

-- No client-controlled GUC, no disabling triggers, no table-wide lock. The
-- worker has no privileges on this private, transaction-local authorization.
CREATE TABLE amuniva.retention_scope (xid xid8 PRIMARY KEY, personal_space uuid);
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION amuniva.prevent_event_mutation() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
DECLARE personal uuid;
BEGIN
    IF current_user='amuniva_owner' AND TG_OP IN ('DELETE','UPDATE') THEN
        SELECT personal_space INTO personal FROM amuniva.retention_scope WHERE xid=pg_current_xact_id();
        IF FOUND THEN
            IF TG_OP='DELETE' THEN
                IF TG_TABLE_NAME IN ('audit_events','auth_events','account_deletion_events') THEN RETURN OLD; END IF;
                IF TG_TABLE_NAME='shared_expense_postings' THEN
                    IF OLD.personal_space_id=personal THEN RETURN OLD; END IF;
                ELSIF TG_TABLE_NAME IN ('journal_entries','journal_postings','financial_transactions',
                    'loan_payment_details','receivable_collection_details','card_installment_plans',
                    'ledger_balance_repairs','space_membership_events') THEN
                    IF OLD.space_id=personal THEN RETURN OLD; END IF;
                END IF;
            ELSIF TG_TABLE_NAME='household_reimbursement_events' THEN
                IF NEW.journal_entry_id IS NULL AND (to_jsonb(NEW)-'journal_entry_id')=(to_jsonb(OLD)-'journal_entry_id')
                   AND EXISTS (SELECT FROM amuniva.journal_entries WHERE id=OLD.journal_entry_id AND space_id=personal)
                THEN RETURN NEW; END IF;
            END IF;
        END IF;
    END IF;
    RAISE EXCEPTION '% is append-only', TG_TABLE_NAME USING ERRCODE = 'AM002';
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER deletion_events_immutable BEFORE DELETE OR UPDATE ON amuniva.account_deletion_events
    FOR EACH ROW EXECUTE FUNCTION amuniva.prevent_event_mutation();
CREATE TRIGGER deletion_events_no_truncate BEFORE TRUNCATE ON amuniva.account_deletion_events
    FOR EACH STATEMENT EXECUTE FUNCTION amuniva.prevent_event_mutation();

-- +goose StatementBegin
CREATE FUNCTION amuniva.purge_due_account() RETURNS text
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
DECLARE
    victim uuid;
    personal uuid;
    address text;
    erased timestamptz := clock_timestamp();
BEGIN
    SELECT id,email INTO victim,address FROM amuniva.users
        WHERE status='CLOSED' AND deletion_scheduled_at IS NOT NULL
          AND greatest(deletion_scheduled_at,purge_next_attempt_at)<=erased
        ORDER BY greatest(deletion_scheduled_at,purge_next_attempt_at),id LIMIT 1 FOR UPDATE SKIP LOCKED;
    IF NOT FOUND THEN RETURN 'EMPTY'; END IF;
    -- Keep the user lock outside the subtransaction. On failure only the
    -- attempt counter and next eligible time survive, never partial erasure.
    BEGIN
        SELECT id INTO STRICT personal FROM amuniva.spaces
            WHERE kind='PERSONAL' AND personal_owner_user_id=victim FOR UPDATE;
        IF EXISTS (SELECT FROM amuniva.space_memberships WHERE user_id=victim AND space_kind='HOUSEHOLD' AND status='ACTIVE')
           OR EXISTS (SELECT FROM amuniva.space_memberships m
                CROSS JOIN LATERAL amuniva.household_reimbursement_capacity(m.space_id,victim,NULL) c
                WHERE m.user_id=victim AND m.space_kind='HOUSEHOLD' AND (c.net<>0 OR c.open_count>0))
        THEN RAISE EXCEPTION 'Unresolved household relationship'; END IF;
        INSERT INTO amuniva.retention_scope VALUES (pg_current_xact_id(),personal);

        UPDATE amuniva.users SET email=gen_random_uuid()::text || '@deleted.invalid',email_verified_at=NULL,
            display_name=NULL,avatar_icon=NULL,avatar_color=NULL,preferred_locale=DEFAULT,time_zone=DEFAULT,
            week_start=DEFAULT,hide_amounts_by_default=DEFAULT,deletion_scheduled_at=NULL,
            purge_attempts=0,purge_next_attempt_at=NULL,purged_at=erased,updated_at=erased
            WHERE id=victim;
        UPDATE amuniva.household_reimbursements SET outbound_entry_id=NULL,debtor_purged_at=erased
            WHERE debtor_id=victim AND outbound_entry_id IN (SELECT id FROM amuniva.journal_entries WHERE space_id=personal);
        UPDATE amuniva.household_reimbursement_events SET journal_entry_id=NULL
            WHERE journal_entry_id IN (SELECT id FROM amuniva.journal_entries WHERE space_id=personal);
        UPDATE amuniva.shared_expense_gifts SET payer_entry_id=NULL,category_id=NULL
            WHERE payer_entry_id IN (SELECT id FROM amuniva.journal_entries WHERE space_id=personal);
        DELETE FROM amuniva.shared_expense_postings WHERE personal_space_id=personal;
        DELETE FROM amuniva.outbox_events WHERE aggregate_public_id IN (victim,personal)
            OR payload->>'space_id'=personal::text OR payload->>'recipient_id'=victim::text
            OR payload->>'subject_id'=victim::text OR payload->>'actor_id'=victim::text
            OR aggregate_public_id IN (SELECT public_id FROM amuniva.financial_transactions WHERE space_id=personal)
            OR aggregate_public_id IN (SELECT id FROM amuniva.household_invitations WHERE email=address OR invited_by_user_id=victim)
            OR event_id IN (SELECT event_id FROM amuniva.email_change_notices WHERE recipient=address)
            OR event_id IN (SELECT event_id FROM amuniva.email_changes WHERE new_email=address);
        DELETE FROM amuniva.household_invitations WHERE email=address OR invited_by_user_id=victim;
        DELETE FROM amuniva.auth_events WHERE user_id=victim;
        DELETE FROM amuniva.audit_events WHERE actor_user_id=victim OR counterparty_user_id=victim
            OR resource_id=victim OR related_resource_id=victim OR space_id=personal;
        DELETE FROM amuniva.account_deletion_events WHERE user_id=victim;
        DELETE FROM amuniva.marketing_consent_events WHERE user_id=victim;
        DELETE FROM amuniva.idempotency_records WHERE actor_user_id=victim;
        DELETE FROM amuniva.email_changes WHERE user_id=victim;
        DELETE FROM amuniva.mfa_login_challenges WHERE user_id=victim;
        DELETE FROM amuniva.mfa_recovery_codes WHERE user_id=victim;
        DELETE FROM amuniva.mfa_totp_factors WHERE user_id=victim;
        DELETE FROM amuniva.user_tokens WHERE user_id=victim;
        DELETE FROM amuniva.user_sessions WHERE user_id=victim;
        DELETE FROM amuniva.user_credentials WHERE user_id=victim;
        DELETE FROM amuniva.auth_login_throttles WHERE user_id=victim;
        DELETE FROM amuniva.obligation_occurrences WHERE space_id=personal;
        DELETE FROM amuniva.obligations WHERE space_id=personal;
        DELETE FROM amuniva.goal_contributions WHERE space_id=personal;
        DELETE FROM amuniva.goals WHERE space_id=personal;
        DELETE FROM amuniva.budget_allocations WHERE space_id=personal;
        DELETE FROM amuniva.budgets WHERE space_id=personal;
        DELETE FROM amuniva.loan_payment_details WHERE space_id=personal;
        DELETE FROM amuniva.receivable_collection_details WHERE space_id=personal;
        DELETE FROM amuniva.card_installment_plans WHERE space_id=personal;
        DELETE FROM amuniva.financial_transactions WHERE space_id=personal AND reversal_of_transaction_id IS NOT NULL;
        DELETE FROM amuniva.financial_transactions WHERE space_id=personal;
        DELETE FROM amuniva.transaction_categories WHERE space_id=personal;
        DELETE FROM amuniva.loan_details WHERE space_id=personal;
        DELETE FROM amuniva.receivable_details WHERE space_id=personal;
        DELETE FROM amuniva.credit_card_details WHERE financial_account_id IN
            (SELECT id FROM amuniva.financial_accounts WHERE space_id=personal);
        DELETE FROM amuniva.financial_accounts WHERE space_id=personal;
        DELETE FROM amuniva.journal_postings WHERE space_id=personal;
        DELETE FROM amuniva.journal_entries WHERE space_id=personal AND reversal_of_id IS NOT NULL;
        DELETE FROM amuniva.journal_entries WHERE space_id=personal;
        DELETE FROM amuniva.ledger_balance_repairs WHERE space_id=personal;
        DELETE FROM amuniva.ledger_account_balances WHERE space_id=personal;
        DELETE FROM amuniva.ledger_accounts WHERE space_id=personal;
        DELETE FROM amuniva.space_membership_events WHERE space_id=personal;
        DELETE FROM amuniva.space_memberships WHERE space_id=personal;
        DELETE FROM amuniva.spaces WHERE id=personal;
        DELETE FROM amuniva.retention_scope WHERE xid=pg_current_xact_id();
        INSERT INTO amuniva.account_deletion_events(action) VALUES ('PURGED');
    EXCEPTION WHEN query_canceled OR OTHERS THEN
        -- OTHERS alone does not catch statement_timeout (SQLSTATE 57014).
        UPDATE amuniva.users SET purge_attempts=purge_attempts+1,
            purge_next_attempt_at=clock_timestamp() + interval '1 hour' * least(24,1 << least(purge_attempts,5))
            WHERE id=victim;
        RETURN 'DEFERRED';
    END;
    RETURN 'PURGED';
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION amuniva.purge_due_account() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION amuniva.purge_due_account() TO app_worker;

-- +goose StatementBegin
CREATE FUNCTION amuniva.purge_retention() RETURNS bigint
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
DECLARE removed bigint;
BEGIN
    INSERT INTO amuniva.retention_scope(xid) VALUES (pg_current_xact_id());
    WITH auth AS (
        DELETE FROM amuniva.auth_events WHERE id IN (SELECT id FROM amuniva.auth_events
            WHERE occurred_at<now()-interval '90 days' ORDER BY occurred_at LIMIT 1000 FOR UPDATE SKIP LOCKED) RETURNING 1
    ), audit AS (
        DELETE FROM amuniva.audit_events WHERE id IN (SELECT id FROM amuniva.audit_events
            WHERE occurred_at<now()-interval '365 days' ORDER BY occurred_at LIMIT 1000 FOR UPDATE SKIP LOCKED) RETURNING 1
    ), closures AS (
        DELETE FROM amuniva.account_deletion_events WHERE id IN (SELECT id FROM amuniva.account_deletion_events
            WHERE occurred_at<now()-interval '365 days' ORDER BY occurred_at LIMIT 1000 FOR UPDATE SKIP LOCKED) RETURNING 1
    ), throttle AS (
        DELETE FROM amuniva.auth_login_throttles WHERE user_id IN (SELECT user_id FROM amuniva.auth_login_throttles
            WHERE updated_at<now()-interval '30 days' AND (locked_until IS NULL OR locked_until<now())
            ORDER BY updated_at LIMIT 1000 FOR UPDATE SKIP LOCKED) RETURNING 1
    ), dead AS (
        DELETE FROM amuniva.outbox_events WHERE id IN (SELECT id FROM amuniva.outbox_events
            WHERE dead_at<now()-interval '30 days' ORDER BY dead_at LIMIT 1000 FOR UPDATE SKIP LOCKED) RETURNING 1
    )
    SELECT (SELECT count(*) FROM auth)+(SELECT count(*) FROM audit)+(SELECT count(*) FROM closures)
        +(SELECT count(*) FROM throttle)+(SELECT count(*) FROM dead) INTO removed;
    DELETE FROM amuniva.retention_scope WHERE xid=pg_current_xact_id();
    RETURN removed;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION amuniva.purge_retention() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION amuniva.purge_retention() TO app_worker;

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION amuniva.read_personal_household_balances(p_actor uuid)
RETURNS jsonb
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
    WITH homes AS (
        SELECT space_id FROM amuniva.space_memberships
        WHERE user_id = p_actor AND space_kind = 'HOUSEHOLD'
    )
    SELECT jsonb_build_object(
        'balances', coalesce((
            SELECT jsonb_agg(jsonb_build_object(
                'householdId', homes.space_id, 'counterpartyId', capacity.counterparty_id, 'netMinor', capacity.net::bigint::text,
                'displayName', CASE WHEN counterparty.status<>'CLOSED' THEN counterparty.display_name END, 'accountDeleted', counterparty.status='CLOSED',
                'maxPayableMinor', capacity.max_payable::text,
                'openReimbursementCount', capacity.open_count,
                'canRegisterReimbursement', capacity.can_register
            ) ORDER BY homes.space_id, capacity.counterparty_id)
            FROM homes
            CROSS JOIN LATERAL amuniva.household_reimbursement_capacity(homes.space_id, p_actor, NULL) AS capacity
            JOIN amuniva.users AS counterparty ON counterparty.id = capacity.counterparty_id
            WHERE capacity.net <> 0 OR capacity.open_count > 0
        ), '[]'::jsonb),
        'reimbursements', coalesce((
            SELECT jsonb_agg(jsonb_build_object(
                'householdId', r.household_id, 'id', r.id, 'debtorId', r.debtor_id, 'creditorId', r.creditor_id,
                'displayName', CASE WHEN counterparty.status<>'CLOSED' THEN counterparty.display_name END, 'accountDeleted', counterparty.status='CLOSED',
                'amountMinor', r.amount_minor::text, 'effectiveDate', to_char(r.effective_date, 'YYYY-MM-DD'),
                'status', r.status,
                'disputeReason', (
                    SELECT event.dispute_reason FROM amuniva.household_reimbursement_events AS event
                    WHERE event.reimbursement_id = r.id AND event.status = 'DISPUTED'
                )
            ) ORDER BY r.id DESC)
            FROM (
                (SELECT * FROM amuniva.household_reimbursements
                WHERE p_actor IN (debtor_id, creditor_id) AND status IN ('PENDING_CONFIRMATION', 'DISPUTED')
                ORDER BY id DESC LIMIT 100)
                UNION ALL
                (SELECT * FROM amuniva.household_reimbursements
                 WHERE p_actor IN (debtor_id, creditor_id) AND status IN ('CONFIRMED', 'CANCELLED')
                 ORDER BY id DESC LIMIT 50)
            ) AS r
            JOIN amuniva.users AS counterparty
                ON counterparty.id = CASE WHEN r.debtor_id = p_actor THEN r.creditor_id ELSE r.debtor_id END
        ), '[]'::jsonb)
    );
$$;
-- +goose StatementEnd

-- +goose Down
SET LOCAL lock_timeout = '5s';
-- +goose StatementBegin
DO $$
BEGIN
    LOCK TABLE amuniva.users,amuniva.account_deletion_events IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT FROM amuniva.account_deletion_events) OR EXISTS
       (SELECT FROM amuniva.users WHERE deletion_scheduled_at IS NOT NULL OR purged_at IS NOT NULL)
    THEN RAISE EXCEPTION 'Deletion history requires forward migration'; END IF;
END;
$$;
-- +goose StatementEnd
DROP TRIGGER closed_allocation_guard ON amuniva.shared_expense_allocations;
DROP TRIGGER closed_gift_guard ON amuniva.shared_expense_gifts;
DROP FUNCTION amuniva.guard_closed_participant();
DROP FUNCTION amuniva.purge_due_account(),amuniva.purge_retention(),amuniva.restore_account(uuid,text,text),
    amuniva.account_deletion(uuid,boolean);
DROP TABLE amuniva.account_deletion_events,amuniva.retention_scope;
ALTER TABLE amuniva.household_reimbursements ALTER COLUMN outbound_entry_id SET NOT NULL,
    DROP CONSTRAINT reimbursement_origin,DROP CONSTRAINT reimbursement_erasure_fk,DROP COLUMN debtor_purged_at;
DROP TRIGGER idempotency_deletion_retention ON amuniva.idempotency_records;
DROP INDEX amuniva.auth_login_throttles_retention,amuniva.audit_events_deletion_space;
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION amuniva.prevent_event_mutation() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    RAISE EXCEPTION '% is append-only', TG_TABLE_NAME USING ERRCODE = 'AM002';
END;
$$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION amuniva.archive_empty_household(p_household uuid, p_actor uuid)
RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    PERFORM amuniva.lock_household(p_household);
    IF NOT EXISTS (
        SELECT 1 FROM amuniva.space_memberships
        WHERE space_id = p_household AND user_id = p_actor AND status = 'LEFT' AND role = 'ADMIN'
    ) OR EXISTS (
        SELECT 1 FROM amuniva.space_memberships WHERE space_id = p_household AND status = 'ACTIVE'
    ) THEN
        RAISE EXCEPTION 'Household unavailable' USING ERRCODE = 'AM130';
    END IF;
    UPDATE amuniva.households SET archived_at = statement_timestamp()
    WHERE space_id = p_household AND archived_at IS NULL;
    UPDATE amuniva.household_invitations
    SET status = 'REVOKED', responded_at = statement_timestamp(), updated_at = statement_timestamp()
    WHERE household_space_id = p_household AND status = 'PENDING';
END;
$$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION amuniva.mfa_notice(p_event uuid, p_user uuid, p_type text)
RETURNS TABLE(recipient text, locale text, remaining integer)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
    SELECT u.email, u.preferred_locale, coalesce(n.remaining,0)
    FROM amuniva.outbox_events e
    JOIN amuniva.users u ON u.id = e.aggregate_public_id
    LEFT JOIN amuniva.mfa_recovery_notices n ON n.event_id = e.event_id
    WHERE e.event_id = p_event AND e.aggregate_type = 'user'
      AND e.event_type = p_type AND u.id = p_user AND u.status = 'ACTIVE'
      AND e.payload = jsonb_build_object('user_id', u.id::text)
      AND e.claimed_until > statement_timestamp() AND e.processed_at IS NULL AND e.dead_at IS NULL
      AND (p_type IN ('identity.totp_enabled','identity.totp_disabled','identity.codes_regenerated')
           OR (p_type = 'identity.recovery_used' AND n.remaining IS NOT NULL))
$$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION amuniva.read_personal_household_balances(p_actor uuid)
RETURNS jsonb
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
    WITH homes AS (
        SELECT space_id FROM amuniva.space_memberships
        WHERE user_id = p_actor AND space_kind = 'HOUSEHOLD'
    )
    SELECT jsonb_build_object(
        'balances', coalesce((
            SELECT jsonb_agg(jsonb_build_object(
                'householdId', homes.space_id, 'counterpartyId', capacity.counterparty_id, 'netMinor', capacity.net::bigint::text,
                'displayName', counterparty.display_name,
                'maxPayableMinor', capacity.max_payable::text,
                'openReimbursementCount', capacity.open_count,
                'canRegisterReimbursement', capacity.can_register
            ) ORDER BY homes.space_id, capacity.counterparty_id)
            FROM homes
            CROSS JOIN LATERAL amuniva.household_reimbursement_capacity(homes.space_id, p_actor, NULL) AS capacity
            JOIN amuniva.users AS counterparty ON counterparty.id = capacity.counterparty_id
            WHERE capacity.net <> 0 OR capacity.open_count > 0
        ), '[]'::jsonb),
        'reimbursements', coalesce((
            SELECT jsonb_agg(jsonb_build_object(
                'householdId', r.household_id, 'id', r.id, 'debtorId', r.debtor_id, 'creditorId', r.creditor_id,
                'displayName', counterparty.display_name,
                'amountMinor', r.amount_minor::text, 'effectiveDate', to_char(r.effective_date, 'YYYY-MM-DD'),
                'status', r.status,
                'disputeReason', (
                    SELECT event.dispute_reason FROM amuniva.household_reimbursement_events AS event
                    WHERE event.reimbursement_id = r.id AND event.status = 'DISPUTED'
                )
            ) ORDER BY r.id DESC)
            FROM (
                (SELECT * FROM amuniva.household_reimbursements
                WHERE p_actor IN (debtor_id, creditor_id) AND status IN ('PENDING_CONFIRMATION', 'DISPUTED')
                ORDER BY id DESC LIMIT 100)
                UNION ALL
                (SELECT * FROM amuniva.household_reimbursements
                 WHERE p_actor IN (debtor_id, creditor_id) AND status IN ('CONFIRMED', 'CANCELLED')
                 ORDER BY id DESC LIMIT 50)
            ) AS r
            JOIN amuniva.users AS counterparty
                ON counterparty.id = CASE WHEN r.debtor_id = p_actor THEN r.creditor_id ELSE r.debtor_id END
        ), '[]'::jsonb)
    );
$$;
-- +goose StatementEnd
ALTER TABLE amuniva.users DROP COLUMN purge_next_attempt_at,DROP COLUMN purge_attempts,
    DROP COLUMN deletion_scheduled_at,DROP COLUMN purged_at;
