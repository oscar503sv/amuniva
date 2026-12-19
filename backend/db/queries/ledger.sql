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

-- name: ListDefaultSystemLedgerAccounts :many
SELECT id, class, system_key
FROM amuniva.ledger_accounts
WHERE space_id = sqlc.arg(space_id)
  AND system_key IN ('OPENING_EQUITY', 'INCOME', 'EXPENSE')
ORDER BY system_key;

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

-- name: PostJournalEntry :one
SELECT id::bigint AS id, public_id::uuid AS public_id
FROM amuniva.post_journal_entry(
    sqlc.arg(space_id)::uuid, sqlc.arg(currency_code)::text::bpchar, sqlc.arg(kind)::text,
    sqlc.arg(effective_date)::date, sqlc.arg(actor_user_id)::uuid,
    sqlc.arg(ledger_account_ids)::bigint[], sqlc.arg(debit_minor)::bigint[], sqlc.arg(credit_minor)::bigint[]
);

-- name: ReverseJournalEntry :one
SELECT id::bigint AS id, public_id::uuid AS public_id
FROM amuniva.reverse_journal_entry(
    sqlc.arg(space_id)::uuid, sqlc.arg(public_id)::uuid, sqlc.arg(actor_user_id)::uuid, sqlc.arg(effective_date)::date
);

-- name: GetJournalEntryByPublicID :one
SELECT id, public_id, space_id, currency_code, kind, effective_date, reversal_of_id, created_by_user_id, created_at
FROM amuniva.journal_entries
WHERE public_id = $1 AND space_id = $2;

-- name: ListJournalPostingsByEntry :many
SELECT id, journal_entry_id, ledger_account_id, space_id, currency_code, debit_minor, credit_minor, created_at
FROM amuniva.journal_postings
WHERE journal_entry_id = $1 AND space_id = $2
ORDER BY id;

-- name: VerifyLedgerBalances :one
SELECT accounts_checked::bigint, mismatched_accounts::bigint, missing_balance_rows::bigint
FROM amuniva.verify_ledger_balances();

-- name: ListPersonalSpaceIDs :many
SELECT id
FROM amuniva.spaces
WHERE kind = 'PERSONAL'
ORDER BY id;

-- name: RebuildLedgerBalances :one
SELECT run_id::uuid, spaces_processed::bigint, accounts_checked::bigint, accounts_repaired::bigint
FROM amuniva.rebuild_ledger_balances(sqlc.arg(space_id)::uuid, sqlc.arg(dry_run)::boolean);

-- name: ListLedgerBalanceMismatches :many
SELECT a.id AS ledger_account_id
FROM amuniva.ledger_accounts AS a
LEFT JOIN amuniva.ledger_account_balances AS b ON b.ledger_account_id = a.id
LEFT JOIN amuniva.journal_postings AS p ON p.ledger_account_id = a.id
WHERE a.space_id = sqlc.arg(space_id)
GROUP BY a.id, b.debit_total_minor, b.credit_total_minor
HAVING b.debit_total_minor IS DISTINCT FROM coalesce(sum(p.debit_minor), 0)
    OR b.credit_total_minor IS DISTINCT FROM coalesce(sum(p.credit_minor), 0)
ORDER BY a.id;
