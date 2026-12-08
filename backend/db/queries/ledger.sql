-- name: ProvisionSystemLedgerAccounts :exec
INSERT INTO amuniva.ledger_accounts (space_id, currency_code, name, class, system_key)
SELECT s.id, s.currency_code, a.name, a.class, a.system_key
FROM amuniva.spaces AS s
CROSS JOIN (VALUES
    ('Patrimonio de apertura', 'EQUITY', 'OPENING_EQUITY'),
    ('Ingresos', 'INCOME', 'INCOME'),
    ('Gastos', 'EXPENSE', 'EXPENSE')
) AS a (name, class, system_key)
WHERE s.id = sqlc.arg(space_id) AND s.kind = 'PERSONAL'
ON CONFLICT (space_id, system_key, counterparty_space_id) WHERE system_key IS NOT NULL DO NOTHING;

-- name: ListLedgerAccountsBySpace :many
SELECT id, space_id, currency_code, name, class, system_key, counterparty_space_id, status, created_at
FROM amuniva.ledger_accounts
WHERE space_id = $1
ORDER BY id;

-- name: GetLedgerAccountBalance :one
SELECT ledger_account_id, space_id, currency_code, debit_total_minor, credit_total_minor, updated_at
FROM amuniva.ledger_account_balances
WHERE ledger_account_id = $1 AND space_id = $2;

-- name: ListFinancialAccountsBySpace :many
SELECT id, space_id, currency_code, ledger_account_id, name, kind, status, include_in_overview, created_at, updated_at
FROM amuniva.financial_accounts
WHERE space_id = $1
ORDER BY id;
