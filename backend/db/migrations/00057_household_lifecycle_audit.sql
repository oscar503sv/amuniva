-- +goose Up
SET LOCAL lock_timeout = '5s';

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
        'RECEIVABLE_DETAILS_UPDATED',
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
        'OCCURRENCE_REMINDER_SNOOZED',
        'GOAL_CREATED', 'GOAL_UPDATED', 'GOAL_ARCHIVED', 'GOAL_REACTIVATED', 'GOAL_CONTRIBUTION_VOIDED',
        'HOUSEHOLD_CREATED', 'HOUSEHOLD_RENAMED', 'HOUSEHOLD_MEMBER_ROLE_CHANGED', 'HOUSEHOLD_MEMBER_REMOVED',
        'HOUSEHOLD_INVITATION_CREATED', 'HOUSEHOLD_INVITATION_RESENT', 'HOUSEHOLD_INVITATION_REVOKED',
        'HOUSEHOLD_INVITATION_ACCEPTED', 'HOUSEHOLD_INVITATION_DECLINED',
        'HOUSEHOLD_DEFAULT_SPLIT_UPDATED', 'SHARED_EXPENSE_REGISTERED',
        'SHARED_EXPENSE_PAYER_CONFIRMED', 'SHARED_EXPENSE_PAYER_REJECTED',
        'SHARED_EXPENSE_ALLOCATION_ACCEPTED', 'SHARED_EXPENSE_ALLOCATION_REJECTED',
        'SHARED_EXPENSE_VOID_REQUESTED', 'SHARED_EXPENSE_ALLOCATION_VOID_CONFIRMED',
        'HOUSEHOLD_REIMBURSEMENT_REGISTERED', 'HOUSEHOLD_REIMBURSEMENT_CONFIRMED',
        'HOUSEHOLD_REIMBURSEMENT_DISPUTED', 'HOUSEHOLD_REIMBURSEMENT_CANCELLED',
        'SHARED_EXPENSE_GIFT_MARKED', 'SHARED_EXPENSE_GIFT_CONFIRMED',
        'SHARED_EXPENSE_ADMIN_CLOSED', 'SHARED_EXPENSE_ADMIN_VOID_CONFIRMED',
        'SHARED_EXPENSE_ADJUSTMENT_REGISTERED', 'HOUSEHOLD_MEMBER_LEFT'
    ));

ALTER TABLE amuniva.audit_events
    DROP CONSTRAINT audit_events_resource_type_check,
    ADD CONSTRAINT audit_events_resource_type_check CHECK (resource_type IN (
        'USER', 'FINANCIAL_ACCOUNT', 'FINANCIAL_TRANSACTION', 'BUDGET', 'OBLIGATION',
        'OBLIGATION_OCCURRENCE', 'GOAL', 'GOAL_CONTRIBUTION', 'HOUSEHOLD', 'HOUSEHOLD_MEMBER',
        'HOUSEHOLD_INVITATION', 'SHARED_EXPENSE', 'HOUSEHOLD_REIMBURSEMENT'
    ));

ALTER TABLE amuniva.audit_events
    ADD COLUMN counterparty_user_id uuid,
    ADD COLUMN related_resource_id uuid;

-- +goose StatementBegin
CREATE FUNCTION amuniva.audit_household_lifecycle() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    event_action text;
    resource_kind text := 'SHARED_EXPENSE';
    resource_key uuid;
    household_key uuid;
    actor_key uuid;
    counterparty_key uuid;
    related_key uuid;
    expense_key bigint;
BEGIN
    CASE TG_TABLE_NAME
        WHEN 'household_reimbursement_events' THEN
            event_action := CASE NEW.status
                WHEN 'PENDING_CONFIRMATION' THEN 'HOUSEHOLD_REIMBURSEMENT_REGISTERED'
                WHEN 'CONFIRMED' THEN 'HOUSEHOLD_REIMBURSEMENT_CONFIRMED'
                WHEN 'DISPUTED' THEN 'HOUSEHOLD_REIMBURSEMENT_DISPUTED'
                WHEN 'CANCELLED' THEN 'HOUSEHOLD_REIMBURSEMENT_CANCELLED'
            END;
            actor_key := NEW.actor_id;
            resource_kind := 'HOUSEHOLD_REIMBURSEMENT';
            resource_key := NEW.reimbursement_id;
            SELECT household_id, CASE WHEN debtor_id = actor_key THEN creditor_id ELSE debtor_id END
            INTO STRICT household_key, counterparty_key
            FROM amuniva.household_reimbursements WHERE id = resource_key;
        WHEN 'shared_expense_gifts' THEN
            expense_key := NEW.expense_id;
            IF TG_OP = 'INSERT' THEN
                event_action := 'SHARED_EXPENSE_GIFT_MARKED';
                actor_key := NEW.marked_by;
                counterparty_key := NEW.participant_id;
            ELSE
                event_action := 'SHARED_EXPENSE_GIFT_CONFIRMED';
                actor_key := NEW.participant_id;
                counterparty_key := NEW.marked_by;
            END IF;
        WHEN 'shared_expense_admin_closures' THEN
            expense_key := NEW.expense_id;
            actor_key := NEW.admin_id;
            event_action := 'SHARED_EXPENSE_ADMIN_CLOSED';
        WHEN 'shared_expense_admin_reversals' THEN
            expense_key := NEW.expense_id;
            actor_key := NEW.participant_id;
            event_action := 'SHARED_EXPENSE_ADMIN_VOID_CONFIRMED';
            SELECT admin_id INTO STRICT counterparty_key
            FROM amuniva.shared_expense_admin_closures WHERE expense_id = expense_key;
        WHEN 'shared_expense_adjustments' THEN
            expense_key := NEW.expense_id;
            event_action := 'SHARED_EXPENSE_ADJUSTMENT_REGISTERED';
            SELECT public_id INTO STRICT related_key FROM amuniva.shared_expenses WHERE id = NEW.original_id;
            SELECT payer_user_id INTO STRICT actor_key FROM amuniva.shared_expenses WHERE id = expense_key;
        WHEN 'space_membership_events' THEN
            event_action := 'HOUSEHOLD_MEMBER_LEFT';
            resource_kind := 'HOUSEHOLD_MEMBER';
            resource_key := NEW.user_id;
            household_key := NEW.space_id;
            actor_key := NEW.actor_user_id;
    END CASE;
    IF expense_key IS NOT NULL THEN
        SELECT public_id, space_id INTO STRICT resource_key, household_key
        FROM amuniva.shared_expenses WHERE id = expense_key;
    END IF;
    INSERT INTO amuniva.audit_events
        (action, resource_type, resource_id, space_id, actor_user_id, counterparty_user_id, related_resource_id)
    VALUES (event_action, resource_kind, resource_key, household_key, actor_key, counterparty_key, related_key);
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION amuniva.audit_household_lifecycle() FROM PUBLIC;
CREATE TRIGGER audit_reimbursement_event AFTER INSERT ON amuniva.household_reimbursement_events
    FOR EACH ROW EXECUTE FUNCTION amuniva.audit_household_lifecycle();
CREATE TRIGGER audit_expense_gift_marked AFTER INSERT ON amuniva.shared_expense_gifts
    FOR EACH ROW EXECUTE FUNCTION amuniva.audit_household_lifecycle();
CREATE TRIGGER audit_expense_gift_confirmed AFTER UPDATE OF confirmed_at ON amuniva.shared_expense_gifts
    FOR EACH ROW WHEN (OLD.confirmed_at IS NULL AND NEW.confirmed_at IS NOT NULL)
    EXECUTE FUNCTION amuniva.audit_household_lifecycle();
CREATE TRIGGER audit_expense_admin_closed AFTER INSERT ON amuniva.shared_expense_admin_closures
    FOR EACH ROW EXECUTE FUNCTION amuniva.audit_household_lifecycle();
CREATE TRIGGER audit_expense_admin_void_confirmed AFTER UPDATE OF confirmed_at ON amuniva.shared_expense_admin_reversals
    FOR EACH ROW WHEN (OLD.confirmed_at IS NULL AND NEW.confirmed_at IS NOT NULL)
    EXECUTE FUNCTION amuniva.audit_household_lifecycle();
CREATE TRIGGER audit_expense_adjusted AFTER INSERT ON amuniva.shared_expense_adjustments
    FOR EACH ROW EXECUTE FUNCTION amuniva.audit_household_lifecycle();
CREATE TRIGGER audit_household_left AFTER INSERT ON amuniva.space_membership_events
    FOR EACH ROW WHEN (NEW.event_type = 'LEFT') EXECUTE FUNCTION amuniva.audit_household_lifecycle();

-- +goose StatementBegin
CREATE FUNCTION amuniva.guard_household_lifecycle_reversal() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    IF EXISTS (
        SELECT 1 FROM amuniva.household_reimbursements
        WHERE outbound_entry_id = NEW.reversal_of_id
          AND (status <> 'CANCELLED' OR debtor_id <> NEW.created_by_user_id)
    ) OR EXISTS (
        SELECT 1 FROM amuniva.household_reimbursement_events
        WHERE journal_entry_id = NEW.reversal_of_id AND status = 'CONFIRMED'
    ) OR EXISTS (
        SELECT 1 FROM amuniva.shared_expense_gifts AS gift
        JOIN amuniva.shared_expenses AS expense ON expense.id = gift.expense_id
        WHERE gift.payer_entry_id = NEW.reversal_of_id
          AND (expense.status NOT IN ('VOIDING', 'VOIDED') OR gift.marked_by <> NEW.created_by_user_id)
    ) THEN
        RAISE EXCEPTION 'Use the household command to reverse this entry' USING ERRCODE = 'AM131';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION amuniva.guard_household_lifecycle_reversal() FROM PUBLIC;
CREATE TRIGGER journal_entries_guard_household_lifecycle_reversal BEFORE INSERT ON amuniva.journal_entries
    FOR EACH ROW WHEN (NEW.reversal_of_id IS NOT NULL) EXECUTE FUNCTION amuniva.guard_household_lifecycle_reversal();

-- +goose Down
-- Restoring the original checks stops atomically if EP-09 audit history exists.
SET LOCAL lock_timeout = '5s';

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
        'RECEIVABLE_DETAILS_UPDATED',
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
        'OCCURRENCE_REMINDER_SNOOZED',
        'GOAL_CREATED', 'GOAL_UPDATED', 'GOAL_ARCHIVED', 'GOAL_REACTIVATED', 'GOAL_CONTRIBUTION_VOIDED',
        'HOUSEHOLD_CREATED', 'HOUSEHOLD_RENAMED', 'HOUSEHOLD_MEMBER_ROLE_CHANGED', 'HOUSEHOLD_MEMBER_REMOVED',
        'HOUSEHOLD_INVITATION_CREATED', 'HOUSEHOLD_INVITATION_RESENT', 'HOUSEHOLD_INVITATION_REVOKED',
        'HOUSEHOLD_INVITATION_ACCEPTED', 'HOUSEHOLD_INVITATION_DECLINED',
        'HOUSEHOLD_DEFAULT_SPLIT_UPDATED', 'SHARED_EXPENSE_REGISTERED',
        'SHARED_EXPENSE_PAYER_CONFIRMED', 'SHARED_EXPENSE_PAYER_REJECTED',
        'SHARED_EXPENSE_ALLOCATION_ACCEPTED', 'SHARED_EXPENSE_ALLOCATION_REJECTED',
        'SHARED_EXPENSE_VOID_REQUESTED', 'SHARED_EXPENSE_ALLOCATION_VOID_CONFIRMED'
    ));

ALTER TABLE amuniva.audit_events
    DROP CONSTRAINT audit_events_resource_type_check,
    ADD CONSTRAINT audit_events_resource_type_check CHECK (resource_type IN (
        'USER', 'FINANCIAL_ACCOUNT', 'FINANCIAL_TRANSACTION', 'BUDGET', 'OBLIGATION',
        'OBLIGATION_OCCURRENCE', 'GOAL', 'GOAL_CONTRIBUTION', 'HOUSEHOLD', 'HOUSEHOLD_MEMBER',
        'HOUSEHOLD_INVITATION', 'SHARED_EXPENSE'
    ));

DROP TRIGGER journal_entries_guard_household_lifecycle_reversal ON amuniva.journal_entries;
DROP FUNCTION amuniva.guard_household_lifecycle_reversal();
DROP TRIGGER audit_household_left ON amuniva.space_membership_events;
DROP TRIGGER audit_expense_adjusted ON amuniva.shared_expense_adjustments;
DROP TRIGGER audit_expense_admin_void_confirmed ON amuniva.shared_expense_admin_reversals;
DROP TRIGGER audit_expense_admin_closed ON amuniva.shared_expense_admin_closures;
DROP TRIGGER audit_expense_gift_confirmed ON amuniva.shared_expense_gifts;
DROP TRIGGER audit_expense_gift_marked ON amuniva.shared_expense_gifts;
DROP TRIGGER audit_reimbursement_event ON amuniva.household_reimbursement_events;
DROP FUNCTION amuniva.audit_household_lifecycle();
ALTER TABLE amuniva.audit_events DROP COLUMN counterparty_user_id, DROP COLUMN related_resource_id;
