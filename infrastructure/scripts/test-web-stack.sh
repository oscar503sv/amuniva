#!/usr/bin/env bash
# Reproduce the GitHub job against a disposable snapshot of the current commit.
set -euo pipefail
cd "$(dirname "$0")/../.."
snapshot=$(mktemp -d)
unset SENTRY_DSN SENTRY_ENVIRONMENT SENTRY_RELEASE
export COMPOSE_PROJECT_NAME="amuniva-lote7-$(openssl rand -hex 6)"
export API_ALLOWED_ORIGIN=http://localhost:18502 PROXY_HOST_PORT=18502 API_HOST_PORT=18503
export CONSOLE_HOST_PORT=18505 CONSOLE_ORIGIN=http://console.localhost:18505
export PG_HOST_PORT=18500 PG_TEST_HOST_PORT=18501 MAILPIT_UI_HOST_PORT=18504
export REGISTRATION_INVITE_REQUIRED=false PLAN_LIMITS_ENFORCED=false BILLING_ENABLED=false WOMPI_SIMULATOR=false
export APP_ENV=development EMAIL_DRIVER=smtp SMTP_ADDR=mailpit:1025
export EMAIL_FROM="Amuniva <no-reply@example.test>" EMAIL_SUPPORT=help@example.test
export WEB_BASE_URL="$API_ALLOWED_ORIGIN" AMUNIVA_E2E_MAILPIT="http://127.0.0.1:$MAILPIT_UI_HOST_PORT"
export AMUNIVA_NETWORK_SUBNET=172.31.204.0/24 AMUNIVA_NETWORK_IP_RANGE=172.31.204.32/27
export PROXY_API_SUBNET=172.31.205.0/24 PROXY_INTERNAL_IP=172.31.204.10
export API_TRUSTED_PROXY_CIDRS=172.31.204.10/32

compose() (cd "$snapshot" && docker compose -p "$COMPOSE_PROJECT_NAME" -f compose.yaml -f e2e/monitoring.compose.yaml "$@")
cleanup() {
  if [[ -f "$snapshot/.env" ]]; then
    compose --profile '*' down -v --remove-orphans --rmi local
  fi
  rm -rf -- "$snapshot"
}
trap cleanup EXIT
git archive HEAD | tar -xC "$snapshot" --exclude=.git --exclude=.env --exclude=.env.secrets
sed -i 's/127\.0\.0\.1:5433/127.0.0.1:18501/g;s/127\.0\.0\.1:5432/127.0.0.1:18500/g' "$snapshot/.env.example"
"$snapshot/infrastructure/scripts/init-env.sh"
mkdir "$snapshot/collector-cert"
openssl req -new -newkey rsa:2048 -nodes -x509 -days 1 -subj /CN=collector.invalid \
  -addext 'subjectAltName=DNS:collector.invalid' \
  -keyout "$snapshot/collector-cert/key.pem" -out "$snapshot/collector-cert/cert.pem" 2>/dev/null
compose --profile '*' config --quiet
compose build api migrate proxy worker wompi
for port in 0 65536; do
  if compose run --rm --no-deps -e "SENTRY_DSN=https://public@collector.invalid:$port/42" \
      proxy validate --config /etc/caddy/Caddyfile --adapter caddyfile >"$snapshot/rejected.log" 2>&1; then
    echo "Proxy accepted an invalid DSN port" >&2
    exit 1
  fi
  grep -q 'Invalid public monitoring configuration' "$snapshot/rejected.log"
done
compose run --rm migrate
compose --profile dev up -d --wait --wait-timeout 90 proxy worker mailpit
# Only the disposable CI database gets this prior-version account. No test
# routes, special credentials or version overrides exist in the application.
export AMUNIVA_E2E_CONSOLE_PASSWORD
AMUNIVA_E2E_CONSOLE_PASSWORD=$(openssl rand -hex 24)
export AMUNIVA_E2E_LEGACY_PASSWORD
AMUNIVA_E2E_LEGACY_PASSWORD=$(openssl rand -hex 24)
node --input-type=module <<'JS'
import { legalVersion } from "./apps/web/src/lib/legal.ts";
const origin = process.env.API_ALLOWED_ORIGIN;
if (!/^http:\/\/localhost:\d+$/.test(origin)) throw new Error("Local E2E only");
const result = await fetch(origin + "/api/v1/auth/register", {
  method: "POST", redirect: "error",
  headers: { Origin: origin, "Content-Type": "application/json" },
  body: JSON.stringify({email:"legacy-legal@example.test",password:process.env.AMUNIVA_E2E_LEGACY_PASSWORD,acceptedLegalVersion:legalVersion}),
});
if (result.status !== 202) throw new Error("Legacy fixture failed");
for (const email of ["admin-console@example.test","viewer-console@example.test"]) {
  const response = await fetch(origin + "/api/v1/auth/register", {
    method: "POST", redirect: "error",
    headers: { Origin: origin, "Content-Type": "application/json" },
    body: JSON.stringify({email,password:process.env.AMUNIVA_E2E_CONSOLE_PASSWORD,acceptedLegalVersion:legalVersion}),
  });
  if (response.status !== 202) throw new Error("Console fixture failed");
}
JS
compose exec -T postgres sh -ec '
  PGPASSWORD="$(cat /run/secrets/postgres_admin_password)" exec psql -X -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB"
' <<'SQL'
UPDATE amuniva.legal_acceptances SET text_version='2026-01-01'
WHERE user_id=(SELECT id FROM amuniva.users WHERE email='legacy-legal@example.test');
UPDATE amuniva.users SET email_verified_at=now()
WHERE email IN ('admin-console@example.test','viewer-console@example.test');
-- Verified synthetic charges with sales disabled. The console must never
-- contact a gateway, even to register a completed full refund.
DO $$
DECLARE customer uuid; first_order uuid; next_order uuid;
BEGIN
  SELECT id INTO customer FROM amuniva.users WHERE email='admin-console@example.test';
  INSERT INTO amuniva.plus_orders(buyer,term,amount_minor,live,next_check)
    VALUES(customer,'MONTH',699,false,NULL) RETURNING id INTO first_order;
  PERFORM amuniva.plus_confirm(first_order,uuidv7()::text,699,false,false,true,NULL);
  INSERT INTO amuniva.plus_orders(buyer,term,amount_minor,live,next_check)
    VALUES(customer,'YEAR',5999,false,NULL) RETURNING id INTO next_order;
  PERFORM amuniva.plus_confirm(next_order,uuidv7()::text,5999,false,false,true,NULL);
  PERFORM amuniva.plus_confirm(first_order,uuidv7()::text,699,false,false,true,NULL);
END $$;
SQL
printf '%s\n' admin-console@example.test | compose run --rm -T migrate bootstrap-console
# Exercise the private policy after bootstrapping the only initial Owner locally.
export REGISTRATION_INVITE_REQUIRED=true
compose --profile '*' config --quiet
compose up -d --no-deps --force-recreate --wait --wait-timeout 90 api
# e2e/console.spec.mjs runs here, outside pnpm test:e2e, after the isolated CLI bootstrap.
pnpm exec playwright test e2e/console.spec.mjs --reporter=line --output="$snapshot/console-results"
# The console household fixture logs in through the web endpoint. All clients
# share one IP and the web suite uses its full 20 attempts per 15 minutes.
# Start a fresh API process at the suite boundary, retaining the real limits.
export REGISTRATION_INVITE_REQUIRED=false
compose --profile '*' config --quiet
compose up -d --no-deps --force-recreate --wait --wait-timeout 90 api
export AMUNIVA_E2E_PLUS_STATE="$snapshot/plus-state.json"
pnpm test:e2e --output="$snapshot/test-results"

# Reuse the accepted legal fixture. Never log in again or contact the real gateway.
export BILLING_ENABLED=true WOMPI_MODE=test WOMPI_SIMULATOR=true PLAN_LIMITS_ENFORCED=true
for secret in wompi_client_id wompi_secret; do
  # Not `install /dev/stdin`: the runner's coreutils cannot copy from a pipe.
  rm -f -- "$snapshot/.env.secrets/$secret"
  printf '%s' "$(openssl rand -hex 24)" >"$snapshot/.env.secrets/$secret"
  chmod 0444 "$snapshot/.env.secrets/$secret"
done
compose --profile '*' config --quiet
compose up -d --wait wompi api worker
pnpm exec playwright test e2e/plus.spec.mjs --reporter=line --output="$snapshot/plus-results"
rm -f "$AMUNIVA_E2E_PLUS_STATE"
export BILLING_ENABLED=false PLAN_LIMITS_ENFORCED=false WOMPI_SIMULATOR=false
compose --profile '*' config --quiet
compose up -d --wait api worker

# Reach the disposable HTTPS collector through the real proxy, without mocks.
export SENTRY_DSN=https://public@collector.invalid/42
compose --profile '*' config --quiet
compose up -d --wait --wait-timeout 90 collector proxy
# Private listener accepts only the project path and a real proxy_api peer.
code=$(compose exec -T proxy curl -sS -o /dev/null -w '%{http_code}' \
  -H 'Via: PRIVATE' -H 'Authorization: Bearer PRIVATE' -d '{}' \
  http://sentry-proxy:8090/api/42/envelope/)
[[ $code == 202 ]]
code=$(compose exec -T proxy curl -sS -o /dev/null -w '%{http_code}' \
  -H 'X-Forwarded-For: 172.31.205.2' -d '{}' http://127.0.0.1:8090/api/42/envelope/)
[[ $code == 404 ]]
pnpm exec playwright test e2e/monitoring.spec.mjs --reporter=line --output="$snapshot/monitoring-results"
