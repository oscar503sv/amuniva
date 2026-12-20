#!/usr/bin/env bash
# Compare repeated reimbursement read plans in one connection.
# Use a migrated postgres_test with at least three fixture users, outside any active household,
# including two users with active bank accounts and three with expense categories. All writes roll back.
set -euo pipefail

compose=(docker compose)
if [[ -n "${COMPOSE_PROJECT_NAME:-}" ]]; then
  compose+=(-p "$COMPOSE_PROJECT_NAME")
fi
endpoint=$("${compose[@]}" --profile test port postgres_test 5432)
case "$endpoint" in
  127.0.0.1:*) ;;
  *) echo "postgres_test debe publicar su puerto en loopback" >&2; exit 1 ;;
esac
case "${DB_TEST_MIGRATE_URL:-}" in
  postgres://app_migrator:*@"$endpoint"/amuniva\?sslmode=disable) ;;
  *) echo "DB_TEST_MIGRATE_URL debe apuntar a postgres_test" >&2; exit 1 ;;
esac

python3 - backend/db/queries/shared_expenses.sql <<'PY' |
import sys
from pathlib import Path

print("""
BEGIN;
SET LOCAL plan_cache_mode = auto;
DO $$
DECLARE
    source record;
    available_users uuid[];
    debtor uuid;
    other_member uuid;
    debtor_category uuid;
    debtor_account uuid;
    payment uuid;
    other_category uuid;
    home uuid;
    expense uuid;
    original uuid;
BEGIN
    SELECT array_agg(u.id) INTO available_users
    FROM amuniva.users AS u
    WHERE NOT EXISTS (
        SELECT 1 FROM amuniva.space_memberships AS m
        WHERE m.user_id = u.id AND m.space_kind = 'HOUSEHOLD' AND m.status = 'ACTIVE'
    );
    SELECT s.personal_owner_user_id AS payer, a.id AS account, c.public_id AS category INTO STRICT source
    FROM amuniva.spaces AS s
    JOIN amuniva.financial_accounts AS a ON a.space_id = s.id AND a.kind = 'BANK' AND a.status = 'ACTIVE'
    JOIN amuniva.transaction_categories AS c ON c.space_id = s.id AND c.kind = 'EXPENSE' AND c.active
    WHERE s.personal_owner_user_id = ANY(available_users)
    ORDER BY s.id, a.id, c.public_id LIMIT 1;
    SELECT s.personal_owner_user_id, c.public_id, a.id INTO STRICT debtor, debtor_category, debtor_account
    FROM amuniva.spaces AS s JOIN amuniva.transaction_categories AS c ON c.space_id = s.id AND c.kind = 'EXPENSE' AND c.active
    JOIN amuniva.financial_accounts AS a ON a.space_id = s.id AND a.kind = 'BANK' AND a.status = 'ACTIVE'
    WHERE s.personal_owner_user_id = ANY(available_users) AND s.personal_owner_user_id <> source.payer ORDER BY s.id, c.public_id, a.id LIMIT 1;
    SELECT s.personal_owner_user_id, c.public_id INTO STRICT other_member, other_category
    FROM amuniva.spaces AS s JOIN amuniva.transaction_categories AS c ON c.space_id = s.id AND c.kind = 'EXPENSE' AND c.active
    WHERE s.personal_owner_user_id = ANY(available_users) AND s.personal_owner_user_id NOT IN (source.payer, debtor) ORDER BY s.id, c.public_id LIMIT 1;

    INSERT INTO amuniva.spaces (kind, currency_code, name)
    VALUES ('HOUSEHOLD', 'USD', 'Benchmark reembolsos') RETURNING id INTO home;
    INSERT INTO amuniva.households (space_id, created_by_user_id) VALUES (home, source.payer);
    INSERT INTO amuniva.space_memberships (space_id, space_kind, user_id, role)
    VALUES (home, 'HOUSEHOLD', source.payer, 'ADMIN'), (home, 'HOUSEHOLD', debtor, 'MEMBER'),
           (home, 'HOUSEHOLD', other_member, 'MEMBER');
    FOR i IN 1..1400 LOOP
        expense := amuniva.command_shared_expense(home, source.payer, NULL, 'REGISTER',
            source.account, source.category, source.payer, 'Benchmark',
            DATE '2026-11-30' - (i % 30), 300, 'EQUAL', ARRAY[source.payer, debtor, other_member],
            ARRAY[0,0,0]::bigint[], ARRAY[100,100,100]::bigint[]);
        IF i <= 1350 THEN
            PERFORM amuniva.command_shared_expense(home, debtor, expense, 'ACCEPT',
                NULL, debtor_category, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL);
            PERFORM amuniva.command_shared_expense(home, other_member, expense, 'ACCEPT',
                NULL, other_category, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL);
            original := expense;
        END IF;
    END LOOP;
    payment := amuniva.command_household_reimbursement(home, debtor, NULL, source.payer,
        'REGISTER', debtor_account, DATE '2026-11-30', 100000, NULL);
    PERFORM amuniva.command_household_reimbursement(home, source.payer, payment, debtor,
        'CONFIRM', source.account, NULL, NULL, NULL);
    PERFORM set_config('amuniva.explain_household', home::text, true);
    PERFORM set_config('amuniva.explain_payer', source.payer::text, true);
    PERFORM set_config('amuniva.explain_debtor', debtor::text, true);
    PERFORM set_config('amuniva.explain_expense', original::text, true);
END;
$$;
SET CONSTRAINTS ALL IMMEDIATE;
ANALYZE amuniva.shared_expenses;
ANALYZE amuniva.shared_expense_allocations;
SELECT current_setting('amuniva.explain_household') AS household, current_setting('amuniva.explain_payer') AS payer,
       current_setting('amuniva.explain_debtor') AS debtor, current_setting('amuniva.explain_expense') AS expense \\gset
""")
query = Path(sys.argv[1]).read_text().split("-- name: ReadSharedExpenseInbox :one\n", 1)[1].split("\n-- name:", 1)[0]
query = query.replace("sqlc.arg(actor_id)", "$1").replace("sqlc.narg(before_date)", "$2").replace("sqlc.narg(before_id)", "$3")
print("PREPARE inbox (uuid,date,uuid) AS " + query)
for mode in ("auto", "force_custom_plan"):
    print("ALTER FUNCTION amuniva.household_reimbursement_capacity(uuid, uuid, uuid) SET plan_cache_mode = " + mode + ";")
    for attempt in range(1, 9):
        for name, query in (
            ("pair", "SELECT amuniva.read_household_pair_balances(:'household', :'payer');"),
            ("personal", "SELECT amuniva.read_personal_household_balances(:'payer');"),
            ("single_pair", "SELECT * FROM amuniva.household_reimbursement_capacity(:'household', :'debtor', :'payer');"),
            ("refund", "SELECT * FROM amuniva.read_shared_expense_refund_split(:'household', :'payer', :'expense');"),
            ("inbox", "EXECUTE inbox (:'debtor', NULL, NULL);"),
        ):
            print(f"\\echo mode={mode} query={name} call={attempt}")
            print("EXPLAIN (ANALYZE, BUFFERS, TIMING OFF) " + query)
print("ROLLBACK;")
PY
  psql "$DB_TEST_MIGRATE_URL" -v ON_ERROR_STOP=1 -X
