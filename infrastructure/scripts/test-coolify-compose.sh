#!/usr/bin/env bash
set -euo pipefail

repo=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd)
scratch=$(mktemp -d)
trap 'rm -rf -- "$scratch"' EXIT
cp -- "$repo/compose.coolify.yaml" "$scratch/"
cd -- "$scratch"

export CONSOLE_ORIGIN=https://console.amuniva.example
export API_ALLOWED_ORIGIN=https://amuniva.example WEB_BASE_URL=https://amuniva.example
export API_TRUSTED_PROXY_CIDRS=172.31.154.0/24,172.31.155.0/24
export PROXY_TRUSTED_PROXY_CIDRS=172.31.155.0/24 PROXY_API_SUBNET=172.31.154.0/24
unset WOMPI_CLIENT_ID_PATH WOMPI_SECRET_PATH WOMPI_NETWORK_INTERNAL BILLING_ENABLED AMUNIVA_IMAGE_REPOSITORY POSTGRES_SHARED_BUFFERS SENTRY_DSN SENTRY_ENVIRONMENT REGISTRATION_INVITE_REQUIRED EMAIL_SUPPORT
export EMAIL_FROM=ops@amuniva.example
export AMUNIVA_IMAGE_TAG=0123456789abcdef0123456789abcdef01234567
# La ruta de ejemplo queda fuera del repositorio. config no lee sus archivos.
export AMUNIVA_SECRETS_DIR=/data/amuniva/validation-secrets

compose=(docker compose -p "${COMPOSE_PROJECT_NAME:-coolify-validation-$$}" --env-file /dev/null)
validate() {
  local model
  # Coolify también interpreta el YAML fuente y espera la cadena "no".
  sed -n '/^  migrate:$/,/^  postgres:$/p' "$1" |
    grep -Ex '    restart: "no"([[:space:]]*#.*|[[:space:]]*)' > /dev/null || return 1
  model=$("${compose[@]}" -f "$1" config --format json) || return 2
  jq -e --arg secrets_dir "$AMUNIVA_SECRETS_DIR" --arg image_tag "$AMUNIVA_IMAGE_TAG" '
  (.services | keys == ["api", "migrate", "postgres", "proxy", "worker"]) and
  (.networks | keys == ["amuniva", "billing_api", "egress", "proxy_api"]) and
  (.networks.amuniva.internal == true and
   .networks.proxy_api.internal == true and
   (.networks.egress.internal // false) == false) and
  (.services.api.networks | keys == ["amuniva", "billing_api", "proxy_api"]) and
  (.networks.billing_api.internal == true and .services.api.environment.WOMPI_NETWORK_INTERNAL == "true") and
  all(.services.api, .services.worker; .environment.BILLING_ENABLED == "false") and
  all(["wompi_client_id","wompi_secret"][] as $name | [.services | to_entries[] | select(any(.value.secrets[]?; .source == $name)) | .key]; . == ["api","worker"]) and
  (.services.api.environment.CONSOLE_ORIGIN == "https://console.amuniva.example") and
  (.services.api.environment.REGISTRATION_INVITE_REQUIRED == "true") and
  all(.services.api, .services.worker; .environment.EMAIL_SUPPORT == "support@amuniva.com") and
  (.services.api.environment.SENTRY_API_TUNNEL == "1") and
  (.services.proxy.networks.proxy_api.aliases == ["sentry-proxy"]) and
  (.services.proxy.environment.PROXY_API_SUBNET == .networks.proxy_api.ipam.config[0].subnet) and
  (.services.worker.networks | keys == ["amuniva", "egress"]) and
  (.services.proxy.networks | keys == ["egress", "proxy_api"]) and
  all(.services.postgres, .services.migrate; .networks | keys == ["amuniva"]) and
  all(.services.api, .services.worker, .services.migrate, .services.proxy;
    .read_only == true and .cap_drop == ["ALL"] and
    (.user // "" | test("^[1-9][0-9]*(:[0-9]+)?$"))
  ) and
  all(.services.api, .services.worker, .services.proxy;
    .environment.SENTRY_DSN == "" and .environment.SENTRY_ENVIRONMENT == "production"
  ) and
  all(.services[]; has("mem_limit") and has("pids_limit")) and
  all(.services | to_entries[];
    .value.image == ("ghcr.io/oscar503sv/amuniva/" + .key + ":" + $image_tag) and
    (.value | has("build") | not)
  ) and
  (.services.postgres.command | index("shared_buffers=256MB") != null) and
  ((.configs // {}) | length == 0) and
  all(.services[];
    (has("ports") or has("profiles") or has("env_file") or
     has("volumes_from") or has("network_mode") or has("privileged") or
     has("devices") or has("cap_add") or has("pid") or has("ipc") or
     has("cgroupns") or has("cgroup") or has("sysctls") or has("userns_mode") | not) and
    (.security_opt // [] | map(gsub("[[:space:]]"; "") | gsub("="; ":")) |
      map(select(startswith("no-new-privileges:"))) == ["no-new-privileges:true"] and
      all(.[]; . != "apparmor:unconfined" and . != "seccomp:unconfined" and . != "label:disable")
    ) and
    all(.volumes[]?; .type == "volume") and
    all(.networks[]?; has("ipv4_address") | not)
  ) and
  (.volumes | keys == ["caddy_data", "pgdata"]) and
  all(.volumes[]; (has("driver_opts") or has("external") | not)) and
  (.secrets | keys == [
    "app_migrator_password", "app_readonly_password", "app_runtime_password",
    "app_worker_password", "email_token_key", "email_unsubscribe_key", "postgres_admin_password", "resend_api_key", "totp_key", "wompi_client_id", "wompi_secret"
  ]) and
  all(.secrets | to_entries[];
    (.value.file == (if (.key | startswith("wompi_")) then "/dev/null" else $secrets_dir + "/" + .key end)) and
    (.value | has("environment") or has("external") | not)
  ) and
  (.services.api.environment.TOTP_KEY_FILE == "/run/secrets/totp_key") and
  ([.services | to_entries[] | select(any(.value.secrets[]?; .source == "totp_key")) | .key] == ["api"]) and
  (.services.migrate.restart == "no") and
  all(.services.api, .services.worker;
    .depends_on.postgres.condition == "service_healthy" and
    .depends_on.migrate.condition == "service_completed_successfully"
  )
  ' <<< "$model" > /dev/null
}
if ! validate compose.coolify.yaml; then
  echo "El Compose de producción no cumple el contrato de servicios, redes, montajes o arranque." >&2
  exit 1
fi

for mode in test production; do
  WOMPI_CLIENT_ID_PATH=/fixture/client WOMPI_SECRET_PATH=/fixture/secret \
  BILLING_ENABLED=true PLAN_LIMITS_ENFORCED=true WOMPI_MODE="$mode" WOMPI_NETWORK_INTERNAL=false \
    "${compose[@]}" -f compose.coolify.yaml config --format json |
    jq -e --arg mode "$mode" '
      (.networks.billing_api.internal // false) == false and
      .secrets.wompi_client_id.file == "/fixture/client" and .secrets.wompi_secret.file == "/fixture/secret" and
      .services.api.environment.WOMPI_NETWORK_INTERNAL == "false" and
      all(.services.api, .services.worker;
        .environment.BILLING_ENABLED == "true" and .environment.PLAN_LIMITS_ENFORCED == "true" and
        .environment.WOMPI_MODE == $mode and
        .environment.WOMPI_CLIENT_ID_FILE == "/run/secrets/wompi_client_id" and
        .environment.WOMPI_SECRET_FILE == "/run/secrets/wompi_secret" and
        (.environment | has("WOMPI_SIMULATOR") | not)
      )
    ' >/dev/null
done

SENTRY_DSN=https://public@collector.invalid/42 SENTRY_ENVIRONMENT=staging \
  "${compose[@]}" -f compose.coolify.yaml config --format json |
  jq -e '
    all(.services.api, .services.worker, .services.proxy;
      .environment.SENTRY_DSN == "https://public@collector.invalid/42" and
      .environment.SENTRY_ENVIRONMENT == "staging"
    ) and
    all(.services.postgres, .services.migrate; .environment | has("SENTRY_DSN") | not)
  ' >/dev/null

for key in CONSOLE_ORIGIN API_ALLOWED_ORIGIN API_TRUSTED_PROXY_CIDRS PROXY_TRUSTED_PROXY_CIDRS WEB_BASE_URL EMAIL_FROM AMUNIVA_SECRETS_DIR AMUNIVA_IMAGE_TAG; do
  if env -u "$key" "${compose[@]}" -f compose.coolify.yaml config --quiet 2>/dev/null; then
    echo "Compose aceptó la ausencia de $key." >&2
    exit 1
  fi
done
# Las mutaciones se aplican al YAML de entrada para cubrir también el parser.
rejected_mutation() {
  local name=$1 expression=$2 expected_status=${3:-1} status=0
  sed "$expression" compose.coolify.yaml > mutation.yaml
  if cmp -s compose.coolify.yaml mutation.yaml; then
    echo "La mutación no modificó el YAML: $name." >&2
    exit 1
  fi
  validate mutation.yaml 2>/dev/null || status=$?
  if [[ $status != "$expected_status" ]]; then
    echo "Resultado inesperado para $name: salida $status; se esperaba $expected_status." >&2
    exit 1
  fi
}

rejected_mutation public_registration 's/REGISTRATION_INVITE_REQUIRED-true/REGISTRATION_INVITE_REQUIRED-false/'
rejected_mutation image_tag 's|/api:${AMUNIVA_IMAGE_TAG:?[^}]*}|/api:latest|'
rejected_mutation build '/^  api:$/a\    build: .'
rejected_mutation ports '/^  api:$/a\    ports: ["8080:8080"]'
rejected_mutation bind 's|caddy_data:/data|./host:/data|'
rejected_mutation ipv4_address 's/^      proxy_api:$/      proxy_api:\n        ipv4_address: 172.31.154.20/'
rejected_mutation profile '/^  worker:$/a\    profiles: [dev]'
rejected_mutation cap_add '/^  api:$/a\    cap_add: [NET_BIND_SERVICE]'
rejected_mutation pid '/^  api:$/a\    pid: host'
rejected_mutation ipc '/^  api:$/a\    ipc: host'
rejected_mutation cgroupns '/^  api:$/a\    cgroupns: host' 2
rejected_mutation cgroup '/^  api:$/a\    cgroup: host'
rejected_mutation sysctls '/^  api:$/a\    sysctls: {net.ipv4.ip_forward: "1"}'
rejected_mutation userns_mode '/^  api:$/a\    userns_mode: host'
rejected_mutation read_only 's/read_only: true/read_only: false/'
rejected_mutation cap_drop 's/cap_drop: \[ALL\]/cap_drop: [NET_RAW]/'
rejected_mutation no_new_privileges 's/no-new-privileges:true/no-new-privileges:false/'
rejected_mutation apparmor 's/^\( *\)- no-new-privileges:true$/&\n\1- apparmor=unconfined/'
rejected_mutation seccomp 's/^\( *\)- no-new-privileges:true$/&\n\1- seccomp=unconfined/'
rejected_mutation label 's/^\( *\)- no-new-privileges:true$/&\n\1- label=disable/'
rejected_mutation root 's/user: "65532:65532"/user: "0:0"/'
rejected_mutation user_implicit '/user: "65532:65532"/d'
rejected_mutation amuniva_internal '/^  amuniva:$/,+1 s/internal: true/internal: false/'
rejected_mutation proxy_api_internal '/^  proxy_api:$/,+1 s/internal: true/internal: false/'
rejected_mutation egress_internal '/^  egress:$/a\    internal: true'
rejected_mutation billing_network '/^  billing_api:$/,+1 s/^    internal:.*/    internal: false/'
rejected_mutation api_networks '/^  api:$/,/^  proxy:$/ { /^      amuniva: {}/d; }'
rejected_mutation worker_networks '/^  worker:$/,/^  migrate:$/ { /^      - egress$/d; }'
rejected_mutation api_egress '/^  api:$/,/^  proxy:$/ { /^      amuniva: {}/a\      egress: {}
}'
rejected_mutation proxy_networks '/^  proxy:$/,/^  worker:$/ s/^      proxy_api:$/      amuniva:/'
rejected_mutation postgres_networks '/^x-postgres:/,/^services:$/ s/^    - amuniva$/    - egress/'
rejected_mutation migrate_networks '/^  migrate:$/a\    networks: [egress]'
rejected_mutation mem_limit '/^    mem_limit:/d'
rejected_mutation pids_limit '/^    pids_limit:/d'
rejected_mutation migrate_restart 's/restart: "no"/restart: always/'
rejected_mutation migrate_restart_unquoted 's/restart: "no"/restart: no/'

echo "Compose de Coolify válido. Se rechazaron las variables ausentes y las mutaciones inseguras."
