-- +goose Up
SET LOCAL lock_timeout = '5s';

-- A null space discovers candidates without row locks. A concrete space
-- rechecks eligibility and locks only that space in the caller's transaction.
-- +goose StatementBegin
CREATE FUNCTION amuniva.claim_obligation_schedules(
    p_space_limit integer, p_horizon_days integer, p_margin_days integer, p_space_id uuid
)
RETURNS TABLE (
    id bigint, space_id uuid, frequency text, frequency_interval smallint,
    day_of_month smallint, day_of_week smallint, month_of_year smallint,
    start_date date, end_date date, materialized_through date, today date
)
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    IF p_space_limit IS NULL OR p_space_limit NOT BETWEEN 1 AND 100
       OR p_horizon_days IS NULL OR p_horizon_days NOT BETWEEN 1 AND 90
       OR p_margin_days IS NULL OR p_margin_days NOT BETWEEN 0 AND p_horizon_days THEN
        RAISE EXCEPTION 'invalid materializer bounds' USING ERRCODE = '22023';
    END IF;

    IF p_space_id IS NULL THEN
        RETURN QUERY
        SELECT NULL::bigint, s.id, NULL::text, NULL::smallint,
               NULL::smallint, NULL::smallint, NULL::smallint,
               NULL::date, NULL::date, NULL::date, local_day.today
        FROM amuniva.spaces AS s
        JOIN amuniva.users AS u ON u.id = s.personal_owner_user_id
        CROSS JOIN LATERAL (SELECT (statement_timestamp() AT TIME ZONE u.time_zone)::date AS today) AS local_day
        WHERE s.kind = 'PERSONAL' AND EXISTS (
            SELECT 1 FROM amuniva.obligations AS o
            WHERE o.space_id = s.id AND o.status = 'ACTIVE'
              AND o.start_date <= local_day.today + p_horizon_days
              AND (o.end_date IS NULL OR o.end_date >= local_day.today)
              AND (o.materialized_through IS NULL OR (
                  o.materialized_through < local_day.today + p_horizon_days - p_margin_days
                  AND (o.end_date IS NULL OR o.materialized_through < o.end_date)
              ))
        )
        ORDER BY s.id
        LIMIT p_space_limit;
        RETURN;
    END IF;

    RETURN QUERY
    SELECT o.id, o.space_id, o.frequency, o.frequency_interval,
           o.day_of_month, o.day_of_week, o.month_of_year,
           o.start_date, o.end_date, o.materialized_through, local_day.today
    FROM amuniva.spaces AS s
    JOIN amuniva.users AS u ON u.id = s.personal_owner_user_id
    JOIN amuniva.obligations AS o ON o.space_id = s.id
    CROSS JOIN LATERAL (SELECT (transaction_timestamp() AT TIME ZONE u.time_zone)::date AS today) AS local_day
    WHERE s.id = p_space_id AND s.kind = 'PERSONAL' AND o.status = 'ACTIVE'
      AND o.start_date <= local_day.today + p_horizon_days
      AND (o.end_date IS NULL OR o.end_date >= local_day.today)
      AND (o.materialized_through IS NULL OR (
          o.materialized_through < local_day.today + p_horizon_days - p_margin_days
          AND (o.end_date IS NULL OR o.materialized_through < o.end_date)
      ))
    ORDER BY o.id
    FOR NO KEY UPDATE OF o SKIP LOCKED;
END;
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION amuniva.materialize_obligation_occurrences(
    p_obligation_id bigint, p_space_id uuid, p_dates date[], p_through date
)
RETURNS bigint
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_start date;
    v_end date;
    v_today date;
    v_through date;
    v_inserted bigint;
BEGIN
    IF p_dates IS NULL OR cardinality(p_dates) > 400 OR p_through IS NULL THEN
        RAISE EXCEPTION 'invalid materialization batch' USING ERRCODE = '22023';
    END IF;

    SELECT o.start_date, o.end_date, (transaction_timestamp() AT TIME ZONE u.time_zone)::date
    INTO v_start, v_end, v_today
    FROM amuniva.obligations AS o
    JOIN amuniva.spaces AS s ON s.id = o.space_id
    JOIN amuniva.users AS u ON u.id = s.personal_owner_user_id
    WHERE o.id = p_obligation_id AND o.space_id = p_space_id AND o.status = 'ACTIVE'
    FOR NO KEY UPDATE OF o NOWAIT;

    IF NOT FOUND OR (v_end IS NOT NULL AND v_end < v_today) THEN
        RAISE EXCEPTION 'obligation is unavailable for materialization' USING ERRCODE = '22023';
    END IF;
    v_through := least(p_through, v_today + 90, v_end);
    IF v_through < greatest(v_start, v_today - 366) THEN
        RAISE EXCEPTION 'invalid materialization boundary' USING ERRCODE = '22023';
    END IF;

    INSERT INTO amuniva.obligation_occurrences (obligation_id, space_id, currency_code, due_date, expected_minor)
    SELECT o.id, o.space_id, o.currency_code, d.due_date, o.expected_minor
    FROM amuniva.obligations AS o
    CROSS JOIN unnest(p_dates) AS d(due_date)
    WHERE o.id = p_obligation_id
      AND d.due_date BETWEEN greatest(v_start, v_today - 366, o.materialized_through + 1) AND v_through
    ON CONFLICT (obligation_id, due_date) DO NOTHING;
    GET DIAGNOSTICS v_inserted = ROW_COUNT;

    UPDATE amuniva.obligations AS o
    SET materialized_through = greatest(o.materialized_through, v_through)
    WHERE o.id = p_obligation_id
      AND (o.materialized_through IS NULL OR o.materialized_through < v_through);

    RETURN v_inserted;
END;
$$;
-- +goose StatementEnd

REVOKE ALL ON FUNCTION amuniva.claim_obligation_schedules(integer, integer, integer, uuid) FROM PUBLIC;
REVOKE ALL ON FUNCTION amuniva.materialize_obligation_occurrences(bigint, uuid, date[], date) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION amuniva.claim_obligation_schedules(integer, integer, integer, uuid) TO app_worker;
GRANT EXECUTE ON FUNCTION amuniva.materialize_obligation_occurrences(bigint, uuid, date[], date) TO app_worker;

-- +goose Down
SET LOCAL lock_timeout = '5s';
DROP FUNCTION amuniva.materialize_obligation_occurrences(bigint, uuid, date[], date);
DROP FUNCTION amuniva.claim_obligation_schedules(integer, integer, integer, uuid);
