#!/usr/bin/env bash
# Genera .env local con contraseñas aleatorias a partir de .env.example.
# No sobrescribe un .env existente.
set -euo pipefail
cd "$(dirname "$0")/../.."

if [ -e .env ]; then
  echo ".env ya existe; no se modifica." >&2
  exit 0
fi

gen() { openssl rand -hex 24; }
admin=$(gen); migrator=$(gen); runtime=$(gen); readonly_pw=$(gen)

umask 077
sed \
  -e "s|^POSTGRES_ADMIN_PASSWORD=.*|POSTGRES_ADMIN_PASSWORD=${admin}|" \
  -e "s|^APP_MIGRATOR_PASSWORD=.*|APP_MIGRATOR_PASSWORD=${migrator}|" \
  -e "s|^APP_RUNTIME_PASSWORD=.*|APP_RUNTIME_PASSWORD=${runtime}|" \
  -e "s|^APP_READONLY_PASSWORD=.*|APP_READONLY_PASSWORD=${readonly_pw}|" \
  -e "s|app_migrator:<generada>|app_migrator:${migrator}|" \
  -e "s|app_runtime:<generada>|app_runtime:${runtime}|" \
  .env.example > .env
echo ".env creado (permisos 600) con contraseñas generadas localmente."
