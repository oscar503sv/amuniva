-- name: GetObligation :one
SELECT o.public_id, o.name, o.currency_code, o.expected_minor, o.frequency, o.frequency_interval,
       o.day_of_month, o.day_of_week, o.month_of_year, o.start_date, o.end_date, o.status,
       o.reminder_days, o.reminder_enabled, o.created_at, o.updated_at, o.suggested_account_id,
       o.loan_account_id, o.card_account_id,
       c.public_id AS category_public_id
FROM amuniva.obligations o
LEFT JOIN amuniva.transaction_categories c ON c.id = o.category_id
WHERE o.space_id = sqlc.arg(space_id) AND o.public_id = sqlc.arg(public_id);

-- name: ListObligations :many
SELECT o.public_id, o.name, o.currency_code, o.expected_minor, o.frequency, o.frequency_interval,
       o.day_of_month, o.day_of_week, o.month_of_year, o.start_date, o.end_date, o.status,
       o.reminder_days, o.reminder_enabled, o.created_at, o.updated_at, o.suggested_account_id,
       o.loan_account_id, o.card_account_id,
       c.public_id AS category_public_id
FROM amuniva.obligations o
LEFT JOIN amuniva.transaction_categories c ON c.id = o.category_id
WHERE o.space_id = sqlc.arg(space_id)
  AND (sqlc.narg(after_id)::uuid IS NULL OR o.public_id > sqlc.narg(after_id))
ORDER BY o.public_id
LIMIT sqlc.arg(page_size);

-- name: LockObligation :one
SELECT id, public_id, category_id, suggested_account_id, loan_account_id, card_account_id, name, expected_minor, frequency, frequency_interval,
       day_of_month, day_of_week, month_of_year, start_date, end_date, status, reminder_days, reminder_enabled, materialized_through
FROM amuniva.obligations
WHERE space_id = $1 AND public_id = $2
FOR NO KEY UPDATE;

-- name: LockActiveObligationSchedules :many
SELECT id, expected_minor, frequency, frequency_interval, day_of_month, day_of_week,
       month_of_year, start_date, end_date, materialized_through
FROM amuniva.obligations
WHERE space_id = $1 AND status = 'ACTIVE' AND start_date <= sqlc.arg(horizon)::date
  AND (end_date IS NULL OR end_date >= sqlc.arg(backfill_floor)::date)
  AND (materialized_through IS NULL OR (materialized_through < sqlc.arg(horizon)::date
      AND (end_date IS NULL OR materialized_through < end_date)))
ORDER BY id
FOR NO KEY UPDATE;

-- name: InsertObligation :one
INSERT INTO amuniva.obligations (
    space_id, currency_code, name, category_id, suggested_account_id, loan_account_id, card_account_id, expected_minor,
    frequency, frequency_interval, day_of_month, day_of_week, month_of_year,
    start_date, end_date, status, reminder_days, reminder_enabled
) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18)
RETURNING id, public_id;

-- name: UpdateObligation :exec
UPDATE amuniva.obligations
SET name = $3, category_id = $4, suggested_account_id = $5, loan_account_id = $6, card_account_id = $7, expected_minor = $8, frequency = $9,
    frequency_interval = $10, day_of_month = $11, day_of_week = $12, month_of_year = $13,
    start_date = $14, end_date = $15, status = $16, reminder_days = $17, reminder_enabled = $18, updated_at = now()
WHERE id = $1 AND space_id = $2;

-- name: SetObligationMaterializedThrough :exec
UPDATE amuniva.obligations SET materialized_through = $3
WHERE id = $1 AND space_id = $2;

-- name: FindObligationCategory :one
SELECT id FROM amuniva.transaction_categories
WHERE space_id = $1 AND public_id = $2 AND kind = 'EXPENSE' AND active;

-- name: FindObligationAccount :one
SELECT id FROM amuniva.financial_accounts
WHERE space_id = $1 AND id = $2 AND currency_code = $3 AND status = 'ACTIVE';

-- name: MaterializeOccurrences :exec
INSERT INTO amuniva.obligation_occurrences (obligation_id, space_id, currency_code, due_date, expected_minor)
SELECT sqlc.arg(obligation_id), sqlc.arg(space_id), sqlc.arg(currency_code), dates.due_date, sqlc.arg(expected_minor)
FROM unnest(sqlc.arg(dates)::date[]) AS dates(due_date)
WHERE NOT EXISTS (
    SELECT 1 FROM amuniva.obligation_occurrences v
    WHERE v.obligation_id = sqlc.arg(obligation_id) AND v.due_date = dates.due_date
)
ON CONFLICT (obligation_id, due_date) DO NOTHING;

-- name: RemoveObsoleteOccurrences :exec
DELETE FROM amuniva.obligation_occurrences
WHERE obligation_id = $1 AND space_id = $2 AND due_date > sqlc.arg(today)::date AND status = 'PENDING'
    AND NOT (due_date = ANY(sqlc.arg(dates)::date[]));

-- name: RefreshOccurrenceEstimates :exec
UPDATE amuniva.obligation_occurrences SET expected_minor = $3
WHERE obligation_id = $1 AND space_id = $2 AND due_date > sqlc.arg(today)::date
    AND status = 'PENDING' AND NOT amount_adjusted AND expected_minor <> $3;

-- name: ListOccurrences :many
SELECT v.public_id, o.public_id AS obligation_public_id, v.due_date, v.expected_minor, v.status,
       v.currency_code, v.paid_at, m.public_id AS transaction_public_id, m.amount_minor AS paid_minor,
       o.card_account_id, o.loan_account_id
FROM amuniva.obligation_occurrences v
JOIN amuniva.obligations o ON o.id = v.obligation_id AND o.space_id = v.space_id
LEFT JOIN amuniva.financial_transactions m ON m.id = v.financial_transaction_id AND m.space_id = v.space_id
WHERE v.space_id = sqlc.arg(space_id) AND v.due_date BETWEEN sqlc.arg(from_date)::date AND sqlc.arg(to_date)::date
    AND (sqlc.narg(filter_status)::text IS NULL OR v.status = sqlc.narg(filter_status))
    AND (sqlc.narg(after_date)::date IS NULL OR (v.due_date, v.public_id) > (sqlc.narg(after_date), sqlc.narg(after_id)::uuid))
ORDER BY v.due_date, v.public_id
LIMIT sqlc.arg(page_size);

-- name: SummarizePendingOccurrences :many
-- SUM(bigint) uses numeric. The final cast rejects totals outside int64.
SELECT currency_code,
       COALESCE(SUM(expected_minor) FILTER (
           WHERE due_date BETWEEN sqlc.arg(month_from)::date AND sqlc.arg(month_to)::date
       ), 0)::bigint AS pending_minor,
       COUNT(*) FILTER (
           WHERE due_date BETWEEN sqlc.arg(month_from)::date AND sqlc.arg(month_to)::date
       ) AS pending_count,
       COUNT(*) FILTER (
           WHERE due_date BETWEEN sqlc.arg(overdue_from)::date AND sqlc.arg(overdue_to)::date
       ) AS overdue_count
FROM amuniva.obligation_occurrences
WHERE space_id = sqlc.arg(space_id) AND status = 'PENDING'
  AND (due_date BETWEEN sqlc.arg(month_from)::date AND sqlc.arg(month_to)::date
    OR due_date BETWEEN sqlc.arg(overdue_from)::date AND sqlc.arg(overdue_to)::date)
GROUP BY currency_code
ORDER BY currency_code;

-- name: LockOccurrence :one
SELECT id, status, financial_transaction_id, due_date, reminder_dismissed_at, reminder_snoozed_until
FROM amuniva.obligation_occurrences
WHERE space_id = $1 AND public_id = $2
FOR NO KEY UPDATE;

-- name: LockReminderOccurrence :one
SELECT v.id, v.due_date, v.reminder_dismissed_at, v.reminder_snoozed_until
FROM amuniva.obligation_occurrences v
JOIN amuniva.obligations o ON o.id = v.obligation_id AND o.space_id = v.space_id
JOIN amuniva.users u ON u.id = sqlc.arg(actor_id)
WHERE v.space_id = sqlc.arg(space_id) AND v.public_id = sqlc.arg(public_id)
  AND v.status = 'PENDING'
  AND o.status = 'ACTIVE'
  AND o.reminder_enabled
  AND u.status = 'ACTIVE'
  AND u.reminders_enabled
FOR NO KEY UPDATE OF v;

-- name: GetOccurrenceTransactionPublicID :one
SELECT public_id FROM amuniva.financial_transactions WHERE space_id = $1 AND id = $2;

-- name: ChangeOccurrenceStatus :exec
UPDATE amuniva.obligation_occurrences SET status = $3, financial_transaction_id = NULL, paid_at = NULL
WHERE id = $1 AND space_id = $2;

-- name: AdjustOccurrenceAmount :exec
UPDATE amuniva.obligation_occurrences SET expected_minor = $3, amount_adjusted = true
WHERE id = $1 AND space_id = $2;

-- name: PayOccurrence :exec
UPDATE amuniva.obligation_occurrences SET status = 'PAID', financial_transaction_id = $3, paid_at = now()
WHERE id = $1 AND space_id = $2;

-- name: ReopenOccurrenceForReversal :one
UPDATE amuniva.obligation_occurrences
SET status = 'PENDING', financial_transaction_id = NULL, paid_at = NULL,
    reminder_dismissed_at = NULL, reminder_snoozed_until = NULL
WHERE space_id = $1 AND financial_transaction_id = $2
RETURNING public_id;

-- name: LockExpenseObligation :one
SELECT o.name, o.card_account_id, o.loan_account_id
FROM amuniva.obligation_occurrences v
JOIN amuniva.obligations o ON o.id = v.obligation_id AND o.space_id = v.space_id
WHERE v.space_id = sqlc.arg(space_id) AND v.public_id = sqlc.arg(public_id)
FOR SHARE OF o;

-- name: ListReminders :many
SELECT v.public_id AS occurrence_id, o.public_id AS obligation_id, o.name AS obligation_name,
       v.due_date, v.expected_minor, v.currency_code, o.card_account_id
FROM amuniva.obligation_occurrences v
JOIN amuniva.obligations o ON o.id = v.obligation_id AND o.space_id = v.space_id
WHERE v.space_id = sqlc.arg(space_id)
  AND v.status = 'PENDING'
  AND o.status = 'ACTIVE'
  AND o.reminder_enabled
  AND o.reminder_days IS NOT NULL
  AND v.due_date <= sqlc.arg(today)::date + o.reminder_days::integer
  AND v.reminder_dismissed_at IS NULL
  AND (v.reminder_snoozed_until IS NULL OR v.reminder_snoozed_until <= sqlc.arg(today)::date)
  AND (
    sqlc.narg(after_due)::date IS NULL
    OR (
      CASE WHEN v.due_date < sqlc.arg(today)::date THEN 0 ELSE 1 END,
      v.due_date,
      v.public_id
    ) > (
      CASE WHEN sqlc.narg(after_due)::date < sqlc.arg(today)::date THEN 0 ELSE 1 END,
      sqlc.narg(after_due)::date,
      sqlc.narg(after_id)::uuid
    )
  )
ORDER BY CASE WHEN v.due_date < sqlc.arg(today)::date THEN 0 ELSE 1 END, v.due_date, v.public_id
LIMIT sqlc.arg(page_size);

-- name: CountReminders :one
SELECT count(*)
FROM amuniva.obligation_occurrences v
JOIN amuniva.obligations o ON o.id = v.obligation_id AND o.space_id = v.space_id
WHERE v.space_id = sqlc.arg(space_id)
  AND v.status = 'PENDING'
  AND o.status = 'ACTIVE'
  AND o.reminder_enabled
  AND o.reminder_days IS NOT NULL
  AND v.due_date <= sqlc.arg(today)::date + o.reminder_days::integer
  AND v.reminder_dismissed_at IS NULL
  AND (v.reminder_snoozed_until IS NULL OR v.reminder_snoozed_until <= sqlc.arg(today)::date);

-- name: DismissOccurrenceReminder :execrows
UPDATE amuniva.obligation_occurrences
SET reminder_dismissed_at = statement_timestamp(), reminder_snoozed_until = NULL
WHERE id = $1 AND space_id = $2 AND status = 'PENDING' AND reminder_dismissed_at IS NULL;

-- name: SnoozeOccurrenceReminder :execrows
UPDATE amuniva.obligation_occurrences
SET reminder_snoozed_until = sqlc.arg(snoozed_until)::date
WHERE id = sqlc.arg(id) AND space_id = sqlc.arg(space_id) AND status = 'PENDING'
  AND reminder_dismissed_at IS NULL
  AND reminder_snoozed_until IS DISTINCT FROM sqlc.arg(snoozed_until)::date;

-- name: FindObligationCardAccount :one
SELECT f.id, f.kind, f.status
FROM amuniva.financial_accounts AS f
WHERE f.space_id = sqlc.arg(space_id)::uuid AND f.id = sqlc.arg(account_id)::uuid;

-- name: LockOccurrenceForCardPayment :one
SELECT v.id, v.status, v.financial_transaction_id, v.reminder_dismissed_at,
       v.reminder_snoozed_until, o.card_account_id, o.name AS obligation_name
FROM amuniva.obligation_occurrences AS v
JOIN amuniva.obligations AS o ON o.id = v.obligation_id AND o.space_id = v.space_id
WHERE v.space_id = sqlc.arg(space_id)::uuid AND v.public_id = sqlc.arg(public_id)::uuid
FOR NO KEY UPDATE OF v;

-- name: GetActiveCardPaymentObligation :one
SELECT public_id
FROM amuniva.obligations
WHERE space_id = sqlc.arg(space_id)::uuid
  AND card_account_id = sqlc.arg(card_account_id)::uuid
  AND status = 'ACTIVE'
ORDER BY id
LIMIT 1;
