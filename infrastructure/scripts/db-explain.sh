#!/usr/bin/env bash
# DB-10: EXPLAIN (ANALYZE, BUFFERS) de las consultas principales, SOLO contra
# postgres_test con datos sintéticos (requiere task db:synthetic previo).
#
# Guarda: la URL debe apuntar exactamente al puerto que postgres_test publica
# en loopback; se niega con cualquier otra URL, incluida la de desarrollo.
set -euo pipefail

test_endpoint=$(docker compose --profile test port postgres_test 5432)
case "$test_endpoint" in
  127.0.0.1:*) ;;
  *) echo "postgres_test debe publicar su puerto en loopback" >&2; exit 1 ;;
esac

case "${DB_TEST_MIGRATE_URL:-}" in
  postgres://app_migrator:*@"$test_endpoint"/amuniva\?sslmode=disable) ;;
  *) echo "DB_TEST_MIGRATE_URL debe apuntar al puerto publicado por postgres_test" >&2; exit 1 ;;
esac

movements=$(psql "$DB_TEST_MIGRATE_URL" -tAc "SELECT count(*) FROM amuniva.financial_transactions" 2>/dev/null || echo 0)
if [ "$movements" -lt 1000 ]; then
  echo "faltan datos sintéticos (movimientos: $movements); ejecuta task db:synthetic primero" >&2
  exit 1
fi

psql "$DB_TEST_MIGRATE_URL" -v ON_ERROR_STOP=1 -f infrastructure/scripts/db-explain.sql
