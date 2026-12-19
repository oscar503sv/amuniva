#!/usr/bin/env bash
set -euo pipefail

repo=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd)
scratch=$(mktemp -d)
trap 'rm -rf -- "$scratch"' EXIT
cp -- "$repo/compose.coolify.yaml" "$scratch/"
cd -- "$scratch"

export API_ALLOWED_ORIGIN=https://amuniva.example WEB_BASE_URL=https://amuniva.example
export API_TRUSTED_PROXY_CIDRS=172.31.154.0/24,172.31.155.0/24
export PROXY_TRUSTED_PROXY_CIDRS=172.31.155.0/24 PROXY_API_SUBNET=172.31.154.0/24
export EMAIL_FROM=ops@amuniva.example
# La ruta de ejemplo queda fuera del contexto de build. config no lee sus archivos.
export AMUNIVA_SECRETS_DIR=/data/amuniva/validation-secrets

config=(docker compose --env-file /dev/null -f compose.coolify.yaml config)
if ! "${config[@]}" --format json | jq -e --arg secrets_dir "$AMUNIVA_SECRETS_DIR" '
  (.services | keys == ["api", "migrate", "postgres", "proxy", "worker"]) and
  (.networks | keys == ["amuniva", "egress", "proxy_api"]) and
  (.networks.amuniva.internal and .networks.proxy_api.internal) and
  ((.configs // {}) | length == 0) and
  all(.services[];
    (has("ports") or has("profiles") or has("env_file") or
     has("volumes_from") or has("network_mode") or has("privileged") or has("devices") | not) and
    all(.volumes[]?; .type == "volume") and
    all(.networks[]?; has("ipv4_address") | not)
  ) and
  (.volumes | keys == ["caddy_data", "pgdata"]) and
  all(.volumes[]; (has("driver_opts") or has("external") | not)) and
  (.secrets | keys == [
    "app_migrator_password", "app_readonly_password", "app_runtime_password",
    "app_worker_password", "email_token_key", "postgres_admin_password", "resend_api_key"
  ]) and
  all(.secrets | to_entries[];
    .value.file == ($secrets_dir + "/" + .key) and
    (.value | has("environment") or has("external") | not)
  ) and
  (.services.migrate.restart == "no") and
  all(.services.api, .services.worker;
    .depends_on.postgres.condition == "service_healthy" and
    .depends_on.migrate.condition == "service_completed_successfully"
  )
' > /dev/null; then
  echo "El Compose de producción no cumple el contrato de servicios, redes, montajes o arranque." >&2
  exit 1
fi

for key in API_ALLOWED_ORIGIN API_TRUSTED_PROXY_CIDRS PROXY_TRUSTED_PROXY_CIDRS WEB_BASE_URL EMAIL_FROM AMUNIVA_SECRETS_DIR; do
  if env -u "$key" "${config[@]}" --quiet 2>/dev/null; then
    echo "Compose aceptó la ausencia de $key." >&2
    exit 1
  fi
done
echo "Compose de Coolify válido. La configuración rechaza las variables requeridas ausentes."
