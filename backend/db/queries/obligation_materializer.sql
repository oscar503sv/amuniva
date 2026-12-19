-- name: ListPendingObligationSpaces :many
SELECT space_id::uuid FROM amuniva.claim_obligation_schedules(
    sqlc.arg(space_limit)::integer, sqlc.arg(horizon_days)::integer, sqlc.arg(margin_days)::integer, NULL::uuid
) AS schedules(id, space_id);

-- name: ClaimObligationSchedules :many
SELECT id::bigint, frequency::text, frequency_interval::smallint,
       coalesce(day_of_month, 0)::smallint AS day_of_month,
       coalesce(day_of_week, 0)::smallint AS day_of_week,
       coalesce(month_of_year, 0)::smallint AS month_of_year,
       start_date::date, end_date::date, materialized_through::date, today::date
FROM amuniva.claim_obligation_schedules(
    1, sqlc.arg(horizon_days)::integer, sqlc.arg(margin_days)::integer, sqlc.arg(space_id)::uuid
) AS schedules(id, space_id, frequency, frequency_interval, day_of_month, day_of_week, month_of_year,
               start_date, end_date, materialized_through, today);

-- name: MaterializeObligationOccurrences :one
SELECT amuniva.materialize_obligation_occurrences(
    sqlc.arg(obligation_id)::bigint, sqlc.arg(space_id)::uuid,
    sqlc.arg(dates)::date[], sqlc.arg(through_date)::date
)::bigint AS inserted;
