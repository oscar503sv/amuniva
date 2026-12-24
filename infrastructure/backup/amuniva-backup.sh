#!/usr/bin/env bash
# Respaldo cifrado de PostgreSQL fuera del VPS (ADR-077). Se ejecuta como root en el host.
#
#   amuniva-backup install   pregunta la configuración e instala el temporizador diario
#   amuniva-backup run       hace un respaldo ahora
#   amuniva-backup keys      sube cifradas las claves necesarias para usar una copia
#
# El volcado nunca toca el disco sin cifrar. La identidad privada de age no está en el VPS.
set -euo pipefail
set +x
umask 077

config=${AMUNIVA_BACKUP_CONFIG:-/etc/amuniva/backup.env}
state_dir=${AMUNIVA_BACKUP_STATE_DIR:-/var/lib/amuniva-backup}

die() { echo "ERROR: $*" >&2; exit 1; }

load_config() {
  [[ -f "$config" && ! -L "$config" ]] || die "falta $config (ejecuta: amuniva-backup install)"
  [[ "$(stat -c '%u %a' "$config")" == "0 600" ]] || die "$config debe ser de root con modo 0600"
  # shellcheck source=/dev/null
  source "$config"
  local name
  for name in PROJECT ENVIRONMENT SECRETS_DIR AGE_RECIPIENT S3_ENDPOINT S3_BUCKET S3_ACCESS_KEY_ID S3_SECRET_ACCESS_KEY; do
    [[ -n "${!name:-}" ]] || die "falta $name en $config"
  done
  # Credenciales solo en el entorno de este proceso, nunca en argv.
  export RCLONE_CONFIG=/dev/null RCLONE_CONFIG_REMOTE_TYPE=s3
  export RCLONE_CONFIG_REMOTE_PROVIDER="${S3_PROVIDER:-Cloudflare}"
  export RCLONE_CONFIG_REMOTE_ENDPOINT="$S3_ENDPOINT" RCLONE_CONFIG_REMOTE_REGION=auto
  export RCLONE_CONFIG_REMOTE_ACCESS_KEY_ID="$S3_ACCESS_KEY_ID"
  export RCLONE_CONFIG_REMOTE_SECRET_ACCESS_KEY="$S3_SECRET_ACCESS_KEY"
  export RCLONE_CONFIG_REMOTE_NO_CHECK_BUCKET=true
}

upload() { # archivo destino
  local size remote
  # rclone 1.60 (Ubuntu 24.04) comprueba la subida con versionId y R2 responde 501.
  # Se omite esa comprobación; el tamaño remoto se verifica a continuación.
  rclone copyto --s3-no-head --retries 5 "$1" "remote:$S3_BUCKET/$2"
  size=$(stat -c %s "$1")
  remote=$(rclone lsjson "remote:$S3_BUCKET/$2" | jq -r '.[0].Size // empty')
  [[ "$remote" == "$size" ]] || die "la copia remota $2 no coincide en tamaño"
}

run() {
  load_config
  install -d -m 0700 "$state_dir"
  exec 9> "$state_dir/lock"
  flock -n 9 || die "ya hay un respaldo en curso"
  work=$(mktemp -d "$state_dir/run.XXXXXX")
  trap 'rm -rf -- "$work"' EXIT

  local containers postgres image tag stamp file name
  mapfile -t containers < <(docker ps -q --filter "label=com.docker.compose.project=$PROJECT" --filter label=com.docker.compose.service=postgres)
  [[ "${#containers[@]}" == 1 ]] || die "se esperaba un contenedor postgres de $PROJECT y hay ${#containers[@]}"
  postgres=${containers[0]}
  image=$(docker inspect --format '{{.Config.Image}}' "$postgres")
  tag=${image##*:}
  [[ "$tag" =~ ^[0-9a-f]{40}$ ]] || die "la imagen de postgres no lleva el SHA del commit"

  stamp=$(date -u +%Y%m%dT%H%M%SZ)
  name="$ENVIRONMENT-$stamp-${tag}.dump.age"
  file="$work/$name"
  # La contraseña se lee dentro del contenedor. La sesión no puede escribir.
  docker exec "$postgres" sh -ec '
    PGPASSWORD=$(cat /run/secrets/postgres_admin_password)
    export PGPASSWORD PGOPTIONS="-c default_transaction_read_only=on"
    exec pg_dump -w -h 127.0.0.1 -U "$POSTGRES_USER" -d amuniva -Fc --lock-wait-timeout=60s
  ' | age -r "$AGE_RECIPIENT" > "$file"
  [[ "$(stat -c %s "$file")" -gt 10000 ]] || die "el respaldo es sospechosamente pequeño"

  upload "$file" "daily/$name"
  if [[ "$(date -u +%u)" == 7 || "${FORCE_WEEKLY:-}" == 1 ]]; then
    upload "$file" "weekly/$name"
  fi
  date -u +%FT%TZ > "$state_dir/last-success"
  if [[ -n "${HEARTBEAT_URL:-}" ]]; then
    printf 'url = "%s"\n' "$HEARTBEAT_URL" | curl -fsS -m 15 --retry 3 -o /dev/null -K - ||
      echo 'AVISO: el respaldo terminó, pero no se pudo avisar al monitor' >&2
  fi
  echo "Respaldo correcto: daily/$name ($(stat -c %s "$file") bytes, sha256 $(sha256sum "$file" | cut -d' ' -f1))"
}

keys() {
  load_config
  install -d -m 0700 "$state_dir"
  work=$(mktemp -d "$state_dir/keys.XXXXXX")
  trap 'rm -rf -- "$work"' EXIT
  local name
  name="$ENVIRONMENT-$(date -u +%Y%m%dT%H%M%SZ).keys.tar.age"
  # Sin totp_key una base restaurada deja fuera a quien usa 2FA. Las contraseñas se regeneran.
  tar -C "$SECRETS_DIR" -cf - totp_key email_token_key email_unsubscribe_key |
    age -r "$AGE_RECIPIENT" > "$work/$name"
  upload "$work/$name" "keys/$name"
  echo "Claves cifradas guardadas: keys/$name"
}

ask() { # variable texto [secreto]
  local value
  if [[ "${3:-}" == secreto ]]; then
    read -rs -p "$2: " value < /dev/tty; echo > /dev/tty
  else
    read -r -p "$2: " value < /dev/tty
  fi
  [[ -n "$value" ]] || die "el valor no puede quedar vacío"
  printf -v "$1" '%s' "$value"
}

install_backup() {
  [[ "$EUID" == 0 ]] || die "ejecútalo con sudo"
  [[ ! -e "$config" ]] || die "$config ya existe; revísalo antes de reemplazarlo"
  apt-get install -y -qq age rclone jq curl > /dev/null
  local PROJECT AGE_RECIPIENT S3_ENDPOINT S3_ACCESS_KEY_ID S3_SECRET_ACCESS_KEY tmp name
  ask PROJECT 'Código de producción en Coolify'
  [[ "$PROJECT" =~ ^[a-z0-9]{20,30}$ ]] || die 'código no válido'
  ask AGE_RECIPIENT 'Clave PÚBLICA de respaldo (empieza por age1)'
  [[ "$AGE_RECIPIENT" =~ ^age1[a-z0-9]{58}$ ]] || die 'clave pública no válida: age1 y 58 caracteres. Si empieza por age1pq1, crea otra con: age-keygen -pq=false'
  ask S3_ENDPOINT 'Dirección S3 de R2 (https://...r2.cloudflarestorage.com)'
  S3_ENDPOINT=${S3_ENDPOINT%/}
  [[ "$S3_ENDPOINT" =~ ^https://[a-z0-9.]+\.r2\.cloudflarestorage\.com$ ]] || die 'dirección no válida: sin el nombre del bucket'
  ask S3_ACCESS_KEY_ID 'Access Key ID' secreto
  ask S3_SECRET_ACCESS_KEY 'Secret Access Key' secreto
  # shellcheck disable=SC2034
  local ENVIRONMENT=production SECRETS_DIR=/data/amuniva/production/secrets S3_BUCKET=amuniva-backup

  install -d -m 0700 "$(dirname "$config")"
  tmp=$(mktemp "$(dirname "$config")/backup.XXXXXX")
  for name in PROJECT ENVIRONMENT SECRETS_DIR AGE_RECIPIENT S3_ENDPOINT S3_BUCKET S3_ACCESS_KEY_ID S3_SECRET_ACCESS_KEY; do
    printf '%s=%q\n' "$name" "${!name}"
  done > "$tmp"
  mv -- "$tmp" "$config"
  install -m 0755 "$0" /usr/local/sbin/amuniva-backup

  cat > /etc/systemd/system/amuniva-backup.service <<'UNIT'
[Unit]
Description=Respaldo cifrado de Amuniva
Wants=network-online.target
After=network-online.target docker.service

[Service]
Type=oneshot
ExecStart=/usr/local/sbin/amuniva-backup run
TimeoutStartSec=1h
Nice=10
IOSchedulingClass=idle
UNIT
  cat > /etc/systemd/system/amuniva-backup.timer <<'UNIT'
[Unit]
Description=Respaldo diario de Amuniva

[Timer]
OnCalendar=*-*-* 08:00:00 UTC
RandomizedDelaySec=15m
Persistent=true

[Install]
WantedBy=timers.target
UNIT
  chmod 0644 /etc/systemd/system/amuniva-backup.{service,timer}
  # Primero demuestra que funciona. El temporizador solo se activa después.
  /usr/local/sbin/amuniva-backup keys
  FORCE_WEEKLY=1 /usr/local/sbin/amuniva-backup run
  systemctl daemon-reload
  systemctl enable --now amuniva-backup.timer
  echo 'Listo: el respaldo se hará cada noche a las 02:00 de El Salvador.'
}

case "${1:-}" in
  install) install_backup ;;
  run) run ;;
  keys) keys ;;
  *) die 'uso: amuniva-backup install|run|keys' ;;
esac
