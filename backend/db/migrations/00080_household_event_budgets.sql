-- +goose Up
SET LOCAL lock_timeout = '5s';

CREATE TABLE amuniva.household_event_budgets (
    id uuid PRIMARY KEY DEFAULT uuidv7(),
    space_id uuid NOT NULL REFERENCES amuniva.households(space_id) ON DELETE CASCADE,
    space_kind text NOT NULL DEFAULT 'HOUSEHOLD' CHECK (space_kind = 'HOUSEHOLD'),
    currency_code char(3) NOT NULL,
    name text NOT NULL CHECK (name = btrim(name) AND char_length(name) BETWEEN 1 AND 60),
    start_date date NOT NULL CHECK (start_date >= DATE '1900-01-01'),
    end_date date NOT NULL CHECK (end_date BETWEEN start_date AND DATE '9999-12-31'),
    target_minor bigint NOT NULL CHECK (target_minor BETWEEN 1 AND 100000000000000),
    status text NOT NULL DEFAULT 'ACTIVE' CHECK (status IN ('ACTIVE','ARCHIVED')),
    version uuid NOT NULL DEFAULT uuidv7(),
    UNIQUE (id, space_id),
    FOREIGN KEY (space_id, space_kind, currency_code)
        REFERENCES amuniva.spaces (id, kind, currency_code) ON DELETE CASCADE
);
CREATE INDEX household_event_budgets_status_idx ON amuniva.household_event_budgets (space_id, status, start_date, id);

-- Shared history survives the personal purge. Cascades point only into planning.
CREATE TABLE amuniva.household_event_expenses (
    expense_id bigint PRIMARY KEY,
    space_id uuid NOT NULL,
    budget_id uuid NOT NULL,
    FOREIGN KEY (expense_id, space_id)
        REFERENCES amuniva.shared_expenses (id, space_id) ON DELETE CASCADE,
    FOREIGN KEY (budget_id, space_id)
        REFERENCES amuniva.household_event_budgets (id, space_id) ON DELETE CASCADE
);
CREATE INDEX household_event_expenses_budget_idx ON amuniva.household_event_expenses (budget_id, space_id, expense_id);

GRANT SELECT (id, space_id, currency_code, name, start_date, end_date, target_minor, status, version),
    INSERT (space_id, currency_code, name, start_date, end_date, target_minor),
    UPDATE (name, start_date, end_date, target_minor, status, version), DELETE
    ON amuniva.household_event_budgets TO app_runtime;
GRANT SELECT (expense_id, space_id, budget_id), INSERT (expense_id, space_id, budget_id),
    UPDATE (budget_id), DELETE ON amuniva.household_event_expenses TO app_runtime;

-- Household closure already holds lock_household. Preserve history like goals.
-- +goose StatementBegin
CREATE FUNCTION amuniva.archive_household_events() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    UPDATE amuniva.household_event_budgets SET status='ARCHIVED', version=uuidv7()
    WHERE space_id=NEW.space_id AND status='ACTIVE';
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION amuniva.archive_household_events() FROM PUBLIC;
CREATE TRIGGER archive_household_events AFTER UPDATE OF archived_at ON amuniva.households
    FOR EACH ROW WHEN (NEW.archived_at IS NOT NULL AND OLD.archived_at IS NULL)
    EXECUTE FUNCTION amuniva.archive_household_events();

-- +goose Down
SET LOCAL lock_timeout = '5s';
LOCK TABLE amuniva.household_event_budgets, amuniva.household_event_expenses IN ACCESS EXCLUSIVE MODE;
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM amuniva.household_event_budgets)
       OR EXISTS (SELECT 1 FROM amuniva.audit_events a JOIN amuniva.households h ON h.space_id=a.space_id
                  WHERE a.resource_type='EVENT_BUDGET') THEN
        RAISE EXCEPTION 'Cannot drop household event data or history';
    END IF;
END;
$$;
-- +goose StatementEnd
DROP TRIGGER archive_household_events ON amuniva.households;
DROP FUNCTION amuniva.archive_household_events();
DROP TABLE amuniva.household_event_expenses, amuniva.household_event_budgets;
