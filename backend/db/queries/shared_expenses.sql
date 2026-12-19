-- name: CommandSharedExpense :one
SELECT amuniva.command_shared_expense(
    sqlc.arg(household_id)::uuid, sqlc.arg(actor_id)::uuid, sqlc.narg(expense_id)::uuid,
    sqlc.arg(action)::text, sqlc.narg(account_id)::uuid, sqlc.narg(category_id)::uuid, sqlc.narg(external_payment)::boolean,
    sqlc.narg(payer_id)::uuid, sqlc.narg(description)::text, sqlc.narg(expense_date)::date,
    sqlc.narg(total_minor)::bigint, sqlc.narg(split_method)::text, sqlc.arg(member_ids)::uuid[],
    sqlc.arg(split_parameters)::bigint[], sqlc.arg(allocations)::bigint[]
)::uuid;

-- name: ListSharedExpenseMemberOrder :many
SELECT user_id FROM amuniva.space_memberships
WHERE space_id = $1 AND status = 'ACTIVE' AND user_id = ANY(sqlc.arg(member_ids)::uuid[])
ORDER BY joined_at, user_id;
