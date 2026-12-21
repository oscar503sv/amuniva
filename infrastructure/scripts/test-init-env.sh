#!/usr/bin/env bash
# Pruebas de los modos y la conservación de secretos de init-env.sh.
# Nunca imprime el contenido de los secretos.
set -euo pipefail

script_dir=$(cd "$(dirname "$0")" && pwd)
repo_root=$(cd "$script_dir/../.." && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

mkdir -p "$work/infrastructure/scripts"
cp "$script_dir/init-env.sh" "$work/infrastructure/scripts/init-env.sh"
cp "$repo_root/.env.example" "$work/.env.example"

fail() {
  echo "FAIL: $*" >&2
  exit 1
}

run_init_env() {
  (cd "$work" && bash infrastructure/scripts/init-env.sh >/dev/null)
}

mode_of() {
  stat -c '%a' "$1"
}

secret_dir="$work/.env.secrets"
email_token_key="$secret_dir/email_token_key"
unsubscribe_key="$secret_dir/email_unsubscribe_key"
totp_key="$secret_dir/totp_key"
resend_secret="$secret_dir/resend_api_key"

# Primera ejecución: modos 0444, token hexadecimal de 32 bytes y clave vacía.
run_init_env
[ "$(mode_of "$secret_dir")" = 700 ] || fail "el directorio .env.secrets debe tener modo 0700"
[ "$(mode_of "$email_token_key")" = 444 ] || fail "email_token_key nuevo debe tener modo 0444"
[ "$(mode_of "$resend_secret")" = 444 ] || fail "resend_api_key nuevo debe tener modo 0444"
[ "$(< "$email_token_key")" != "" ] || fail "email_token_key no debe estar vacío"
[[ "$(< "$email_token_key")" =~ ^[0-9a-f]{64}$ ]] || fail "email_token_key debe ser hexadecimal de 32 bytes"
[ ! -s "$resend_secret" ] || fail "resend_api_key nuevo debe estar vacío"

[ "$(mode_of "$unsubscribe_key")" = 444 ] || fail "modo de email_unsubscribe_key"
[[ "$(< "$unsubscribe_key")" =~ ^[0-9a-f]{64}$ ]] || fail "formato de email_unsubscribe_key"
! cmp -s "$unsubscribe_key" "$email_token_key" || fail "las claves deben ser independientes"
[ "$(mode_of "$totp_key")" = 444 ] || fail "modo de totp_key"
[[ "$(< "$totp_key")" =~ ^[0-9a-f]{64}$ ]] || fail "formato de totp_key"
! cmp -s "$totp_key" "$email_token_key" || fail "totp_key debe ser independiente"
! cmp -s "$totp_key" "$unsubscribe_key" || fail "totp_key debe ser independiente"
totp_hash=$(sha256sum "$totp_key" | cut -d" " -f1)
unsubscribe_hash=$(sha256sum "$unsubscribe_key" | cut -d" " -f1)
email_hash=$(sha256sum "$email_token_key" | cut -d' ' -f1)
resend_hash=$(sha256sum "$resend_secret" | cut -d' ' -f1)

# Segunda ejecución: conserva contenido y modos.
run_init_env
[ "$(mode_of "$email_token_key")" = 444 ] || fail "email_token_key debe conservar modo 0444"
[ "$(mode_of "$resend_secret")" = 444 ] || fail "resend_api_key debe conservar modo 0444"
[ "$(sha256sum "$email_token_key" | cut -d' ' -f1)" = "$email_hash" ] || fail "email_token_key cambió de contenido"
[ "$(sha256sum "$resend_secret" | cut -d' ' -f1)" = "$resend_hash" ] || fail "resend_api_key cambió de contenido"

[ "$(sha256sum "$unsubscribe_key" | cut -d" " -f1)" = "$unsubscribe_hash" ] || fail "email_unsubscribe_key cambió"

[ "$(sha256sum "$totp_key" | cut -d" " -f1)" = "$totp_hash" ] || fail "totp_key cambió"

# Instalaciones antiguas con modo 0600: corrige permisos sin tocar contenido.
printf '%s' 'clave-de-prueba' | install -m 0600 /dev/stdin "$resend_secret"
resend_hash=$(sha256sum "$resend_secret" | cut -d' ' -f1)
chmod 600 "$email_token_key"
run_init_env
[ "$(mode_of "$email_token_key")" = 444 ] || fail "email_token_key existente con 0600 debe corregirse a 0444"
[ "$(mode_of "$resend_secret")" = 444 ] || fail "resend_api_key existente con 0600 debe corregirse a 0444"
[ "$(sha256sum "$email_token_key" | cut -d' ' -f1)" = "$email_hash" ] || fail "corregir el modo cambió email_token_key"
[ "$(sha256sum "$resend_secret" | cut -d' ' -f1)" = "$resend_hash" ] || fail "corregir el modo cambió resend_api_key"

# Un contenedor con UID 65532 debe poder leer ambos archivos a través del bind mount.
docker_image=${SECFIX_DOCKER_IMAGE:-busybox}
if command -v docker >/dev/null 2>&1 && docker image inspect "$docker_image" >/dev/null 2>&1; then
  for file in "$email_token_key" "$unsubscribe_key" "$resend_secret"; do
    docker run --rm --network none --user 65532:65532 \
      -v "$file:/s:ro" "$docker_image" cat /s >/dev/null ||
      fail "el contenedor UID 65532 no pudo leer $(basename "$file")"
  done
else
  echo "AVISO: se omite la lectura como UID 65532 (docker o imagen $docker_image no disponibles)." >&2
fi

# Los enlaces simbólicos se rechazan sin modificar el destino.
base_target="$work/target-secreto"
printf '%s' 'contenido-intacto' > "$base_target"
chmod 600 "$base_target"
target_hash=$(sha256sum "$base_target" | cut -d' ' -f1)

rm -f "$email_token_key"
ln -s "$base_target" "$email_token_key"
if run_init_env; then fail "email_token_key simbólico debe rechazarse"; fi
[ "$(sha256sum "$base_target" | cut -d' ' -f1)" = "$target_hash" ] || fail "el enlace de email_token_key alteró el destino"
[ "$(mode_of "$base_target")" = 600 ] || fail "el enlace de email_token_key alteró el modo del destino"

rm -f "$email_token_key"
cp "$base_target" "$email_token_key"
chmod 444 "$email_token_key"
rm -f "$resend_secret"
ln -s "$base_target" "$resend_secret"
if run_init_env; then fail "resend_api_key simbólico debe rechazarse"; fi
[ "$(sha256sum "$base_target" | cut -d' ' -f1)" = "$target_hash" ] || fail "el enlace de resend_api_key alteró el destino"
[ "$(mode_of "$base_target")" = 600 ] || fail "el enlace de resend_api_key alteró el modo del destino"

echo "init-env.sh: pruebas superadas"
