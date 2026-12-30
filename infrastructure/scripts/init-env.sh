#!/usr/bin/env bash
# Genera .env local y los archivos de secretos de Compose.
# No sobrescribe un .env existente. Solo usa funciones internas de bash para que
# las contraseñas no pasen por argv; escribe a un temporal y lo mueve al final.
set -euo pipefail
cd "$(dirname "$0")/../.."

umask 077

init_env() (
  gen() { openssl rand -hex 24; }
  admin=$(gen); migrator=$(gen); runtime=$(gen); readonly_pw=$(gen); worker=$(gen)

  tmp=$(mktemp .env.XXXXXX)
  trap 'rm -f "$tmp"' EXIT

  while IFS= read -r line || [ -n "$line" ]; do
    case "$line" in
      POSTGRES_ADMIN_PASSWORD=*) line="POSTGRES_ADMIN_PASSWORD=${admin}" ;;
      APP_MIGRATOR_PASSWORD=*)   line="APP_MIGRATOR_PASSWORD=${migrator}" ;;
      APP_RUNTIME_PASSWORD=*)    line="APP_RUNTIME_PASSWORD=${runtime}" ;;
      APP_READONLY_PASSWORD=*)   line="APP_READONLY_PASSWORD=${readonly_pw}" ;;
      APP_WORKER_PASSWORD=*)     line="APP_WORKER_PASSWORD=${worker}" ;;
      WORKER_UID=*)              line="WORKER_UID=$((EUID == 0 ? 65532 : EUID))" ;;
      WORKER_GID=*)              line="WORKER_GID=$(if (( EUID == 0 )); then echo 65532; else id -g; fi)" ;;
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
)

if [ -e .env ]; then
  echo ".env ya existe; no se modifica." >&2
else
  init_env
fi

# Compose exige secretos respaldados por archivos para servicios read_only.
# Solo se leen las asignaciones de los roles; .env nunca se ejecuta como código.
while IFS= read -r line || [ -n "$line" ]; do
  case "$line" in
    APP_RUNTIME_PASSWORD=*) runtime=${line#*=} ;;
    APP_MIGRATOR_PASSWORD=*) migrator=${line#*=} ;;
    APP_WORKER_PASSWORD=*) worker=${line#*=} ;;
  esac
done < .env

secret_dir=.env.secrets
if [ -L "$secret_dir" ]; then
  echo "ERROR: .env.secrets debe ser un directorio local privado." >&2
  exit 1
fi
mkdir -p "$secret_dir"
chmod 700 "$secret_dir"

write_secret() (
  local_name=$1
  var_name=$2
  value=$3
  # El formato generado por init_env es hexadecimal sin comillas.
  if [[ ! "$value" =~ ^[0-9a-f]{48}$ ]]; then
    # Los operadores con credenciales personalizadas pueden aprovisionar estos archivos.
    if [ -f "$secret_dir/$local_name" ]; then
      echo "AVISO: se conserva $secret_dir/$local_name existente; verifica que coincide con $var_name en .env." >&2
      exit 0
    fi
    echo "ERROR: configura el archivo de secreto $local_name para la credencial existente." >&2
    exit 1
  fi
  tmp=$(mktemp "$secret_dir/.secret.XXXXXX")
  trap 'rm -f "$tmp"' EXIT
  printf '%s' "$value" > "$tmp"
  # El UID no root del contenedor lee el bind mount. En el host el directorio
  # 0700 restringe el acceso a los archivos a su propietario.
  chmod 444 "$tmp"
  if [ "$local_name" = app_worker_password ]; then
    mv -nT "$tmp" "$secret_dir/$local_name"
  else
    mv -fT "$tmp" "$secret_dir/$local_name"
  fi
)

write_secret app_runtime_password APP_RUNTIME_PASSWORD "${runtime:-}"
write_secret app_migrator_password APP_MIGRATOR_PASSWORD "${migrator:-}"
worker_secret="$secret_dir/app_worker_password"
if [ -e "$worker_secret" ]; then
  worker_file_value=$(< "$worker_secret")
  if [[ "$worker_file_value" != "${worker:-}" ]]; then
    echo "AVISO: $worker_secret prevalece sobre APP_WORKER_PASSWORD en .env. Para rotar en una base existente, actualiza la contraseña del rol app_worker en PostgreSQL, sincroniza el archivo y .env, y recrea los contenedores que montan el archivo." >&2
  fi
else
  write_secret app_worker_password APP_WORKER_PASSWORD "${worker:-}"
fi
for key_name in email_token_key email_unsubscribe_key totp_key; do
  key_file="$secret_dir/$key_name"
  if [ -L "$key_file" ]; then
    echo "ERROR: $key_name debe ser un archivo local privado." >&2
    exit 1
  fi
  if [ ! -e "$key_file" ]; then
    (
      tmp=$(mktemp "$secret_dir/.secret.XXXXXX")
      trap 'rm -f "$tmp"' EXIT
      openssl rand -hex 32 > "$tmp"
      if (( EUID == 0 )); then chown 65532:65532 "$tmp"; fi
      chmod 444 "$tmp"
      mv -nT "$tmp" "$key_file"
    )
  fi
  if [ ! -f "$key_file" ] || [ -L "$key_file" ]; then
    echo "ERROR: $key_name debe ser un archivo local privado." >&2
    exit 1
  fi
  # Corrige instalaciones antiguas con modo 0600 sin seguir enlaces simbólicos.
  chmod -h 444 "$key_file"
done

for key_name in wompi_client_id wompi_secret resend_api_key; do
  key_file="$secret_dir/$key_name"
  if [ -L "$key_file" ]; then
    echo "ERROR: $key_name debe ser un archivo local privado." >&2
    exit 1
  fi
  if [ ! -e "$key_file" ]; then
    (
      tmp=$(mktemp "$secret_dir/.secret.XXXXXX")
      trap 'rm -f "$tmp"' EXIT
      chmod 444 "$tmp"
      mv -nT "$tmp" "$key_file"
    )
  fi
  if [ ! -f "$key_file" ] || [ -L "$key_file" ]; then
    echo "ERROR: $key_name debe ser un archivo local privado." >&2
    exit 1
  fi
  # Corrige instalaciones antiguas con modo 0600 sin seguir enlaces simbólicos.
  chmod -h 444 "$key_file"
done
resend_secret="$secret_dir/resend_api_key"
if [ ! -s "$resend_secret" ]; then
  echo "Para habilitar el envío real, guarda una clave de Resend con permiso Sending access en $resend_secret:"
  echo "  read -rs RESEND_KEY && printf '%s' \"\$RESEND_KEY\" | install -m 0444 /dev/stdin $resend_secret && unset RESEND_KEY"
  echo "Pega la clave y pulsa Enter; no se muestra ni queda en el historial."
fi
echo "Archivos de secretos de Compose preparados."
