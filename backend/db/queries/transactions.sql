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
-- Columnas explícitas: nunca se proyecta el id BIGINT interno; el recurso público
-- se identifica por public_id. Las FKs internas se conservan porque las rutas de
-- servicio y las pruebas de coherencia las necesitan.
SELECT t.public_id, t.space_id, t.currency_code, t.journal_entry_id, t.kind,
    t.primary_account_id, t.other_account_id, t.category_id, t.amount_minor, t.description,
    t.effective_date, t.reversal_of_transaction_id, t.created_at, c.minor_units,
    cat.public_id AS category_public_id, original.public_id AS reversal_of_public_id,
    reversal.public_id AS reversed_by_public_id
FROM amuniva.financial_transactions AS t
JOIN amuniva.currencies AS c ON c.code = t.currency_code
LEFT JOIN amuniva.transaction_categories AS cat ON cat.id = t.category_id AND cat.space_id = t.space_id
LEFT JOIN amuniva.financial_transactions AS original ON original.id = t.reversal_of_transaction_id AND original.space_id = t.space_id
LEFT JOIN amuniva.financial_transactions AS reversal ON reversal.reversal_of_transaction_id = t.id AND reversal.space_id = t.space_id
WHERE t.public_id = sqlc.arg(public_id)::uuid AND t.space_id = sqlc.arg(space_id)::uuid;

-- name: ListFinancialTransactionsBySpace :many
-- Historial paginado por cursor opaco construido con public_id. El id BIGINT
-- interno no se expone: se resuelve dentro del mismo espacio y solo alimenta la
-- comparación de fila del índice. Con cursor nulo el COALESCE aporta la cota
-- superior ('infinity', max bigint), así que la comparación entra siempre en
-- financial_transactions_history_idx como condición de índice. El EXISTS con
-- One-Time Filter devuelve cero filas si el cursor no existe en el espacio, en
-- lugar de reiniciar el historial o filtrar datos ajenos.
SELECT t.public_id, t.space_id, t.currency_code, t.journal_entry_id, t.kind,
    t.primary_account_id, t.other_account_id, t.category_id, t.amount_minor, t.description,
    t.effective_date, t.reversal_of_transaction_id, t.created_at, c.minor_units,
    cat.public_id AS category_public_id, original.public_id AS reversal_of_public_id,
    reversal.public_id AS reversed_by_public_id
FROM amuniva.financial_transactions AS t
JOIN amuniva.currencies AS c ON c.code = t.currency_code
LEFT JOIN amuniva.transaction_categories AS cat ON cat.id = t.category_id AND cat.space_id = t.space_id
LEFT JOIN amuniva.financial_transactions AS original ON original.id = t.reversal_of_transaction_id AND original.space_id = t.space_id
LEFT JOIN amuniva.financial_transactions AS reversal ON reversal.reversal_of_transaction_id = t.id AND reversal.space_id = t.space_id
WHERE t.space_id = sqlc.arg(space_id)::uuid
  AND (t.effective_date, t.id) < (
      COALESCE((SELECT c.effective_date FROM amuniva.financial_transactions AS c
                WHERE c.public_id = sqlc.narg(cursor_public_id)::uuid
                  AND c.space_id = sqlc.arg(space_id)::uuid), 'infinity'::date),
      COALESCE((SELECT c.id FROM amuniva.financial_transactions AS c
                WHERE c.public_id = sqlc.narg(cursor_public_id)::uuid
                  AND c.space_id = sqlc.arg(space_id)::uuid), 9223372036854775807::bigint)
  )
  AND (sqlc.narg(cursor_public_id)::uuid IS NULL
       OR EXISTS (SELECT 1 FROM amuniva.financial_transactions AS c
                  WHERE c.public_id = sqlc.narg(cursor_public_id)::uuid
                    AND c.space_id = sqlc.arg(space_id)::uuid))
ORDER BY t.effective_date DESC, t.id DESC
LIMIT sqlc.arg(page_size)::integer;

-- name: CreateTransactionCategory :one
INSERT INTO amuniva.transaction_categories (space_id, kind, name) VALUES ($1, $2, $3)
RETURNING public_id;

-- name: ListTransactionCategoriesBySpace :many
SELECT public_id, kind, name, active
FROM amuniva.transaction_categories
WHERE space_id = sqlc.arg(space_id)
  AND (sqlc.arg(kind)::text = '' OR kind = sqlc.arg(kind)::text)
ORDER BY kind, id;

-- name: ArchiveTransactionCategory :execrows
UPDATE amuniva.transaction_categories SET active = false WHERE public_id = $1 AND space_id = $2 AND active;

-- name: IsTransactionAccountAllowed :one
-- Los ingresos solo admiten activos; los gastos admiten activos y pasivos
-- (compras con tarjeta u otros pasivos). La cuenta debe estar activa.
SELECT EXISTS (
    SELECT 1 FROM amuniva.financial_accounts
    WHERE id = sqlc.arg(account_id) AND space_id = sqlc.arg(space_id)
      AND status = 'ACTIVE'
      AND (
          (sqlc.arg(kind)::text = 'INCOME' AND ledger_class = 'ASSET')
          OR (sqlc.arg(kind)::text = 'EXPENSE' AND ledger_class IN ('ASSET', 'LIABILITY'))
      )
);

-- name: LockAccountPair :many
SELECT id, currency_code, ledger_class, status, kind
FROM amuniva.financial_accounts
WHERE space_id = sqlc.arg(space_id)::uuid
  AND id IN (sqlc.arg(source_id)::uuid, sqlc.arg(destination_id)::uuid)
ORDER BY id
FOR SHARE;
