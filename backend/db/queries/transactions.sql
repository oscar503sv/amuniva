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
    reversal.public_id AS reversed_by_public_id,
    event_link.budget_id AS event_budget_id,
    linked_occurrence.public_id AS obligation_occurrence_public_id,
    linked_obligation.public_id AS obligation_public_id,
    linked_obligation.name AS obligation_name,
    linked_occurrence.due_date AS obligation_due_date,
    COALESCE(CASE WHEN t.kind = 'ADJUSTMENT' OR original.kind = 'ADJUSTMENT' THEN (
        SELECT CASE WHEN (p.debit_minor > p.credit_minor) = (a.ledger_class = 'ASSET')
            THEN 'INCREASE' ELSE 'DECREASE' END
        FROM amuniva.financial_accounts AS a
        JOIN amuniva.journal_postings AS p ON p.ledger_account_id = a.ledger_account_id
            AND p.space_id = a.space_id
        WHERE a.id = t.primary_account_id AND a.space_id = t.space_id AND p.journal_entry_id = t.journal_entry_id
    ) END, '')::text AS adjustment_direction,
    loan_detail.principal_minor AS loan_principal_minor,
    loan_detail.interest_minor AS loan_interest_minor,
    loan_detail.fees_minor AS loan_fees_minor,
    loan_category.public_id AS loan_category_public_id,
    receivable_detail.principal_minor AS receivable_principal_minor,
    receivable_detail.interest_minor AS receivable_interest_minor,
    receivable_category.public_id AS receivable_category_public_id,
    card_plan.installment_count AS installment_count,
    card_plan.installment_minor AS installment_minor,
    card_plan.first_installment_date AS first_installment_date,
    card_plan.annual_rate_e4 AS installment_annual_rate_e4
FROM amuniva.financial_transactions AS t
LEFT JOIN amuniva.event_budget_movements event_link ON event_link.transaction_id=t.id AND event_link.space_id=t.space_id
JOIN amuniva.currencies AS c ON c.code = t.currency_code
LEFT JOIN amuniva.transaction_categories AS cat ON cat.id = t.category_id AND cat.space_id = t.space_id
LEFT JOIN amuniva.financial_transactions AS original ON original.id = t.reversal_of_transaction_id AND original.space_id = t.space_id
LEFT JOIN amuniva.financial_transactions AS reversal ON reversal.reversal_of_transaction_id = t.id AND reversal.space_id = t.space_id
LEFT JOIN amuniva.loan_payment_details AS loan_detail
    ON loan_detail.transaction_id = COALESCE(original.id, t.id) AND loan_detail.space_id = t.space_id
LEFT JOIN amuniva.transaction_categories AS loan_category
    ON loan_category.id = loan_detail.category_id AND loan_category.space_id = t.space_id
LEFT JOIN amuniva.receivable_collection_details AS receivable_detail
    ON receivable_detail.transaction_id = COALESCE(original.id, t.id) AND receivable_detail.space_id = t.space_id
LEFT JOIN amuniva.transaction_categories AS receivable_category
    ON receivable_category.id = receivable_detail.category_id AND receivable_category.space_id = t.space_id
LEFT JOIN amuniva.card_installment_plans AS card_plan
    ON card_plan.transaction_id = t.id AND card_plan.space_id = t.space_id
LEFT JOIN amuniva.obligation_occurrences AS linked_occurrence
    ON linked_occurrence.financial_transaction_id = t.id AND linked_occurrence.space_id = t.space_id
LEFT JOIN amuniva.obligations AS linked_obligation
    ON linked_obligation.id = linked_occurrence.obligation_id AND linked_obligation.space_id = linked_occurrence.space_id
WHERE t.public_id = sqlc.arg(public_id)::uuid AND t.space_id = sqlc.arg(space_id)::uuid;

-- name: GetMovementGoalUse :one
SELECT c.amount_minor, g.name AS goal_name, a.name AS account_name,
       (g.status = 'ARCHIVED')::boolean AS goal_archived,
       (a.status = 'ARCHIVED')::boolean AS account_archived
FROM amuniva.financial_transactions t
JOIN amuniva.goal_contributions c ON c.financial_transaction_id = t.id AND c.space_id = t.space_id
JOIN amuniva.goals g ON g.id = c.goal_id AND g.space_id = c.space_id
JOIN amuniva.financial_accounts a ON a.id = c.financial_account_id AND a.space_id = c.space_id
WHERE t.public_id = sqlc.arg(movement_id)::uuid AND t.space_id = sqlc.arg(space_id)::uuid;

-- name: ListFinancialTransactionsBySpace :many
-- Historial paginado por cursor opaco construido con public_id. El id BIGINT
-- interno no se expone: se resuelve dentro del mismo espacio y solo alimenta la
-- comparación de fila del índice. Con cursor nulo el COALESCE aporta la cota
-- superior ('infinity', max bigint), así que la comparación entra siempre en
-- financial_transactions_history_idx como condición de índice. El EXISTS con
-- One-Time Filter devuelve cero filas si el cursor no existe en el espacio, en
-- lugar de reiniciar el historial o filtrar datos ajenos.
-- Los filtros son opcionales y se combinan con AND. Un identificador de cuenta,
-- categoría o cursor de otro espacio no encuentra filas: la consulta filtra por
-- space_id en todos los enlaces y no revela existencia ajena.
-- account_id busca tanto la cuenta primaria como la contraparte; category_id
-- resuelve la categoría dentro del mismo espacio en una subconsulta iniciada
-- una sola vez, de modo que el filtro usa financial_transactions_history_category_idx
-- sin obligar a ordenar el resultado. Una categoría ajena o inexistente produce
-- NULL y deja la lista vacía. Las reversiones no tienen categoría y las
-- transferencias/pagos tampoco.
SELECT t.public_id, t.space_id, t.currency_code, t.journal_entry_id, t.kind,
    t.primary_account_id, t.other_account_id, t.category_id, t.amount_minor, t.description,
    t.effective_date, t.reversal_of_transaction_id, t.created_at, c.minor_units,
    cat.public_id AS category_public_id, original.public_id AS reversal_of_public_id,
    reversal.public_id AS reversed_by_public_id,
    event_link.budget_id AS event_budget_id,
    linked_occurrence.public_id AS obligation_occurrence_public_id,
    linked_obligation.public_id AS obligation_public_id,
    linked_obligation.name AS obligation_name,
    linked_occurrence.due_date AS obligation_due_date,
    COALESCE(CASE WHEN t.kind = 'ADJUSTMENT' OR original.kind = 'ADJUSTMENT' THEN (
        SELECT CASE WHEN (p.debit_minor > p.credit_minor) = (a.ledger_class = 'ASSET')
            THEN 'INCREASE' ELSE 'DECREASE' END
        FROM amuniva.financial_accounts AS a
        JOIN amuniva.journal_postings AS p ON p.ledger_account_id = a.ledger_account_id
            AND p.space_id = a.space_id
        WHERE a.id = t.primary_account_id AND a.space_id = t.space_id AND p.journal_entry_id = t.journal_entry_id
    ) END, '')::text AS adjustment_direction,
    loan_detail.principal_minor AS loan_principal_minor,
    loan_detail.interest_minor AS loan_interest_minor,
    loan_detail.fees_minor AS loan_fees_minor,
    loan_category.public_id AS loan_category_public_id,
    receivable_detail.principal_minor AS receivable_principal_minor,
    receivable_detail.interest_minor AS receivable_interest_minor,
    receivable_category.public_id AS receivable_category_public_id,
    card_plan.installment_count AS installment_count,
    card_plan.installment_minor AS installment_minor,
    card_plan.first_installment_date AS first_installment_date,
    card_plan.annual_rate_e4 AS installment_annual_rate_e4
FROM amuniva.financial_transactions AS t
LEFT JOIN amuniva.event_budget_movements event_link ON event_link.transaction_id=t.id AND event_link.space_id=t.space_id
JOIN amuniva.currencies AS c ON c.code = t.currency_code
LEFT JOIN amuniva.transaction_categories AS cat ON cat.id = t.category_id AND cat.space_id = t.space_id
LEFT JOIN amuniva.financial_transactions AS original ON original.id = t.reversal_of_transaction_id AND original.space_id = t.space_id
LEFT JOIN amuniva.financial_transactions AS reversal ON reversal.reversal_of_transaction_id = t.id AND reversal.space_id = t.space_id
LEFT JOIN amuniva.loan_payment_details AS loan_detail
    ON loan_detail.transaction_id = COALESCE(original.id, t.id) AND loan_detail.space_id = t.space_id
LEFT JOIN amuniva.transaction_categories AS loan_category
    ON loan_category.id = loan_detail.category_id AND loan_category.space_id = t.space_id
LEFT JOIN amuniva.receivable_collection_details AS receivable_detail
    ON receivable_detail.transaction_id = COALESCE(original.id, t.id) AND receivable_detail.space_id = t.space_id
LEFT JOIN amuniva.transaction_categories AS receivable_category
    ON receivable_category.id = receivable_detail.category_id AND receivable_category.space_id = t.space_id
LEFT JOIN amuniva.card_installment_plans AS card_plan
    ON card_plan.transaction_id = t.id AND card_plan.space_id = t.space_id
LEFT JOIN amuniva.obligation_occurrences AS linked_occurrence
    ON linked_occurrence.financial_transaction_id = t.id AND linked_occurrence.space_id = t.space_id
LEFT JOIN amuniva.obligations AS linked_obligation
    ON linked_obligation.id = linked_occurrence.obligation_id AND linked_obligation.space_id = linked_occurrence.space_id
WHERE t.space_id = sqlc.arg(space_id)::uuid
  AND (sqlc.narg(account_id)::uuid IS NULL
       OR t.primary_account_id = sqlc.narg(account_id)::uuid
       OR t.other_account_id = sqlc.narg(account_id)::uuid)
  AND (sqlc.narg(category_id)::uuid IS NULL
       OR t.category_id = (
           SELECT filtered_category.id FROM amuniva.transaction_categories AS filtered_category
           WHERE filtered_category.public_id = sqlc.narg(category_id)::uuid
             AND filtered_category.space_id = sqlc.arg(space_id)::uuid
       )
       OR (t.kind = 'LOAN_PAYMENT' AND EXISTS (
           SELECT 1 FROM amuniva.loan_payment_details AS loan_filter
           WHERE loan_filter.transaction_id = t.id AND loan_filter.space_id = t.space_id
             AND loan_filter.category_id = (
                 SELECT filtered_category.id FROM amuniva.transaction_categories AS filtered_category
                 WHERE filtered_category.public_id = sqlc.narg(category_id)::uuid
                   AND filtered_category.space_id = sqlc.arg(space_id)::uuid
             )
       ))
       OR (t.kind = 'RECEIVABLE_COLLECTION' AND EXISTS (
           SELECT 1 FROM amuniva.receivable_collection_details AS receivable_filter
           WHERE receivable_filter.transaction_id = t.id AND receivable_filter.space_id = t.space_id
             AND receivable_filter.category_id = (
                 SELECT filtered_category.id FROM amuniva.transaction_categories AS filtered_category
                 WHERE filtered_category.public_id = sqlc.narg(category_id)::uuid
                   AND filtered_category.space_id = sqlc.arg(space_id)::uuid
             )
       )))
  AND (sqlc.narg(types)::text[] IS NULL
       OR t.kind = ANY(sqlc.narg(types)::text[]))
  AND (sqlc.narg(from_date)::date IS NULL
       OR t.effective_date >= sqlc.narg(from_date)::date)
  AND (sqlc.narg(to_date)::date IS NULL
       OR t.effective_date <= sqlc.narg(to_date)::date)
  AND (sqlc.narg(shared_cursor_date)::date IS NULL OR t.effective_date < sqlc.narg(shared_cursor_date)::date)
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

-- name: IsMovementAccountAllowed :one
-- Validación de las rutas genéricas de movimientos: un EXPENSE sobre un
-- préstamo o una cuenta por cobrar sigue admitido (cargo explícito o
-- condonación); el SQL de contabilización no lo bloquea. INCOME rechaza
-- pasivos y cuentas por cobrar; las transferencias siguen rechazando pasivos.
SELECT EXISTS (
    SELECT 1 FROM amuniva.financial_accounts AS f
    WHERE f.id = sqlc.arg(account_id) AND f.space_id = sqlc.arg(space_id)
      AND f.status = 'ACTIVE'
      AND (
          (sqlc.arg(kind)::text = 'INCOME' AND f.ledger_class = 'ASSET' AND f.kind <> 'RECEIVABLE')
          OR (sqlc.arg(kind)::text = 'EXPENSE' AND f.ledger_class IN ('ASSET', 'LIABILITY'))
      )
);

-- name: LockAccountPair :many
SELECT id, currency_code, ledger_class, status, kind
FROM amuniva.financial_accounts
WHERE space_id = sqlc.arg(space_id)::uuid
  AND id IN (sqlc.arg(source_id)::uuid, sqlc.arg(destination_id)::uuid)
ORDER BY id
FOR SHARE;

-- name: LockFinancialTransaction :one
SELECT public_id FROM amuniva.financial_transactions
WHERE space_id = sqlc.arg(space_id)::uuid AND public_id = sqlc.arg(public_id)::uuid
FOR NO KEY UPDATE;

-- name: LockActiveMovementCategory :one
SELECT id FROM amuniva.transaction_categories
WHERE space_id = sqlc.arg(space_id)::uuid AND public_id = sqlc.arg(public_id)::uuid
  AND kind = sqlc.arg(kind)::text AND active
FOR SHARE;

-- name: UpdateMovementMetadata :exec
UPDATE amuniva.financial_transactions
SET category_id = CASE WHEN sqlc.arg(set_category)::boolean THEN sqlc.narg(category_id)::bigint ELSE category_id END,
    description = COALESCE(sqlc.narg(description)::text, description)
WHERE space_id = sqlc.arg(space_id)::uuid AND public_id = sqlc.arg(public_id)::uuid;

-- name: LockMovementForObligation :one
SELECT id, kind, other_account_id FROM amuniva.financial_transactions
WHERE space_id = $1 AND public_id = $2
FOR NO KEY UPDATE;

-- name: IsMovementReversed :one
SELECT EXISTS (SELECT 1 FROM amuniva.financial_transactions
    WHERE space_id = $1 AND reversal_of_transaction_id = $2);

-- name: AdjustmentAccountExists :one
SELECT EXISTS (
    SELECT 1 FROM amuniva.financial_accounts AS f
    WHERE f.space_id = sqlc.arg(space_id)::uuid AND f.id = sqlc.arg(account_id)::uuid
);

-- name: AdjustFinancialAccountBalance :one
SELECT transaction_public_id::uuid
FROM amuniva.adjust_financial_account_balance(
    sqlc.arg(space_id)::uuid, sqlc.arg(actor_user_id)::uuid, sqlc.arg(account_id)::uuid,
    sqlc.arg(actual_balance)::bigint, sqlc.arg(effective_date)::date, sqlc.narg(note)::text
);

-- name: IsPersonalSharedExpenseEntry :one
SELECT amuniva.is_personal_shared_expense_entry(
    sqlc.arg(space_id)::uuid, sqlc.arg(actor_id)::uuid, sqlc.arg(movement_id)::uuid
)::boolean;

-- name: ReadSharedExpenseMovements :many
SELECT public_id::uuid, effective_date::date, created_at::timestamptz, kind::text, amount_minor::bigint,
       account_id::uuid, category_public_id::uuid, description::text, expense_id::uuid, household_id::uuid,
       reversal_of::uuid, reversed_by::uuid
FROM amuniva.read_shared_expense_movements(
    sqlc.arg(space_id)::uuid, sqlc.arg(actor_id)::uuid, sqlc.narg(movement_id)::uuid,
    sqlc.narg(account_id)::uuid, sqlc.narg(category_id)::uuid, sqlc.narg(types)::text[],
    sqlc.narg(from_date)::date, sqlc.narg(to_date)::date, sqlc.narg(before_date)::date,
    sqlc.narg(before_id)::uuid, sqlc.arg(page_size)::integer
);
