-- name: ConsolePaymentWait :one
SELECT coalesce((SELECT ceil(extract(epoch FROM occurred_at+interval '15 minutes'-statement_timestamp()))::integer
    FROM amuniva.console_events WHERE actor_id=$1 AND action LIKE 'PAYMENT_%'
      AND occurred_at>statement_timestamp()-interval '15 minutes'
    ORDER BY occurred_at DESC OFFSET 99 LIMIT 1),0)::integer AS seconds;

-- name: ConsoleRefund :one
SELECT amuniva.console_refund(sqlc.arg(token)::bytea,sqlc.narg(payment_id)::uuid,
    sqlc.arg(motive)::text,nullif(sqlc.arg(note)::text,''),sqlc.arg(confirmation)::text,sqlc.arg(version)::text)::text;
