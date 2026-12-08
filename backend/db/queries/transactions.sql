-- name: RecordFinancialTransaction :one
SELECT transaction_public_id::uuid, journal_entry_public_id::uuid
FROM amuniva.record_financial_transaction(
    sqlc.arg(space_id)::uuid, sqlc.arg(actor_user_id)::uuid, sqlc.arg(kind)::text,
    sqlc.arg(primary_account_id)::uuid, sqlc.narg(other_account_id)::uuid, sqlc.narg(category_public_id)::uuid,
    sqlc.arg(amount_minor)::bigint, sqlc.narg(description)::text, sqlc.arg(effective_date)::date
);

-- name: ReverseFinancialTransaction :one
SELECT transaction_public_id::uuid, journal_entry_public_id::uuid
FROM amuniva.reverse_financial_transaction(
    sqlc.arg(space_id)::uuid, sqlc.arg(transaction_public_id)::uuid, sqlc.arg(actor_user_id)::uuid, sqlc.arg(effective_date)::date
);

-- name: GetFinancialTransactionByPublicID :one
SELECT * FROM amuniva.financial_transactions WHERE public_id = $1 AND space_id = $2;

-- name: CreateTransactionCategory :one
INSERT INTO amuniva.transaction_categories (space_id, kind, name) VALUES ($1, $2, $3)
RETURNING public_id;

-- name: ListTransactionCategoriesBySpace :many
SELECT public_id, kind, name, active
FROM amuniva.transaction_categories WHERE space_id = $1 ORDER BY kind, lower(name), id;

-- name: ArchiveTransactionCategory :execrows
UPDATE amuniva.transaction_categories SET active = false WHERE public_id = $1 AND space_id = $2 AND active;
