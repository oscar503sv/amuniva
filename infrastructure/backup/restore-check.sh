#!/usr/bin/env bash
# Ensayo de restauración (ADR-077): restaura una copia cifrada en un PostgreSQL desechable,
# sin red ni puertos, y comprueba el esquema y el libro mayor. No toca ningún entorno.
#
#   restore-check.sh <copia.dump.age> <identidad-age>
set -euo pipefail
set +x
umask 077

die() { echo "ERROR: $*" >&2; exit 1; }
[[ $# == 2 && -f "$1" && -f "$2" ]] || die 'uso: restore-check.sh <copia.dump.age> <identidad-age>'
backup=$1 identity=$2
[[ "$(basename "$backup")" =~ -([0-9a-f]{40})\.dump\.age$ ]] || die 'el nombre de la copia no incluye el commit'
tag=${BASH_REMATCH[1]}
repository=${AMUNIVA_IMAGE_REPOSITORY:-ghcr.io/oscar503sv/amuniva}
name="amuniva-restore-$$"
work=$(mktemp -d)
cleanup() {
  docker rm -fv "$name" > /dev/null 2>&1 || true
  docker network rm "$name" > /dev/null 2>&1 || true
  rm -rf -- "$work"
}
trap cleanup EXIT
started=$SECONDS

for secret in postgres_admin_password app_migrator_password app_runtime_password app_readonly_password app_worker_password; do
  head -c 32 /dev/urandom | od -An -tx1 | tr -d ' \n' > "$work/$secret"
done
chmod 0444 "$work"/*
docker network create --internal "$name" > /dev/null
mounts=()
for file in "$work"/*; do mounts+=(-v "$file:/run/secrets/$(basename "$file"):ro"); done
docker run -d --name "$name" --network "$name" --network-alias postgres --shm-size 256m --memory 1g \
  -e POSTGRES_USER=postgres -e POSTGRES_DB=amuniva -e POSTGRES_INITDB_ARGS=--auth=scram-sha-256 \
  -e POSTGRES_PASSWORD_FILE=/run/secrets/postgres_admin_password "${mounts[@]}" \
  "$repository/postgres:$tag" postgres -c config_file=/etc/postgresql/postgresql.conf \
  -c shared_buffers=128MB -c log_statement=none -c log_min_duration_statement=-1 -c log_min_error_statement=panic > /dev/null
for _ in $(seq 1 60); do
  docker exec "$name" pg_isready -q -h 127.0.0.1 -U postgres -d amuniva && break
  sleep 1
done
# shellcheck disable=SC2016 # se expande dentro del contenedor
as_admin='PGPASSWORD=$(cat /run/secrets/postgres_admin_password); export PGPASSWORD; exec'
query() { docker exec -i "$name" sh -ec "$as_admin psql -XAtq -v ON_ERROR_STOP=1 -h 127.0.0.1 -U postgres -d amuniva"; }

echo 'DROP SCHEMA amuniva;' | query
command -v age > /dev/null || die 'instala age'
age -d -i "$identity" "$backup" | docker exec -i "$name" sh -ec \
  "$as_admin pg_restore --exit-on-error --single-transaction -h 127.0.0.1 -U postgres -d amuniva"

echo "Versión del esquema: $(echo 'SELECT max(version_id) FROM amuniva.goose_db_version WHERE is_applied;' | query)"
echo "Tablas: $(echo "SELECT count(*) FROM pg_tables WHERE schemaname = 'amuniva';" | query)"
echo "Cuentas de usuario: $(echo 'SELECT count(*) FROM amuniva.users;' | query)"
docker run --rm --network "$name" --read-only --cap-drop ALL --security-opt no-new-privileges --user 65532:65532 \
  -e 'DB_MIGRATE_URL=postgres://app_migrator@postgres:5432/amuniva?sslmode=disable' \
  -e DB_MIGRATE_PASSWORD_FILE=/run/secrets/app_migrator_password \
  -v "$work/app_migrator_password:/run/secrets/app_migrator_password:ro" \
  "$repository/migrate:$tag" ledger-verify
echo "Restauración correcta en $((SECONDS - started)) s"
