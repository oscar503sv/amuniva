#!/usr/bin/env bash
# Reproduce the GitHub job against a disposable snapshot of the current commit.
set -euo pipefail
cd "$(dirname "$0")/../.."
snapshot=$(mktemp -d)
unset SENTRY_DSN SENTRY_ENVIRONMENT SENTRY_RELEASE
export COMPOSE_PROJECT_NAME="amuniva-lote7-$(openssl rand -hex 6)"
export API_ALLOWED_ORIGIN=http://localhost:18502 PROXY_HOST_PORT=18502 API_HOST_PORT=18503
export PG_HOST_PORT=18500 PG_TEST_HOST_PORT=18501 MAILPIT_UI_HOST_PORT=18504
export AMUNIVA_NETWORK_SUBNET=172.31.204.0/24 AMUNIVA_NETWORK_IP_RANGE=172.31.204.32/27
export PROXY_API_SUBNET=172.31.205.0/24 PROXY_INTERNAL_IP=172.31.204.10
export API_TRUSTED_PROXY_CIDRS=172.31.204.10/32

compose() (cd "$snapshot" && docker compose -p "$COMPOSE_PROJECT_NAME" -f compose.yaml "$@")
cleanup() {
  if [[ -f "$snapshot/.env" ]]; then
    compose --profile '*' down -v --remove-orphans --rmi local
  fi
  rm -rf -- "$snapshot"
}
trap cleanup EXIT
git archive HEAD | tar -xC "$snapshot" --exclude=.git --exclude=.env --exclude=.env.secrets
"$snapshot/infrastructure/scripts/init-env.sh"
sed -i 's/127\.0\.0\.1:5433/127.0.0.1:18501/g;s/127\.0\.0\.1:5432/127.0.0.1:18500/g' "$snapshot/.env"
compose --profile '*' config --quiet
compose build api migrate proxy
compose run --rm migrate
compose up -d --wait --wait-timeout 90 proxy
pnpm test:e2e --output="$snapshot/test-results"

# Use a synthetic, non-routable destination. Playwright intercepts the envelope.
export SENTRY_DSN=https://public@collector.invalid/42
compose --profile '*' config --quiet
compose up --no-deps -d --wait --wait-timeout 90 proxy
pnpm exec playwright test e2e/monitoring.spec.mjs --reporter=line --output="$snapshot/monitoring-results"
