-- +goose Up
SET LOCAL lock_timeout = '5s';

-- Keep the default account catalog in sync with ProvisionSystemLedgerAccounts.
INSERT INTO amuniva.ledger_accounts (space_id, currency_code, name, class, system_key)
SELECT s.id, s.currency_code, a.name, a.class, a.system_key
FROM amuniva.spaces AS s
CROSS JOIN (VALUES
    ('Patrimonio de apertura', 'EQUITY', 'OPENING_EQUITY'),
    ('Ingresos', 'INCOME', 'INCOME'),
    ('Gastos', 'EXPENSE', 'EXPENSE')
) AS a (name, class, system_key)
WHERE s.kind = 'PERSONAL'
ON CONFLICT (space_id, system_key, counterparty_space_id) WHERE system_key IS NOT NULL DO NOTHING;

-- +goose Down
-- Keep the accounts and balances because they may already have postings.
SELECT 1;
