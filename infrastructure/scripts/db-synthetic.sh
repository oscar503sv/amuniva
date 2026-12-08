#!/usr/bin/env bash
# DB-10: genera datos sintéticos para EXPLAIN SOLO en postgres_test.
#
# Guardas:
#  1. La URL debe apuntar exactamente al puerto que postgres_test publica en
#     loopback (se niega con cualquier otra URL, incluida la de desarrollo).
#  2. psql exige -v con valores; el SQL rechaza una base que no esté vacía.
#
# Volumen configurable por entorno (valores por defecto abajo):
#   SYNTH_USERS SYNTH_LIGHT_PER_SPACE SYNTH_HEAVY_1 SYNTH_HEAVY_2
#   SYNTH_IDEMPOTENCY SYNTH_OUTBOX_PROCESSED SYNTH_OUTBOX_PENDING SYNTH_OUTBOX_LEASED
#
# Uso: task db:reset-test --yes && task db:test-migrations && task db:synthetic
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

users=$(psql "$DB_TEST_MIGRATE_URL" -tAc "SELECT count(*) FROM amuniva.users" 2>/dev/null || echo x)
if [ "$users" != "0" ]; then
  echo "la base de pruebas no está vacía (usuarios: ${users}); usa task db:reset-test --yes y migra antes" >&2
  exit 1
fi

psql "$DB_TEST_MIGRATE_URL" \
  -v ON_ERROR_STOP=1 \
  -v synth_users="${SYNTH_USERS:-1000}" \
  -v synth_light_per_space="${SYNTH_LIGHT_PER_SPACE:-10}" \
  -v synth_heavy_1="${SYNTH_HEAVY_1:-50000}" \
  -v synth_heavy_2="${SYNTH_HEAVY_2:-100000}" \
  -v synth_idempotency="${SYNTH_IDEMPOTENCY:-10000}" \
  -v synth_outbox_processed="${SYNTH_OUTBOX_PROCESSED:-50000}" \
  -v synth_outbox_pending="${SYNTH_OUTBOX_PENDING:-4000}" \
  -v synth_outbox_leased="${SYNTH_OUTBOX_LEASED:-1000}" \
  -f infrastructure/scripts/db-synthetic.sql
