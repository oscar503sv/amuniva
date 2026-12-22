-- name: CommandSharedExpense :one
SELECT amuniva.command_shared_expense(
    sqlc.arg(household_id)::uuid, sqlc.arg(actor_id)::uuid, sqlc.narg(expense_id)::uuid,
    sqlc.arg(action)::text, sqlc.narg(account_id)::uuid, sqlc.narg(category_id)::uuid,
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

-- name: ReadHouseholdSharedExpenses :one
SELECT coalesce((
    SELECT jsonb_agg(jsonb_build_object(
        'id', expense.public_id,
        'replaces', prior.public_id,
        'replacedBy', successor.public_id,
        'respondOnReplacement', coalesce(successor.status = 'CONFIRMED' AND EXISTS (
            SELECT 1 FROM amuniva.shared_expense_allocations a WHERE a.expense_id = successor.id
                AND a.user_id = actor.user_id AND a.status = 'PENDING'
                AND NOT EXISTS (SELECT 1 FROM amuniva.shared_expense_gifts g
                    WHERE g.expense_id = a.expense_id AND g.participant_id = a.user_id)
        ), false),
        'canEdit', adjustment.expense_id IS NULL AND prior.status IS DISTINCT FROM 'VOIDING'
            AND NOT EXISTS (SELECT 1 FROM amuniva.shared_expense_admin_reversals ar
                WHERE ar.expense_id = prior.id AND ar.confirmed_at IS NULL)
            AND NOT EXISTS (SELECT 1 FROM amuniva.shared_expense_gifts g WHERE g.expense_id = expense.id)
            AND EXISTS (SELECT 1 FROM amuniva.space_memberships m WHERE m.space_id = expense.space_id
                AND m.user_id = expense.payer_user_id AND m.status = 'ACTIVE')
            AND 'VOID' = ANY(expense.actions),
        'goalName', (SELECT g.name FROM amuniva.household_goal_uses x
            JOIN amuniva.household_goal_lots l ON l.id=x.lot_id
            JOIN amuniva.goals g ON g.id=l.goal_id WHERE x.expense_id=expense.id LIMIT 1),
        'goalHeldMinor', (SELECT sum(x.amount_minor)::text FROM amuniva.household_goal_uses x
            WHERE x.expense_id=expense.id AND x.user_id=actor.user_id AND x.state='HELD'),
        'description', expense.description,
        'expenseDate', to_char(expense.expense_date, 'YYYY-MM-DD'),
        'totalMinor', expense.total_minor::text,
        'adjustmentOf', original.public_id,
        'deltaMinor', CASE WHEN adjustment.expense_id IS NOT NULL
                           THEN (CASE WHEN adjustment.negative THEN -expense.total_minor ELSE expense.total_minor END)::text END,
        'payerId', expense.payer_user_id,
        'payerName', CASE WHEN payer.status<>'CLOSED' THEN payer.display_name END, 'payerDeleted', payer.status='CLOSED',
        'registeredById', expense.registered_by_user_id,
        'registeredByName', CASE WHEN registrar.status<>'CLOSED' THEN registrar.display_name END, 'registeredByDeleted', registrar.status='CLOSED',
        'splitMethod', expense.split_method,
        'status', expense.status,
        'allowedSettlementActions', expense.actions,
        'allocations', (
            SELECT jsonb_agg(jsonb_build_object(
                'userId', allocation.user_id,
                'displayName', CASE WHEN member.status<>'CLOSED' THEN member.display_name END, 'accountDeleted', member.status='CLOSED',
                'amountMinor', allocation.amount_minor::text,
                'basisPoints', CASE WHEN expense.split_method = 'PERCENT' THEN allocation.split_parameter END,
                'allocationDeltaMinor', CASE WHEN adjustment.expense_id IS NOT NULL
                    THEN (CASE WHEN adjustment.negative THEN -allocation.amount_minor ELSE allocation.amount_minor END)::text END,
                'allowedSettlementActions', CASE WHEN sqlc.narg(expense_id)::uuid IS NOT NULL
                    THEN amuniva.read_shared_expense_allocation_settlement_actions(
                        actor.space_id, actor.user_id, expense.id, allocation.user_id
                    ) ELSE ARRAY[]::text[] END,
                'status', CASE WHEN gift.expense_id IS NOT NULL THEN 'CLOSED' ELSE allocation.status END,
                'settlementPolicy', CASE WHEN gift.expense_id IS NOT NULL THEN 'NO_REIMBURSEMENT' ELSE 'REIMBURSE' END
            ) ORDER BY allocation.member_order)
            FROM amuniva.shared_expense_allocations AS allocation
            JOIN amuniva.users AS member ON member.id = allocation.user_id
            LEFT JOIN amuniva.shared_expense_gifts AS gift
                ON gift.expense_id = allocation.expense_id AND gift.participant_id = allocation.user_id
            WHERE allocation.expense_id = expense.id
        )
    ) ORDER BY expense.expense_date DESC, expense.id DESC)
    FROM (
        SELECT e.*, amuniva.read_shared_expense_settlement_actions(actor.space_id, actor.user_id, e.public_id) AS actions
        FROM amuniva.shared_expenses AS e
        WHERE e.space_id = actor.space_id
          AND (sqlc.narg(expense_id)::uuid IS NULL OR e.public_id = sqlc.narg(expense_id)::uuid)
          AND (sqlc.narg(before_id)::uuid IS NULL OR (e.expense_date, e.id) < (
              SELECT cursor_expense.expense_date, cursor_expense.id
              FROM amuniva.shared_expenses AS cursor_expense
              WHERE cursor_expense.space_id = actor.space_id AND cursor_expense.public_id = sqlc.narg(before_id)::uuid
          ))
        ORDER BY e.expense_date DESC, e.id DESC
        LIMIT 51
    ) AS expense
    LEFT JOIN amuniva.shared_expense_replacements incoming ON incoming.replacement_id = expense.id
    LEFT JOIN amuniva.shared_expenses prior ON prior.id = incoming.original_id
    LEFT JOIN amuniva.shared_expense_replacements outgoing ON outgoing.original_id = expense.id
    LEFT JOIN amuniva.shared_expenses successor ON successor.id = outgoing.replacement_id
    LEFT JOIN amuniva.shared_expense_adjustments AS adjustment ON adjustment.expense_id = expense.id
    LEFT JOIN amuniva.shared_expenses AS original ON original.id = adjustment.original_id
    JOIN amuniva.users AS payer ON payer.id = expense.payer_user_id
    JOIN amuniva.users AS registrar ON registrar.id = expense.registered_by_user_id
), '[]'::jsonb)::jsonb AS expenses
FROM amuniva.space_memberships AS actor
WHERE actor.space_id = sqlc.arg(household_id)::uuid AND actor.user_id = sqlc.arg(actor_id)::uuid
  AND actor.space_kind = 'HOUSEHOLD' AND actor.status = 'ACTIVE';

-- name: ReadHouseholdContributions :one
WITH actor AS (
    SELECT space_id FROM amuniva.space_memberships
    WHERE space_id = sqlc.arg(household_id)::uuid AND user_id = sqlc.arg(actor_id)::uuid
      AND space_kind = 'HOUSEHOLD' AND status = 'ACTIVE'
), confirmed AS (
    SELECT e.id, CASE WHEN adjustment.negative THEN -1 ELSE 1 END AS direction
    FROM amuniva.shared_expenses AS e
    JOIN actor ON actor.space_id = e.space_id
    LEFT JOIN amuniva.shared_expense_adjustments AS adjustment ON adjustment.expense_id = e.id
    WHERE e.status IN ('CONFIRMED', 'DISPUTED')
), activity AS (
    SELECT p.payer_user_id AS user_id, confirmed.direction * p.amount_minor AS paid, 0::bigint AS allocated
    FROM confirmed JOIN amuniva.shared_expense_payments AS p ON p.expense_id = confirmed.id
    UNION ALL
    SELECT a.user_id, 0::bigint AS paid, confirmed.direction * a.amount_minor AS allocated
    FROM confirmed JOIN amuniva.shared_expense_allocations AS a ON a.expense_id = confirmed.id
), totals AS (
    SELECT user_id, sum(paid) AS paid, sum(allocated) AS allocated
    FROM activity GROUP BY user_id
)
SELECT coalesce((
    SELECT jsonb_agg(jsonb_build_object(
        'userId', member.user_id,
        'displayName', CASE WHEN u.status<>'CLOSED' THEN u.display_name END, 'accountDeleted', u.status='CLOSED',
        'paidMinor', coalesce(totals.paid, 0)::bigint::text,
        'allocatedMinor', coalesce(totals.allocated, 0)::bigint::text,
        'netMinor', (coalesce(totals.paid, 0) - coalesce(totals.allocated, 0))::bigint::text
    ) ORDER BY member.joined_at, member.user_id)
    FROM amuniva.space_memberships AS member
    JOIN amuniva.users AS u ON u.id = member.user_id
    LEFT JOIN totals ON totals.user_id = member.user_id
    WHERE member.space_id = actor.space_id AND (member.status = 'ACTIVE' OR totals.user_id IS NOT NULL)
), '[]'::jsonb)::jsonb AS contributions
FROM actor;

-- name: ReadSharedExpenseInbox :one
WITH membership AS (
    SELECT space_id FROM amuniva.space_memberships
    WHERE user_id = sqlc.arg(actor_id)::uuid AND space_kind = 'HOUSEHOLD' AND status = 'ACTIVE'
), responses AS (
    SELECT r.original_id, r.replacement_id
    FROM membership m
    JOIN amuniva.shared_expense_allocations a ON a.space_id = m.space_id AND a.user_id = sqlc.arg(actor_id)::uuid
    JOIN amuniva.shared_expenses e ON e.id = a.expense_id AND e.status = 'CONFIRMED'
    JOIN amuniva.shared_expense_replacements r ON r.replacement_id = e.id
    WHERE a.status = 'PENDING' AND NOT EXISTS (SELECT 1 FROM amuniva.shared_expense_gifts g
        WHERE g.expense_id = a.expense_id AND g.participant_id = a.user_id)
), tasks AS (
    SELECT e.id, e.public_id, e.space_id, e.description, e.expense_date, e.total_minor, e.payer_user_id,
           a.amount_minor AS allocation_minor, 'PAYER_RESPONSE' AS action
    FROM membership
    JOIN amuniva.shared_expenses AS e ON e.space_id = membership.space_id
    LEFT JOIN amuniva.shared_expense_allocations AS a ON a.expense_id = e.id AND a.user_id = sqlc.arg(actor_id)::uuid
    WHERE e.payer_user_id = sqlc.arg(actor_id)::uuid AND e.status = 'PENDING_PAYER'
    UNION ALL
    SELECT e.id, e.public_id, e.space_id, e.description, e.expense_date, e.total_minor, e.payer_user_id,
           a.amount_minor AS allocation_minor,
           CASE WHEN EXISTS (SELECT 1 FROM responses WHERE replacement_id = e.id) THEN 'EDIT_RESPONSE'
                WHEN a.status = 'PENDING' THEN 'ALLOCATION_RESPONSE' ELSE 'ALLOCATION_VOID_CONFIRMATION' END AS action
    FROM amuniva.shared_expense_allocations AS a
    JOIN membership ON membership.space_id = a.space_id
    JOIN amuniva.shared_expenses AS e ON e.id = a.expense_id
    WHERE a.user_id = sqlc.arg(actor_id)::uuid AND a.status IN ('PENDING', 'VOID_PENDING')
      AND NOT EXISTS (SELECT 1 FROM responses WHERE original_id = e.id)
      AND ((a.status = 'PENDING' AND e.status = 'CONFIRMED') OR (a.status = 'VOID_PENDING' AND e.status = 'VOIDING'))
      AND NOT EXISTS (
          SELECT 1 FROM amuniva.shared_expense_gifts AS gift
          WHERE gift.expense_id = a.expense_id AND gift.participant_id = a.user_id
      )
    UNION ALL
    SELECT e.id, e.public_id, e.space_id, ''::text AS description, e.expense_date,
           CASE WHEN EXISTS (SELECT 1 FROM membership WHERE space_id = e.space_id) THEN a.amount_minor END AS total_minor,
           e.payer_user_id, a.amount_minor, 'GIFT_CONFIRMATION' AS action
    FROM amuniva.shared_expense_gifts AS gift
    JOIN amuniva.shared_expense_allocations AS a ON a.expense_id = gift.expense_id AND a.user_id = gift.participant_id
    JOIN amuniva.shared_expenses AS e ON e.id = gift.expense_id
    WHERE gift.participant_id = sqlc.arg(actor_id)::uuid AND gift.requires_confirmation AND gift.confirmed_at IS NULL
    UNION ALL
    SELECT e.id, e.public_id, e.space_id, e.description, e.expense_date,
           NULL::bigint AS total_minor, e.payer_user_id, a.amount_minor, 'ADMIN_VOID_CONFIRMATION' AS action
    FROM amuniva.shared_expense_admin_reversals AS pending_reversal
    JOIN amuniva.shared_expense_allocations AS a
        ON a.expense_id = pending_reversal.expense_id AND a.user_id = pending_reversal.participant_id
    JOIN amuniva.shared_expenses AS e ON e.id = a.expense_id
    WHERE NOT EXISTS (SELECT 1 FROM responses WHERE original_id = e.id)
      AND pending_reversal.participant_id = sqlc.arg(actor_id)::uuid AND pending_reversal.confirmed_at IS NULL
      AND NOT EXISTS (
          SELECT 1 FROM amuniva.shared_expense_gifts AS gift
          WHERE gift.expense_id = a.expense_id AND gift.participant_id = a.user_id
            AND gift.requires_confirmation AND gift.confirmed_at IS NULL
      )
), pending AS (
    SELECT tasks.* FROM tasks
    WHERE sqlc.narg(before_date)::date IS NULL OR (tasks.expense_date, tasks.public_id) <
          (sqlc.narg(before_date)::date, sqlc.narg(before_id)::uuid)
    ORDER BY tasks.expense_date DESC, tasks.public_id DESC
    LIMIT 51
)
SELECT coalesce(jsonb_agg(jsonb_build_object(
    'expenseId', pending.public_id,
    'replaces', prior.public_id,
    'replacedBy', successor.public_id,
    'previousDescription', prior.description,
    'previousDate', to_char(prior.expense_date, 'YYYY-MM-DD'),
    'previousTotalMinor', prior.total_minor::text,
    'previousAllocationMinor', previous.amount_minor::text,
    'householdId', pending.space_id,
    'description', pending.description,
    'expenseDate', to_char(pending.expense_date, 'YYYY-MM-DD'),
    'occurredOn', CASE WHEN pending.action = 'ADMIN_VOID_CONFIRMATION'
        THEN to_char(pending.expense_date, 'YYYY-MM-DD') END,
    'adjustmentOf', original.public_id,
    'deltaMinor', CASE WHEN adjustment.expense_id IS NOT NULL AND pending.action <> 'ADMIN_VOID_CONFIRMATION'
        THEN (CASE WHEN adjustment.negative THEN -snapshot.total_minor ELSE snapshot.total_minor END)::text END,
    'allocationDeltaMinor', CASE WHEN adjustment.expense_id IS NOT NULL
        THEN (CASE WHEN adjustment.negative THEN -pending.allocation_minor ELSE pending.allocation_minor END)::text END,
    'totalMinor', pending.total_minor::text,
    'payerId', pending.payer_user_id,
    'payerName', payer.display_name,
    'displayName', CASE WHEN pending.action = 'PAYER_RESPONSE' THEN (
        SELECT registrar.display_name FROM amuniva.shared_expenses AS snapshot
        JOIN amuniva.users AS registrar ON registrar.id = snapshot.registered_by_user_id
        WHERE snapshot.id = pending.id
    ) ELSE payer.display_name END,
    'allocationMinor', pending.allocation_minor::text,
    'action', pending.action
) ORDER BY pending.expense_date DESC, pending.public_id DESC), '[]'::jsonb)::jsonb AS items
FROM pending
LEFT JOIN amuniva.shared_expense_replacements outgoing ON outgoing.original_id = pending.id
    AND pending.action = 'ALLOCATION_VOID_CONFIRMATION'
LEFT JOIN amuniva.shared_expenses successor ON successor.id = outgoing.replacement_id
LEFT JOIN responses ON responses.replacement_id = pending.id AND pending.action = 'EDIT_RESPONSE'
LEFT JOIN amuniva.shared_expenses prior ON prior.id = responses.original_id
LEFT JOIN amuniva.shared_expense_allocations previous ON previous.expense_id = prior.id AND previous.user_id = sqlc.arg(actor_id)::uuid
LEFT JOIN amuniva.shared_expense_adjustments AS adjustment ON adjustment.expense_id = pending.id
LEFT JOIN amuniva.shared_expenses AS original ON original.id = adjustment.original_id
LEFT JOIN amuniva.shared_expenses AS snapshot ON snapshot.id = adjustment.expense_id
JOIN amuniva.users AS payer ON payer.id = pending.payer_user_id;

-- name: ListPersonalSharedExpenseActivity :many
SELECT movement_id::uuid, expense_id::uuid, household_id::uuid, description::text,
       effective_date::date, kind::text, category_id::uuid, category_name::text,
       expense_minor::bigint, funded_minor::bigint
FROM amuniva.list_personal_shared_expense_activity(
    sqlc.arg(space_id)::uuid, sqlc.arg(actor_id)::uuid, sqlc.narg(before_id)::uuid
);

-- name: ReadHouseholdPairBalances :one
SELECT amuniva.read_household_pair_balances(sqlc.arg(household_id)::uuid, sqlc.arg(actor_id)::uuid)::jsonb;

-- name: CommandHouseholdReimbursement :one
SELECT amuniva.command_household_reimbursement(
    sqlc.arg(household_id)::uuid, sqlc.arg(actor_id)::uuid,
    sqlc.narg(reimbursement_id)::uuid, sqlc.narg(counterparty_id)::uuid, sqlc.arg(action)::text,
    sqlc.narg(account_id)::uuid, sqlc.narg(effective_date)::date, sqlc.arg(amount_minor)::bigint, sqlc.narg(reason)::text
)::uuid;

-- name: ReadHouseholdReimbursements :one
SELECT amuniva.read_household_reimbursements(sqlc.arg(household_id)::uuid, sqlc.arg(actor_id)::uuid)::jsonb;

-- name: ReadPersonalHouseholdBalances :one
SELECT amuniva.read_personal_household_balances(sqlc.arg(actor_id)::uuid)::jsonb;

-- name: CheckHouseholdMembershipHistory :one
SELECT EXISTS (
    SELECT 1 FROM amuniva.space_memberships
    WHERE space_id = sqlc.arg(household_id)::uuid AND user_id = sqlc.arg(actor_id)::uuid
      AND space_kind = 'HOUSEHOLD'
)::boolean;


-- name: CommandSharedExpenseGift :one
SELECT amuniva.command_shared_expense_gift(
    sqlc.arg(household_id)::uuid, sqlc.arg(actor_id)::uuid, sqlc.arg(expense_id)::uuid,
    sqlc.arg(participant_id)::uuid, sqlc.narg(category_id)::uuid, sqlc.arg(confirm)::boolean
)::uuid;

-- name: CommandSharedExpenseAdminClosure :one
SELECT amuniva.command_shared_expense_admin_closure(
    sqlc.arg(household_id)::uuid, sqlc.arg(actor_id)::uuid,
    sqlc.arg(expense_id)::uuid, sqlc.arg(confirm)::boolean
)::uuid;

-- name: ReadOriginalAdjustmentSplit :many
SELECT e.split_method, a.user_id, a.split_parameter, a.amount_minor
FROM amuniva.shared_expenses AS e
JOIN amuniva.shared_expense_allocations AS a ON a.expense_id = e.id
JOIN amuniva.space_memberships AS m ON m.space_id = a.space_id AND m.user_id = a.user_id
WHERE e.space_id = sqlc.arg(household_id)::uuid AND e.public_id = sqlc.arg(expense_id)::uuid
  AND e.payer_user_id = sqlc.arg(actor_id)::uuid AND m.status = 'ACTIVE'
  AND a.status IN ('ACCEPTED', 'PAYER')
  AND NOT EXISTS (
      SELECT 1 FROM amuniva.shared_expense_gifts AS gift
      WHERE gift.expense_id = a.expense_id AND gift.participant_id = a.user_id
  )
ORDER BY a.member_order;

-- name: RegisterSharedExpenseAdjustment :one
SELECT amuniva.register_shared_expense_adjustment(
    sqlc.arg(household_id)::uuid, sqlc.arg(actor_id)::uuid, sqlc.arg(original_id)::uuid, sqlc.arg(negative)::boolean,
    sqlc.arg(account_id)::uuid, sqlc.narg(category_id)::uuid, sqlc.arg(description)::text,
    sqlc.arg(expense_date)::date, sqlc.arg(total_minor)::bigint, sqlc.arg(split_method)::text,
    sqlc.arg(member_ids)::uuid[], sqlc.arg(split_parameters)::bigint[], sqlc.arg(allocations)::bigint[]
)::uuid;

-- name: ReadAdjustmentRefundSplit :many
SELECT user_id::uuid, available::text
FROM amuniva.read_shared_expense_refund_split(
    sqlc.arg(household_id)::uuid, sqlc.arg(actor_id)::uuid, sqlc.arg(expense_id)::uuid
);

-- name: HasPersonalAdminVoid :one
SELECT EXISTS (
    SELECT 1
    FROM amuniva.shared_expenses AS e
    JOIN amuniva.shared_expense_admin_reversals AS r ON r.expense_id = e.id
    WHERE e.space_id = sqlc.arg(household_id)::uuid AND e.public_id = sqlc.arg(expense_id)::uuid
      AND r.participant_id = sqlc.arg(actor_id)::uuid
)::boolean;

-- name: HasPersonalGift :one
SELECT EXISTS (
    SELECT 1
    FROM amuniva.shared_expenses AS e
    JOIN amuniva.shared_expense_gifts AS g ON g.expense_id = e.id
    WHERE e.space_id = sqlc.arg(household_id)::uuid AND e.public_id = sqlc.arg(expense_id)::uuid
      AND g.participant_id = sqlc.arg(actor_id)::uuid
)::boolean;

-- name: IsSharedExpensePayer :one
SELECT (payer_user_id = sqlc.arg(actor_id)::uuid OR (sqlc.arg(allow_registrar)::boolean
        AND registered_by_user_id = sqlc.arg(actor_id)::uuid))::boolean AS is_payer
FROM amuniva.shared_expenses
WHERE space_id = sqlc.arg(household_id)::uuid AND public_id = sqlc.arg(expense_id)::uuid;

-- name: CanVoidSharedExpense :one
SELECT EXISTS (
    SELECT 1 FROM amuniva.shared_expenses
    WHERE space_id = sqlc.arg(household_id)::uuid AND public_id = sqlc.arg(expense_id)::uuid
      AND (payer_user_id = sqlc.arg(actor_id)::uuid
           OR (status = 'PENDING_PAYER' AND registered_by_user_id = sqlc.arg(actor_id)::uuid))
);

-- name: HasSharedExpenseAllocation :one
SELECT EXISTS (
    SELECT 1 FROM amuniva.shared_expenses AS e
    JOIN amuniva.shared_expense_allocations AS a ON a.expense_id = e.id
    WHERE e.space_id = sqlc.arg(household_id)::uuid AND e.public_id = sqlc.arg(expense_id)::uuid
      AND a.user_id = sqlc.arg(actor_id)::uuid AND a.user_id <> e.payer_user_id
)::boolean;

-- name: HasHouseholdReimbursementRole :one
SELECT amuniva.has_household_reimbursement_role(
    sqlc.arg(household_id)::uuid, sqlc.arg(reimbursement_id)::uuid, sqlc.arg(debtor_id)::uuid, sqlc.arg(creditor_id)::uuid
)::boolean;

-- name: HasHouseholdReimbursementRelationship :one
SELECT amuniva.has_household_reimbursement_relationship(
    sqlc.arg(household_id)::uuid, sqlc.arg(actor_id)::uuid, sqlc.arg(counterparty_id)::uuid
)::boolean;

-- name: ReadSharedExpenseFunding :one
SELECT amuniva.read_shared_expense_funding(sqlc.arg(space_id)::uuid, sqlc.arg(actor_id)::uuid, sqlc.arg(expense_id)::uuid)::jsonb;

-- name: PendingEditReversal :one
SELECT prior.public_id FROM amuniva.shared_expenses e
JOIN amuniva.shared_expense_replacements r ON r.replacement_id = e.id
JOIN amuniva.shared_expenses prior ON prior.id = r.original_id
JOIN amuniva.shared_expense_allocations a ON a.expense_id = prior.id AND a.user_id = sqlc.arg(actor_id)::uuid
WHERE e.space_id = sqlc.arg(household_id)::uuid AND e.public_id = sqlc.arg(expense_id)::uuid
  AND (a.status = 'VOID_PENDING' OR EXISTS (
      SELECT 1 FROM amuniva.shared_expense_admin_reversals ar
      WHERE ar.expense_id = prior.id AND ar.participant_id = a.user_id AND ar.confirmed_at IS NULL
  ));
