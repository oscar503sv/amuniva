-- name: CreateUserLedgerAccount :one
INSERT INTO amuniva.ledger_accounts (space_id, currency_code, name, class)
VALUES ($1, $2, $3, $4) RETURNING id;

-- name: CreateFinancialAccount :one
INSERT INTO amuniva.financial_accounts (space_id, currency_code, ledger_account_id, ledger_class, name, kind, include_in_overview)
VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING id;

-- name: CreateCreditCardDetails :exec
INSERT INTO amuniva.credit_card_details (financial_account_id, credit_limit_minor, statement_day, due_day, card_color)
VALUES ($1, $2, $3, $4, $5);

-- name: GetCurrencyExponent :one
SELECT minor_units FROM amuniva.currencies WHERE code = $1;

-- name: PostFinancialAccountOpening :exec
SELECT amuniva.post_financial_account_opening(
    sqlc.arg(space_id)::uuid, sqlc.arg(actor_user_id)::uuid, sqlc.arg(account_id)::uuid, sqlc.arg(amount)::bigint
);

-- name: ListUserFinancialAccounts :many
SELECT f.id, f.name, f.kind, f.ledger_class, f.status, f.include_in_overview, f.currency_code,
       f.created_at, c.minor_units, b.debit_total_minor, b.credit_total_minor,
       d.credit_limit_minor, d.statement_day, d.due_day, d.card_color,
       earmarks.total::bigint AS earmarked_minor,
       round((CASE WHEN f.ledger_class = 'ASSET' THEN b.debit_total_minor - b.credit_total_minor
                   ELSE b.credit_total_minor - b.debit_total_minor END - earmarks.total)
             * power(0.1::numeric, c.minor_units), c.minor_units)::text AS available,
       (f.status = 'ACTIVE' AND NOT EXISTS (
           SELECT 1 FROM amuniva.financial_transactions AS t
           WHERE t.space_id = f.space_id AND (t.primary_account_id = f.id OR t.other_account_id = f.id)
       )) AS opening_balance_editable
FROM amuniva.financial_accounts AS f
JOIN amuniva.currencies AS c ON c.code = f.currency_code
JOIN amuniva.ledger_account_balances AS b ON b.ledger_account_id = f.ledger_account_id AND b.space_id = f.space_id
LEFT JOIN amuniva.credit_card_details AS d ON d.financial_account_id = f.id
CROSS JOIN LATERAL (
    SELECT COALESCE(sum(e.amount_minor), 0) AS total
    FROM amuniva.goal_earmarks e WHERE e.space_id = f.space_id AND e.financial_account_id = f.id
) AS earmarks
WHERE f.space_id = $1 AND (sqlc.arg(status_filter)::text = 'ALL' OR f.status = sqlc.arg(status_filter))
ORDER BY f.created_at, f.id;

-- name: GetUserFinancialAccount :one
SELECT f.id, f.name, f.kind, f.ledger_class, f.status, f.include_in_overview, f.currency_code,
       f.created_at, c.minor_units, b.debit_total_minor, b.credit_total_minor,
       d.credit_limit_minor, d.statement_day, d.due_day, d.card_color,
       earmarks.total::bigint AS earmarked_minor,
       round((CASE WHEN f.ledger_class = 'ASSET' THEN b.debit_total_minor - b.credit_total_minor
                   ELSE b.credit_total_minor - b.debit_total_minor END - earmarks.total)
             * power(0.1::numeric, c.minor_units), c.minor_units)::text AS available,
       (f.status = 'ACTIVE' AND NOT EXISTS (
           SELECT 1 FROM amuniva.financial_transactions AS t
           WHERE t.space_id = f.space_id AND (t.primary_account_id = f.id OR t.other_account_id = f.id)
       )) AS opening_balance_editable
FROM amuniva.financial_accounts AS f
JOIN amuniva.currencies AS c ON c.code = f.currency_code
JOIN amuniva.ledger_account_balances AS b ON b.ledger_account_id = f.ledger_account_id AND b.space_id = f.space_id
LEFT JOIN amuniva.credit_card_details AS d ON d.financial_account_id = f.id
CROSS JOIN LATERAL (
    SELECT COALESCE(sum(e.amount_minor), 0) AS total
    FROM amuniva.goal_earmarks e WHERE e.space_id = f.space_id AND e.financial_account_id = f.id
) AS earmarks
WHERE f.space_id = $1 AND f.id = $2;

-- name: LockUserFinancialAccount :one
SELECT kind, status, ledger_account_id
FROM amuniva.financial_accounts
WHERE space_id = $1 AND id = $2
FOR NO KEY UPDATE;

-- name: UpdateUserFinancialAccount :exec
UPDATE amuniva.financial_accounts
SET name = coalesce(sqlc.narg(name), name),
    include_in_overview = coalesce(sqlc.narg(include_in_overview), include_in_overview),
    status = coalesce(sqlc.narg(status), status),
    updated_at = now()
WHERE space_id = $1 AND id = $2;

-- name: UpdateUserLedgerAccount :execrows
UPDATE amuniva.ledger_accounts
SET name = coalesce(sqlc.narg(name), name), status = coalesce(sqlc.narg(status), status)
WHERE space_id = $1 AND id = $2 AND system_key IS NULL;

-- name: UpdateUserCreditCard :execrows
UPDATE amuniva.credit_card_details
SET credit_limit_minor = CASE WHEN sqlc.arg(set_limit)::boolean THEN sqlc.narg(credit_limit_minor) ELSE credit_limit_minor END,
    statement_day = CASE WHEN sqlc.arg(set_statement)::boolean THEN sqlc.narg(statement_day) ELSE statement_day END,
    due_day = CASE WHEN sqlc.arg(set_due)::boolean THEN sqlc.narg(due_day) ELSE due_day END,
    card_color = coalesce(sqlc.narg(card_color), card_color)
WHERE financial_account_id = $1;

-- name: CorrectFinancialAccountOpening :exec
SELECT amuniva.correct_financial_account_opening(
    sqlc.arg(space_id)::uuid, sqlc.arg(actor_user_id)::uuid, sqlc.arg(account_id)::uuid,
    sqlc.arg(amount)::bigint, sqlc.arg(request_id)::text
);
