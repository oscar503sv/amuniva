-- name: CreateUserLedgerAccount :one
INSERT INTO amuniva.ledger_accounts (space_id, currency_code, name, class)
VALUES ($1, $2, $3, $4) RETURNING id;

-- name: CreateFinancialAccount :one
INSERT INTO amuniva.financial_accounts (space_id, currency_code, ledger_account_id, ledger_class, name, kind, include_in_overview)
VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING id;

-- name: CreateCreditCardDetails :exec
INSERT INTO amuniva.credit_card_details (financial_account_id, credit_limit_minor, statement_day, due_day)
VALUES ($1, $2, $3, $4);

-- name: GetCurrencyExponent :one
SELECT minor_units FROM amuniva.currencies WHERE code = $1;

-- name: PostFinancialAccountOpening :exec
SELECT amuniva.post_financial_account_opening(
    sqlc.arg(space_id)::uuid, sqlc.arg(actor_user_id)::uuid, sqlc.arg(account_id)::uuid, sqlc.arg(amount)::bigint
);

-- name: ListUserFinancialAccounts :many
SELECT f.id, f.name, f.kind, f.ledger_class, f.status, f.include_in_overview, f.currency_code,
       f.created_at, c.minor_units, b.debit_total_minor, b.credit_total_minor,
       d.credit_limit_minor, d.statement_day, d.due_day
FROM amuniva.financial_accounts AS f
JOIN amuniva.currencies AS c ON c.code = f.currency_code
JOIN amuniva.ledger_account_balances AS b ON b.ledger_account_id = f.ledger_account_id AND b.space_id = f.space_id
LEFT JOIN amuniva.credit_card_details AS d ON d.financial_account_id = f.id
WHERE f.space_id = $1
ORDER BY f.created_at, f.id;

-- name: GetUserFinancialAccount :one
SELECT f.id, f.name, f.kind, f.ledger_class, f.status, f.include_in_overview, f.currency_code,
       f.created_at, c.minor_units, b.debit_total_minor, b.credit_total_minor,
       d.credit_limit_minor, d.statement_day, d.due_day
FROM amuniva.financial_accounts AS f
JOIN amuniva.currencies AS c ON c.code = f.currency_code
JOIN amuniva.ledger_account_balances AS b ON b.ledger_account_id = f.ledger_account_id AND b.space_id = f.space_id
LEFT JOIN amuniva.credit_card_details AS d ON d.financial_account_id = f.id
WHERE f.space_id = $1 AND f.id = $2;
