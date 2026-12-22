-- +goose Up
SET LOCAL lock_timeout = '5s';

ALTER TABLE amuniva.goals
    DROP CONSTRAINT goals_space_kind_check,
    ADD COLUMN creator_id uuid,
    ADD CONSTRAINT goals_scope CHECK (
        (space_kind = 'PERSONAL' AND creator_id IS NULL) OR
        (space_kind = 'HOUSEHOLD' AND creator_id IS NOT NULL AND NOT featured AND note IS NULL)),
    ADD CONSTRAINT goals_creator FOREIGN KEY (space_id, creator_id)
        REFERENCES amuniva.space_memberships(space_id,user_id),
    ADD CONSTRAINT goals_typed_key UNIQUE (id,space_id,space_kind);
ALTER TABLE amuniva.goal_contributions
    ADD COLUMN space_kind text NOT NULL DEFAULT 'PERSONAL' CHECK (space_kind='PERSONAL'),
    ADD CONSTRAINT contributions_personal_goal FOREIGN KEY (goal_id,space_id,space_kind)
        REFERENCES amuniva.goals(id,space_id,space_kind);
GRANT SELECT (creator_id,space_kind), INSERT (creator_id,space_kind) ON amuniva.goals TO app_runtime;

-- A dated lot has one private source. Only purging the financial account
-- erases that reference. Amounts already used survive departure and purge.
CREATE TABLE amuniva.household_goal_lots (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    public_id uuid NOT NULL UNIQUE DEFAULT uuidv7(),
    goal_id bigint NOT NULL,
    space_id uuid NOT NULL,
    space_kind text NOT NULL DEFAULT 'HOUSEHOLD' CHECK (space_kind='HOUSEHOLD'),
    user_id uuid NOT NULL,
    personal_id uuid,
    account_id uuid,
    contribution_date date NOT NULL CHECK (contribution_date BETWEEN DATE '1900-01-01' AND DATE '9999-12-31'),
    amount_minor bigint NOT NULL CHECK (amount_minor BETWEEN 1 AND 100000000000000),
    withdrawn bigint NOT NULL DEFAULT 0 CHECK (withdrawn>=0),
    committed bigint NOT NULL DEFAULT 0 CHECK (committed>=0),
    spent bigint NOT NULL DEFAULT 0 CHECK (spent>=0),
    released_at timestamptz,
    reversed_through_lot bigint CHECK (reversed_through_lot>=id),
    CHECK (withdrawn::numeric+committed+spent<=amount_minor),
    CHECK (released_at IS NULL OR committed=0),
    CHECK ((personal_id IS NULL)=(account_id IS NULL) AND (account_id IS NOT NULL OR released_at IS NOT NULL)),
    UNIQUE(id,space_id,user_id),
    FOREIGN KEY (goal_id,space_id,space_kind) REFERENCES amuniva.goals(id,space_id,space_kind),
    FOREIGN KEY (space_id,user_id) REFERENCES amuniva.space_memberships(space_id,user_id),
    FOREIGN KEY (personal_id,user_id) REFERENCES amuniva.spaces(id,personal_owner_user_id),
    FOREIGN KEY (account_id,personal_id) REFERENCES amuniva.financial_accounts(id,space_id) ON DELETE SET NULL
);
CREATE INDEX household_goal_lots_goal ON amuniva.household_goal_lots(goal_id,user_id,id);
CREATE INDEX household_goal_lots_page ON amuniva.household_goal_lots(goal_id,contribution_date,public_id);
CREATE INDEX household_goal_lots_owner ON amuniva.household_goal_lots(account_id,personal_id);
CREATE INDEX household_goal_lots_personal ON amuniva.household_goal_lots(personal_id,user_id);
CREATE INDEX household_goal_lots_member ON amuniva.household_goal_lots(space_id,user_id);

CREATE TABLE amuniva.household_goal_uses (
    expense_id bigint NOT NULL,
    lot_id bigint NOT NULL,
    space_id uuid NOT NULL,
    user_id uuid NOT NULL,
    amount_minor bigint NOT NULL CHECK (amount_minor BETWEEN 1 AND 100000000000000),
    state text NOT NULL CHECK (state IN ('HELD','USED','CANCELLED','REVERSED')),
    PRIMARY KEY (expense_id,lot_id),
    FOREIGN KEY (lot_id,space_id,user_id) REFERENCES amuniva.household_goal_lots(id,space_id,user_id),
    FOREIGN KEY (expense_id,space_id) REFERENCES amuniva.shared_expenses(id,space_id),
    FOREIGN KEY (expense_id,user_id) REFERENCES amuniva.shared_expense_allocations(expense_id,user_id)
);
CREATE INDEX household_goal_uses_lot ON amuniva.household_goal_uses(lot_id);
CREATE INDEX household_goal_uses_held ON amuniva.household_goal_uses(space_id,user_id) WHERE state='HELD';

GRANT SELECT, INSERT(goal_id,space_id,user_id,personal_id,account_id,contribution_date,amount_minor),
    UPDATE(withdrawn) ON amuniva.household_goal_lots TO app_runtime;
GRANT SELECT, INSERT(expense_id,lot_id,space_id,user_id,amount_minor,state) ON amuniva.household_goal_uses TO app_runtime;
-- +goose StatementBegin
CREATE FUNCTION amuniva.check_household_goal_source() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    PERFORM FROM amuniva.financial_accounts WHERE id=NEW.account_id AND space_id=NEW.personal_id
        AND kind IN ('BANK','CASH','OTHER_ASSET') AND status='ACTIVE' FOR SHARE;
    IF NOT FOUND THEN RAISE EXCEPTION 'Invalid goal source' USING ERRCODE='23514'; END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER household_goal_account BEFORE INSERT ON amuniva.household_goal_lots
    FOR EACH ROW EXECUTE FUNCTION amuniva.check_household_goal_source();

-- A held share is still earmarked. A reversal leaves the money free.
CREATE OR REPLACE VIEW amuniva.goal_earmarks WITH (security_invoker=true) AS
SELECT space_id, financial_account_id, goal_id,
       sum(CASE WHEN kind = 'CONTRIBUTION' THEN amount_minor ELSE -amount_minor END)::bigint AS amount_minor
FROM amuniva.goal_contributions
WHERE financial_account_id IS NOT NULL AND voided_at IS NULL
GROUP BY space_id, financial_account_id, goal_id
UNION ALL
SELECT personal_id, account_id, goal_id, sum(amount_minor-withdrawn-spent)::bigint
FROM amuniva.household_goal_lots WHERE released_at IS NULL
GROUP BY personal_id,account_id,goal_id;

-- +goose StatementBegin
CREATE FUNCTION amuniva.apply_household_goal_use() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    IF TG_OP='INSERT' THEN
        IF NOT EXISTS (SELECT FROM amuniva.shared_expenses e
            JOIN amuniva.shared_expense_allocations a ON a.expense_id=e.id
            WHERE e.id=NEW.expense_id AND e.created_in_transaction=pg_current_xact_id()
              AND e.status='CONFIRMED' AND a.user_id=NEW.user_id
              AND ((a.status='PAYER' AND NEW.state='USED') OR (a.status='PENDING' AND NEW.state='HELD'))
              AND NEW.amount_minor<=a.amount_minor) THEN
            RAISE EXCEPTION 'Invalid goal allocation' USING ERRCODE='23514';
        END IF;
        UPDATE amuniva.household_goal_lots SET
            committed=committed+CASE WHEN NEW.state='HELD' THEN NEW.amount_minor ELSE 0 END,
            spent=spent+CASE WHEN NEW.state='USED' THEN NEW.amount_minor ELSE 0 END
        WHERE id=NEW.lot_id AND released_at IS NULL;
        IF NOT FOUND THEN RAISE EXCEPTION 'Inactive lot' USING ERRCODE='23514'; END IF;
    ELSIF OLD.state='HELD' THEN
        UPDATE amuniva.household_goal_lots SET committed=committed-OLD.amount_minor,
            spent=spent+CASE WHEN NEW.state='USED' THEN OLD.amount_minor ELSE 0 END
        WHERE id=OLD.lot_id;
    ELSIF OLD.state='USED' AND NEW.state='REVERSED' THEN
        -- Writers hold the household lock. Record the last lot already
        -- present, independent of user-entered dates and the wall clock.
        UPDATE amuniva.household_goal_lots l SET reversed_through_lot=(
            SELECT max(n.id) FROM amuniva.household_goal_lots n
            WHERE n.goal_id=l.goal_id AND n.user_id=l.user_id
        ) WHERE l.id=OLD.lot_id;
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER apply_goal_use AFTER INSERT OR UPDATE OF state ON amuniva.household_goal_uses
    FOR EACH ROW EXECUTE FUNCTION amuniva.apply_household_goal_use();

-- All these transitions run inside the existing household command.
-- +goose StatementBegin
CREATE FUNCTION amuniva.sync_household_goal_use() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    IF TG_TABLE_NAME='space_memberships' THEN
        UPDATE amuniva.household_goal_uses SET state='CANCELLED'
        WHERE space_id=NEW.space_id AND user_id=NEW.user_id AND state='HELD';
        UPDATE amuniva.household_goal_lots SET released_at=statement_timestamp()
        WHERE space_id=NEW.space_id AND user_id=NEW.user_id AND released_at IS NULL;
    ELSIF TG_TABLE_NAME='households' THEN
        UPDATE amuniva.household_goal_uses SET state='CANCELLED'
        WHERE space_id=NEW.space_id AND state='HELD';
        UPDATE amuniva.household_goal_lots SET released_at=statement_timestamp()
        WHERE space_id=NEW.space_id AND released_at IS NULL;
        UPDATE amuniva.goals SET status='ARCHIVED',archived_at=statement_timestamp(),updated_at=statement_timestamp()
        WHERE space_id=NEW.space_id AND status='ACTIVE';
    ELSIF TG_TABLE_NAME='shared_expense_gifts' THEN
        UPDATE amuniva.household_goal_uses SET state=CASE WHEN state='HELD' THEN 'CANCELLED' ELSE 'REVERSED' END
        WHERE expense_id=NEW.expense_id AND user_id=NEW.participant_id
          AND (state='HELD' OR (state='USED' AND NEW.confirmed_at IS NOT NULL));
    ELSIF TG_TABLE_NAME='shared_expense_admin_reversals' THEN
        UPDATE amuniva.household_goal_uses SET state='REVERSED'
        WHERE expense_id=NEW.expense_id AND user_id=NEW.participant_id AND state='USED';
    ELSIF NEW.status='REJECTED' THEN
        -- A dispute closes the response window for every pending participant.
        UPDATE amuniva.household_goal_uses SET state='CANCELLED'
        WHERE expense_id=NEW.expense_id AND state='HELD';
    ELSE
        UPDATE amuniva.household_goal_uses SET state=CASE
            WHEN NEW.status='ACCEPTED' THEN 'USED'
            WHEN state='HELD' THEN 'CANCELLED' ELSE 'REVERSED' END
        WHERE expense_id=NEW.expense_id AND user_id=NEW.user_id
          AND ((state='HELD' AND NEW.status IN ('ACCEPTED','CLOSED'))
            OR (state='USED' AND (NEW.status='VOIDED' OR (OLD.status='PAYER' AND NEW.status='CLOSED'))));
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER goal_member_exit AFTER UPDATE OF status ON amuniva.space_memberships
    FOR EACH ROW WHEN (NEW.space_kind='HOUSEHOLD' AND OLD.status='ACTIVE' AND NEW.status<>'ACTIVE')
    EXECUTE FUNCTION amuniva.sync_household_goal_use();
CREATE TRIGGER goal_home_exit AFTER UPDATE OF archived_at ON amuniva.households
    FOR EACH ROW WHEN (NEW.archived_at IS NOT NULL) EXECUTE FUNCTION amuniva.sync_household_goal_use();
CREATE TRIGGER goal_share AFTER UPDATE OF status ON amuniva.shared_expense_allocations
    FOR EACH ROW WHEN (OLD.status<>NEW.status) EXECUTE FUNCTION amuniva.sync_household_goal_use();
CREATE TRIGGER goal_gift AFTER INSERT OR UPDATE OF confirmed_at ON amuniva.shared_expense_gifts
    FOR EACH ROW EXECUTE FUNCTION amuniva.sync_household_goal_use();
CREATE TRIGGER goal_admin_reversal AFTER UPDATE OF confirmed_at ON amuniva.shared_expense_admin_reversals
    FOR EACH ROW WHEN (NEW.confirmed_at IS NOT NULL) EXECUTE FUNCTION amuniva.sync_household_goal_use();
REVOKE ALL ON FUNCTION amuniva.apply_household_goal_use(),amuniva.sync_household_goal_use(),
    amuniva.check_household_goal_source() FROM PUBLIC;

-- +goose Down
SET LOCAL lock_timeout = '5s';
-- +goose StatementBegin
DO $$
BEGIN
    LOCK TABLE amuniva.goals IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT FROM amuniva.goals WHERE space_kind='HOUSEHOLD') THEN
        RAISE EXCEPTION 'Cannot discard household goal history';
    END IF;
END;
$$;
-- +goose StatementEnd
DROP TRIGGER goal_admin_reversal ON amuniva.shared_expense_admin_reversals;
DROP TRIGGER goal_gift ON amuniva.shared_expense_gifts;
DROP TRIGGER goal_share ON amuniva.shared_expense_allocations;
DROP TRIGGER goal_home_exit ON amuniva.households;
DROP TRIGGER goal_member_exit ON amuniva.space_memberships;
CREATE OR REPLACE VIEW amuniva.goal_earmarks WITH (security_invoker=true) AS
SELECT space_id, financial_account_id, goal_id,
       sum(CASE WHEN kind = 'CONTRIBUTION' THEN amount_minor ELSE -amount_minor END)::bigint AS amount_minor
FROM amuniva.goal_contributions
WHERE financial_account_id IS NOT NULL AND voided_at IS NULL
GROUP BY space_id, financial_account_id, goal_id;
DROP TABLE amuniva.household_goal_uses,amuniva.household_goal_lots;
DROP FUNCTION amuniva.apply_household_goal_use(),amuniva.sync_household_goal_use(),amuniva.check_household_goal_source();
ALTER TABLE amuniva.goal_contributions DROP COLUMN space_kind;
REVOKE SELECT(space_kind),INSERT(space_kind) ON amuniva.goals FROM app_runtime;
ALTER TABLE amuniva.goals DROP COLUMN creator_id, DROP CONSTRAINT goals_typed_key,
    ADD CONSTRAINT goals_space_kind_check CHECK (space_kind='PERSONAL');
