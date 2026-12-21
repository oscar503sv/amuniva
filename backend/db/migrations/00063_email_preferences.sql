-- +goose Up
SET LOCAL lock_timeout = '5s';
ALTER TABLE amuniva.users
    ADD COLUMN household_emails boolean NOT NULL DEFAULT true,
    ADD COLUMN marketing_emails boolean NOT NULL DEFAULT false;
GRANT SELECT (household_emails, marketing_emails), UPDATE (household_emails, marketing_emails)
    ON amuniva.users TO app_runtime;

-- Existing history never triggers deliveries. No volatile default or backfill.
ALTER TABLE amuniva.space_membership_events ADD COLUMN notice_id uuid;
CREATE UNIQUE INDEX membership_notice_id_idx ON amuniva.space_membership_events(notice_id) WHERE notice_id IS NOT NULL;

-- Append-only evidence, including withdrawal. No application role can read it.
CREATE TABLE amuniva.marketing_consent_events (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id uuid NOT NULL REFERENCES amuniva.users(id) ON DELETE RESTRICT,
    granted boolean NOT NULL,
    recorded_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    source text NOT NULL CHECK (source IN ('profile', 'unsubscribe')),
    text_version text NOT NULL,
    CHECK (NOT granted OR source = 'profile')
);
GRANT INSERT (user_id, granted, source, text_version) ON amuniva.marketing_consent_events TO app_runtime;
CREATE INDEX marketing_consent_user_idx ON amuniva.marketing_consent_events(user_id, id);

-- +goose StatementBegin
CREATE FUNCTION amuniva.household_email(p_event uuid, p_space uuid)
RETURNS TABLE(recipient_id uuid, recipient text, locale text, household_name text,
              member_name text, action text, personal boolean, enabled boolean)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
    SELECT u.id, u.email, u.preferred_locale, s.name, coalesce(subject.display_name, ''),
           change.event_type, u.id = subject.id, u.household_emails
    FROM amuniva.outbox_events e
    JOIN amuniva.spaces s ON s.id = e.aggregate_public_id AND s.kind = 'HOUSEHOLD'
    JOIN amuniva.space_membership_events change ON change.space_id = s.id
        AND change.notice_id = (e.payload->>'notice_id')::uuid AND change.event_type IN ('JOINED','REJOINED','LEFT','REMOVED')
        AND change.user_id = (e.payload->>'subject_id')::uuid
    JOIN amuniva.users subject ON subject.id = change.user_id
    JOIN amuniva.space_memberships m ON m.space_id = s.id AND m.space_kind = 'HOUSEHOLD'
        AND m.user_id = (e.payload->>'recipient_id')::uuid
    JOIN amuniva.users u ON u.id = m.user_id AND u.status = 'ACTIVE' AND u.email_verified_at IS NOT NULL
    WHERE e.event_id = p_event AND s.id = p_space AND e.aggregate_type = 'household'
      AND e.event_type = 'household.membership.notice'
      AND e.claimed_until > statement_timestamp() AND e.processed_at IS NULL AND e.dead_at IS NULL
      AND (m.status = 'ACTIVE' OR (u.id = subject.id AND change.event_type IN ('LEFT','REMOVED')))
      AND NOT EXISTS (SELECT FROM amuniva.space_membership_events later
                      WHERE later.membership_id = m.id AND later.id > change.id
                        AND later.event_type IN ('LEFT','REMOVED','REJOINED'))
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION amuniva.household_email(uuid,uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION amuniva.household_email(uuid,uuid) TO app_worker;

-- +goose Down
SET LOCAL lock_timeout = '5s';
-- +goose StatementBegin
DO $$
BEGIN
    LOCK TABLE amuniva.users, amuniva.marketing_consent_events IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT FROM amuniva.users WHERE NOT household_emails OR marketing_emails)
       OR EXISTS (SELECT FROM amuniva.marketing_consent_events) THEN
        RAISE EXCEPTION 'refusing to discard email preferences or consent history';
    END IF;
END $$;
-- +goose StatementEnd
DROP FUNCTION amuniva.household_email(uuid,uuid);
DROP TABLE amuniva.marketing_consent_events;
ALTER TABLE amuniva.space_membership_events DROP COLUMN notice_id;
ALTER TABLE amuniva.users DROP COLUMN household_emails, DROP COLUMN marketing_emails;
