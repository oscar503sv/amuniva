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
| `LEDGER_VERIFY_INTERVAL` | `24h` | Intervalo de verificación de saldos materializados; `0` deshabilita |
| `OBLIGATION_MATERIALIZE_INTERVAL` | `1h` | Intervalo de materialización de vencimientos, con retraso inicial aleatorio de hasta 30 s. `0` deshabilita |
| `OBLIGATION_MATERIALIZE_BATCH_SIZE` | `50` | Máximo de espacios candidatos por ciclo, entre 1 y 100 |
| `WORKER_HEARTBEAT_FILE` | `/tmp/worker-heartbeat` | Archivo de actividad para `/worker healthcheck` |

El barrido de vencimientos usa una transacción por espacio con `lock_timeout`
de 250 ms, `statement_timeout` de 1,5 s y un plazo total de 2 s por espacio. Los calendarios
bloqueados y los conflictos transitorios quedan pendientes para el siguiente
ciclo. El lote prioriza la cobertura más atrasada. Los logs del barrido
registran conteos, duración y totales de fallos por SQLSTATE o categoría fija.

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

## Proxy local y despliegue con Coolify (AMU-110, ADR-033)

**Estado:** parte local implementada y aprobada; staging aprobado por el usuario
el 2026-12-18. El despliegue en VPS con Coolify, DNS, TLS/ACME real de Traefik,
provisión de secretos, validación de CIDR, `testssl.sh` y la ejecución del
staging quedan pendientes. No se ha accedido a ningún VPS ni se ha modificado DNS.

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
- **Red local y reserva de IP (L-B):** la red `amuniva` usa
  `172.30.110.0/24` con `ip_range` `172.30.110.32/27` y `proxy` tiene la IP
  estática `172.30.110.10` fuera de ese rango dinámico. Así Docker no puede
  asignar la `.10` a otro contenedor; se verificó que `api`/`postgres` reciben
  IPs del `ip_range` y `proxy` conserva `.10`. La API llama `api-internal`
  (alias de `api` solo en `amuniva`) y confía en `172.30.110.10/32`.
- **Cambio de red local (L-C):** al aplicar la rama, Compose crea la red con
  subred/IPAM nuevos. Si existe una red local anterior del proyecto, `docker
  compose up` recrea los contenedores al detectar el cambio; si la red no se
  actualiza, ejecuta `task app:down` (conserva el volumen `pgdata`) y después
  `task app:up` o `docker compose up -d --wait`. No uses `down -v` salvo que
  quieras perder los datos. Si la subred choca con otra red del host,
  cambia a la vez en `.env` (o en los defaults de `compose.yaml`):
  `AMUNIVA_NETWORK_SUBNET`, `AMUNIVA_NETWORK_IP_RANGE`, `PROXY_INTERNAL_IP` y
  `API_TRUSTED_PROXY_CIDRS`. La IP estática del proxy debe quedar fuera del
  `ip_range` y `API_TRUSTED_PROXY_CIDRS` debe ser exactamente `<IP>/32`; valida
  con `docker compose config` y `docker network inspect`. `proxy_api` tiene su
  propia subred `PROXY_API_SUBNET` para producción.
- **IP del cliente (H-1):** `API_TRUSTED_PROXY_CIDRS` es una lista separada por
  comas, vacía por defecto (ignora `X-Forwarded-For`). Se rechazan CIDR
  inválidas, `/0`, elementos vacíos y prefijos demasiado amplios: IPv4 < `/8`
  o IPv6 < `/32`, revalidados después de `Unmap()` para que la notación 4-in-6
  no salte el guard (`::ffff:0:0/96` y `::ffff:0:0/97` se rechazan). La API solo
  usa `X-Forwarded-For` si el peer directo está en una CIDR de confianza;
  recorre la cabecera de derecha a izquierda descartando proxies confiables y
  toma la primera IP no confiable; si falta o está malformada, usa el peer.
  También se rechazan CIDR con bits de host (`10.0.0.5/8`,
  `::ffff:10.0.0.5/104`) con un error claro de red mal escrita, en lugar de
  enmascararlas. Todos los limitadores usan el mismo helper.
- **Cuota compartida en local (L4):** las conexiones del host llegan a Caddy a
  través del gateway NAT de Docker; todos los clientes del host comparten esa IP
  de gateway y por tanto la misma cuota por IP. Es lo esperado en desarrollo; la
  separación por cliente real se prueba con clientes en redes distintas y en
  producción con la cadena Traefik→Caddy.
- **Red del proxy (`host_access`):** el `proxy` se conecta a `amuniva`,
  `proxy_api` y `host_access`. Esta última es necesaria para publicar el puerto
  en loopback desde Compose y le da salida a internet, el mismo tradeoff
  aceptado para la API y Mailpit (una red `internal` aislada no publica puertos
  en el host en esta versión de Docker/Compose). Se acepta solo en
  local/desarrollo; en producción se revisará firewall y red de ingreso.
- **Estáticos:** build multi-stage con `node:26.14.0-alpine` y `pnpm@12.26.0`,
  `pnpm install --frozen-lockfile` y `pnpm build`; `apps/web/dist` se sirve desde
  `/srv`. Vite usa `build.assetsInlineLimit: 0` para no incrustar fuentes `data:`
  y mantener `font-src 'self'`. `/api/*` va a `api-internal:8080` en local
  (alias de `api` solo en `amuniva`); en producción `Caddyfile.prod` usa
  `api-coolify:8080` (alias de `api` solo en `proxy_api`). Cualquier otra ruta
  que no exista como archivo devuelve `index.html` (fallback SPA). `/health/*`
  no se reenvía a la API ni se publica en Internet. `index.html` y el fallback
  llevan `Cache-Control: no-cache`; `/assets/*` (hash de Vite) lleva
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
  tampoco envían `Server`). HSTS no se emite en local porque no hay TLS.
- **Límites:** `request_body max_size` toma `PROXY_MAX_BODY_BYTES` (1 MiB por
  defecto), alineado con `API_MAX_BODY_BYTES` que Compose pasa a la API y al
  proxy; un cuerpo mayor recibe 413 en el proxy. Timeouts de servidor: 5s
  cabeceras, 15s cuerpo, 30s escritura y 60s inactividad (cabeceras máximas
  32 KiB); hacia la API: `dial_timeout` 5s, `response_header_timeout` 30s y
  `expect_continue_timeout` 5s.
- **Contenedor:** `read_only`, `cap_drop: [ALL]` (sin `NET_BIND_SERVICE` en
  local), `no-new-privileges`, usuario `1000:1000`, `mem_limit: 128m`,
  `pids_limit: 128`, `/tmp` y `/config` en tmpfs, volumen `caddy_data` para
  `/data` y healthcheck contra `/`.
- **Producción detrás de Traefik/Coolify:** `Caddyfile.prod` escucha HTTP
  interno en `:8080` (`auto_https off`), sin ACME ni dominio propio; TLS/ACME y
  la redirección HTTP→HTTPS los hace Traefik/Coolify. Ambos Caddyfiles se
  hornean en la imagen del proxy y el de producción se selecciona con
  `PROXY_CONFIG=/etc/caddy/Caddyfile.prod` (sin bind del repositorio en
  Coolify). Requiere `PROXY_TRUSTED_PROXY_CIDRS` con la CIDR de la red del
  recurso del stack (separadas por espacio si hay IPv4+IPv6; no la red
  compartida `coolify`, ver runbook) y usa `trusted_proxies static` con
  `trusted_proxies_strict`: conserva el `X-Forwarded-For` que añade Traefik y
  añade la IP de Traefik; fuera de esa CIDR sustituye la cabecera por el peer
  directo. En local no se configura `trusted_proxies`. Caddy emite
  `Strict-Transport-Security: max-age=31536000` también en producción: el tramo
  Traefik→Caddy es HTTP, pero el cliente lo recibe por HTTPS a través de Traefik,
  que reenvía la cabecera.
- **Red `proxy_api`:** red interna dedicada solo a `proxy` y `api` (subred
  `PROXY_API_SUBNET`, por defecto `172.30.111.0/24`; alias `api-coolify`). En
  producción la API confía en toda esa CIDR porque no hay más servicios en ella,
  más la CIDR de la red del recurso del stack (donde está Traefik); el proxy llega a la API por `api-coolify`.
  En local el tráfico sigue por `api-internal` y la confianza es solo la /32
  `.10`. Si producción y staging comparten VPS, cada uno necesita su propia
  subred.

### Runbook: desplegar con Coolify (PENDIENTE DE EJECUCIÓN)

No se ha accedido a ningún VPS ni se ha modificado DNS. Fuentes oficiales de
Coolify consultadas en ADR-033: Docker Compose, Networking in Coolify,
Destinations, Services networking, Traefik overview, Caddy overview, Domains,
Environment Variables y Applications see the Docker gateway IP.

1. **DNS en Cloudflare.** Crear el registro `A` de `amuniva.com` apuntando a la
   IP del VPS donde corre Coolify. No se configura `www.amuniva.com`; si se
   decide publicar, añadir DNS y una redirección/dominio en Coolify. Para el
   arranque se recomienda **DNS only** (nube gris): Traefik/Coolify obtiene el
   certificado de Let's Encrypt por HTTP-01 y la IP real llega al origen. Si se
   activa **proxied** (nube naranja), Cloudflare termina TLS en el borde: usar
   SSL/TLS **Full (strict)**, revisar que HTTP-01/renovación siga funcionando (o
   usar la alternativa de certificado/ACME que se decida) y no usar Flexible.
   Cloudflare proxied oculta la IP del cliente y añade otro salto: hoy no se
   implementa `CF-Connecting-IP`; si se activa, revisar la cadena de proxies y
   decidir cómo obtener la IP real antes de confiar en XFF.
2. **Crear el recurso en Coolify.** Añadir una aplicación Docker Compose desde el
   repositorio Git: Build strategy **Compose**, Base Directory raíz del repo,
   Docker Compose Location `compose.yaml`. Coolify crea una red por recurso y
   añade etiquetas de proxy. Configurar en **Environment Variables** (Coolify
   crea variables editables a partir de referencias `${VAR}` del Compose, admite
   valores por defecto/requeridos, variables bloqueadas, compartidas y gestores
   de secretos; añade su `.env` al final):
   - `PROXY_CONFIG=/etc/caddy/Caddyfile.prod` (los dos Caddyfiles van horneados
     en la imagen del proxy; ver L5 más abajo)
   - `PROXY_TRUSTED_PROXY_CIDRS=<CIDR de la red del recurso del stack>`
   - `API_TRUSTED_PROXY_CIDRS=<PROXY_API_SUBNET>,<CIDR de la red del recurso>`
   - `PROXY_API_SUBNET=<subred dedicada única, por defecto 172.30.111.0/24>`
   - `API_ALLOWED_ORIGIN=https://amuniva.com` y `WEB_BASE_URL=https://amuniva.com`
   - variables de base de datos, worker y correo. Los secretos actuales de
     archivo `.env.secrets/` no están en Git: hay que provisionarlos en Coolify
     (volumen/archivo con permisos del UID del contenedor, o adaptar el Compose
     a secretos de Coolify) antes de desplegar; pendiente de validar.
   - **L5 — Caddyfile en la imagen:** el bind de `Caddyfile.prod` en un Compose
     desplegado por Coolify exigiría activar **Preserve repository during
     deployment** (o usar `content:`/un archivo persistente) o el bind podría
     apuntar a un archivo ausente. La opción más robusta ya está aplicada: ambos
     Caddyfiles se hornean en la imagen del proxy (`/etc/caddy/Caddyfile` y
     `/etc/caddy/Caddyfile.prod`) y se elige con `PROXY_CONFIG`; no hay bind del
     repositorio que preservar. Si se vuelve a usar un bind, documentar y
     activar Preserve repository o `content:`.
3. **Retirar publicaciones loopback de `api` y `proxy` (L3).** El `compose.yaml`
   publica `127.0.0.1:${API_HOST_PORT}` y `127.0.0.1:${PROXY_HOST_PORT}` para
   desarrollo local; en Coolify no se necesitan porque Traefik accede por la red
   Docker. Es un paso explícito del despliegue: usar un archivo Compose de
   producción/override con `ports: !reset []` en `api` y `proxy` (Compose 2.24+;
   Coolify puede cargar el Compose con `include` o un `compose.coolify.yaml`), o
   una variante del Compose sin esas claves `ports:`. Verificar en **Show
   Deployable Compose** que `api` y `proxy` no tienen `ports:` y que en el host
   no escuchan esos puertos (`docker ps`, `ss -ltn`); solo `coolify-proxy` debe
   publicar 80/443 y `api` debe quedar sin puerto de host.
4. **Redes, CIDR reales y confianza de XFF (M1/L2).** Para la cadena
   cliente→Traefik→Caddy→API, `PROXY_TRUSTED_PROXY_CIDRS` debe ser la CIDR de la
   **red del recurso** del stack Compose (Traefik se une automáticamente a ella
   para alcanzar `proxy`), no la red compartida `coolify`. Obtenerla:
   ```bash
   docker inspect <contenedor-proxy-o-proxy-de-coolify> \
     --format '{{range $k,$v := .NetworkSettings.Networks}}{{println $k $v.IPAddress}}{{end}}'
   docker network inspect <red-del-recurso> \
     --format '{{range .IPAM.Config}}{{println .Subnet}}{{end}}'
   docker network inspect coolify \
     --format '{{range .IPAM.Config}}{{println .Subnet}}{{end}}'
   ```
   **Advertencia (M1):** si el stack activa **Connect to predefined network**
   (u otra forma de unirse a `coolify`), NO se debe poner la subred de `coolify`
   en `PROXY_TRUSTED_PROXY_CIDRS` (ni en la parte de Traefik de
   `API_TRUSTED_PROXY_CIDRS`): cualquier otro recurso conectado a esa red
   compartida podría falsificar `X-Forwarded-For` y elegir su propia IP de
   cuota. Si se necesita esa conexión, acotar a la IP exacta de Traefik si es
   estable o, preferentemente, no activar Connect to predefined network: Traefik
   ya se une a la red del recurso automáticamente. La red del recurso incluye
   también al `worker` y a `postgres` del propio stack; no contiene recursos
   ajenos. Poner en `PROXY_TRUSTED_PROXY_CIDRS` la CIDR (IPv4/IPv6, separadas
   por espacio) de la red del recurso; poner en `API_TRUSTED_PROXY_CIDRS` la
   subred de `proxy_api` (`PROXY_API_SUBNET`) y la CIDR de esa red del recurso,
   acotadas y nunca `/0` (IPv4 mínimo `/8`, IPv6 mínimo `/32`, sin bits de host).
   Verificar que la red `proxy_api` solo contiene `proxy` y `api`.
   **L2:** si se olvida `API_TRUSTED_PROXY_CIDRS` en producción, la API ignora
   `X-Forwarded-For` y usa como IP de cliente el peer Caddy para todos: es
   fail-closed (no se puede falsificar la IP), pero todas las cuotas caen en un
   único bucket global y tras 20 intentos se bloquea login/registro a todos
   (problema de disponibilidad). La API emite un warning de arranque, sin datos
   sensibles, cuando escucha en una dirección no loopback sin CIDR de confianza;
   revisarlo en los logs de arranque como señal de configuración incompleta.
   Coolify no documenta subred/IP fija para redes gestionadas ni para Traefik;
   las redes personalizadas del Compose usan IPAM estándar y Coolify añade
   además su red de recurso, así que validar en el deployable real que
   `proxy_api` conserva la subred esperada; si no, fijar
   `API_TRUSTED_PROXY_CIDRS` con la subred real observada o adaptar la red.
5. **Dominio y TLS en Coolify.** En **Domains**, añadir `https://amuniva.com:8080`
   al servicio `proxy` (el sufijo `:8080` indica el puerto interno del
   contenedor; los visitantes usan 443). Coolify/Traefik gestionan el certificado
   ACME/Let's Encrypt y la redirección HTTP→HTTPS; Caddy no hace ACME. Comprobar
   que el dominio apunta al VPS y que 80/443 están abiertos en el firewall del
   proveedor. HSTS sigue saliendo de Caddy y Traefik lo reenvía al cliente.
6. **Verificación post-despliegue y evidencia.** Desde una máquina externa:
   ```bash
   curl -sSI https://amuniva.com/
   curl -sS -o /dev/null -w '%{http_code}\n' https://amuniva.com/api/v1/ping
   curl -sS https://amuniva.com/app/accounts | head
   testssl.sh --full https://amuniva.com > /tmp/testssl-amuniva.txt 2>&1
   ```
   Revisar redirección HTTP→HTTPS, HSTS, CSP, `nosniff`, Referrer-Policy,
   Permissions-Policy, ausencia de `Server`/`Via` en `/api`, deep links SPA,
   cookies `__Host-` y rechazo de cuerpos >1 MiB. **L6:** verificar que el proxy
   de Coolify/Traefik no tiene `forwardedHeaders.insecure` activado (debe estar
   ausente o `false`, para que Traefik no confíe en un XFF entrante
   falsificado); revisar `/data/coolify/proxy/` o la configuración del proxy en
   Coolify:
   ```bash
   grep -R "forwardedHeaders" /data/coolify/proxy/ 2>/dev/null || true
   ```
   No debe aparecer `insecure: true` (si aparece, corregirlo en Coolify y
   reiniciar el proxy antes de continuar). Revisar también los logs de arranque
   de la API para descartar el warning de `API_TRUSTED_PROXY_CIDRS` ausente. No
   debe haber hallazgos HIGH/CRITICAL en `testssl.sh`; guardar la salida en
   `docs/evidence/amu-110/testssl-<AAAAMMDD>.txt` (crear el directorio al
   ejecutar, incluir fecha y commit desplegado; revisar antes de commitear).
   **Pendiente de ejecución:** aún no existe evidencia real.
7. **Staging (aprobado por el usuario el 2026-12-18).** Crear otro proyecto o
   entorno en Coolify para `staging.amuniva.com` con su propio recurso Compose,
   base PostgreSQL, volúmenes, secretos, correo y dominio; nunca compartir base,
   secretos ni volumen con producción. Usar datos sintéticos, activar
   **Noindex** en el dominio de Coolify (`X-Robots-Tag: noindex, nofollow`) y
   restringir el acceso con Basic Auth o allowlist (Coolify/Traefik o proxy).
   Si comparte VPS con producción, usar otra `PROXY_API_SUBNET` y otros CIDR de
   confianza (red del recurso de staging) para no chocar ni mezclar redes. No
   desplegado todavía.

**Riesgos abiertos:** la cadena de IPs de producción (Traefik/Coolify → Caddy →
API) y la subred de `proxy_api` están pendientes de validar en un Coolify real;
`PROXY_TRUSTED_PROXY_CIDRS` y `API_TRUSTED_PROXY_CIDRS` deben obtenerse de la
red del recurso real (nunca de la red compartida `coolify` si el stack está
conectado a ella) y no hay subred universal de Coolify. Si se añade Cloudflare
proxied u otro proxy, revisar la lista y decidir sobre `CF-Connecting-IP` (no
implementado). Los secretos de archivo, el despliegue VPS, DNS, ACME/TLS real,
`testssl.sh` y la ejecución de staging quedan pendientes.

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
predeterminada. `API_EMAIL_VERIFICATION_GLOBAL_LIMIT` hace lo mismo con el
reenvío público de verificación. Configura un entero positivo para ajustar
esas cuotas.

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
