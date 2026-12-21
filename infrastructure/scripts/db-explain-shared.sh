#!/usr/bin/env bash
# Compare shared-expense history plans on an isolated, migrated postgres_test.
set -euo pipefail

endpoint=$(docker compose --profile test port postgres_test 5432)
case "$endpoint" in
  127.0.0.1:*) ;;
  *) echo "postgres_test debe publicar su puerto en loopback" >&2; exit 1 ;;
esac
case "${DB_TEST_MIGRATE_URL:-}" in
  postgres://app_migrator:*@"$endpoint"/amuniva\?sslmode=disable) ;;
  *) echo "DB_TEST_MIGRATE_URL debe apuntar a postgres_test" >&2; exit 1 ;;
esac

python3 - "$1" backend/db/migrations/00060_shared_refund_projections.sql backend/db/migrations/00055_shared_expense_adjustments.sql <<'PY' |
import re
import sys
from pathlib import Path

print("""
BEGIN;
DO $$
DECLARE
    scenario integer;
    sample record;
    home uuid;
    participant uuid;
    expense uuid;
    i integer;
BEGIN
    IF (SELECT count(*) FROM amuniva.journal_entries) < 89000 THEN
        RAISE EXCEPTION 'Run task db:synthetic with at least 89000 journal entries first';
    END IF;
    FOR scenario IN 1..2 LOOP
        SELECT s.id AS space_id, s.personal_owner_user_id AS actor, a.id AS account, c.public_id AS category
        INTO STRICT sample
        FROM amuniva.spaces s
        JOIN amuniva.financial_accounts a ON a.space_id = s.id AND a.kind = 'BANK'
        JOIN amuniva.transaction_categories c ON c.space_id = s.id AND c.kind = 'EXPENSE'
        WHERE s.name = 'Espacio sintético ' || scenario;
        SELECT personal_owner_user_id INTO STRICT participant
        FROM amuniva.spaces WHERE name = 'Espacio sintético ' || (scenario + 2);
        INSERT INTO amuniva.spaces (kind, currency_code, name)
        VALUES ('HOUSEHOLD','USD','Benchmark shared expense ' || scenario) RETURNING id INTO home;
        INSERT INTO amuniva.households (space_id, created_by_user_id) VALUES (home,sample.actor);
        INSERT INTO amuniva.space_memberships (space_id,space_kind,user_id,role)
        VALUES (home,'HOUSEHOLD',sample.actor,'ADMIN'), (home,'HOUSEHOLD',participant,'MEMBER');
        INSERT INTO amuniva.budgets(space_id, currency_code, period, total_limit)
        VALUES (sample.space_id, 'USD', DATE '2026-11-01', 100000);
        FOR i IN 1..(CASE scenario WHEN 1 THEN 4000 ELSE 12 END) LOOP
            expense := amuniva.command_shared_expense(home, sample.actor, NULL, 'REGISTER',
                sample.account, sample.category, sample.actor, 'Benchmark', DATE '2026-12-01' - (i % 30),
                100, 'EQUAL', ARRAY[sample.actor,participant], ARRAY[0,0]::bigint[], ARRAY[50,50]::bigint[]);
            IF i % 5 = 0 THEN
                PERFORM amuniva.command_shared_expense(home, sample.actor, expense, 'VOID',
                    NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL);
            END IF;
        END LOOP;
    END LOOP;
END;
$$;
SET CONSTRAINTS ALL IMMEDIATE;
ANALYZE amuniva.financial_transactions;
ANALYZE amuniva.shared_expenses;
ANALYZE amuniva.journal_entries;
ANALYZE amuniva.shared_expense_postings;
ANALYZE amuniva.journal_postings;
SET plan_cache_mode = force_custom_plan;
SELECT count(*) AS global_journals FROM amuniva.journal_entries;
SELECT s.name, (SELECT count(*) FROM amuniva.journal_entries j WHERE j.space_id = s.id) AS personal_journals,
       (SELECT count(*) FROM amuniva.shared_expense_postings p WHERE p.personal_space_id = s.id) AS shared_links
FROM amuniva.spaces s WHERE s.name IN ('Espacio sintético 1','Espacio sintético 2') ORDER BY s.name;
""")
def prepare(name, migration, function, params, types):
    body = migration.split(f"FUNCTION amuniva.{function}(", 1)[1].split("AS $$", 1)[1].split("$$;", 1)[0]
    body = re.sub(r"\bp_\w+\b", lambda match: f"${params.index(match[0]) + 1}", body)
    print(f"PREPARE {name} ({types}) AS {body.strip()}")


baseline, history, budget = (Path(file).read_text() for file in sys.argv[1:])
for name, migration, consumption in (("before", baseline, baseline), ("after", history, budget)):
    prepare(f"history_{name}", migration, "read_shared_expense_movements",
            ("p_space", "p_actor", "p_id", "p_account", "p_category", "p_types",
             "p_from", "p_to", "p_before", "p_before_id", "p_limit"),
            "uuid,uuid,uuid,uuid,uuid,text[],date,date,date,uuid,integer")
    prepare(f"budget_{name}", consumption, "get_shared_expense_budget_consumption",
            ("p_space", "p_actor", "p_from", "p_to"), "uuid,uuid,date,date")
for scenario in (1, 2):
    print(f"""SELECT id AS target_space, personal_owner_user_id AS target_actor
FROM amuniva.spaces WHERE name = 'Espacio sintético {scenario}' \\gset""")
    for attempt in range(4):
        for name in (("before", "after") if attempt % 2 == 0 else ("after", "before")):
            for query, args in (
                ("history", "NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, 50"),
                ("budget", "DATE '2026-11-01', DATE '2026-12-01'"),
            ):
                print(f"\\echo scenario={scenario} attempt={attempt} version={name} query={query}")
                print(f"""EXPLAIN (ANALYZE, BUFFERS, TIMING OFF)
EXECUTE {query}_{name} (:'target_space', :'target_actor', {args});""")
# Also exercise the actual sqlc statements, including the entire budget
# breakdown. PostgreSQL can switch to a generic plan after five executions.
def sqlc_query(file, name):
    source = Path(f"backend/internal/infra/db/dbgen/{file}.sql.go").read_text()
    return source.split(f"const {name} = `", 1)[1].split("`", 1)[0]

for scenario in (1, 2):
    print(f"""SELECT s.id AS target_space, s.personal_owner_user_id AS target_actor, b.id AS budget_id
FROM amuniva.spaces s JOIN amuniva.budgets b ON b.space_id = s.id AND b.period = DATE '2026-11-01'
WHERE s.name = 'Espacio sintético {scenario}' \\gset""")
    for mode in ("auto", "force_generic_plan"):
        print(f"SET LOCAL plan_cache_mode = {mode};")
        for query, file, name, args in (
            ("history", "transactions", "readSharedExpenseMovements",
             ":'target_space', :'target_actor', NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, 50"),
            ("breakdown", "budgets", "getBudgetBreakdown",
             ":'target_space', DATE '2026-11-01', DATE '2026-12-01', :'target_actor', :'budget_id'"),
        ):
            print(f"PREPARE {query} AS {sqlc_query(file, name)};")
            for attempt in range(1, 9):
                print(f"\\echo scenario={scenario} attempt={attempt} mode={mode} query={query}")
                print(f"EXPLAIN (ANALYZE, BUFFERS, TIMING OFF) EXECUTE {query} ({args});")
            print(f"SELECT name, generic_plans, custom_plans FROM pg_prepared_statements WHERE name = '{query}';")
            print(f"DEALLOCATE {query};")
print("ROLLBACK;")
PY
  psql "$DB_TEST_MIGRATE_URL" -v ON_ERROR_STOP=1 -X |
  awk '
    function fail(line) {
      print "Unexpected global journal access in " current ": " line > "/dev/stderr"
      failed = 1
    }
    pending && !/Index Cond:/ { fail(pending) }
    { pending = "" }
    /^scenario=/ { current = $0; after = /version=after/ }
    after && !/never executed/ {
      if (/Seq Scan on journal_entries/) fail($0)
      if (/Index (Only )?Scan (Backward )?using .* on journal_entries( |$)/) pending = $0
    }
    { print }
    END { exit failed }
  '
