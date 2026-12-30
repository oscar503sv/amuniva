-- name: AccountDeletion :one
SELECT amuniva.account_deletion(sqlc.arg(user_id)::uuid,sqlc.arg(apply_change)::boolean)::text[];

-- name: RestoreAccount :one
SELECT amuniva.restore_account(sqlc.arg(user_id)::uuid,sqlc.arg(operator_id)::text,sqlc.arg(reason)::text)::boolean;

-- name: PurgeDueAccount :one
SELECT amuniva.purge_due_account()::text;

-- name: PurgeRetention :one
SELECT (amuniva.purge_retention()+amuniva.purge_plus_orders()+amuniva.purge_console_data()+amuniva.purge_tickets()+amuniva.purge_beta_invitations())::bigint AS removed;
