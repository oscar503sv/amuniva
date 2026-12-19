-- +goose Up
SET LOCAL lock_timeout = '5s';

-- An empty weight set represents EQUAL. PERCENT updates replace the whole set.
CREATE TABLE amuniva.household_split_rule_weights (
    space_id uuid NOT NULL REFERENCES amuniva.households (space_id),
    user_id uuid NOT NULL,
    basis_points integer NOT NULL CHECK (basis_points BETWEEN 0 AND 10000),
    PRIMARY KEY (space_id, user_id),
    FOREIGN KEY (space_id, user_id) REFERENCES amuniva.space_memberships (space_id, user_id)
);

GRANT SELECT ON amuniva.household_split_rule_weights TO app_runtime;

-- +goose StatementBegin
CREATE FUNCTION amuniva.put_household_split_rule(
    p_household uuid, p_actor uuid, p_method text, p_members uuid[], p_weights integer[]
) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    actor_role text;
    member_count integer := coalesce(cardinality(p_members), 0);
    weight_count integer := coalesce(cardinality(p_weights), 0);
BEGIN
    PERFORM amuniva.lock_household(p_household);
    SELECT role INTO actor_role FROM amuniva.space_memberships
    WHERE space_id = p_household AND user_id = p_actor AND space_kind = 'HOUSEHOLD' AND status = 'ACTIVE';
    IF NOT FOUND THEN
        RAISE EXCEPTION 'Household unavailable' USING ERRCODE = 'AM130';
    END IF;
    IF actor_role <> 'ADMIN' THEN
        RAISE EXCEPTION 'Household admin required' USING ERRCODE = 'AM134';
    END IF;

    IF p_method = 'EQUAL' THEN
        IF member_count <> 0 OR weight_count <> 0 THEN
            RAISE EXCEPTION 'Equal split has no weights' USING ERRCODE = 'AM132';
        END IF;
    ELSIF p_method = 'PERCENT' THEN
        IF member_count NOT BETWEEN 1 AND 6 OR member_count <> weight_count OR (
            SELECT count(*) FROM amuniva.space_memberships
            WHERE space_id = p_household AND status = 'ACTIVE' AND user_id = ANY(p_members)
        ) <> member_count OR (
            SELECT count(*) <> weight_count OR coalesce(sum(weight), 0) <> 10000
            FROM unnest(p_weights) AS w(weight) WHERE weight BETWEEN 0 AND 10000
        ) THEN
            RAISE EXCEPTION 'Invalid percentage split' USING ERRCODE = 'AM132';
        END IF;
    ELSE
        RAISE EXCEPTION 'Unsupported default split method' USING ERRCODE = 'AM132';
    END IF;

    DELETE FROM amuniva.household_split_rule_weights WHERE space_id = p_household;
    INSERT INTO amuniva.household_split_rule_weights (space_id, user_id, basis_points)
    SELECT p_household, member, weight FROM unnest(p_members, p_weights) AS w(member, weight);
END;
$$;
-- +goose StatementEnd

REVOKE ALL ON FUNCTION amuniva.put_household_split_rule(uuid, uuid, text, uuid[], integer[]) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION amuniva.put_household_split_rule(uuid, uuid, text, uuid[], integer[]) TO app_runtime;

-- +goose Down
SET LOCAL lock_timeout = '5s';

LOCK TABLE amuniva.household_split_rule_weights IN ACCESS EXCLUSIVE MODE;
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM amuniva.household_split_rule_weights) THEN
        RAISE EXCEPTION 'Household split rules exist; use a forward migration';
    END IF;
END;
$$;
-- +goose StatementEnd
DROP FUNCTION amuniva.put_household_split_rule(uuid, uuid, text, uuid[], integer[]);
DROP TABLE amuniva.household_split_rule_weights;
