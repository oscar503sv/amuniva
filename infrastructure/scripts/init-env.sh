#!/usr/bin/env bash
# Genera .env local con contraseñas aleatorias a partir de .env.example.
# No sobrescribe un .env existente. Solo usa funciones internas de bash para que
# las contraseñas no pasen por argv; escribe a un temporal y lo mueve al final.
set -euo pipefail
cd "$(dirname "$0")/../.."

if [ -e .env ]; then
  echo ".env ya existe; no se modifica." >&2
  exit 0
fi

gen() { openssl rand -hex 24; }
admin=$(gen); migrator=$(gen); runtime=$(gen); readonly_pw=$(gen); worker=$(gen)

umask 077
tmp=$(mktemp .env.XXXXXX)
trap 'rm -f "$tmp"' EXIT

while IFS= read -r line || [ -n "$line" ]; do
  case "$line" in
    POSTGRES_ADMIN_PASSWORD=*) line="POSTGRES_ADMIN_PASSWORD=${admin}" ;;
    APP_MIGRATOR_PASSWORD=*)   line="APP_MIGRATOR_PASSWORD=${migrator}" ;;
    APP_RUNTIME_PASSWORD=*)    line="APP_RUNTIME_PASSWORD=${runtime}" ;;
    APP_READONLY_PASSWORD=*)   line="APP_READONLY_PASSWORD=${readonly_pw}" ;;
    APP_WORKER_PASSWORD=*)     line="APP_WORKER_PASSWORD=${worker}" ;;
    # Las URLs DB_* y DB_TEST_* usan los mismos roles en servicios separados.
    *) line=${line//app_migrator:<generada>/app_migrator:${migrator}}
       line=${line//app_runtime:<generada>/app_runtime:${runtime}}
       line=${line//app_readonly:<generada>/app_readonly:${readonly_pw}}
       line=${line//app_worker:<generada>/app_worker:${worker}} ;;
  esac
  printf '%s\n' "$line"
done < .env.example > "$tmp"

if grep -q '<generada>' "$tmp"; then
  echo "ERROR: quedaron placeholders sin sustituir; no se crea .env" >&2
  exit 1
fi

mv "$tmp" .env
trap - EXIT
echo ".env creado (permisos 600) con contraseñas generadas localmente."
