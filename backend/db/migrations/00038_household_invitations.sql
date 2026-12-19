-- +goose Up
-- AMU-052/053: household invitation delivery, resend and response audit.
SET LOCAL lock_timeout = '5s';

-- Tokens are derived and hashed by the worker, matching user email tokens.
-- The API creates a PENDING invitation without a token hash; the worker stores
-- the SHA-256 digest once, and only through issue_household_invitation.
ALTER TABLE amuniva.household_invitations
    ALTER COLUMN token_hash DROP NOT NULL;
ALTER TABLE amuniva.household_invitations
    DROP CONSTRAINT household_invitations_token_hash_check,
    ADD CONSTRAINT household_invitations_token_hash_check
        CHECK (token_hash IS NULL OR octet_length(token_hash) = 32);

-- The runtime never supplies token_hash: the worker writes it through
-- issue_household_invitation. Replace the table-level INSERT grant inherited
-- from 00001 with explicit column grants used by the application.
REVOKE INSERT ON amuniva.household_invitations FROM app_runtime;
GRANT INSERT (household_space_id, email, invited_by_user_id, expires_at)
    ON amuniva.household_invitations TO app_runtime;

DROP TRIGGER household_invitations_prevent_immutable_columns ON amuniva.household_invitations;
CREATE TRIGGER household_invitations_prevent_immutable_columns BEFORE UPDATE ON amuniva.household_invitations
    FOR EACH ROW EXECUTE FUNCTION amuniva.prevent_immutable_columns(
        'id', 'household_space_id', 'email', 'invited_by_user_id', 'created_at', 'expires_at'
    );

-- The runtime still has no UPDATE grant on token_hash. The worker writes the
-- digest once from NULL through a SECURITY DEFINER function; once present it
-- can never change (AM001).
-- +goose StatementBegin
CREATE FUNCTION amuniva.prevent_household_invitation_token_mutation() RETURNS trigger
LANGUAGE plpgsql SECURITY INVOKER SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    IF OLD.token_hash IS NOT NULL AND OLD.token_hash IS DISTINCT FROM NEW.token_hash THEN
        RAISE EXCEPTION 'immutable column %.token_hash', TG_TABLE_NAME USING ERRCODE = 'AM001';
    END IF;
    IF OLD.token_hash IS NULL AND NEW.token_hash IS NOT NULL AND current_user <> 'amuniva_owner' THEN
        RAISE EXCEPTION 'immutable column %.token_hash', TG_TABLE_NAME USING ERRCODE = 'AM001';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd

REVOKE ALL ON FUNCTION amuniva.prevent_household_invitation_token_mutation() FROM PUBLIC;
CREATE TRIGGER household_invitations_prevent_token_hash_mutation BEFORE UPDATE ON amuniva.household_invitations
    FOR EACH ROW EXECUTE FUNCTION amuniva.prevent_household_invitation_token_mutation();

CREATE INDEX household_invitations_household_email_created_idx
    ON amuniva.household_invitations (household_space_id, email, created_at DESC);
CREATE INDEX household_invitations_pending_email_lookup_idx
    ON amuniva.household_invitations (email, created_at, id)
    WHERE status = 'PENDING';

-- Resolve recipient, locale and invitation labels only for the outbox event
-- currently claimed by the worker. Retries reuse the same derived token hash.
-- +goose StatementBegin
CREATE FUNCTION amuniva.issue_household_invitation(
    p_event_id uuid, p_invitation_id uuid, p_token_hash bytea
)
RETURNS TABLE (
    recipient text, locale text, expires_at timestamptz,
    household_name text, inviter_name text, should_send boolean
)
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    invitation amuniva.household_invitations%ROWTYPE;
    event_created_at timestamptz;
    household text;
    inviter_display text;
    inviter_locale text;
    account_locale text;
    issued_at timestamptz;
BEGIN
    IF octet_length(p_token_hash) IS DISTINCT FROM 32 THEN
        RAISE EXCEPTION 'invalid token hash length' USING ERRCODE = '22023';
    END IF;
    recipient := NULL;
    locale := NULL;
    expires_at := NULL;
    household_name := NULL;
    inviter_name := NULL;
    should_send := false;

    SELECT e.created_at INTO event_created_at FROM amuniva.outbox_events AS e
        WHERE e.event_id = p_event_id AND e.event_type = 'household.invitation.requested'
          AND e.aggregate_type = 'household_invitation' AND e.aggregate_public_id = p_invitation_id
          AND e.payload = jsonb_build_object('invitation_id', p_invitation_id::text)
          AND e.claimed_until > statement_timestamp() AND e.processed_at IS NULL AND e.dead_at IS NULL
          AND e.created_at >= statement_timestamp() - interval '7 days';
    IF NOT FOUND THEN
        RETURN NEXT;
        RETURN;
    END IF;

    SELECT i.* INTO invitation FROM amuniva.household_invitations AS i
        WHERE i.id = p_invitation_id
        FOR NO KEY UPDATE;
    IF NOT FOUND THEN
        RETURN NEXT;
        RETURN;
    END IF;
    issued_at := clock_timestamp();
    IF invitation.status <> 'PENDING' OR invitation.expires_at <= issued_at THEN
        RETURN NEXT;
        RETURN;
    END IF;
    IF invitation.token_hash IS NOT NULL AND invitation.token_hash <> p_token_hash THEN
        RETURN NEXT;
        RETURN;
    END IF;
    IF invitation.token_hash IS NULL THEN
        UPDATE amuniva.household_invitations AS i
            SET token_hash = p_token_hash, updated_at = issued_at
            WHERE i.id = p_invitation_id;
    END IF;

    SELECT s.name INTO household FROM amuniva.spaces AS s
        WHERE s.id = invitation.household_space_id AND s.kind = 'HOUSEHOLD';
    SELECT u.display_name, u.preferred_locale INTO inviter_display, inviter_locale
        FROM amuniva.users AS u WHERE u.id = invitation.invited_by_user_id;
    SELECT u.preferred_locale INTO account_locale
        FROM amuniva.users AS u
        WHERE u.email = invitation.email AND u.status = 'ACTIVE'
        LIMIT 1;

    recipient := invitation.email;
    locale := coalesce(
        CASE WHEN account_locale IN ('es', 'en') THEN account_locale END,
        CASE WHEN inviter_locale IN ('es', 'en') THEN inviter_locale END,
        'es'
    );
    expires_at := invitation.expires_at;
    household_name := household;
    inviter_name := coalesce(inviter_display, '');
    should_send := true;
    RETURN NEXT;
END;
$$;
-- +goose StatementEnd

REVOKE ALL ON FUNCTION amuniva.issue_household_invitation(uuid, uuid, bytea) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION amuniva.issue_household_invitation(uuid, uuid, bytea) TO app_worker;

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
        'HOUSEHOLD_INVITATION_ACCEPTED', 'HOUSEHOLD_INVITATION_DECLINED'
    ));

ALTER TABLE amuniva.audit_events
    DROP CONSTRAINT audit_events_resource_type_check,
    ADD CONSTRAINT audit_events_resource_type_check CHECK (resource_type IN (
        'USER', 'FINANCIAL_ACCOUNT', 'FINANCIAL_TRANSACTION', 'BUDGET', 'OBLIGATION',
        'OBLIGATION_OCCURRENCE', 'GOAL', 'GOAL_CONTRIBUTION', 'HOUSEHOLD', 'HOUSEHOLD_MEMBER',
        'HOUSEHOLD_INVITATION'
    ));

-- +goose Down
-- Safe rollback for development and CI. Restoring token_hash NOT NULL fails
-- atomically if any invitation was created without a worker-issued hash.
-- Restoring the audit checks fails atomically if new invitation events exist;
-- in a deployed environment keep the schema and correct forward.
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
        'HOUSEHOLD_CREATED', 'HOUSEHOLD_RENAMED', 'HOUSEHOLD_MEMBER_ROLE_CHANGED', 'HOUSEHOLD_MEMBER_REMOVED'
    ));

ALTER TABLE amuniva.audit_events
    DROP CONSTRAINT audit_events_resource_type_check,
    ADD CONSTRAINT audit_events_resource_type_check CHECK (resource_type IN (
        'USER', 'FINANCIAL_ACCOUNT', 'FINANCIAL_TRANSACTION', 'BUDGET', 'OBLIGATION',
        'OBLIGATION_OCCURRENCE', 'GOAL', 'GOAL_CONTRIBUTION', 'HOUSEHOLD', 'HOUSEHOLD_MEMBER'
    ));

DROP FUNCTION amuniva.issue_household_invitation(uuid, uuid, bytea);

DROP INDEX amuniva.household_invitations_pending_email_lookup_idx;
DROP INDEX amuniva.household_invitations_household_email_created_idx;

DROP TRIGGER household_invitations_prevent_token_hash_mutation ON amuniva.household_invitations;
DROP FUNCTION amuniva.prevent_household_invitation_token_mutation();

DROP TRIGGER household_invitations_prevent_immutable_columns ON amuniva.household_invitations;
CREATE TRIGGER household_invitations_prevent_immutable_columns BEFORE UPDATE ON amuniva.household_invitations
    FOR EACH ROW EXECUTE FUNCTION amuniva.prevent_immutable_columns(
        'id', 'household_space_id', 'email', 'invited_by_user_id', 'token_hash', 'created_at', 'expires_at'
    );

ALTER TABLE amuniva.household_invitations
    DROP CONSTRAINT household_invitations_token_hash_check,
    ADD CONSTRAINT household_invitations_token_hash_check CHECK (octet_length(token_hash) = 32);
ALTER TABLE amuniva.household_invitations
    ALTER COLUMN token_hash SET NOT NULL;

REVOKE INSERT (household_space_id, email, invited_by_user_id, expires_at)
    ON amuniva.household_invitations FROM app_runtime;
GRANT INSERT ON amuniva.household_invitations TO app_runtime;
