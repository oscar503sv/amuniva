-- name: ReserveIdempotencyRecord :one
INSERT INTO amuniva.idempotency_records (actor_user_id, operation, idempotency_key, request_hash)
VALUES ($1, $2, $3, $4) ON CONFLICT (actor_user_id, operation, idempotency_key) DO NOTHING
RETURNING id;

-- name: GetIdempotencyRecord :one
SELECT id, request_hash, resource_type, resource_public_id, response_code, expires_at <= statement_timestamp() AS expired
FROM amuniva.idempotency_records WHERE actor_user_id = $1 AND operation = $2 AND idempotency_key = $3
FOR KEY SHARE;

-- name: CompleteIdempotencyRecord :execrows
UPDATE amuniva.idempotency_records SET resource_type = $1, resource_public_id = $2, response_code = $3
WHERE id = $4 AND actor_user_id = $5 AND resource_public_id IS NULL;

-- name: PurgeIdempotencyRecords :one
SELECT amuniva.purge_idempotency_records(sqlc.arg(batch_size)::integer)::bigint;
