#!/usr/bin/env bash
# DBT-001. Invocado por Task desde la raíz con las variables de .env.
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

dump_dir=$(mktemp -d)
trap 'rm -rf -- "$dump_dir"' EXIT

migrate() (
  cd backend
  GOOSE_DRIVER=postgres GOOSE_DBSTRING="$DB_TEST_MIGRATE_URL" \
    go tool -modfile=tools/go.mod goose -dir db/migrations "$@"
)

dump_schema() {
  # Clave fija para que el metacomando de protección de pg_dump sea reproducible.
  # Los dumps solo se comparan. La clave de pg_dump no es una credencial de PostgreSQL.
  docker compose --profile test exec -T postgres_test sh -ec '
    PGPASSWORD="$(cat /run/secrets/postgres_admin_password)" exec pg_dump \
      --username "$POSTGRES_USER" --dbname "$POSTGRES_DB" \
      --schema-only --restrict-key=AmunivaDBT001
  '
}

migrate up
dump_schema > "$dump_dir/first.sql"
migrate down-to 0
migrate up
dump_schema > "$dump_dir/second.sql"
diff -u "$dump_dir/first.sql" "$dump_dir/second.sql"
echo "DBT-001: esquema idéntico después de up → down a 0 → up."
