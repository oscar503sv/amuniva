#!/bin/bash
# Roles, schema y REVOKE iniciales de Amuniva (doc 03, «Roles y privilegios»).
# Se ejecuta una sola vez, al inicializar un volumen vacío. Las contraseñas llegan
# por variables de entorno (nunca en Git) y se pasan a psql sin pasar por argv.
set -euo pipefail

for v in APP_MIGRATOR_PASSWORD APP_RUNTIME_PASSWORD APP_READONLY_PASSWORD; do
  if [ -z "${!v:-}" ]; then
    echo "ERROR: falta la variable de entorno $v" >&2
    exit 1
  fi
done

psql -v ON_ERROR_STOP=1 --username "$POSTGRES_USER" --dbname "$POSTGRES_DB" <<'SQL'
\getenv migrator_pw APP_MIGRATOR_PASSWORD
\getenv runtime_pw  APP_RUNTIME_PASSWORD
\getenv readonly_pw APP_READONLY_PASSWORD

-- Dueño de los objetos: nadie se conecta como él.
CREATE ROLE amuniva_owner NOLOGIN;

-- Roles de conexión, sin privilegios de administración.
CREATE ROLE app_migrator LOGIN PASSWORD :'migrator_pw' NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS;
CREATE ROLE app_runtime  LOGIN PASSWORD :'runtime_pw'  NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS;
CREATE ROLE app_readonly LOGIN PASSWORD :'readonly_pw' NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS;

-- app_migrator puede asumir amuniva_owner (SET ROLE) pero no hereda sus privilegios.
GRANT amuniva_owner TO app_migrator WITH INHERIT FALSE, SET TRUE;

-- Base de datos: sin acceso por defecto.
REVOKE ALL ON DATABASE amuniva FROM PUBLIC;
GRANT CONNECT ON DATABASE amuniva TO app_migrator, app_runtime, app_readonly;

-- Schema público: nadie lo usa.
REVOKE ALL ON SCHEMA public FROM PUBLIC;

-- Schema de la aplicación.
CREATE SCHEMA amuniva AUTHORIZATION amuniva_owner;
REVOKE ALL ON SCHEMA amuniva FROM PUBLIC;
GRANT USAGE ON SCHEMA amuniva TO app_runtime, app_readonly;

-- Ninguna función nueva del dueño es ejecutable por PUBLIC (DBT-002). Es una
-- restricción: no concede nada. Los EXECUTE se otorgan explícitamente por migración.
ALTER DEFAULT PRIVILEGES FOR ROLE amuniva_owner REVOKE EXECUTE ON FUNCTIONS FROM PUBLIC;

-- Límites y search_path por rol.
ALTER ROLE app_runtime SET search_path = amuniva;
ALTER ROLE app_runtime SET statement_timeout = '5s';
ALTER ROLE app_runtime SET lock_timeout = '2s';
ALTER ROLE app_runtime SET idle_in_transaction_session_timeout = '15s';

ALTER ROLE app_readonly SET search_path = amuniva;
ALTER ROLE app_readonly SET statement_timeout = '30s';
ALTER ROLE app_readonly SET lock_timeout = '2s';
ALTER ROLE app_readonly SET idle_in_transaction_session_timeout = '15s';

ALTER ROLE app_migrator SET search_path = amuniva;
ALTER ROLE app_migrator SET lock_timeout = '5s';
-- Al conectar, app_migrator actúa como amuniva_owner: goose crea los objetos con ese dueño.
ALTER ROLE app_migrator SET role = amuniva_owner;
SQL
