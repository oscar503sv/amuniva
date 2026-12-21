-- +goose Up
SET LOCAL lock_timeout = '5s';

-- Extend the installed allowlist, including actions from intervening migrations.
-- +goose StatementBegin
DO $$
DECLARE allowed text;
BEGIN
    SELECT pg_get_expr(conbin, conrelid) INTO STRICT allowed FROM pg_constraint
    WHERE conrelid = 'amuniva.audit_events'::regclass AND conname = 'audit_events_action_check';
    ALTER TABLE amuniva.audit_events DROP CONSTRAINT audit_events_action_check;
    EXECUTE format('ALTER TABLE amuniva.audit_events ADD CONSTRAINT audit_events_action_check
        CHECK ((%s) OR action = %L)', allowed, 'DATA_EXPORTED');
END;
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION amuniva.export_notice(p_event uuid, p_user uuid)
RETURNS TABLE(recipient text, locale text)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
    SELECT u.email, u.preferred_locale FROM amuniva.outbox_events e
    JOIN amuniva.users u ON u.id = e.aggregate_public_id
    WHERE e.event_id = p_event AND e.aggregate_type = 'user'
      AND e.event_type = 'identity.data_exported' AND u.id = p_user AND u.status = 'ACTIVE'
      AND e.payload = jsonb_build_object('user_id', u.id::text)
      AND e.claimed_until > statement_timestamp() AND e.processed_at IS NULL AND e.dead_at IS NULL
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION amuniva.export_notice(uuid,uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION amuniva.export_notice(uuid,uuid) TO app_worker;

-- These projections deliberately grant no table access. Every row belongs to
-- the actor. Only personal journal links survive the joins.
-- +goose StatementBegin
CREATE FUNCTION amuniva.export_consents(p_actor uuid)
RETURNS TABLE(granted boolean, recorded_at timestamptz, source text, text_version text)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
    SELECT c.granted, c.recorded_at, c.source, c.text_version
    FROM amuniva.marketing_consent_events c WHERE c.user_id = p_actor ORDER BY c.id
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION amuniva.export_shared_entries(p_actor uuid)
RETURNS TABLE(expense_id uuid, entry_id uuid, category_id uuid, consumption_minor bigint, funded_minor bigint)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
    WITH links AS (
        SELECT p.expense_id, p.personal_space_id, p.journal_entry_id, p.category_id
        FROM amuniva.shared_expense_postings p WHERE p.actor_user_id = p_actor
        UNION ALL
        -- A waived share is a separate expense in the payer's book.
        SELECT g.expense_id, j.space_id, j.id, g.category_id
        FROM amuniva.shared_expense_gifts g
        JOIN amuniva.journal_entries j ON j.id = g.payer_entry_id
        WHERE j.created_by_user_id = p_actor
    )
    SELECT e.public_id, j.public_id, c.public_id,
           coalesce(sum(p.debit_minor - p.credit_minor) FILTER (WHERE l.system_key = 'EXPENSE'),0)::bigint,
           coalesce(sum(p.credit_minor - p.debit_minor) FILTER (WHERE a.id IS NOT NULL),0)::bigint
    FROM links x
    JOIN amuniva.spaces s ON s.id = x.personal_space_id AND s.personal_owner_user_id = p_actor
    JOIN amuniva.shared_expenses e ON e.id = x.expense_id
    JOIN amuniva.journal_entries j ON j.space_id = s.id AND (j.id = x.journal_entry_id OR j.reversal_of_id = x.journal_entry_id)
    JOIN amuniva.journal_postings p ON p.journal_entry_id = j.id
    JOIN amuniva.ledger_accounts l ON l.id = p.ledger_account_id AND l.space_id = s.id
    LEFT JOIN amuniva.financial_accounts a ON a.ledger_account_id = l.id AND a.space_id = s.id
    LEFT JOIN amuniva.transaction_categories c ON c.id = x.category_id AND c.space_id = s.id
    GROUP BY e.public_id, j.public_id, c.public_id
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION amuniva.export_reimbursements(p_actor uuid)
RETURNS TABLE(id uuid, household_id uuid, debtor_member uuid, creditor_member uuid, amount_minor bigint,
              offset_minor bigint, effective_date date, status text)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
    SELECT r.id, r.household_id, r.debtor_id, r.creditor_id, r.amount_minor, r.offset_minor, r.effective_date, r.status
    FROM amuniva.household_reimbursements r WHERE p_actor IN (r.debtor_id,r.creditor_id)
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION amuniva.export_payment_events(p_actor uuid)
RETURNS TABLE(reimbursement_id uuid, actor_member uuid, status text, created_at timestamptz, dispute_reason text, entry_id uuid)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
    SELECT r.id, e.actor_id, e.status, e.created_at, e.dispute_reason, j.public_id
    FROM amuniva.household_reimbursements r
    JOIN amuniva.household_reimbursement_events e ON e.reimbursement_id = r.id
    LEFT JOIN amuniva.journal_entries j ON j.id = e.journal_entry_id AND j.created_by_user_id = p_actor
    WHERE p_actor IN (r.debtor_id,r.creditor_id)
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION amuniva.export_applications(p_actor uuid)
RETURNS TABLE(reimbursement_id uuid, expense_id uuid, participant_member uuid, amount_minor bigint)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
    SELECT r.id, e.public_id, a.participant_id, a.amount_minor
    FROM amuniva.household_reimbursements r
    JOIN amuniva.household_reimbursement_applications a ON a.reimbursement_id = r.id
    JOIN amuniva.shared_expenses e ON e.id = a.expense_id AND e.space_id = r.household_id
    WHERE p_actor IN (r.debtor_id,r.creditor_id) AND p_actor IN (a.participant_id,e.payer_user_id)
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION amuniva.export_settlements(p_actor uuid)
RETURNS TABLE(household_id uuid, counterparty_member uuid, net_minor bigint, max_payable_minor bigint)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
    SELECT m.space_id, c.counterparty_id, c.net::bigint, c.max_payable::bigint
    FROM amuniva.space_memberships m
    CROSS JOIN LATERAL amuniva.household_reimbursement_capacity(m.space_id, p_actor, NULL) c
    WHERE m.user_id = p_actor AND m.space_kind = 'HOUSEHOLD' AND (c.net <> 0 OR c.open_count > 0)
$$;
-- +goose StatementEnd

REVOKE ALL ON FUNCTION amuniva.export_consents(uuid), amuniva.export_shared_entries(uuid),
    amuniva.export_reimbursements(uuid), amuniva.export_payment_events(uuid),
    amuniva.export_applications(uuid), amuniva.export_settlements(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION amuniva.export_consents(uuid), amuniva.export_shared_entries(uuid),
    amuniva.export_reimbursements(uuid), amuniva.export_payment_events(uuid),
    amuniva.export_applications(uuid), amuniva.export_settlements(uuid) TO app_runtime;

-- +goose Down
SET LOCAL lock_timeout = '5s';
-- Fail closed if an export has already been authorized. Keep other actions.
-- +goose StatementBegin
DO $$
DECLARE allowed text;
BEGIN
    SELECT pg_get_expr(conbin, conrelid) INTO STRICT allowed FROM pg_constraint
    WHERE conrelid = 'amuniva.audit_events'::regclass AND conname = 'audit_events_action_check';
    ALTER TABLE amuniva.audit_events DROP CONSTRAINT audit_events_action_check;
    EXECUTE format('ALTER TABLE amuniva.audit_events ADD CONSTRAINT audit_events_action_check
        CHECK ((%s) AND action <> %L)', allowed, 'DATA_EXPORTED');
END;
$$;
-- +goose StatementEnd
DROP FUNCTION amuniva.export_notice(uuid,uuid), amuniva.export_consents(uuid),
    amuniva.export_shared_entries(uuid), amuniva.export_reimbursements(uuid),
    amuniva.export_payment_events(uuid), amuniva.export_applications(uuid), amuniva.export_settlements(uuid);
