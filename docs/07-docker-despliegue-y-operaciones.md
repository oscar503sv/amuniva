# Docker, PostgreSQL 19 y operación inicial en VPS

**Infraestructura definida:** VPS 4 vCPU / 8 GB RAM, almacenamiento SSD/NVMe 80–160 GB por cotizar, Docker Compose, un único servidor inicial (SPOF aceptado explícitamente para beta). **No se presupone que esta configuración garantice carga o alta disponibilidad.**

## API y PostgreSQL en Compose (AMU-005)

```bash
task env:init
docker compose up -d --wait
task app:migrate
curl -i http://127.0.0.1:8080/api/v1/ping
curl -i http://127.0.0.1:8080/health/live
curl -i http://127.0.0.1:8080/health/ready
```

El ping devuelve 204. `/health/live` responde 200 sin tocar dependencias y
`/health/ready` responde 200 solo si PostgreSQL está disponible (503
`NOT_READY` en caso contrario, doc 06). `task app:up` espera hasta 90 segundos
a que los servicios estén saludables.
`task app:build` construye ambas imágenes localmente y `task app:down` retira
los contenedores y conserva el volumen de PostgreSQL.

- API, PostgreSQL y el job de migración comparten una red interna. La API usa
  una segunda red para publicar su puerto solo en loopback
  (`127.0.0.1:${API_HOST_PORT:-8080}`). El Compose base deja PostgreSQL sin
  puertos publicados.
- PostgreSQL comprueba readiness por TCP. La API espera a PostgreSQL, valida
  su conexión como `app_runtime` al arrancar y su healthcheck de Compose
  (`/api healthcheck`) consulta `GET /health/ready` con un plazo de dos
  segundos. Compose usa readiness, no liveness, para `service_healthy`:
  mientras PostgreSQL no responda la API figura como no sana y no recibe
  tráfico nuevo, pero el proceso sigue vivo y se recupera solo cuando la
  base vuelve.
- El access log JSON registra request ID, método, patrón de ruta, status,
  duración y bytes; nunca cuerpos, query strings, cookies, `Authorization`
  ni datos financieros. Las sondas correctas de `/health/*` se omiten del
  access log para no generar ruido; los fallos de readiness (503) sí se
  registran.
- `/health/*` es solo para sondas internas (Compose y operación). El proxy
  inverso de AMU-110 no debe publicar estas rutas en Internet.
- El Dockerfile compila con `CGO_ENABLED=0` y usa bases fijadas por digest.
  Las imágenes finales usan distroless/static sin shell y UID/GID 65532.
  Compose configura un sistema de archivos de solo lectura, elimina las
  capabilities y bloquea la adquisición de privilegios. La API dispone de
  15 segundos para detenerse y su plazo de apagado HTTP es de 10 segundos.
- `task app:migrate` ejecuta explícitamente `goose up` como `app_migrator`
  una vez que PostgreSQL está healthy. El código de salida del job indica el
  resultado. La API arranca sin aplicar migraciones. Para un despliegue,
  ejecuta el job antes de poner en servicio una API que requiera el esquema
  actualizado.
- `task env:init` prepara los archivos de `app_runtime`, `app_migrator` y
  `app_worker` en `.env.secrets/` (modo 0700, ignorado por Git y excluido del build). Los
  archivos son legibles por el UID 65532 a través del montaje de solo lectura.
  Si ya existe un `.env` generado por Task, vuelve a ejecutar `task env:init`
  para preparar los montajes. Con credenciales personalizadas, aprovisiona
  los archivos con las contraseñas de los roles existentes. Si cambias una
  credencial, recrea los contenedores que montan el archivo.
- Compose monta únicamente la contraseña del rol correspondiente en la API
  y en el job de migración. Sus URLs omiten la contraseña. La API lee
  `DB_RUNTIME_PASSWORD_FILE`; el launcher del job lee
  `DB_MIGRATE_PASSWORD_FILE` y entrega la contraseña a goose en
  `PGPASSWORD` dentro de su proceso, fuera de los argumentos y de
  `docker inspect`. El launcher reutiliza la validación de URLs y
  archivos de la API. Goose permanece fijado en `backend/tools/go.mod`.
- AMU-008 definirá el despliegue con imágenes etiquetadas por commit.
  El Compose de desarrollo construye las imágenes a partir del código local.
- `web` y `console` se compilarán con Vite a archivos estáticos servidos por el proxy.

### Worker de outbox (AMU-106)

Ejecuta `task env:init` para preparar también el archivo de `app_worker`, y aplica
`task app:migrate` antes de levantar la aplicación con `task app:up`. Si la
contraseña de `app_worker` es personalizada, prepara su archivo de secreto
con permisos 444 dentro del directorio 0700. El worker usa `DB_WORKER_URL`
con `DB_WORKER_PASSWORD_FILE` en Compose. Corre como UID 65532, en la red
interna, con raíz de solo lectura y `/tmp` en tmpfs.
Si `APP_WORKER_PASSWORD` difiere del archivo existente, `task env:init` avisa
y conserva el archivo, que prevalece en Compose. Para rotar la credencial en
una base existente, actualiza el rol `app_worker` en PostgreSQL, sincroniza el
archivo y las credenciales de `.env`, y recrea los contenedores que montan el archivo.

| Variable | Predeterminado | Comportamiento |
| --- | --- | --- |
| `WORKER_POLL_INTERVAL` | `1s` | Intervalo de reclamo |
| `WORKER_BATCH_SIZE` | `10` | Tope por reclamo, máximo 100 |
| `WORKER_CONCURRENCY` | `4` | Manejadores simultáneos, máximo 16 |
| `WORKER_HANDLER_TIMEOUT` | `2m` | Plazo por manejador, máximo 4 minutos |
| `WORKER_SHUTDOWN_TIMEOUT` | `30s` | Plazo para completar trabajo en curso tras SIGTERM o SIGINT |
| `WORKER_STOP_GRACE_PERIOD` | `40s` | Debe ser al menos `WORKER_SHUTDOWN_TIMEOUT + 10s` |
| `WORKER_LAG_LOG_INTERVAL` | `60s` | Frecuencia del log `outbox lag` |
| `WORKER_SESSION_PURGE_INTERVAL` | `1h` | Intervalo de purga de sesiones y eventos procesados |
| `WORKER_HEARTBEAT_FILE` | `/tmp/worker-heartbeat` | Archivo de actividad para `/worker healthcheck` |

Cada reclamo se limita a los slots libres para que los eventos empiecen a
procesarse dentro del lease de cinco minutos. Ante un fallo o un tipo
desconocido se reintenta con backoff de un minuto a una hora, y el décimo
fallo marca el evento como muerto. Un reclamo sin confirmar vuelve a estar
disponible tras vencer. El apagado detiene los reclamos y cancela el trabajo
pendiente al terminar el plazo. El log de arranque indica el plazo efectivo.
Si el margen de Compose es insuficiente, un SIGKILL puede interrumpir el
drenado y los eventos sin confirmar se reentregan al vencer el lease. Los manejadores deben respetar la cancelación
y deduplicar efectos por `event_id`, también en los sistemas externos que los
reciben. El registro incluye las solicitudes de correo de verificación y recuperación.

El healthcheck mide actividad del bucle por la antigüedad del archivo,
con umbral de tres veces el intervalo de reclamo o 30 segundos, el que sea mayor.
El log `outbox lag` informa `pending_count`, `oldest_pending_age_seconds`
y `dead_count`. Cuenta como pendiente todo evento sin procesar y sin marca
de muerto, incluidos los reclamados y los que esperan un reintento. Los logs
por lote registran procesados, reintentos y fallos de confirmación o reintento.
Los errores registran tipos y excluyen el payload y los mensajes originales.

Al iniciar y periódicamente, el worker elimina por lotes de hasta 1000
sesiones que terminaron y tokens que vencieron o se consumieron hace más de
siete días, además de eventos procesados hace más de 30 días.

## Correo transaccional (AMU-105, AMU-011, ADR-029)

Solo el worker se conecta a la red `egress` para salir por HTTPS hacia Resend. También
mantiene la conexión a la red interna `amuniva` para PostgreSQL. El secreto
`resend_api_key` y `email_token_key` se montan exclusivamente en el worker.

| Variable | Predeterminado en Compose | Comportamiento |
| --- | --- | --- |
| `EMAIL_TOKEN_KEY_FILE` | `/run/secrets/email_token_key` | Obligatorio con cualquier driver. Debe contener 32 bytes codificados en hexadecimal. |
| `WORKER_UID`, `WORKER_GID` | `65532`, `65532` | Identidad sin privilegios del worker. Los secretos montados tienen modo `0444` y son legibles por esa identidad. |
| `WEB_BASE_URL` | Sin valor | Origen público de los enlaces, sin ruta, consulta ni fragmento. Usa HTTPS en producción. El .env de desarrollo nuevo usa `http://localhost:5173`, igual que `API_ALLOWED_ORIGIN`. |
| `APP_ENV` | `production` si no está definido en Compose | `development` habilita el driver `smtp` local; cualquier otro valor o su ausencia lo bloquea (fail-closed). `.env.example` lo deja comentado: descoméntalo solo para el sandbox. |
| `EMAIL_DRIVER` | `log` | Simula entregas. Usa `resend` para el proveedor real o `smtp` solo en el sandbox local con `APP_ENV=development`. |
| `EMAIL_FROM` | vacío | Obligatorio para Resend y `smtp`. Usa `Amuniva <no-reply@mail.amuniva.com>` con el dominio verificado. |
| `SMTP_ADDR` | vacío | `host:puerto` del sandbox SMTP local. Solo se acepta `mailpit` (red interna de Compose), `localhost` o loopback (incluida `[::ffff:127.0.0.1]`) con puerto válido; sin AUTH ni TLS (ADR-031). |
| `RESEND_API_KEY_FILE` | `/run/secrets/resend_api_key` | Ruta al secreto de archivo. Con `resend` debe contener una clave y tener como máximo 4096 bytes. |

El inicializador crea `.env.secrets/resend_api_key` vacío con permisos `0444`,
igual que los secretos de PostgreSQL, y conserva el directorio padre con
permisos `0700`. Conserva el archivo si ya existe y corrige su modo a `0444` sin
seguir enlaces simbólicos. Para habilitar Resend en Compose, guarda la clave en
ese archivo con el mismo modo:

```bash
read -rs RESEND_KEY && printf '%s' "$RESEND_KEY" | install -m 0444 /dev/stdin .env.secrets/resend_api_key && unset RESEND_KEY
```

Pega la clave y pulsa Enter; no se muestra ni queda en el historial. El
driver `log` ignora el contenido del archivo.

Los rechazos permanentes del proveedor se registran en WARN con el tipo e ID
del evento y la razón `send_permanent`. El worker confirma y descarta ese envío.
Los errores transitorios se reintentan. Cada intento muestra los minutos
restantes hasta el vencimiento y omite el envío si el token ya caducó.

El inicializador genera `.env.secrets/email_token_key` con 32 bytes aleatorios
en hexadecimal, modo `0444`, y conserva el valor que encuentre. Si un archivo
existente tiene modo `0600`, corrige el modo a `0444` sin tocar el contenido ni
seguir enlaces simbólicos. Compose monta el archivo y mantiene su modo del host;
la identidad `WORKER_UID`/`WORKER_GID` sin privilegios puede leerlo. Tras
reemplazar la clave, recrea todos los workers juntos. Consulta el doc 05 para el
efecto sobre enlaces y reintentos.

**DNS de envío pendiente del propietario de `amuniva.com`.**

1. Añadir y verificar el subdominio de envío `mail.amuniva.com` en Resend. Desactivar el seguimiento de aperturas y clics.
2. Publicar el TXT DKIM de `resend._domainkey.mail.amuniva.com` con el valor que entregue Resend. Publicar SPF (TXT) y MX en el subdominio de rebotes según los nombres, valores y prioridad que indique Resend.
3. Publicar un TXT en `_dmarc.amuniva.com` con `v=DMARC1; p=none; rua=mailto:dmarc@amuniva.com` y usar un buzón de informes habilitado. Revisar la alineación y los informes antes de pasar a `p=quarantine` y luego a `p=reject`.
4. Crear una clave con permiso «Sending access» restringida a `mail.amuniva.com` y configurar `EMAIL_DRIVER=resend` y el remitente.

Para rotar la clave, crea otra con el mismo permiso y alcance. Reemplaza el archivo
local con la clave nueva, mantén los permisos de lectura del montaje y recrea
solo el worker (`docker compose up -d --no-deps --force-recreate worker`).
Verifica el arranque y confirma una entrega
controlada antes de revocar la clave anterior.

[Dominios verificados en Resend](https://resend.com/docs/dashboard/domains/introduction)

### Sandbox local de correo con Mailpit (ADR-031)

Para inspeccionar los correos de verificación y recuperación en desarrollo sin
escribir tokens en los logs:

```bash
task dev:mail:up
```

En `.env` local (generado desde `.env.example`) descomenta
`APP_ENV=development` y `SMTP_ADDR=mailpit:1025`, cambia `EMAIL_DRIVER=log`
por `EMAIL_DRIVER=smtp` y usa un `EMAIL_FROM` válido. `.env.example` deja
`APP_ENV=development` comentado porque su ausencia equivale a `production`;
descomentarlo es un paso explícito del sandbox. Recrea el worker para aplicar
los cambios (`docker compose up -d --no-deps --force-recreate worker`). La UI
queda solo en `http://127.0.0.1:8025` y su API en
`http://127.0.0.1:8025/api/v1/messages`. El puerto SMTP `1025` no se publica en
el host: el worker lo alcanza como `mailpit:1025` en la red interna `amuniva`.

El servicio `mailpit` pertenece al perfil `dev`, no arranca con el Compose por
defecto (tampoco en producción) y no usa volumen de persistencia: al retirarlo
con `task dev:mail:down` se pierden los mensajes. La UI se publica únicamente en
loopback; el contenedor corre sin privilegios, con raíz de solo lectura,
`cap_drop: [ALL]`, `no-new-privileges` y límite de memoria.

Para publicar la UI en loopback, `mailpit` se conecta también a `host_access`,
igual que la API. En esta versión de Docker/Compose una red `internal` aislada
no publica puertos en el host. El tradeoff aceptado solo en desarrollo es que
`mailpit` puede salir a internet por esa red y que el puerto SMTP `1025` es
alcanzable por IP desde otros contenedores de `host_access`, aunque no esté
publicado en el host. Alternativas si se requiere aislamiento estricto: cortar
la salida con un firewall en el host o ejecutar Mailpit fuera de Compose y
apuntar `SMTP_ADDR=127.0.0.1:1025` (loopback).

El driver `smtp` no usa AUTH ni TLS y el arranque del worker falla si
`APP_ENV` no es exactamente `development` o si `SMTP_ADDR` no apunta a
`mailpit`, `localhost` o una dirección de loopback; se acepta de forma
intencional la forma IPv4-mapeada `[::ffff:127.0.0.1]:1025`. La comparación de
host es ASCII estricta. Compose pasa `APP_ENV=production` cuando la variable no
está definida, de modo que un despliegue sin configuración explícita no puede
habilitar el sandbox. El log del envío mantiene solo tipo de correo, idioma y
clave de idempotencia.

## Proxy local y runbook VPS pendiente (AMU-110, ADR-033)

**Estado:** implementada solo la parte local. El despliegue al VPS, el DNS de
`amuniva.com`, ACME real, la verificación externa con `testssl.sh` y el entorno
de staging quedan pendientes (ver más abajo).

### Proxy local con Caddy

El servicio `proxy` del `compose.yaml` pertenece al perfil por defecto y sirve
la SPA compilada y `/api/*` bajo el mismo origen:

```bash
task env:init
task proxy:validate
task proxy:build
task proxy:up
curl -sSI http://localhost:8448/
curl -sS -o /dev/null -w '%{http_code}\n' http://localhost:8448/api/v1/ping
```

- **Topología:** Caddy 2.11.9 (`caddy:2.11.9-alpine` fijado por tag y digest)
  escucha HTTP en `8080` dentro del contenedor y Compose lo publica solo en
  loopback `127.0.0.1:${PROXY_HOST_PORT:-8448}`. La API sigue publicada solo en
  loopback `127.0.0.1:${API_HOST_PORT:-8080}` porque `task web:dev` (Vite en
  `localhost:5173` con proxy a `127.0.0.1:8080`) lo necesita; en producción no
  se publica. El origen local del proxy es `http://localhost:8448`; no cambia
  el origen de desarrollo `http://localhost:5173`. Para que los enlaces del
  worker o clientes no navegador usen el proxy local, fija
  `WEB_BASE_URL=http://localhost:8448` y
  `API_ALLOWED_ORIGIN=http://localhost:8448` en `.env`; el navegador en el mismo
  origen pasa la comprobación CSRF por `Sec-Fetch-Site: same-origin`.
- **IP del cliente (H-1):** la red interna `amuniva` usa `172.30.110.0/24`,
  `proxy` tiene la IP estática `172.30.110.10` y Compose pasa a la API
  `API_TRUSTED_PROXY_CIDRS=172.30.110.10/32` (solo esa /32, nunca toda la
  subred que comparten worker, PostgreSQL y Mailpit). El proxy llama a la API
  mediante el alias `api-internal`, registrado solo en `amuniva`, para que la
  conexión salga desde `172.30.110.10` y no por `host_access`. La API solo usa
  `X-Forwarded-For` si el peer directo está en una CIDR de confianza; recorre
  la cabecera de derecha a izquierda descartando proxies confiables y toma la
  primera IP no confiable. Si falta o está malformada, usa el peer. La variable
  es una lista de CIDR separada por comas, vacía por defecto (ignora
  `X-Forwarded-For`), y rechaza CIDR inválidas y `/0` al arrancar. No se
  implementa `CF-Connecting-IP` (decisión futura si se activa Cloudflare
  proxied).
- **Red del proxy (`host_access`):** el `proxy` se conecta a `amuniva` y a
  `host_access`. Esta última es necesaria para publicar el puerto en loopback
  desde Compose y le da salida a internet, el mismo tradeoff aceptado para la
  API y Mailpit (una red `internal` aislada no publica puertos en el host en
  esta versión de Docker/Compose). Se acepta solo en local/desarrollo; en
  producción se revisará firewall y red de ingreso dedicada.
- **Estáticos:** build multi-stage con `node:26.14.0-alpine` y `pnpm@12.26.0`,
  `pnpm install --frozen-lockfile` y `pnpm build`; `apps/web/dist` se sirve desde
  `/srv`. Vite usa `build.assetsInlineLimit: 0` para no incrustar fuentes `data:`
  y mantener `font-src 'self'`. `/api/*` va a `api-internal:8080` (alias de
  `api` solo en la red `amuniva`); cualquier otra ruta que no exista como
  archivo devuelve `index.html` (fallback SPA). `/health/*` no se
  reenvía a la API ni se publica en Internet. `index.html` y el fallback llevan
  `Cache-Control: no-cache`; `/assets/*` (hash de Vite) lleva
  `public, max-age=31536000, immutable`.
- **Cabeceras:** CSP restrictiva sin `'unsafe-inline'` ni `'unsafe-eval'`
  (`default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:;
  font-src 'self'; connect-src 'self'; object-src 'none'; base-uri 'none';
  form-action 'self'; frame-ancestors 'none'`), `X-Content-Type-Options: nosniff`,
  `Referrer-Policy: no-referrer`, `Permissions-Policy` restrictiva
  (`camera=(), microphone=(), geolocation=(), payment=(), usb=()`) y sin cabecera
  `Server`, ni `Via` en las respuestas de `/api`. `handle_errors` reaplica el
  mismo juego de cabeceras (y HSTS en producción) a los errores generados por
  Caddy, como 413, 404 y errores de handlers; 431 y 400 provienen del parser
  HTTP de Go antes del router de Caddy y no admiten `handle_errors` (verificado:
  tampoco envían `Server`). `vite.config.ts` usa `build.assetsInlineLimit: 0`
  para que Fontsource no quede como fuente `data:` y `font-src 'self'` no
  necesite `'data:'`. HSTS no se emite en local porque no hay TLS; el
  `Caddyfile.prod` lo añade solo con HTTPS real.
- **Límites:** `request_body max_size` toma `PROXY_MAX_BODY_BYTES` (1 MiB por
  defecto), alineado con `API_MAX_BODY_BYTES` que Compose pasa a la API y al
  proxy; un cuerpo mayor recibe 413 en el proxy. Timeouts de servidor: 5s
  cabeceras, 15s cuerpo, 30s escritura y 60s inactividad (cabeceras máximas
  32 KiB); hacia la API: `dial_timeout` 5s, `response_header_timeout` 30s y
  `expect_continue_timeout` 5s.
- **Contenedor:** `read_only`, `cap_drop: [ALL]` (sin `NET_BIND_SERVICE` en
  local), `no-new-privileges`, usuario `1000:1000`, `mem_limit: 128m`,
  `pids_limit: 128`, `/tmp` y `/config` en tmpfs, volumen `caddy_data` para
  `/data` y healthcheck contra `/`. El `Caddyfile.prod` (ACME y HSTS) no se
  activa por defecto: requiere `PROXY_CADDYFILE`, `AMUNIVA_DOMAIN` y
  `ACME_EMAIL`; sin ellas la validación falla.

### Runbook VPS (PENDIENTE DE EJECUCIÓN)

No se ha accedido a ningún VPS ni se ha modificado DNS. Ejecutar cuando el
titular apruebe el despliegue y AMU-008 esté listo:

1. **DNS en Cloudflare.** Crear el registro `A` de `amuniva.com` apuntando a
   la IP del VPS. `Caddyfile.prod` solo sirve `{$AMUNIVA_DOMAIN}`: no hay sitio
   ni registro para `www.amuniva.com` configurado; si se decide publicarlo más
   adelante, añadir explícitamente el DNS y un sitio/redirección en Caddy. Para
   el arranque se recomienda **DNS only** (nube gris): Caddy obtiene y renueva
   el certificado por ACME con HTTP-01 (puerto 80) o TLS-ALPN-01 (443) y la IP
   real llega al origen. Si se activa **proxied** (nube naranja), Cloudflare
   termina TLS en el borde: el origen necesita un certificado válido y el modo
   SSL/TLS debe ser **Full (strict)**; HTTP-01 puede interferir con
   redirecciones/WAF de Cloudflare y el binario oficial de Caddy no incluye
   DNS-01 de Cloudflare. En ese caso se deberá elegir entre mantener DNS only,
   usar un certificado Origin CA de Cloudflare con rotación manual, o compilar
   Caddy con el plugin DNS de Cloudflare y un token con permisos mínimos; no
   usar Flexible. Cloudflare proxied además oculta la IP del cliente en el
   origen: no se implementa `CF-Connecting-IP` y habrá que revisar los CIDRs de
   confianza y decidir cómo obtener la IP real antes de activarlo (ver doc 10).
2. **Firewall y puertos.** Permitir 80 y 443 entrantes para ACME y tráfico
   público; no publicar PostgreSQL. Retirar la publicación de `api` en el host
   en producción (solo `proxy` debe escuchar en 80/443); el `proxy` de
   producción requiere un override de Compose (pendiente) que publique 80/443
   del contenedor, añada `NET_BIND_SERVICE` si se ejecuta sin root y conserve
   `/data` persistente para certificados.
3. **ACME.** En el `.env` del VPS: `PROXY_CADDYFILE=./infrastructure/docker/proxy/Caddyfile.prod`,
   `AMUNIVA_DOMAIN=amuniva.com`, `ACME_EMAIL=<correo operativo>`,
   `WEB_BASE_URL=https://amuniva.com` y
   `API_ALLOWED_ORIGIN=https://amuniva.com`. Mantén
   `API_TRUSTED_PROXY_CIDRS=172.30.110.10/32` (IP estática del proxy en la red
   interna; si se cambia la topología, ajustar ambos). Arrancar el proxy y
   comprobar que Caddy obtuvo el certificado y que HTTP redirige a HTTPS. El
   puerto 80 debe seguir alcanzable para renovaciones; los certificados se
   guardan en el volumen `caddy_data` (`/data`). Revisar los logs de Caddy sin
   exponer secretos. HSTS solo debe quedar activo cuando HTTPS funcione.
4. **Verificación externa y evidencia.** Desde una máquina externa:
   ```bash
   testssl.sh --full https://amuniva.com > /tmp/testssl-amuniva.txt 2>&1
   ```
   (o la imagen oficial de testssl.sh fijada por digest cuando se ejecute).
   Revisar que no haya hallazgos HIGH/CRITICAL y guardar el resultado en
   `docs/evidence/amu-110/testssl-<AAAAMMDD>.txt` (crear el directorio al
   ejecutar, incluir en la cabecera fecha y commit desplegado; revisar antes de
   commitear que no contenga datos sensibles). Adjuntar también la salida de
   `curl -sSI https://amuniva.com/`, `/api/v1/ping`, el deep link SPA, la
   redirección HTTP→HTTPS, la ausencia de `Server` y las cabeceras de
   seguridad. **Pendiente de ejecución:** aún no existe evidencia real.
5. **Staging.** Recomendación pendiente de aprobación del usuario (ADR-033):
   se recomienda `staging.amuniva.com` con proyecto Compose, base, secretos,
   correo y ACME propios, datos sintéticos, `X-Robots-Tag: noindex` y acceso
   restringido; nunca compartir base, secretos ni volumen con producción. No
   desplegado.

**Riesgo abierto:** la API confía en `X-Forwarded-For` solo cuando el peer
directo está en `API_TRUSTED_PROXY_CIDRS` (por defecto `172.30.110.10/32`, la
IP estática del proxy). Si se añade Cloudflare proxied u otro proxy, habrá que
revisar esa lista y la obtención de la IP real (hoy no se implementa
`CF-Connecting-IP`). El límite de cuerpo del proxy reduce el coste de cuerpos
sobrantes antes de la API.

## Base de datos de desarrollo (DB-02)

Implementado en `compose.yaml` e `infrastructure/docker/postgres/`:

- **Imagen:** `postgres:19.0` con digest fijado. Subir de versión es una decisión deliberada: cambiar tag y digest en `compose.yaml` y repetir las pruebas (`task db:verify`, `task test:db`).
- **Volumen:** se monta en `/var/lib/postgresql` (layout de PG18+; `PGDATA=/var/lib/postgresql/19/docker`).
- **Red:** para el acceso desde el host, `task db:start` añade explícitamente `compose.dev.yaml`, que publica PostgreSQL en loopback (`PG_HOST_PORT`, 5432 por defecto). Usa este archivo solo en desarrollo. Si cambias el puerto, actualiza las URLs locales correspondientes en tu archivo de entorno.
- **Autenticación:** `scram-sha-256` en socket, loopback y red (`POSTGRES_INITDB_ARGS=--auth=scram-sha-256`); no hay `trust`.
- **Secretos:** `.env` (ignorado por Git, permisos 600) lo genera `task env:init` con contraseñas aleatorias, escribiendo a un temporal y sin que pasen por argv; `.env.example` no contiene valores reales. Compose monta las contraseñas como **secretos de archivo** (`/run/secrets/*`), por lo que no aparecen en `docker inspect` ni en el entorno del contenedor. El script de inicio rechaza secretos vacíos, con `<` (placeholder) o de menos de 24 caracteres. El superusuario del contenedor (`postgres`) es solo de administración local; API, worker y migraciones usan los roles de aplicación.
- **Roles y schema** (`init/01-roles-and-schema.sh`, solo en volumen vacío): `amuniva_owner` (sin login), `app_migrator`, `app_runtime`, `app_readonly`, `app_worker`, schema `amuniva`, `REVOKE` sobre `public` y la base, timeouts y `search_path` por rol. `app_migrator` entra directamente como `amuniva_owner` (`ALTER ROLE … SET role`), de modo que goose crea los objetos con ese dueño sin pasos extra. Las funciones nuevas de `amuniva_owner` no son ejecutables por `PUBLIC` (`ALTER DEFAULT PRIVILEGES … REVOKE EXECUTE`); es solo una restricción, los `EXECUTE` y demás grants se escriben explícitos en cada migración.
- **Configuración** (`postgresql.conf`): logs sin valores de parámetros, `log_error_verbosity = terse` (los errores de constraint no vuelcan valores de fila), `jit = off`, `scram-sha-256`, `max_connections = 50`, memoria del punto de partida de 8 GB. El script de inicio ejecuta `SET log_statement = 'none'` antes de crear los roles: con `log_statement = 'ddl'`, `CREATE ROLE … PASSWORD` quedaría en claro en el log. `task db:check-logs` lo comprueba y forma parte de `task db:verify`.
- **Límites por rol:** `statement_timeout`, `lock_timeout` e `idle_in_transaction_session_timeout` son valores por defecto de sesión, no límites duros: una sesión comprometida de `app_runtime` podría cambiarlos. La defensa real es no aceptar SQL arbitrario; las funciones `SECURITY DEFINER` futuras fijan su propio `search_path`.
- **Credencial de migración:** `app_migrator` puede asumir `amuniva_owner` (equivale al dueño dentro del schema). Úsala solo en el job de migración; `task db:migrate` y `db:down` se niegan a ejecutarse contra un host que no sea loopback.
- **No copiar a producción sin revisar:** este `postgresql.conf` usa `listen_addresses = '*'`, sin TLS y con `sslmode=disable` en las URLs de desarrollo.
- **Desarrollo:** `task env:init`, `task db:start`, `task db:migrate` y `task db:verify`. La verificación usa `DB_MIGRATE_URL`, `DB_RUNTIME_URL`, `DB_READONLY_URL` y `DB_WORKER_URL` para comprobar el log de PostgreSQL, la versión de goose y los controles de roles y schema.
- **Pruebas de base de datos:** `task db:reset-test --yes` recrea solo `postgres_test` (perfil `test`, volumen `pgdata_test`, puerto 5433 en loopback). Este puerto está reservado para CI y las pruebas locales. Despliega con el perfil `test` desactivado. Luego `task db:test-migrations` ejecuta `up → down-to 0 → up`, compara volcados de esquema y borra los datos de las tablas migradas en esa base desechable. `task test:db` ejecuta la integración con detector de carreras sobre `postgres_test` ya migrado. Ambos comandos requieren las conexiones `DB_TEST_*` correspondientes, generadas para archivos nuevos por `task env:init`. Si el archivo ya existía, añade las URLs que falten según `.env.example` con las credenciales locales de los roles.
- **Actualización local a DB-06:** genera `APP_WORKER_PASSWORD` y añade `DB_WORKER_URL` y `DB_TEST_WORKER_URL` al `.env` existente. Recrea solo los volúmenes locales desechables después de verificar que puedes perder sus datos. Si conservas el volumen, aprovisiona `app_worker` con los mismos privilegios y parámetros del script de inicio antes de aplicar `00004`.
- **Pendiente de mantenimiento:** el digest de la imagen se actualiza a mano (sin Dependabot/Renovate todavía) y las credenciales de dev y test comparten `.env`.

## API local (AMU-003)

Con PostgreSQL local iniciado, `task run:api` carga `DB_RUNTIME_URL` para
`app_runtime` y las variables opcionales `API_*` con los valores de
`.env.example`. La API comprueba la conexión al arrancar. La ruta provisional
`GET /api/v1/ping` devuelve 204. El servidor limita las cabeceras a 32 KiB
y aplica un límite de cuerpo configurable, con 1 MiB por defecto y un máximo de
8 MiB. La API lee el cuerpo completo antes de ejecutar el handler para poder
responder con 413 incluso si la solicitud llega por fragmentos. Presupuesta
`solicitudes concurrentes × API_MAX_BODY_BYTES` para los cuerpos, más la
sobrecarga de memoria del proceso. Mantén el límite bajo. El control general
de concurrencia y tasa queda para el proxy o la historia de rate limiting.

`API_PASSWORD_RESET_GLOBAL_LIMIT` acota las solicitudes de recuperación a
100 por cada ventana de 15 minutos por instancia de API de forma
predeterminada. Configura un entero positivo para ajustar esa cuota.

SIGINT y SIGTERM cierran el listener, esperan las peticiones en curso hasta
`API_SHUTDOWN_TIMEOUT` y cierran el pool.

## Producción

- Proxy HTTPS, certificados, red privada, política de firewall, límites de recursos, logs rotados, healthchecks, watchdog y alertas.
- Roles de DB: `app_runtime` para la API, `app_worker` para outbox y purgas, `app_migrator` separado y `backup_reader` según la estrategia de respaldo. Aprovisionar `app_worker` antes de aplicar `00004` en un volumen existente.
- Backups **externos** con política de retención, restauraciones ensayadas; WAL/PITR si se pretende RPO <=15min. Snapshot de volumen **no** es respaldo completo.
- Backups **cifrados antes de salir del VPS** (por ejemplo con `age` o el cifrado del propio gestor de WAL), con la clave guardada fuera del VPS. El destino externo solo recibe datos cifrados. Disco del VPS cifrado si el proveedor lo permite.
- Configuración de PostgreSQL que evita filtrar datos financieros a los logs: `log_parameter_max_length = 0` y `log_parameter_max_length_on_error = 0` (por defecto PG escribe los valores de los parámetros en logs de consultas lentas y errores), `log_statement = 'ddl'`, `log_min_duration_statement` solo con esos límites activos. `pg_stat_statements` sí puede usarse: guarda consultas normalizadas sin valores.
- Conexiones: `max_connections` bajo (≈50); `pgxpool` de la API y del worker dimensionados en función de los vCPU (empezar con 10 y 5) y medidos. Timeouts por rol definidos en doc 03.
- Memoria en un VPS de 8 GB compartido con API y worker: punto de partida `shared_buffers` ≈ 1,5–2 GB, `effective_cache_size` ≈ 4 GB, `work_mem` moderado; ajustar con métricas, no a ciegas.
- Tablas de alta rotación (`outbox_events`, `user_sessions`, `idempotency_records`): purga por lotes y autovacuum vigilado.
- RTO objetivo 4 h; establecer solo tras ensayo. Pruebas periódicas de restore; restaurar en entorno aislado.
- Control de capacidad: memoria PG, memoria de los procesos Go (`GOMEMLIMIT`), disco/WAL, índices, conexiones (tamaño del pool `pgxpool`), colas.
- No implementar Redis por defecto. Outbox PG + worker Go; Redis solo bajo necesidad medida. El rate limiting en memoria es válido mientras haya una sola instancia de API.

## Entregables de Fase 6.2

```text
compose.yaml
.env.example
Dockerfile (targets api, migrate y worker)
infrastructure/docker/postgres/init/ (roles, schema y REVOKE iniciales; contraseñas por entorno)
infrastructure/docker/postgres/postgresql.conf (logs sin parámetros, memoria, conexiones)
backend/go.mod
backend/sqlc.yaml
backend/db/migrations/
backend/db/queries/
Taskfile.yml o Makefile (db:start, db:stop, db:migrate, db:verify, db:reset-test, db:test-migrations, test:db)
infrastructure/runbooks/backup-restore.md
```

Los scripts deben ser seguros por defecto; no incluir `docker compose down -v` en scripts de CI contra datos persistentes y no ejecutar destrucción de BD sin confirmación explícita.

## Métricas mínimas

- Errores HTTP 5xx/4xx, latencias API p95, CPU/RAM, espacio de disco, lag de outbox, conexiones PG, crecimiento WAL, duración/fallo backups, últimas restauraciones.
- Nunca registrar payloads de movimientos ni `DATABASE_URL` con contraseña.
