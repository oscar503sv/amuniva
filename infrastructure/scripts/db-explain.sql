-- db-explain.sql · DB-10: EXPLAIN (ANALYZE, BUFFERS) de las consultas
-- principales del núcleo, SOLO sobre postgres_test con datos sintéticos.
--
-- Elige solo los dos espacios con más movimientos (los pesados del generador)
-- y mide exactamente las consultas de backend/db/queries (sqlc):
--   * historial paginado por cursor (effective_date, id) — patrón de paginación
--     del doc 03; la consulta aún no existe en db/queries y se documenta como
--     pendiente en el informe DB-10,
--   * GetLedgerAccountBalance, ListLedgerAccountsBySpace,
--     ListFinancialAccountsBySpace (ledger.sql),
--   * GetFinancialTransactionByPublicID (transactions.sql),
--   * ReserveIdempotencyRecord (idempotency.sql) — con ROLLBACK: EXPLAIN
--     ANALYZE ejecuta el INSERT y no debe dejar filas,
--   * claim_outbox_events (outbox.sql) — con ROLLBACK por lo mismo,
--   * ListLedgerBalanceMismatches (ledger.sql) — verificación completa por
--     diseño (FIN-015); su costo se evalúa en el informe.

\set ON_ERROR_STOP on

SELECT space_id AS explain_space_1, movements
FROM (
    SELECT space_id, count(*) AS movements
    FROM amuniva.financial_transactions
    GROUP BY space_id
    ORDER BY movements DESC
    LIMIT 1
) top_space \gset
SELECT min(effective_date) AS explain_from_date FROM amuniva.financial_transactions WHERE space_id = :'explain_space_1' \gset
SELECT public_id AS explain_movement_id
FROM amuniva.financial_transactions
WHERE space_id = :'explain_space_1'
ORDER BY effective_date DESC, id DESC
LIMIT 1 \gset
SELECT l.id AS explain_ledger_account
FROM amuniva.ledger_accounts l
WHERE l.space_id = :'explain_space_1' AND l.name = 'Banco sintético' \gset

\echo === 1. Historial paginado por cursor (patrón doc 03; índice financial_transactions_history_idx) ===
EXPLAIN (ANALYZE, BUFFERS)
SELECT id, public_id, kind, primary_account_id, other_account_id, category_id,
       amount_minor, description, effective_date
FROM amuniva.financial_transactions
WHERE space_id = :'explain_space_1'
  AND (effective_date, id) < ((:'explain_from_date')::date, 9223372036854775807)
ORDER BY effective_date DESC, id DESC
LIMIT 50;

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
