-- +goose Up
SET LOCAL lock_timeout = '5s';

-- +goose StatementBegin
CREATE FUNCTION amuniva.read_household_pair_balances(p_household uuid, p_actor uuid)
RETURNS jsonb
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
    WITH actor AS (
        SELECT space_id FROM amuniva.space_memberships
        WHERE space_id = p_household AND user_id = p_actor
          AND space_kind = 'HOUSEHOLD' AND status = 'ACTIVE'
    ), positions AS (
        SELECT CASE WHEN e.payer_user_id = p_actor THEN a.user_id ELSE e.payer_user_id END AS counterparty,
               CASE WHEN e.payer_user_id = p_actor THEN a.amount_minor ELSE -a.amount_minor END AS amount
        FROM actor
        JOIN amuniva.shared_expenses AS e ON e.space_id = actor.space_id
        JOIN amuniva.shared_expense_allocations AS a ON a.expense_id = e.id
        WHERE e.status = 'CONFIRMED' AND e.settlement_policy = 'REIMBURSE'
          AND a.status = 'ACCEPTED' AND a.user_id <> e.payer_user_id
          AND p_actor IN (a.user_id, e.payer_user_id)
    ), totals AS (
        SELECT counterparty, sum(amount) AS net FROM positions
        GROUP BY counterparty HAVING sum(amount) <> 0
    )
    SELECT coalesce((
        SELECT jsonb_agg(jsonb_build_object(
            'counterpartyId', counterparty,
            'netMinor', net::bigint::text
        ) ORDER BY counterparty) FROM totals
    ), '[]'::jsonb)
    FROM actor;
$$;
-- +goose StatementEnd

REVOKE ALL ON FUNCTION amuniva.read_household_pair_balances(uuid, uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION amuniva.read_household_pair_balances(uuid, uuid) TO app_runtime;

-- +goose Down
-- Removes a read façade only. Shared snapshots and journal records are preserved.
DROP FUNCTION amuniva.read_household_pair_balances(uuid, uuid);
