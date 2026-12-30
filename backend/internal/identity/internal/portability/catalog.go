// Package portability streams the explicit v1 personal data projections.
package portability

// All queries bind exactly one UUID from the authorized snapshot. Suffixes
// _minor and _member trigger mandatory decimal and pseudonym transformations.
type entity struct {
	name, description, sql string
	byUser                 bool
}

const ledger = `WITH ledger AS (
 SELECT id,'L'||row_number() OVER(ORDER BY id) AS ledger_ref,name,class,system_key,counterparty_space_id,status,created_at
 FROM amuniva.ledger_accounts WHERE space_id=$1
) `

var entities = []entity{
	{"profile", "Perfil y preferencias / Profile and preferences", `
 SELECT id,email,email_verified_at,display_name,preferred_locale,time_zone,reminders_enabled,avatar_icon,avatar_color,
 week_start,hide_amounts_by_default,household_emails,marketing_emails,created_at,updated_at FROM amuniva.users WHERE id=$1`, true},
	{"beta_invitations", "Invitaciones a la beta aceptadas / Accepted beta invitations", `
 SELECT created_at,expires_at,accepted_at FROM amuniva.beta_invitations WHERE accepted_by=$1 ORDER BY created_at,id`, true},
	{"legal_acceptances", "Aceptaciones de términos y privacidad / Terms and privacy acceptances", `
 SELECT text_version,recorded_at,source FROM amuniva.legal_acceptances WHERE user_id=$1 ORDER BY recorded_at,text_version`, true},
	{"marketing_consent", "Historial de consentimiento / Consent history", `
 SELECT granted,recorded_at,source,text_version FROM amuniva.export_consents($1)`, true},
	{"personal_space", "Espacio personal / Personal space", `
 SELECT id,name,currency_code,created_at,updated_at FROM amuniva.spaces WHERE id=$1`, false},
	{"personal_plan", "Plan efectivo / Effective plan", `
 SELECT plan,version FROM amuniva.space_plans WHERE space_id=$1`, false},
	{"plus_purchases", "Compras Plus / Plus purchases", `
 SELECT o.term,p.recorded_at,p.currency,p.amount_minor,p.starts_at,p.ends_at,
 (p.review IS NOT NULL AND r.payment_id IS NULL) AS under_review,r.refunded_at FROM amuniva.plus_orders o
 JOIN amuniva.plus_effective p ON p.order_id=o.id LEFT JOIN amuniva.plus_refunds r ON r.payment_id=p.id
 WHERE o.buyer=$1 ORDER BY p.recorded_at,p.id`, true},
	{"plan_grants", "Historial de concesiones / Grant history", `
 SELECT origin,plan,version,starts_at,expires_at,revoked_at FROM amuniva.plan_grants WHERE space_id=$1 ORDER BY starts_at,id`, false},
	{"accounts", "Cuentas financieras / Financial accounts", ledger + `
 SELECT a.id,l.ledger_ref,a.name,a.kind,a.currency_code,a.status,a.include_in_overview,a.created_at,a.updated_at
 FROM amuniva.financial_accounts a JOIN ledger l ON l.id=a.ledger_account_id WHERE a.space_id=$1 ORDER BY a.id`, false},
	{"cards", "Tarjetas / Credit cards", `
 SELECT d.financial_account_id,d.credit_limit_minor,d.statement_day,d.due_day,d.card_color
 FROM amuniva.credit_card_details d JOIN amuniva.financial_accounts a ON a.id=d.financial_account_id WHERE a.space_id=$1 ORDER BY 1`, false},
	{"loans", "Préstamos / Loans", `
 SELECT financial_account_id,creditor,original_minor,annual_rate_e4,term_months,installment_minor,payment_day,start_date,created_at,updated_at
 FROM amuniva.loan_details WHERE space_id=$1 ORDER BY 1`, false},
	{"receivables", "Cuentas por cobrar / Receivables", `
 SELECT financial_account_id,debtor,original_minor,expected_date,note,created_at,updated_at
 FROM amuniva.receivable_details WHERE space_id=$1 ORDER BY 1`, false},
	{"categories", "Categorías / Categories", `
 SELECT public_id AS id,kind,name,active,created_at FROM amuniva.transaction_categories WHERE space_id=$1 ORDER BY id`, false},
	{"movements", "Movimientos privados / Personal transactions", `
 SELECT t.public_id AS id,j.public_id AS entry_id,t.kind,t.primary_account_id,t.other_account_id,c.public_id AS category_id,
 t.amount_minor,t.description,t.effective_date,r.public_id AS reversal_of,t.created_at
 FROM amuniva.financial_transactions t JOIN amuniva.journal_entries j ON j.id=t.journal_entry_id AND j.space_id=t.space_id
 LEFT JOIN amuniva.transaction_categories c ON c.id=t.category_id AND c.space_id=t.space_id
 LEFT JOIN amuniva.financial_transactions r ON r.id=t.reversal_of_transaction_id AND r.space_id=t.space_id
 WHERE t.space_id=$1 ORDER BY t.id`, false},
	{"installments", "Compras a cuotas / Installment plans", `
 SELECT t.public_id AS movement_id,d.installment_count,d.installment_minor,d.first_installment_date,d.annual_rate_e4,d.created_at
 FROM amuniva.card_installment_plans d JOIN amuniva.financial_transactions t ON t.id=d.transaction_id AND t.space_id=d.space_id
 WHERE d.space_id=$1 ORDER BY 1`, false},
	{"loan_payments", "Pagos de deuda / Loan payments", `
 SELECT t.public_id AS movement_id,d.principal_minor,d.interest_minor,d.fees_minor,c.public_id AS category_id
 FROM amuniva.loan_payment_details d JOIN amuniva.financial_transactions t ON t.id=d.transaction_id AND t.space_id=d.space_id
 LEFT JOIN amuniva.transaction_categories c ON c.id=d.category_id AND c.space_id=d.space_id WHERE d.space_id=$1 ORDER BY 1`, false},
	{"collections", "Cobros / Receivable collections", `
 SELECT t.public_id AS movement_id,d.principal_minor,d.interest_minor,c.public_id AS category_id
 FROM amuniva.receivable_collection_details d JOIN amuniva.financial_transactions t ON t.id=d.transaction_id AND t.space_id=d.space_id
 LEFT JOIN amuniva.transaction_categories c ON c.id=d.category_id AND c.space_id=d.space_id WHERE d.space_id=$1 ORDER BY 1`, false},
	{"budgets", "Presupuestos mensuales / Monthly budgets", `
 SELECT id,period,total_limit AS total_limit_minor,created_at,updated_at FROM amuniva.budgets WHERE space_id=$1 ORDER BY period`, false},
	{"budget_allocations", "Asignaciones / Budget allocations", `
 SELECT a.budget_id,c.public_id AS category_id,a.amount AS amount_minor FROM amuniva.budget_allocations a
 JOIN amuniva.transaction_categories c ON c.id=a.category_id AND c.space_id=a.space_id WHERE a.space_id=$1 ORDER BY 1,2`, false},
	{"event_budgets", "Eventos y proyectos / Events and projects", `
 SELECT id,name,start_date,end_date,target_minor,currency_code,status FROM amuniva.event_budgets
 WHERE space_id=$1 ORDER BY start_date,id`, false},
	{"event_budget_movements", "Gastos por evento / Event expenses", `
 SELECT l.budget_id,t.public_id AS movement_id FROM amuniva.event_budget_movements l
 JOIN amuniva.financial_transactions t ON t.id=l.transaction_id AND t.space_id=l.space_id
 WHERE l.space_id=$1 ORDER BY 1,2`, false},
	{"goals", "Metas / Goals", `
 SELECT public_id AS id,name,target_minor,target_date,note,status,featured,created_at,updated_at,archived_at
 FROM amuniva.goals WHERE space_id=$1 ORDER BY 1`, false},
	{"goal_contributions", "Aportes, retiros y usos / Contributions, withdrawals and uses", `
 SELECT h.public_id AS id,g.public_id AS goal_id,h.kind,h.amount_minor,h.contribution_date,h.note,h.created_at,h.voided_at,
 h.financial_account_id,t.public_id AS movement_id FROM amuniva.goal_contributions h
 JOIN amuniva.goals g ON g.id=h.goal_id AND g.space_id=h.space_id
 LEFT JOIN amuniva.financial_transactions t ON t.id=h.financial_transaction_id AND t.space_id=h.space_id
 WHERE h.space_id=$1 ORDER BY 1`, false},
	{"household_goal_lots", "Mis aportes de hogar / My household contributions", `
 SELECT l.public_id AS id,g.public_id AS goal_id,g.name AS goal_name,l.account_id,l.amount_minor,l.contribution_date,
 l.withdrawn AS withdrawn_minor,l.spent AS released_by_spending_minor,l.committed AS committed_minor,l.released_at
 FROM amuniva.household_goal_lots l JOIN amuniva.goals g ON g.id=l.goal_id
 WHERE l.personal_id=$1 ORDER BY l.id`, false},
	{"household_goal_uses", "Mis usos de metas compartidas / My household goal uses", `
 SELECT l.public_id AS contribution_id,e.public_id AS expense_id,x.amount_minor,x.state
 FROM amuniva.household_goal_lots l JOIN amuniva.household_goal_uses x ON x.lot_id=l.id
 JOIN amuniva.shared_expenses e ON e.id=x.expense_id WHERE l.personal_id=$1 ORDER BY l.id,e.id`, false},
	{"earmarks", "Apartados actuales / Current earmarks", `
 SELECT a.financial_account_id,g.public_id AS goal_id,a.amount_minor FROM amuniva.goal_earmarks a
 JOIN amuniva.goals g ON g.id=a.goal_id WHERE a.space_id=$1 ORDER BY 1,2`, false},
	{"obligations", "Obligaciones y recurrencia / Obligations and recurrence rules", `
 SELECT o.public_id AS id,o.name,c.public_id AS category_id,o.suggested_account_id,o.loan_account_id,o.card_account_id,o.expected_minor,
 o.frequency,o.frequency_interval,o.day_of_month,o.day_of_week,o.month_of_year,o.start_date,o.end_date,o.status,
 o.reminder_days,o.reminder_enabled,o.materialized_through,o.created_at,o.updated_at FROM amuniva.obligations o
 LEFT JOIN amuniva.transaction_categories c ON c.id=o.category_id AND c.space_id=o.space_id WHERE o.space_id=$1 ORDER BY 1`, false},
	{"occurrences", "Vencimientos y avisos / Due dates and reminders", `
 SELECT d.public_id AS id,o.public_id AS obligation_id,d.due_date,d.expected_minor,d.amount_adjusted,d.status,
 t.public_id AS movement_id,d.paid_at,d.reminder_dismissed_at,d.reminder_snoozed_until
 FROM amuniva.obligation_occurrences d JOIN amuniva.obligations o ON o.id=d.obligation_id AND o.space_id=d.space_id
 LEFT JOIN amuniva.financial_transactions t ON t.id=d.financial_transaction_id AND t.space_id=d.space_id WHERE d.space_id=$1 ORDER BY 1`, false},
	{"ledger_accounts", "Libro y acumulados / Ledger accounts and totals", ledger + `
 SELECT l.ledger_ref,l.name,l.class,l.system_key,l.counterparty_space_id AS household_id,l.status,l.created_at,
 b.debit_total_minor,b.credit_total_minor,b.updated_at FROM ledger l
 JOIN amuniva.ledger_account_balances b ON b.ledger_account_id=l.id WHERE b.space_id=$1 ORDER BY l.id`, false},
	{"entries", "Asientos / Journal entries", `
 SELECT j.public_id AS id,j.kind,j.effective_date,r.public_id AS reversal_of,j.created_at FROM amuniva.journal_entries j
 LEFT JOIN amuniva.journal_entries r ON r.id=j.reversal_of_id AND r.space_id=j.space_id WHERE j.space_id=$1 ORDER BY j.id`, false},
	{"postings", "Partidas / Journal postings", ledger + `
 SELECT j.public_id AS entry_id,l.ledger_ref,p.debit_minor,p.credit_minor,p.created_at FROM amuniva.journal_postings p
 JOIN ledger l ON l.id=p.ledger_account_id JOIN amuniva.journal_entries j ON j.id=p.journal_entry_id AND j.space_id=p.space_id
 WHERE p.space_id=$1 ORDER BY p.id`, false},
	{"households", "Membresías propias / Your memberships", `
 SELECT s.id,s.name,m.role,m.status,m.joined_at,m.left_at,h.archived_at
 FROM amuniva.space_memberships m JOIN amuniva.spaces s ON s.id=m.space_id JOIN amuniva.households h ON h.space_id=s.id
 WHERE m.user_id=$1 ORDER BY 1`, true},
	{"membership_history", "Cambios de membresía / Membership changes", `
 SELECT e.space_id AS household_id,e.event_type,e.occurred_at FROM amuniva.space_membership_events e
 JOIN amuniva.households h ON h.space_id=e.space_id WHERE e.user_id=$1 ORDER BY e.id`, true},
	{"split_rules", "Regla actual y peso propio / Current split and own weight", `
 SELECT m.space_id AS household_id,CASE WHEN w.user_id IS NULL THEN 'EQUAL' ELSE 'PERCENT' END AS method,w.basis_points
 FROM amuniva.space_memberships m LEFT JOIN amuniva.household_split_rule_weights w ON w.space_id=m.space_id AND w.user_id=m.user_id
 WHERE m.user_id=$1 AND m.space_kind='HOUSEHOLD' AND m.status='ACTIVE' ORDER BY 1`, true},
	{"household_event_budgets", "Eventos del hogar / Household events", `
 SELECT b.id,b.space_id AS household_id,b.name,b.start_date,b.end_date,b.target_minor,b.currency_code,b.status
 FROM amuniva.household_event_budgets b JOIN amuniva.space_memberships m ON m.space_id=b.space_id
 WHERE m.user_id=$1 AND m.status='ACTIVE' AND m.role IN ('ADMIN','MEMBER') ORDER BY b.id`, true},
	{"household_event_expenses", "Gastos propios por evento del hogar / Your household event expenses", `
 SELECT l.budget_id,e.public_id AS expense_id FROM amuniva.household_event_expenses l
 JOIN amuniva.space_memberships m ON m.space_id=l.space_id
 JOIN amuniva.shared_expenses e ON e.id=l.expense_id AND e.space_id=l.space_id
 WHERE m.user_id=$1 AND m.status='ACTIVE' AND m.role IN ('ADMIN','MEMBER')
 AND (e.payer_user_id=$1 OR EXISTS (SELECT 1 FROM amuniva.shared_expense_allocations a
 WHERE a.expense_id=e.id AND a.user_id=$1)) ORDER BY l.budget_id,e.public_id`, true},
	{"shared_expenses", "Gastos y ajustes propios / Your shared expenses and adjustments", `
 WITH involved AS (
 SELECT id FROM amuniva.shared_expenses WHERE payer_user_id=$1
 UNION SELECT expense_id FROM amuniva.shared_expense_allocations WHERE user_id=$1
 ), mine AS (
 SELECT e.id,e.public_id,e.space_id,e.expense_date,e.payer_user_id,e.split_method,e.status,e.total_minor,
 a.amount_minor,a.status AS share_status,CASE WHEN e.split_method='PERCENT' THEN a.split_parameter END AS basis_points
 FROM involved i JOIN amuniva.shared_expenses e ON e.id=i.id
 LEFT JOIN amuniva.shared_expense_allocations a ON a.expense_id=e.id AND a.user_id=$1)
 SELECT m.public_id AS id,m.space_id AS household_id,m.expense_date,m.payer_user_id AS payer_member,m.split_method,m.status,
 m.share_status,m.basis_points,coalesce(m.amount_minor,0)*CASE WHEN d.negative THEN -1 ELSE 1 END AS share_minor,
 CASE WHEN m.payer_user_id=$1 THEN m.total_minor*CASE WHEN d.negative THEN -1 ELSE 1 END END AS payer_total_minor,
 original.public_id AS adjustment_of,prior.public_id AS replacement_of,
 ar.expense_id IS NOT NULL AS admin_reversal,ar.confirmed_at AS admin_reversal_confirmed_at
 FROM mine m LEFT JOIN amuniva.shared_expense_adjustments d ON d.expense_id=m.id LEFT JOIN mine original ON original.id=d.original_id
 LEFT JOIN amuniva.shared_expense_replacements r ON r.replacement_id=m.id LEFT JOIN mine prior ON prior.id=r.original_id
 LEFT JOIN amuniva.shared_expense_admin_reversals ar ON ar.expense_id=m.id AND ar.participant_id=$1 ORDER BY m.id`, true},
	{"shared_payments", "Pagos propios / Your shared payments", `
 SELECT e.public_id AS expense_id,CASE WHEN d.negative THEN -p.amount_minor ELSE p.amount_minor END AS amount_minor,p.confirmed_at
 FROM amuniva.shared_expense_payments p JOIN amuniva.shared_expenses e ON e.id=p.expense_id
 LEFT JOIN amuniva.shared_expense_adjustments d ON d.expense_id=p.expense_id WHERE p.payer_user_id=$1 ORDER BY 1`, true},
	{"gifts", "Perdones / Waived shares", `
 SELECT e.public_id AS expense_id,g.participant_id AS participant_member,a.amount_minor,g.requires_confirmation,g.confirmed_at
 FROM amuniva.shared_expense_gifts g JOIN amuniva.shared_expenses e ON e.id=g.expense_id
 JOIN amuniva.shared_expense_allocations a ON a.expense_id=g.expense_id AND a.user_id=g.participant_id
 WHERE $1 IN (e.payer_user_id,g.participant_id) ORDER BY e.id,a.member_order`, true},
	{"shared_movements", "Consumo y financiación propios / Your consumption and funding", `
 SELECT expense_id,entry_id,category_id,consumption_minor,funded_minor FROM amuniva.export_shared_entries($1) ORDER BY entry_id`, true},
	{"reimbursements", "Reembolsos / Reimbursements", `
 SELECT id,household_id,debtor_member,creditor_member,amount_minor,offset_minor,effective_date,status FROM amuniva.export_reimbursements($1) ORDER BY id`, true},
	{"payment_events", "Historial de pagos / Payment history", `
 SELECT reimbursement_id,actor_member,status,created_at,dispute_reason,entry_id FROM amuniva.export_payment_events($1) ORDER BY created_at,reimbursement_id`, true},
	{"applications", "Aplicaciones de pagos / Reimbursement applications", `
 SELECT reimbursement_id,expense_id,participant_member,amount_minor FROM amuniva.export_applications($1) ORDER BY 1,2`, true},
	{"settlements", "Liquidaciones por pareja / Pair balances", `
 SELECT household_id,counterparty_member,net_minor,max_payable_minor FROM amuniva.export_settlements($1) ORDER BY 1,2`, true},
}
