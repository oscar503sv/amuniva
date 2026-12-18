-- db-explain.sql · DB-10: EXPLAIN (ANALYZE, BUFFERS) de las consultas
-- principales del núcleo, SOLO sobre postgres_test con datos sintéticos.
--
-- Elige solo los dos espacios con más movimientos (los pesados del generador)
-- y mide exactamente las consultas de backend/db/queries (sqlc):
--   * historial paginado por cursor y filtros (transactions.sql,
--     ListFinancialTransactionsBySpace): sin filtros, type, categoryId,
--     accountId y rango from/to, con los parámetros opcionales de sqlc y los
--     LEFT JOIN de vínculo de obligación (índice único del vencimiento),
--   * GetLedgerAccountBalance, ListLedgerAccountsBySpace,
--     ListFinancialAccountsBySpace (ledger.sql),
--   * GetFinancialTransactionByPublicID (transactions.sql),
--   * ReserveIdempotencyRecord (idempotency.sql) — con ROLLBACK: EXPLAIN
--     ANALYZE ejecuta el INSERT y no debe dejar filas,
--   * claim_outbox_events (outbox.sql) — con ROLLBACK por lo mismo,
--   * ListLedgerBalanceMismatches (ledger.sql) — verificación completa por
--     diseño (FIN-015); su costo se evalúa en el informe.

\set ON_ERROR_STOP on

-- Igual que el autovacuum en producción: sin estadísticas el planificador
-- subestima las filas del espacio y puede preferir ordenar todo el subconjunto.
ANALYZE amuniva.financial_transactions;
ANALYZE amuniva.transaction_categories;
ANALYZE amuniva.financial_accounts;

SELECT space_id AS explain_space_1, movements
FROM (
    SELECT space_id, count(*) AS movements
    FROM amuniva.financial_transactions
    GROUP BY space_id
    ORDER BY movements DESC
    LIMIT 1
) top_space \gset
SELECT max(effective_date) - 90 AS explain_range_from,
       max(effective_date) AS explain_range_to
FROM amuniva.financial_transactions
WHERE space_id = :'explain_space_1' \gset
SELECT public_id AS explain_movement_id
FROM amuniva.financial_transactions
WHERE space_id = :'explain_space_1'
ORDER BY effective_date DESC, id DESC
LIMIT 1 \gset
SELECT l.id AS explain_ledger_account
FROM amuniva.ledger_accounts l
WHERE l.space_id = :'explain_space_1' AND l.name = 'Banco sintético' \gset
SELECT id AS explain_filter_account
FROM amuniva.financial_accounts
WHERE space_id = :'explain_space_1' AND kind = 'CASH'
ORDER BY id LIMIT 1 \gset
SELECT public_id AS explain_filter_category
FROM amuniva.transaction_categories
WHERE space_id = :'explain_space_1' AND kind = 'EXPENSE'
ORDER BY id LIMIT 1 \gset

\echo === 1. Historial paginado por cursor y filtros (transactions.sql, ListFinancialTransactionsBySpace) ===
PREPARE explain_history(uuid, uuid, uuid, text[], date, date, uuid, integer) AS
SELECT t.public_id, t.space_id, t.currency_code, t.journal_entry_id, t.kind,
    t.primary_account_id, t.other_account_id, t.category_id, t.amount_minor, t.description,
    t.effective_date, t.reversal_of_transaction_id, t.created_at, c.minor_units,
    cat.public_id AS category_public_id, original.public_id AS reversal_of_public_id,
    reversal.public_id AS reversed_by_public_id,
    linked_occurrence.public_id AS obligation_occurrence_public_id,
    linked_obligation.public_id AS obligation_public_id,
    linked_obligation.name AS obligation_name,
    linked_occurrence.due_date AS obligation_due_date
FROM amuniva.financial_transactions AS t
JOIN amuniva.currencies AS c ON c.code = t.currency_code
LEFT JOIN amuniva.transaction_categories AS cat ON cat.id = t.category_id AND cat.space_id = t.space_id
LEFT JOIN amuniva.financial_transactions AS original ON original.id = t.reversal_of_transaction_id AND original.space_id = t.space_id
LEFT JOIN amuniva.financial_transactions AS reversal ON reversal.reversal_of_transaction_id = t.id AND reversal.space_id = t.space_id
LEFT JOIN amuniva.obligation_occurrences AS linked_occurrence
    ON linked_occurrence.financial_transaction_id = t.id AND linked_occurrence.space_id = t.space_id
LEFT JOIN amuniva.obligations AS linked_obligation
    ON linked_obligation.id = linked_occurrence.obligation_id AND linked_obligation.space_id = linked_occurrence.space_id
WHERE t.space_id = $1::uuid
  AND ($2::uuid IS NULL OR t.primary_account_id = $2::uuid OR t.other_account_id = $2::uuid)
  AND ($3::uuid IS NULL OR t.category_id = (
      SELECT filtered_category.id FROM amuniva.transaction_categories AS filtered_category
      WHERE filtered_category.public_id = $3::uuid
        AND filtered_category.space_id = $1::uuid))
  AND ($4::text[] IS NULL OR t.kind = ANY($4::text[]))
  AND ($5::date IS NULL OR t.effective_date >= $5::date)
  AND ($6::date IS NULL OR t.effective_date <= $6::date)
  AND (t.effective_date, t.id) < (
      COALESCE((SELECT c.effective_date FROM amuniva.financial_transactions AS c
                WHERE c.public_id = $7::uuid AND c.space_id = $1::uuid), 'infinity'::date),
      COALESCE((SELECT c.id FROM amuniva.financial_transactions AS c
                WHERE c.public_id = $7::uuid AND c.space_id = $1::uuid), 9223372036854775807::bigint))
  AND ($7::uuid IS NULL OR EXISTS (SELECT 1 FROM amuniva.financial_transactions AS c
      WHERE c.public_id = $7::uuid AND c.space_id = $1::uuid))
ORDER BY t.effective_date DESC, t.id DESC
LIMIT $8::integer;

\echo --- 1a. Sin filtros (primera página, cursor nulo) ---
EXPLAIN (ANALYZE, BUFFERS)
EXECUTE explain_history(:'explain_space_1'::uuid, NULL, NULL, NULL, NULL, NULL, NULL, 51);

\echo --- 1b. Filtro type (REVERSAL: caso selectivo/vacío con history_kind_idx) ---
EXPLAIN (ANALYZE, BUFFERS)
EXECUTE explain_history(:'explain_space_1'::uuid, NULL, NULL, ARRAY['REVERSAL']::text[], NULL, NULL, NULL, 51);

\echo --- 1c. Filtro categoryId ---
EXPLAIN (ANALYZE, BUFFERS)
EXECUTE explain_history(:'explain_space_1'::uuid, NULL, :'explain_filter_category'::uuid, NULL, NULL, NULL, NULL, 51);

\echo --- 1d. Filtro accountId (CASH como contraparte) ---
EXPLAIN (ANALYZE, BUFFERS)
EXECUTE explain_history(:'explain_space_1'::uuid, :'explain_filter_account'::uuid, NULL, NULL, NULL, NULL, NULL, 51);

\echo --- 1e. Rango de fechas from/to (últimos 90 días del espacio) ---
EXPLAIN (ANALYZE, BUFFERS)
EXECUTE explain_history(:'explain_space_1'::uuid, NULL, NULL, NULL, :'explain_range_from'::date, :'explain_range_to'::date, NULL, 51);

DEALLOCATE explain_history;

\echo === 2. GetLedgerAccountBalance (ledger.sql) ===
EXPLAIN (ANALYZE, BUFFERS)
SELECT ledger_account_id, space_id, currency_code, debit_total_minor, credit_total_minor, updated_at
FROM amuniva.ledger_account_balances
WHERE ledger_account_id = :'explain_ledger_account'::bigint AND space_id = :'explain_space_1';

\echo === 3. ListLedgerAccountsBySpace (ledger.sql) ===
EXPLAIN (ANALYZE, BUFFERS)
SELECT id, space_id, currency_code, name, class, system_key, counterparty_space_id, status, created_at
FROM amuniva.ledger_accounts
WHERE space_id = :'explain_space_1'
ORDER BY id;

\echo === 4. ListFinancialAccountsBySpace (ledger.sql) ===
EXPLAIN (ANALYZE, BUFFERS)
SELECT id, space_id, currency_code, ledger_account_id, name, kind, status, include_in_overview, created_at, updated_at
FROM amuniva.financial_accounts
WHERE space_id = :'explain_space_1'
ORDER BY id;

\echo === 5. GetFinancialTransactionByPublicID (transactions.sql) ===
EXPLAIN (ANALYZE, BUFFERS)
SELECT * FROM amuniva.financial_transactions WHERE public_id = :'explain_movement_id' AND space_id = :'explain_space_1';

\echo === 6. ReserveIdempotencyRecord (idempotency.sql; se revierte) ===
BEGIN;
EXPLAIN (ANALYZE, BUFFERS)
INSERT INTO amuniva.idempotency_records (actor_user_id, operation, idempotency_key, request_hash)
VALUES ((SELECT personal_owner_user_id FROM amuniva.spaces WHERE id = :'explain_space_1'),
        'record_movement', 'explain-probe', decode(repeat(md5('explain'), 2), 'hex'))
ON CONFLICT (actor_user_id, operation, idempotency_key) DO NOTHING
RETURNING id;
ROLLBACK;

\echo === 7. ClaimOutboxEvents (outbox.sql; se revierte) ===
BEGIN;
EXPLAIN (ANALYZE, BUFFERS)
SELECT id, event_id, event_type, aggregate_type, aggregate_public_id, payload, attempts, claim_token, claimed_until
FROM amuniva.claim_outbox_events(100);
ROLLBACK;

\echo === 8. ListLedgerBalanceMismatches (ledger.sql; verificación completa por diseño) ===
EXPLAIN (ANALYZE, BUFFERS)
SELECT a.id AS ledger_account_id
FROM amuniva.ledger_accounts AS a
LEFT JOIN amuniva.ledger_account_balances AS b ON b.ledger_account_id = a.id
LEFT JOIN amuniva.journal_postings AS p ON p.ledger_account_id = a.id
WHERE a.space_id = :'explain_space_1'
GROUP BY a.id, b.debit_total_minor, b.credit_total_minor
HAVING b.debit_total_minor IS DISTINCT FROM coalesce(sum(p.debit_minor), 0)
    OR b.credit_total_minor IS DISTINCT FROM coalesce(sum(p.credit_minor), 0)
ORDER BY a.id;

\echo === 9. GetBudgetBreakdown (budgets.sql) ===
-- El índice de historial por tipo acota espacio, EXPENSE y rango mensual.
-- La búsqueda de reversiones puede usar financial_transactions_reversal_key.
BEGIN;
SELECT date_trunc('month', :'explain_range_to'::date)::date AS explain_budget_month,
       (date_trunc('month', :'explain_range_to'::date) + interval '1 month')::date AS explain_budget_end \gset
INSERT INTO amuniva.budgets (space_id, currency_code, period)
SELECT id, currency_code, :'explain_budget_month'::date FROM amuniva.spaces WHERE id = :'explain_space_1'::uuid
RETURNING id AS explain_budget_id \gset
INSERT INTO amuniva.budget_allocations (budget_id, space_id, category_id, amount)
SELECT :'explain_budget_id'::uuid, space_id, id, 10000
FROM amuniva.transaction_categories WHERE public_id = :'explain_filter_category'::uuid;

EXPLAIN (ANALYZE, BUFFERS)
WITH spent AS (
    SELECT t.category_id, SUM(t.amount_minor)::bigint AS amount
    FROM amuniva.financial_transactions AS t
    WHERE t.space_id = :'explain_space_1'::uuid AND t.kind = 'EXPENSE'
      AND t.effective_date >= :'explain_budget_month'::date
      AND t.effective_date < :'explain_budget_end'::date
      AND NOT EXISTS (
          SELECT 1 FROM amuniva.financial_transactions AS r
          WHERE r.reversal_of_transaction_id = t.id AND r.space_id = t.space_id
      )
    GROUP BY t.category_id
), allocated AS (
    SELECT a.category_id, a.amount
    FROM amuniva.budget_allocations AS a
    WHERE a.space_id = :'explain_space_1'::uuid AND a.budget_id = :'explain_budget_id'::uuid
)
SELECT c.public_id AS category_id,
       COALESCE(a.amount, 0)::bigint AS allocated,
       COALESCE(s.amount, 0)::bigint AS spent
FROM allocated AS a
FULL JOIN spent AS s ON a.category_id = s.category_id
LEFT JOIN amuniva.transaction_categories AS c
    ON c.id = COALESCE(a.category_id, s.category_id) AND c.space_id = :'explain_space_1'::uuid
ORDER BY c.public_id NULLS FIRST;
ROLLBACK;
