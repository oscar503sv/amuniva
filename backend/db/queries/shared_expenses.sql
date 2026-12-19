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

-- name: GetHouseholdSplitRule :one
SELECT coalesce(array_agg(w.user_id ORDER BY member.joined_at, w.user_id)
           FILTER (WHERE w.user_id IS NOT NULL AND member.status = 'ACTIVE'), '{}'::uuid[])::uuid[] AS member_ids,
       coalesce(array_agg(w.basis_points ORDER BY member.joined_at, w.user_id)
           FILTER (WHERE w.user_id IS NOT NULL AND member.status = 'ACTIVE'), '{}'::integer[])::integer[] AS basis_points,
       coalesce(bool_and(member.status = 'ACTIVE'), true)::boolean AS members_active
FROM amuniva.space_memberships AS actor
LEFT JOIN amuniva.household_split_rule_weights AS w ON w.space_id = actor.space_id
LEFT JOIN amuniva.space_memberships AS member ON member.space_id = w.space_id AND member.user_id = w.user_id
WHERE actor.space_id = $1 AND actor.user_id = $2 AND actor.space_kind = 'HOUSEHOLD' AND actor.status = 'ACTIVE'
GROUP BY actor.space_id;

-- name: PutHouseholdSplitRule :exec
SELECT amuniva.put_household_split_rule(
    sqlc.arg(household_id)::uuid, sqlc.arg(actor_id)::uuid, sqlc.arg(split_method)::text,
    sqlc.arg(member_ids)::uuid[], sqlc.arg(basis_points)::integer[]
);
