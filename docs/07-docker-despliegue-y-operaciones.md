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
  inverso publica únicamente los alias `/healthz` y `/readyz` para las dos sondas (ADR-062).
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
y `dead_count`. Los eventos ajenos a Plus y `plus.verify` cuentan desde
`created_at`, incluso durante el arrendamiento y la espera de reintento.
Se excluyen únicamente los avisos Plus futuros sin intentos. Cuando vencen,
su antigüedad parte de la programación original (`plus_scheduled_at`),
que se conserva durante los reintentos. Si falta, se usa `available_at`
antes del primer intento y `created_at` después.
Al agotar los intentos normales, `plus_retry` guarda `plus_exhausted_at` y
mantiene el contador en 9 para la recuperación horaria. Estos eventos se
cuentan solo en `dead_count` hasta su reactivación o procesamiento.
Los demás eventos agotados se identifican por `dead_at`. Los logs
por lote registran procesados, reintentos y fallos de confirmación o reintento.
Los errores registran tipos y excluyen el payload y los mensajes originales.

Al iniciar y periódicamente, el worker elimina por lotes de hasta 1000
sesiones que terminaron y tokens que vencieron o se consumieron hace más de
siete días, además de eventos procesados hace más de 30 días.
La purga de idempotencia se ejecuta al iniciar y cada cinco minutos o antes
si `WORKER_SESSION_PURGE_INTERVAL` es menor. Usa los mismos lotes y el índice
de vencimientos. Las reservas de cambio de contraseña y correo vencen en una
hora y las demás conservan su plazo habitual. Vigilar los errores de purga y
la disponibilidad del worker para limitar el tiempo hasta el borrado.

## Correo transaccional (AMU-105, AMU-011, ADR-029)

**Antes de publicar la landing o la app, comprobar que `support@amuniva.com` recibe
correo externo.** Es el contacto de los textos legales y de la licencia. Al configurar
su MX en `@`, conservar los registros de `send.mail` y `resend._domainkey.mail` que usa Resend.

La API y el worker usan `support@amuniva.com` si `EMAIL_SUPPORT` falta o está vacío.
Una dirección inválida impide arrancar ambos procesos. El pie en HTML y texto
plano y la cabecera `Reply-To` de SMTP y Resend usan el mismo buzón.

Publicar la API compatible con `locale` antes de la web y los PNG antes del worker.
Para regenerar el logo a 3× y el paisaje desde el SVG de la landing y el componente
de la web, ejecutar `bash tools/render-email-assets.sh` con librsvg desde la raíz.
Caddy sirve `/assets/email-logo-v1.png` y `/assets/email-landscape-v1.png` desde
`WEB_BASE_URL` con caché inmutable de un año. Al cambiar el arte, versionar los
nombres en el script y el renderizador y conservar los archivos previos para
mensajes antiguos. Solo en desarrollo se permiten imágenes HTTP de localhost o
127.0.0.1. Confirmar que ambos recursos devuelven `image/png` sin redirecciones.

**Antes de desplegar la API y el worker, configura `EMAIL_UNSUBSCRIBE_KEY_FILE` en ambos.**
Sin una clave válida ninguno arranca, incluso con el driver de simulación. Ambos
deben leer la misma clave, distinta de la que usa el worker para verificar correos.

El worker usa `egress` para salir por HTTPS hacia Resend y la red interna
`amuniva` para PostgreSQL. En Coolify el proxy también usa `egress`
para monitoreo. Con el cobro apagado la API se mantiene en redes internas. Envía los eventos por
`proxy_api` al puerto privado 8090 del proxy (ADR-062). Los secretos
`resend_api_key` y `email_token_key` se montan exclusivamente en el worker.

| Variable | Predeterminado en Compose | Comportamiento |
| --- | --- | --- |
| `TOTP_KEY_FILE` | `/run/secrets/totp_key` | Solo API. Clave AES independiente de 32 bytes hexadecimales para 2FA web. |
| `EMAIL_UNSUBSCRIBE_KEY_FILE` | `/run/secrets/email_unsubscribe_key` | API y worker. Clave independiente de 32 bytes en hexadecimal para la baja de avisos y marketing. |
| `EMAIL_TOKEN_KEY_FILE` | `/run/secrets/email_token_key` | Obligatorio con cualquier driver. Debe contener 32 bytes codificados en hexadecimal. |
| `WORKER_UID`, `WORKER_GID` | `65532`, `65532` | Identidad sin privilegios del worker. Los secretos montados tienen modo `0444` y son legibles por esa identidad. |
| `WEB_BASE_URL` | Sin valor | Origen público de los enlaces, sin ruta, consulta ni fragmento. Usa HTTPS con Resend y en producción. El .env de desarrollo nuevo usa `http://localhost:5173`, igual que `API_ALLOWED_ORIGIN`. |
| `APP_ENV` | `production` si no está definido en Compose | `development` habilita el driver `smtp` local; cualquier otro valor o su ausencia lo bloquea (fail-closed). `.env.example` lo deja comentado: descoméntalo solo para el sandbox. |
| `EMAIL_DRIVER` | `log` | Simula entregas. Usa `resend` para el proveedor real o `smtp` solo en el sandbox local con `APP_ENV=development`. |
| `EMAIL_SUPPORT` | `support@amuniva.com` | Contacto de registro y buzón atendido para las respuestas a todos los correos. |
| `EMAIL_PRIVACY_URL`, `EMAIL_TERMS_URL` | vacío | Enlaces HTTPS independientes. Si se omiten y `WEB_BASE_URL` usa HTTPS, el worker añade `/privacy` y `/terms` a ese origen (ADR-069). Ambos enlaces incluyen el idioma del mensaje en `lang`. |
| `EMAIL_POSTAL_ADDRESS` | vacío | Dirección postal real opcional en una línea. |
| `EMAIL_FROM` | vacío | Obligatorio para Resend y `smtp`. Usa `Amuniva <no-reply@mail.amuniva.com>` con el dominio verificado. |
| `SMTP_ADDR` | vacío | `host:puerto` del sandbox SMTP local. Solo se acepta `mailpit` (red interna de Compose), `localhost` o loopback (incluida `[::ffff:127.0.0.1]`) con puerto válido; sin AUTH ni TLS (ADR-031). |
| `RESEND_API_KEY_FILE` | `/run/secrets/resend_api_key` | Ruta al secreto de archivo. Con `resend` debe contener una clave y tener como máximo 4096 bytes. |

La confirmación inicial y el restablecimiento encolan respectivamente `identity.welcome`
e `identity.password_changed` en la misma transacción. Solo se guarda el ID de usuario.
El worker resuelve cada destinatario con la función de 00062 y un reclamo vigente.
Resend recibe el ID estable del evento. SMTP de desarrollo puede duplicar si falla el
acuse tras la entrega. El aviso de seguridad no contiene tokens. Para revertir en
desarrollo, detener la API, drenar eventos y detener el worker antes del down de
00062. En producción usar una migración correctiva hacia adelante.

Aplicar 00065 después de 00064 y antes de habilitar los cambios de credenciales.
El trigger limita el vencimiento al insertar. La migración recorre la tabla y
reinserta en la misma transacción solo las reservas previas de ambas operaciones
que superan la hora, conservando sus IDs, huellas y resultados. Prever una
ventana sin escrituras si ya hay datos. En desarrollo aislado, detener la API
y el worker antes del Down. Este elimina el trigger y su función, conserva los
vencimientos ya reducidos y no restaura huellas purgadas. En entornos compartidos
corregir hacia adelante.

**Despliegue de 00066 y ADR-063.** En desarrollo volver a ejecutar `infrastructure/scripts/init-env.sh`. En Coolify crear `totp_key` dentro de `AMUNIVA_SECRETS_DIR` con el procedimiento de abajo. Usar 32 bytes aleatorios codificados como 64 dígitos hexadecimales, distintos de ambas claves de correo y exclusivos del entorno. Solo la API recibe el archivo por `TOTP_KEY_FILE=/run/secrets/totp_key`. No imprimir la clave ni ponerla en variables de texto. Respaldarla cifrada por separado de PostgreSQL y comprobar la restauración conjunta. La API rechaza una clave ausente, mal formada, de ceros o igual a la de baja.

Detener escrituras y retirar todas las API antiguas antes de habilitar altas. Aplicar 00066 con goose, desplegar worker, API y SPA y validar alta, acceso y avisos con una cuenta sintética. No mezclar réplicas antiguas que puedan emitir sesiones solo con contraseña. Comprobar sincronización de reloj y excluir cookies, cuerpos de autenticación y capturas de sesión de registros y telemetría.

La versión actual lee una única clave `web-totp-v1`. No sobrescribirla. Para rotarla con factores activos preparar primero una versión con lectura de ambas claves y un procedimiento revisado de recifrado transaccional por usuario, conservando la sesión de alta, el estado y el último paso, y manteniendo las claves históricas con sus respaldos. No hay rotador automático. En producción corregir hacia adelante. Solo en desarrollo aislado, detener accesos, drenar los avisos y detener el worker antes de `down`. Se descartan desafíos y altas pendientes. Se rechaza la reversión si quedan factores web confirmados o avisos sin procesar.

Para desplegar 00064, prever el bloqueo y la reescritura de `user_sessions` al
asignar los UUIDv7. Aplicar la migración y actualizar primero el worker, luego
la API y la SPA. Los eventos `identity.email_change.requested` e
`identity.email_changed` usan la clave de correo y el origen web existentes.
El cambio de contraseña reutiliza `identity.password_changed`. En desarrollo
aislado, detener escrituras, drenar eventos, esperar el vencimiento de enlaces
y detener el worker antes de revertir. El Down rechaza eventos pendientes o
enlaces vigentes y descarta metadatos de navegador, UUID públicos y datos de
entrega. Conserva las credenciales y las revocaciones. En entornos compartidos
corregir con una migración nueva.

Para desplegar 00063, ejecutar de nuevo el inicializador en desarrollo o aprovisionar
`email_unsubscribe_key` en el directorio de secretos de cada entorno. Usar una
clave independiente de `email_token_key`, que sigue siendo exclusiva del worker.
Aplicar la migración, actualizar el worker y después la API y Caddy. Configurar
`WEB_BASE_URL` con el origen HTTPS accesible a los proveedores de correo.
No registrar consultas ni URLs completas en proxies, APM ni trazas. Una rotación
requiere sincronizar API y worker e invalida las bajas antiguas.

Caddy y el proxy de desarrollo de Vite sirven `/email/unsubscribe` desde la API.
GET muestra la confirmación sin modificar preferencias.
POST acepta `List-Unsubscribe=One-Click` como formulario de hasta 4096 bytes,
con 20 solicitudes por IP cada 15 minutos entre ambos métodos. Por proceso y
ventana hay dos cupos independientes de 1000 solicitudes, uno para GET y HEAD
y otro para POST. No hay redirecciones.
Verificar la entrega y la cobertura DKIM de las dos cabeceras en un buzón de
prueba antes de habilitar envíos opcionales reales. Mantener desactivado el
seguimiento de aperturas y clics. Marketing pendiente de revisión legal (ADR-060).

Para revertir 00063 en desarrollo, detener las escrituras, drenar el outbox y
detener el worker. El Down bloquea la pérdida de preferencias distintas de las
iniciales y de cualquier historial de consentimiento. Con datos, conservar el
esquema y corregir hacia adelante. Mantener disponible la baja de los mensajes
ya enviados durante cualquier reversión de la aplicación.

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

**Estado (2026-12-24):** landing, staging y producción están publicados en un VPS con
Coolify 4 y Traefik 3, detrás del proxy de Cloudflare. Se validaron en el servidor las
redes, la cadena de confianza de IP, los certificados y la migración previa al arranque.
Siguen pendientes `testssl.sh`, una renovación real de certificados con el proxy activo
y el ensayo de reversión.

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
- **2FA en desarrollo local.** En `http://localhost`, Chromium y Firefox aceptan la cookie `__Host-amuniva_challenge`. [Safari puede descartarla por el atributo Secure](https://bugs.webkit.org/show_bug.cgi?id=232088). Para probar en Safari usa HTTPS local y conserva `Secure`. Esta limitación de HTTP local no afecta al despliegue con TLS.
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
  `/srv/assets` y el HTML de ejecución desde `/tmp/spa`. Vite usa `build.assetsInlineLimit: 0` para no incrustar fuentes `data:`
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
  hornean en la imagen del proxy y `compose.coolify.yaml` fija
  `/etc/caddy/Caddyfile.prod` como configuración. Requiere `PROXY_TRUSTED_PROXY_CIDRS` con la CIDR de la red del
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
  La API envía sus envelopes por el alias privado `sentry-proxy:8090` en esa misma red.
  En local el tráfico de Caddy a la API sigue por `api-internal` y la confianza es solo la /32
  `.10`. Si producción y staging comparten VPS, cada uno necesita su propia
  subred.

### Monitoreo de errores y disponibilidad (AMUNI-158)

Seguir el [runbook de Owlee en Coolify](07-owlee.md) para las variables de API, worker y web, las sondas, el monitor externo y las copias. Sin DSN la CSP mantiene solo el origen propio en `connect-src`.

### DNS en Cloudflare (ADR-075)

Registrador: Namecheap. Zona DNS y proxy: Cloudflare, plan Free. La sección
[DNS en Namecheap](#dns-en-namecheap) queda como referencia de los hosts y de la
vuelta atrás. Los registros nuevos se crean en Cloudflare.

1. Añadir la zona y comparar los registros importados con los anteriores. La importación automática puede omitir subdominios: revisar los MX, SPF, DKIM y DMARC de Zoho y los tres registros de Resend (`resend._domainkey.mail`, y MX y TXT de `send.mail`).
2. Empezar con todos los registros en **DNS only**. Elegir **SSL/TLS → Full (strict)**. Cambiar los servidores de nombres en Namecheap y comprobar web y correo.
3. Emitir los certificados de Traefik y validar cada host sin proxy.
4. Activar **Proxied** solo cuando estén publicados el aviso de privacidad vigente y la cadena de confianza de abajo. Empezar por staging. Los registros de correo permanecen en **DNS only**.
5. Dejar desactivado lo que inserta scripts o cookies: Rocket Loader, Email Address Obfuscation, Web Analytics automático y Bot Fight Mode. La CSP los bloquearía y contradicen el aviso de cookies. Email Address Obfuscation venía activa en la zona: reescribió los enlaces `mailto:` de la landing y, con su script bloqueado por la CSP, dejaron de funcionar. No crear reglas de caché para `/api/*` ni `/console/api/*`.

**Cadena de confianza.** Con el proxy activo el recorrido es cliente → Cloudflare →
Traefik → Caddy → API. Cada salto debe confiar en el anterior:

| Salto | Configuración |
|---|---|
| Traefik | `forwardedHeaders.trustedIPs` del entrypoint HTTPS con los rangos IPv4 de Cloudflare. Nunca `insecure` |
| Caddy | `PROXY_TRUSTED_PROXY_CIDRS` = red del recurso + rangos IPv4 de Cloudflare, separados por espacios |
| API | `API_TRUSTED_PROXY_CIDRS` = `proxy_api` + red del recurso + rangos IPv4 de Cloudflare, separados por comas |

El origen publica solo IPv4. No añadir los rangos IPv6: la API rechaza prefijos más
amplios que `/32` y Cloudflare publica un `/29`. Obtener los rangos de
<https://www.cloudflare.com/ips-v4> y revisarlos periódicamente. Si falta un rango, los
visitantes comparten cuota por IP y pueden quedar bloqueados. Verificar en staging, desde
dos conexiones distintas, que cada una conserva su propia cuota y que un
`X-Forwarded-For` falsificado no la cambia, tanto por Cloudflare como directo al origen.

**Estado (2026-12-24).** Activo en la landing, `www`, la app, la consola y los dos hosts de
staging. Comprobado desde fuera: la cuota por IP se aplica a la dirección real, un
`X-Forwarded-For` falsificado no la evita, y las respuestas no llevan código añadido.
Comprobar esto último después de cambiar opciones de la zona. Ambos comandos deben mostrar
`0` y un número mayor que `0`, respectivamente:

```bash
curl -s https://amuniva.com/ | grep -cE 'cdn-cgi|__cf_email__'
curl -s https://amuniva.com/ | grep -c 'mailto:'
```

**Orden para activar o cambiar rangos.** Primero Traefik, después las variables de Caddy y
API con **Redeploy**, y al final la nube naranja. Al revés, todos los visitantes
comparten las cuotas de las direcciones de Cloudflare.

#### Cambiar la configuración de Traefik

Un error en la configuración estática impide que el proxy arranque y deja sin servicio
**todos** los sitios del servidor. Ocurrió el 2026-12-24 durante unos 15 minutos: el editor partió la
línea de `trustedIPs` y quedó un espacio dentro de un rango.

1. Guardar una copia de `/data/coolify/proxy/docker-compose.yml` fuera de ese directorio.
2. Cambiar la línea con un script que valide cada CIDR. No pegar listas largas en el editor web de Coolify.
3. Reiniciar el proxy **desde Coolify**, que también lo reconecta a la red de cada recurso.
4. Comprobar enseguida `docker logs --tail 20 coolify-proxy` y una respuesta 200 de cada sitio.

**Si el proxy no arranca:** restaurar la copia y levantarlo con
`docker compose -f /data/coolify/proxy/docker-compose.yml up -d`. Levantado a mano, Traefik
no vuelve a unirse a las redes de los recursos y los sitios responden `504`. Reconectarlo
como root, con el mismo procedimiento que usa Coolify:

```bash
docker ps -aq --filter label=coolify.managed=true |
  xargs docker inspect --format '{{range $k, $_ := .NetworkSettings.Networks}}{{println $k}}{{end}}' |
  sort -u |
  while read -r net; do
    case "$net" in ''|bridge|host|none|default) continue ;; esac
    docker network connect --gw-priority -1 "$net" coolify-proxy 2>/dev/null || true
  done
```

### DNS en Namecheap

La zona de `amuniva.com` está delegada en `dns1.registrar-servers.com` y
`dns2.registrar-servers.com`. Conservar esos servidores. Preparar únicamente los
hosts del recurso que se vaya a publicar.

1. En Namecheap abrir **Domain List → Manage** junto a `amuniva.com` y entrar en **Advanced DNS → Host Records**. Anotar tipo, host, valor y TTL anteriores para poder revertir.
2. Editar el registro existente o elegir **Add New Record → A Record**. En **Host** escribir solo la etiqueta de la tabla. En **Value** introducir la IPv4 pública del VPS de Coolify, sin protocolo, puerto ni ruta. Dejar **TTL** en **Automatic** y guardar con la marca verde. [Guía de registros A de Namecheap](https://www.namecheap.com/support/knowledgebase/article.aspx/319/2237/how-can-i-set-up-an-a-address-record-for-my-domain/).
3. Revisar si hay registros de aparcamiento, redirecciones, CNAME u otras direcciones A o AAAA que envíen ese mismo host a otro destino. Resolver solo los conflictos del host elegido. Conservar los registros de correo, verificación y monitoreo.
4. Consultar los registros A y AAAA de cada nombre completo. Comprobar que la IPv4 sea la prevista y que cualquier IPv6 publicada llegue al mismo servicio. Esperar la propagación antes de solicitar el certificado. Traefik recibe el tráfico en 80 y 443 y gestiona TLS mediante HTTP-01.

| Recurso | Host en Namecheap | Nombre completo |
|---|---|---|
| Landing | `@` | `amuniva.com` |
| Web y API | `app` | `app.amuniva.com` |
| Consola | `console` | `console.amuniva.com` |
| Staging (ADR-033) | `staging` | `staging.amuniva.com` |
| Consola de staging | `console-staging` | `console-staging.amuniva.com` |

### Publicar solo la landing en Coolify (ADR-072)

| Host | Destino |
|---|---|
| `amuniva.com` | Recurso estático independiente, `landing:8080` |
| `app.amuniva.com` | Web, API y sondas, `proxy:8080` |
| `console.amuniva.com` | Consola y API administrativa, `proxy:8081` |
| `staging.amuniva.com` | Staging de la app según ADR-033 |
| `console-staging.amuniva.com` | Consola de staging, `proxy:8081` del entorno de pruebas |

`mail.amuniva.com` sigue reservado para envío y `monitor.amuniva.com` para Owlee.
La landing se puede publicar antes de la app. No ejecutar la migración ni crear
los recursos de la app para este paso.

El archivo independiente `compose.landing.yaml` fija `name: amuniva-landing` para
evitar que una ejecución manual desde la raíz tome el nombre del proyecto de la
app. El [flujo de Compose desde Git](https://coolify.io/docs/applications/builds/docker-compose)
usa [el nombre del recurso mediante `--project-name`](https://github.com/coollabsio/coolify/blob/main/app/Jobs/ApplicationDeploymentJob.php#L1337-L1345).
El [orden de precedencia de Docker](https://docs.docker.com/compose/how-tos/project-name/)
da prioridad a ese argumento sobre `COMPOSE_PROJECT_NAME` y sobre `name`. Conservar
el nombre que asigna Coolify al recurso. El perfil local de `compose.yaml` solo
importa el servicio y mantiene el nombre del stack local.

1. Revisar las capturas, las tarifas y los documentos públicos de la revisión que se va a publicar. Conservar el SHA anterior y anotar el destino y TTL actuales del DNS. Para probar el perfil opcional en local, desde la raíz:

   ```bash
   docker compose --profile landing config --quiet
   docker compose --profile landing up -d --build --wait landing
   pnpm test:landing
   docker compose --profile landing stop landing
   ```

   Abrir `http://127.0.0.1:8450/`. Exportar `LANDING_HOST_PORT` antes de Compose y Playwright para cambiar el puerto. El perfil usa una red propia, sin API, y omite HSTS en HTTP local.
2. Seguir los [pasos de Namecheap](#dns-en-namecheap) solo para `@`. No publicar el puerto 8080. Si se incorpora `www`, usar **CNAME Record** con Host `www` y destino `amuniva.com`. Configurar en Traefik el certificado de `www.amuniva.com` y la redirección permanente al dominio raíz conservando ruta y consulta. El CNAME por sí solo no redirige.
3. Crear una aplicación **nueva** en Coolify desde el repositorio Git y la revisión aprobada. Seleccionar Docker Compose, Base Directory `/`, Docker Compose Location `/compose.landing.yaml`. Desactivar despliegues automáticos, **Connect to predefined network** y **Preserve repository during deployment**. No asignar secretos, archivos ni variables de la app. Verificar que el único servicio sea `landing` en su red de recurso independiente. El [Dockerfile](../apps/landing/Dockerfile) usa la raíz como contexto.
4. En Domains de `landing` indicar `https://amuniva.com:8080`. El puerto es interno. Traefik termina TLS y redirige HTTP a HTTPS. Caddy sirve archivos por HTTP, con HSTS de un año sin `includeSubDomains`. Ejecutar **Deploy**, comprobar el SHA, el estado healthy y el certificado del dominio raíz. No activar autenticación ni `noindex` en este recurso público.
5. Desde fuera del VPS, comprobar el registro, la redirección, seis respuestas 200 y dos respuestas 404. Revisar CSP con `default-src 'none'`, HSTS, compresión, ausencia de `Set-Cookie` y caché con revalidación para HTML. Abrir las páginas sin JavaScript, cambiar idioma y comprobar el correo. Verificar que la red no contenga servicios de la app.

   ```bash
   dig +short A amuniva.com
   dig +short AAAA amuniva.com
   curl -sSI http://amuniva.com/
   curl -sS --compressed -D - -o /dev/null https://amuniva.com/
   for route in / /en/ /terms /privacy /en/terms /en/privacy /missing /api/v1/ping; do
     curl -sS -o /dev/null -w '%{http_code} %{url_effective}\n' "https://amuniva.com$route"
   done
   testssl.sh --full https://amuniva.com
   ```

6. Para volver atrás, redesplegar el último SHA verificado del recurso y repetir las sondas. Si fue la primera publicación, restaurar en Namecheap los registros anteriores del host afectado o retirar el nuevo si antes no existía, esperar su TTL y retirar el dominio y el recurso. Mantener HTTPS si existe un destino anterior por la persistencia de HSTS. Conservar siempre la versión legal vigente según ADR-069. Si difiere, publicar una corrección hacia delante. El resto de servicios y la base quedan intactos.

Durante la beta privada, `PrimaryLink` abre un correo a la dirección de contacto para
pedir una invitación. La landing no recoge datos ni usa formularios.
Cuando la app esté pública, cambiar solo el enlace de `PrimaryLink` en
[page.tsx](../apps/landing/src/page.tsx) y su etiqueta localizada. Actualizar entonces las
pruebas que hoy excluyen ese destino. Para una nueva versión legal reconstruir y
publicar también la landing con los mismos catálogos de la web y verificar la fecha en las cuatro rutas.

### Compatibilidad del idioma de cuenta

Publicar la API que devuelve `preferredLocale` en `GET /api/v1/auth/session` antes de la web que lo consume. El cambio no requiere migración ni una nueva versión legal. Comprobar la renovación con una cuenta de prueba cuyo idioma difiera del navegador. No hay traducción masiva al desplegar. Si una cuenta ya tenía las categorías en el otro idioma, cambiar a ese idioma y volver al deseado permite actualizar las coincidencias del catálogo. Revertir el binario conserva los nombres guardados.

### Runbook: desplegar la app con Coolify

Ejecutado en staging y en producción el 2026-12-24. Lo que se aprendió en el servidor
está en [Comportamiento comprobado de Coolify](#comportamiento-comprobado-de-coolify).
Fuentes oficiales de Coolify consultadas en ADR-033: Docker Compose, Networking in Coolify,
Destinations, Services networking, Traefik overview, Caddy overview, Domains,
Environment Variables y Applications see the Docker gateway IP.

1. **DNS en Cloudflare.** Seguir el [procedimiento de la zona](#dns-en-cloudflare-adr-075)
   para `app` y, cuando se publique la consola, para `console`. Mantener intacto
   el registro `@` de la landing. Comprobar cada nombre antes de asignarlo en Coolify.

   ```bash
   for host in app.amuniva.com console.amuniva.com; do
     dig +short A "$host"
     dig +short AAAA "$host"
   done
   ```

2. **Crear el recurso en Coolify.** Desde Git, elegir **Compose**, Base
   Directory raíz y Docker Compose Location `compose.coolify.yaml`. Mantener
   desactivados **Connect to predefined network** y **Preserve repository during
   deployment**. Dejar el primer despliegue manual hasta terminar la
   configuración. Proveer las variables de la matriz y preparar los siete
   archivos en el host de despliegue. Los scripts de PostgreSQL vienen en la
   imagen y crean roles, grants y schema solo al inicializar un volumen vacío.
   Con un volumen existente, comprobar los roles y sus credenciales antes de
   migrar. [Docker Compose en Coolify](https://coolify.io/docs/applications/builds/docker-compose)
3. **Revisar Show Deployable Compose.** Confirmar que se preservan los secretos
   `file:` y permisos, las dependencias, el volumen de PostgreSQL y las redes.
   Confirmar que ningún servicio de Amuniva tiene `ports:`; Traefik publica
   80/443 y apunta a 8080 para la web y a 8081 para la consola. Validar la configuración con
   `task coolify:validate` en el checkout de pruebas. Ese comando valida el
   modelo de Compose sin abrir puertos, leer secretos ni iniciar contenedores.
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
   Compose rechaza el arranque si falta alguno de los CIDR requeridos. Si
   aún no existe la red del recurso, identificar su nombre exacto en la
   configuración generada. En staging, validar la opción de crear previamente
   esa red Docker como `--attachable` con una subred libre y verificar que
   Coolify la reutiliza y conecta Traefik antes de publicar el dominio.
   Coolify no documenta una CIDR fija para sus redes gestionadas. Validar en
   Coolify real la red del recurso, el IPAM de `proxy_api` y el enlace
   Traefik → Caddy.
5. **Dominio y TLS en Coolify.** En **Domains**, añadir `https://app.amuniva.com:8080`
   y `https://console.amuniva.com:8081` al servicio `proxy`. Los sufijos indican los puertos
   internos del contenedor. Los visitantes usan 443. Coolify/Traefik gestionan el certificado
   ACME/Let's Encrypt y la redirección HTTP→HTTPS; Caddy no hace ACME. Comprobar
   que el dominio apunta al VPS y que 80/443 están abiertos en el firewall del
   proveedor. Lanzar el primer **Deploy** y revisar la salida de `migrate`
   antes de habilitar despliegues automáticos. HSTS sale de Caddy y Traefik lo
   reenvía al cliente.
6. **Verificación post-despliegue y evidencia.** Desde una máquina externa:
   ```bash
   curl -sSI https://app.amuniva.com/
   curl -sS -o /dev/null -w '%{http_code}\n' https://app.amuniva.com/api/v1/ping # 204
   curl -sS https://app.amuniva.com/app/accounts | head
   testssl.sh --full https://app.amuniva.com > /tmp/testssl-amuniva.txt 2>&1
   ```
   Confirmar `migrate` en `exited (0)` y API, worker, proxy y PostgreSQL
   saludables. Revisar redirección HTTP→HTTPS, HSTS, CSP, `nosniff`, Referrer-Policy,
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
   **Pendiente:** falta ejecutar `testssl.sh` contra producción.
7. **Staging (aprobado por el usuario el 2026-12-18).** Crear otro proyecto o
   entorno en Coolify para `staging.amuniva.com` con su propio recurso Compose,
   base PostgreSQL, volúmenes, directorio de secretos, correo y dominio. Usar
   el mismo `compose.coolify.yaml` con valores propios; nunca compartir base,
   secretos ni volumen con producción. Usar datos sintéticos, activar
   **Noindex** en el dominio de Coolify (`X-Robots-Tag: noindex, nofollow`) y
   restringir el acceso con Basic Auth o allowlist (Coolify/Traefik o proxy).
   **Consola de staging.** Crear en Cloudflare los registros A `staging` y `console-staging` hacia la IPv4
   del VPS de pruebas. Asignar en Coolify `https://staging.amuniva.com:8080` y
   `https://console-staging.amuniva.com:8081` al proxy de staging. Configurar
   `CONSOLE_ORIGIN=https://console-staging.amuniva.com`, verificar el certificado
   de cada host y aplicar las restricciones y el bloqueo de indexación a ambos.
   Si comparte VPS con producción, usar otra `PROXY_API_SUBNET` y otros CIDR de
   confianza (red del recurso de staging) para no chocar ni mezclar redes.
   Desplegado el 2026-12-24 en el mismo VPS que producción, con redes, base,
   secretos y contraseña de acceso propios.

#### Comportamiento comprobado de Coolify

Validado con Coolify 4.7 y Traefik 3.8 el 2026-12-24. Revisarlo al actualizar Coolify.

- **Red del recurso.** Se llama como el UUID del recurso (el código que sigue a
  `/application/` en la URL). Crearla antes del primer despliegue con una subred libre
  fija su CIDR, y Coolify la reutiliza:
  `docker network create --attachable --subnet <cidr> <uuid>`. Usar subredes distintas en
  staging y producción, también para `PROXY_API_SUBNET`.
- **Dominios.** Coolify puede añadir variantes `www.` al guardar. Borrarlas y dejar
  primero la web (`:8080`) y después la consola (`:8081`).
- **Nombres en Traefik.** Los servicios se llaman `https-0-<uuid>-proxy-4313@docker` (web)
  y `https-1-<uuid>-proxy-4313@docker` (consola). El sufijo no cambió entre despliegues.
- **Contraseña de acceso.** Se define en un archivo por entorno dentro de
  `/data/coolify/proxy/dynamic/`, con `basicAuth`, `removeHeader: true` y un router de
  prioridad alta por host. **Falla abierto:** si el router apunta a un servicio que no
  existe, se usa el router de Coolify y el sitio queda sin contraseña. Comprobar siempre
  desde fuera que responde `401`. Staging la lleva en ambos hosts y producción solo en
  la consola. Repetir la comprobación si se recrea el recurso, porque cambia el UUID.
- **Migración.** `migrate` se ejecuta en cada despliegue antes de API y worker y, al
  terminar con código 0, no altera el estado del recurso.
- **Despliegue.** Manual. Cambiar `AMUNIVA_IMAGE_TAG` y pulsar **Redeploy**, primero en
  staging. La landing es otro recurso y se compila en el servidor: requiere su propio
  **Redeploy** cuando cambian sus textos o los documentos legales.

**Riesgos abiertos:** `testssl.sh`, la renovación real de certificados con Cloudflare
activo (antes de marzo de 2027) y el ensayo de reversión en staging quedan pendientes.
El origen acepta conexiones directas en 80 y 443 (ADR-075).

#### Variables y archivos de secretos

Configurar las variables en **Environment Variables**. Guardar las credenciales
en los archivos de la segunda tabla. Compose las monta bajo `/run/secrets/*`
solo en los servicios indicados. Verificar que `AMUNIVA_SECRETS_DIR` y los demás valores requeridos estén
disponibles cuando Coolify interpola Compose durante el build y el despliegue.
Los valores fijos internos de Compose,
incluidas las URLs de conexión sin contraseña y las rutas `*_FILE`, no
requieren configuración.

| Variable | Requerida | Secreta | Por defecto | Cómo elegirla | Servicio |
|---|---|---|---|---|---|
| `AMUNIVA_IMAGE_TAG` | Sí | No | — | SHA completo del commit publicado por el workflow «Imágenes» (ADR-076). El mismo valor probado en staging pasa a producción | todos |
| `POSTGRES_SHARED_BUFFERS`, `POSTGRES_EFFECTIVE_CACHE_SIZE`, `POSTGRES_MAINTENANCE_WORK_MEM` | No | No | `256MB`, `768MB`, `64MB` | Memoria de PostgreSQL para un VPS de 4 GB. Subir con métricas y dentro de su `mem_limit` | postgres |
| `AMUNIVA_SECRETS_DIR` | Sí | No | — | Ruta absoluta fuera del checkout, p. ej. `/data/amuniva/secrets` | Compose |
| `PROXY_TRUSTED_PROXY_CIDRS` | Sí | No | — | CIDR de la red del recurso, separadas por espacios | proxy |
| `API_TRUSTED_PROXY_CIDRS` | Sí | No | — | CIDR de `proxy_api` y del recurso, separadas por comas | api |
| `CONSOLE_ORIGIN` | Sí | No | — | `https://console.amuniva.com` en producción y `https://console-staging.amuniva.com` en staging, sin ruta ni puerto interno | api |
| `API_ALLOWED_ORIGIN`, `WEB_BASE_URL` | Sí | No | — | `https://app.amuniva.com` en producción, `https://staging.amuniva.com` en staging, sin puerto interno | api, worker respectivamente |
| `EMAIL_SUPPORT` | No | No | `support@amuniva.com` | Buzón real atendido | api, worker |
| `EMAIL_PRIVACY_URL`, `EMAIL_TERMS_URL`, `EMAIL_POSTAL_ADDRESS` | No | No | — | Pie legal opcional | worker |
| `EMAIL_FROM` | Sí | No | — | Remitente del dominio verificado en Resend | worker |
| `EMAIL_DRIVER` | No | No | `resend` | Usar Resend en producción | worker |
| `PROXY_API_SUBNET` | No | No | `172.30.111.0/24` | Subred libre, exclusiva por entorno | api, proxy |
| `POSTGRES_ADMIN_USER` | No | No | `postgres` | Nombre elegido al crear el volumen | postgres |
| `API_REGISTER_MIN_DURATION` | No | No | `250ms` | Duración mínima de registro | api |
| `API_REGISTER_GLOBAL_LIMIT`, `API_PASSWORD_RESET_GLOBAL_LIMIT`, `API_EMAIL_VERIFICATION_GLOBAL_LIMIT` | No | No | `100` cada una | Cuotas globales por instancia | api |
| `API_MAX_BODY_BYTES` | No | No | `1048576` | Límite común en bytes | api, proxy |
| `APP_ENV`, `SMTP_ADDR` | No | No | `production`, vacío | SMTP corresponde al sandbox de desarrollo | worker |
| `WORKER_UID`, `WORKER_GID` | No | No | `65532` ambos | UID/GID no privilegiados | worker |
| `WORKER_STOP_GRACE_PERIOD`, `WORKER_SHUTDOWN_TIMEOUT` | No | No | `40s`, `30s` | La gracia de Compose debe superar el timeout interno | worker |
| `WORKER_POLL_INTERVAL`, `WORKER_BATCH_SIZE`, `WORKER_CONCURRENCY` | No | No | `1s`, `10`, `4` | Polling, lote y concurrencia del outbox | worker |
| `WORKER_HANDLER_TIMEOUT`, `WORKER_LAG_LOG_INTERVAL`, `WORKER_SESSION_PURGE_INTERVAL` | No | No | `2m`, `60s`, `1h` | Temporizadores operativos del worker | worker |
| `WORKER_HEARTBEAT_FILE` | No | No | `/tmp/worker-heartbeat` | Ruta absoluta escribible en tmpfs | worker |
| `LEDGER_VERIFY_INTERVAL` | No | No | `24h` | Intervalo de auditoría; `0` desactiva | worker |
| `OBLIGATION_MATERIALIZE_INTERVAL`, `OBLIGATION_MATERIALIZE_BATCH_SIZE` | No | No | `1h`, `50` | Intervalo del barrido (`0` desactiva) y lote (1–100) | worker |

| Archivo dentro de `AMUNIVA_SECRETS_DIR` | Requerido | Secreto | Por defecto | Cómo generarlo | Servicio |
|---|---|---|---|---|---|
| `postgres_admin_password` | Sí | Sí | — | `openssl rand -hex 32` | postgres |
| `app_migrator_password` | Sí | Sí | — | `openssl rand -hex 32` | postgres, migrate |
| `app_runtime_password` | Sí | Sí | — | `openssl rand -hex 32` | postgres, api |
| `app_readonly_password` | Sí | Sí | — | `openssl rand -hex 32` | postgres |
| `app_worker_password` | Sí | Sí | — | `openssl rand -hex 32` | postgres, worker |
| `totp_key` | Sí | Sí | — | `openssl rand -hex 32` | api |
| `email_unsubscribe_key` | Sí | Sí | — | `openssl rand -hex 32` | api, worker |
| `email_token_key` | Sí | Sí | — | `openssl rand -hex 32` | worker |
| `resend_api_key` | Sí | Sí | — | Token Resend con permiso de envío para ese dominio | worker |
| `wompi_client_id` | Solo al activar | Sí | `/dev/null` | Identificador del aplicativo al activar ventas | api, worker |
| `wompi_secret` | Solo al activar | Sí | `/dev/null` | API Secret del mismo aplicativo al activar ventas | api, worker |

**Directorio persistente del VPS.** En una shell Bash administrativa, con
trazas desactivadas, preparar los archivos antes del primer despliegue. El daemon
Docker debe poder atravesar el directorio `root:root 0700`. Como en local,
los archivos son `0444` para que los UID no root puedan leer los archivos que
se les montan. El directorio completo queda accesible solo al administrador
del host y se monta cada archivo por separado. Docker Compose conserva el
propietario y modo del host en los secretos `file:`. Caddy (UID 1000) no
recibe secretos. [Secretos en Docker Compose](https://docs.docker.com/reference/compose-file/services/#secrets)

```bash
set +x
set -euo pipefail
umask 077
secret_dir=/data/amuniva/secrets
install -d -o root -g root -m 0700 "$secret_dir"
for name in postgres_admin_password app_migrator_password app_runtime_password \
            app_readonly_password app_worker_password totp_key email_unsubscribe_key email_token_key; do
  if [[ ! -e "$secret_dir/$name" ]]; then
    openssl rand -hex 32 | install -o root -g root -m 0444 /dev/stdin "$secret_dir/$name"
  fi
done
if [[ ! -e "$secret_dir/resend_api_key" ]]; then
  read -rs -p 'Token de envío de Resend: ' resend_key
  printf '\n'
  printf '%s' "${resend_key:?se requiere un token}" |
    install -o root -g root -m 0444 /dev/stdin "$secret_dir/resend_api_key"
  unset resend_key
fi
for name in postgres_admin_password app_migrator_password app_runtime_password \
            app_readonly_password app_worker_password totp_key email_unsubscribe_key email_token_key resend_api_key; do
  [[ -f "$secret_dir/$name" && ! -L "$secret_dir/$name" && -s "$secret_dir/$name" ]]
done
```

**Alternativa con Persistent Storage de Coolify.** Validar en Coolify real si
la versión instalada permite aprovisionar allí los nueve archivos base y, al activar cobros, dos adicionales con una ruta
persistente absoluta del host compatible con `AMUNIVA_SECRETS_DIR` y preservar
los modos anteriores. Revisar los mounts generados por servicio y la
visibilidad de los valores en la UI. Mantener la provisión por directorio
del VPS si esta integración requiere exponer el contenido en el Compose
generado o el entorno del contenedor.
[Persistent Storage](https://coolify.io/docs/applications/configuration/persistent-storage)

**Rotación.** Preparar la credencial nueva con acceso administrativo al
directorio de secretos y guardarla en el gestor de secretos del operador.
Este ejemplo prepara la contraseña nueva de `app_runtime` en el mismo
filesystem que el archivo activo. Ejecutarlo como root en Bash.

```bash
set +x
set -euo pipefail
umask 077
secret_dir=/data/amuniva/secrets
name=app_runtime_password
new=$(mktemp "$secret_dir/.$name.XXXXXXXX.new")
staged=$(mktemp "$secret_dir/.$name.XXXXXXXX")
trap 'rm -f -- "$new" "$staged"' EXIT
read -rs -p 'Contraseña nueva de app_runtime: ' password
printf '\n'
printf '%s' "${password:?se requiere una contraseña}" > "$new"
unset password
install -o root -g root -m 0444 -- "$new" "$staged"
rm -f -- "$new"
```

Para un rol PostgreSQL de un volumen existente, coordinar una ventana de
mantenimiento y detener al consumidor indicado en la matriz. En una sesión
administrativa de `psql`, ejecutar `SET log_statement = 'none'` y
`\password app_runtime`, que ejecuta `ALTER ROLE` con la credencial nueva
introducida en el prompt oculto. Mantener abierta esa sesión hasta comprobar
la reconexión. Solo tras confirmar el cambio en la base, volver a la shell
anterior y publicar el archivo con un renombre atómico.

```bash
mv -fT -- "$staged" "$secret_dir/$name"
```

Recrear el consumidor con Coolify para remontar el archivo y verificar su
salud. Un simple reinicio puede conservar el bind del inode anterior.
Recrear PostgreSQL en una ventana coordinada para refrescar sus montajes de
init. Si el consumidor no vuelve a conectar, mantenerlo detenido y corregir
en la sesión administrativa la discrepancia entre el archivo y el rol antes
de reanudar tráfico. Para Resend, validar el envío con el token nuevo antes
de revocar el anterior. Coordinar la rotación de `email_token_key` con la
expiración de enlaces y la cola de correo pendiente.
[Comando `\password` de psql](https://www.postgresql.org/docs/current/app-psql.html)

#### Actualización y reversión

- Ensayar el commit en staging. Conservar el volumen, registrar el commit
  activo y obtener un respaldo anterior a la actualización. Aplicar
  migraciones hacia delante con expand/contract: añadir cambios compatibles,
  desplegar lectores y escritores nuevos y hacer el backfill antes de retirar
  el contrato anterior en otro despliegue.
- Desplegar cambiando `AMUNIVA_IMAGE_TAG` al SHA que publicó el workflow «Imágenes» y usando ese mismo commit de `compose.coolify.yaml`. El servidor descarga las imágenes y no compila (ADR-076).
- Coolify debe recrear o ejecutar `migrate` para el commit objetivo. Compose
  espera PostgreSQL saludable y luego código `0` antes de iniciar la nueva API
  y el nuevo worker. `restart: "no"` excluye el job del estado agregado en el
  código de Coolify consultado. Validar en Coolify real la ejecución por
  despliegue, la exclusión del contenedor terminado y la conducta ante código
  distinto de cero. Revisar el log del job y la versión de Goose. Si falla,
  detener la promoción, revisar qué migraciones ya se confirmaron y corregir
  hacia delante. Comprobar si siguen activos los contenedores anteriores.
  [Docker Compose en Coolify](https://coolify.io/docs/applications/builds/docker-compose#health-checks)
- Volver al commit anterior solo si la versión anterior es compatible con el
  esquema y los datos actuales. Si es incompatible, aislar tráfico y
  escrituras, restaurar el respaldo previo en un volumen nuevo y verificar
  con el commit correspondiente antes del corte. Conciliar las escrituras
  posteriores al respaldo y conservar el volumen fallido para diagnóstico.
  Nunca ejecutar `goose down` en producción sin un plan de reversión probado.

- Para AMUNI-155 aplicar 00067 antes del código nuevo en una ventana de poco tráfico. El cambio del `CHECK` de acciones revalida toda la tabla `audit_events` bajo bloqueo `ACCESS EXCLUSIVE`. Los cinco segundos de `lock_timeout` limitan la espera para adquirir el bloqueo. La validación puede mantenerlo durante más tiempo y bloquear lecturas y escrituras hasta el fin de la transacción. El Down rechaza presupuestos, categorías o auditoría de hogar existentes. Revertir el código conservando el esquema y corregir hacia delante (ADR-064).

#### Respaldos y ensayo de restauración

Decisión en ADR-077. El programa es `infrastructure/backup/amuniva-backup.sh`. Se
instala en el host y un temporizador de systemd lo ejecuta cada día a las 08:00 UTC
(02:00 en El Salvador).

**Qué hace.** Localiza el contenedor `postgres` del recurso de producción, ejecuta
`pg_dump` dentro de él con una sesión de solo lectura, cifra el flujo con `age` y sube
el resultado a R2. El volcado nunca se escribe sin cifrar. Comprueba el tamaño remoto
antes de darlo por bueno. Los domingos guarda además una copia semanal.

| Prefijo del bucket `amuniva-backup` | Contenido | Caducidad (regla de ciclo de vida) |
|---|---|---|
| `daily/` | Copia diaria | 14 días |
| `weekly/` | Copia del domingo | 56 días |
| `keys/` | `totp_key`, `email_token_key` y `email_unsubscribe_key`, cifradas | No caduca |

**Preparación del bucket.** Privado, sin dominio ni acceso público. Crear las dos
reglas de caducidad y una regla de bloqueo (**Bucket lock**) de siete días sobre todo
el bucket, para que una credencial robada en el VPS no pueda borrar ni sobrescribir las
copias recientes. Usar un token «Object Read & Write» limitado a este bucket.

**Instalación.** Generar la identidad con `age-keygen -pq=false` en un equipo de
confianza, nunca en el VPS. Las versiones recientes (visto en age 1.4) crean por
defecto una clave poscuántica (`age1pq1…`) que el age 1.1.1 de Ubuntu 24.04 no admite.
Guardar la clave privada en el gestor de claves y otra copia fuera de línea: sin ella
las copias no se pueden abrir. Descargar el script de un commit revisado y
ejecutar `sudo bash amuniva-backup.sh install`. Pregunta el UUID del recurso, la clave
pública y los datos de R2, sin mostrar las credenciales. Las guarda en
`/etc/amuniva/backup.env` (`root`, `0600`). Hace un respaldo real y solo entonces activa
el temporizador. Tras rotar una de las tres claves ejecutar `sudo amuniva-backup keys`.

```bash
sudo amuniva-backup run                          # respaldo inmediato, antes de actualizar
systemctl list-timers amuniva-backup.timer       # próxima ejecución
journalctl -u amuniva-backup.service -n 20       # último resultado
```

`HEARTBEAT_URL` es opcional en `backup.env`. Se visita al terminar bien, para que un
monitor externo avise si falta un respaldo. Configurado en producción el 2026-12-24 con
una hora de margen. La URL permite falsear el aviso: tratarla como credencial. Falta
comprobar la primera ejecución automática y que la alerta llegue cuando no hay aviso.

**Disponibilidad.** Un monitor externo consulta cada cinco minutos
`https://app.amuniva.com/readyz` y `https://amuniva.com/`, y avisa por correo. Los avisos
de caída y de recuperación se comprobaron en el incidente del 2026-12-24.

**Ensayo de restauración.** En un equipo con Docker y `age`, descargar una copia y
ejecutar:

```bash
infrastructure/backup/restore-check.sh production-….dump.age identidad.txt
```

Crea un PostgreSQL desechable sin puertos ni salida a internet, con las imágenes del
commit que figura en el nombre de la copia. Restaura en una transacción, muestra la
versión del esquema y ejecuta `ledger-verify`. Al terminar borra el contenedor y sus
datos. Repetirlo cada mes, antes de una migración de riesgo y cuando cambie el proceso.
Registrar la duración y la antigüedad de la copia.

Primer ensayo con una copia real de producción descargada de R2 (2026-12-24): esquema
78, 74 tablas, ledger sin diferencias, 5 segundos.

**Recuperación real.** Provisionar secretos nuevos, recuperar las tres claves de `keys/`
en `AMUNIVA_SECRETS_DIR` y arrancar solo PostgreSQL con un volumen vacío. Ejecutar
`DROP SCHEMA amuniva` **solo en esa base vacía** y restaurar como administrador con
`pg_restore --exit-on-error --single-transaction`, conservando propietarios y permisos.
Conciliar las bajas posteriores a la copia antes de reabrir (ver «Caducidad de las copias»).

#### Operaciones puntuales

Desde el host de despliegue, usar la ubicación y el nombre del proyecto de
Coolify confirmados en **Show Deployable Compose**. Usar
`docker compose -p "$project" -f "$deployable_compose" run --rm --no-deps migrate ledger-verify`
para revisar el ledger, o el mismo comando con
`ledger-rebuild --space <uuid> --dry-run` para ensayar una corrección. Ejecutar
la corrección sin `--dry-run` solo para el espacio autorizado y tras verificar
el respaldo. Ambos comandos usan `app_migrator`, el rol que requiere el
binario de operaciones. No ejecutar `exec` sobre un job ya terminado.

En la Terminal de Coolify del contenedor `postgres`, usar
`psql -h 127.0.0.1 -U app_readonly -d amuniva -W` para consultas autorizadas.
Desde el host se puede anteponer `docker exec -it "$postgres_container"`.
Reservar el superusuario para administración, rotación y restauraciones.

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
- **Alcance de esta configuración:** `postgresql.conf` escucha con `listen_addresses = '*'`. ADR-046 acepta `sslmode=disable` para el stack de producción en el VPS dedicado, con PostgreSQL en la red interna y sin puertos publicados. El TLS interno queda pendiente en doc 10.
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

- Usar `compose.coolify.yaml` y el runbook anterior (ADR-046).
- Proxy HTTPS, certificados, red privada, política de firewall, límites de recursos, logs rotados, healthchecks, watchdog y alertas.
- Roles de DB: `app_runtime` para la API, `app_worker` para outbox y purgas, `app_migrator` separado y `backup_reader` según la estrategia de respaldo. Aprovisionar `app_worker` antes de aplicar `00004` en un volumen existente.
- Backups **externos** con política de retención, restauraciones ensayadas; WAL/PITR si se pretende RPO <=15min. Snapshot de volumen **no** es respaldo completo.
- Backups **cifrados antes de salir del VPS** (por ejemplo con `age` o el cifrado del propio gestor de WAL), con la clave guardada fuera del VPS. El destino externo solo recibe datos cifrados. Disco del VPS cifrado si el proveedor lo permite.
- Configuración de PostgreSQL que evita filtrar datos financieros a los logs: `log_parameter_max_length = 0` y `log_parameter_max_length_on_error = 0` (por defecto PG escribe los valores de los parámetros en logs de consultas lentas y errores), `log_statement = 'ddl'`, `log_min_duration_statement` solo con esos límites activos. `pg_stat_statements` sí puede usarse: guarda consultas normalizadas sin valores.
- Conexiones: `max_connections` bajo (≈50); `pgxpool` de la API y del worker dimensionados en función de los vCPU (empezar con 10 y 5) y medidos. Timeouts por rol definidos en doc 03.
- El VPS se amplió de 4 a 8 GB y se comparte con otros servicios. Siguen aplicando los límites de `compose.coolify.yaml` (ADR-076). Subirlos solo con métricas.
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

## ADR-067 — Restaurar durante la gracia y operar la purga

Aplicar 00071 con goose antes de desplegar el worker, la API y la SPA coordinadamente. Evitar réplicas antiguas que omitan los bloqueos de alta o no reconozcan el aviso. Verificar soporte y una entrega ES/EN antes de habilitar el autoservicio. Down solo en desarrollo vacío. Si ya hubo cierres, avanzar con una migración correctora. Ninguna operación manual modifica filas o desactiva triggers.

### Runbook de cancelación del borrado

1. Abrir expediente según doc 05. Avisar al correo registrado y validar titularidad con evidencia independiente y revisión humana. No admitir como prueba exclusiva el correo o la sesión anterior, ni pedir contraseñas, códigos o saldos. Si hay indicios de robo, escalar a seguridad antes de reactivar.
2. Verificar en el registro restringido el UUID de cuenta y la solicitud vigente, contrastar el folio con otro operador y documentar la autorización. Nunca buscar al titular en consultas financieras. Sin evidencia suficiente, mantener el cierre. La solicitud de soporte por sí sola no congela la fecha límite.
3. Desde Coolify ejecutar un job puntual de la imagen **migrate** de la misma versión, en la red privada, con su conexión y secreto montado habituales. El entrypoint es `/migrate`. Usar como argumentos `restore-account --user <UUID> --operator <ID_INTERNO> --reason OWNER_REQUEST-<FOLIO>`. Para una solicitud no autorizada ya investigada usar `UNAUTHORIZED_REQUEST-<FOLIO>`. Usar solo códigos opacos alfanuméricos, guion o guion bajo, sin texto libre ni PII. Restringir y auditar el acceso al job, que usa la identidad de migración. No montar ese secreto en API ni worker.
4. El comando serializa con la purga y exige CLOSED con vencimiento futuro. Devuelve error si ya se restauró, expiró o el usuario no es elegible. El éxito confirma en una transacción la auditoría de operador y motivo y el regreso a ACTIVE. Registrar salida y cierre del caso, avisar al titular por la dirección registrada y pedir un inicio de sesión nuevo. No reactivar automáticamente correos, invitaciones o membresías. El factor confirmado sigue vigente. Un aviso ya entregado al proveedor puede llegar tras la cancelación.

### Operación y copias

El worker procesa al arranque y cada WORKER_SESSION_PURGE_INTERVAL (una hora por defecto) hasta WORKER_BATCH_SIZE cuentas por ciclo (10 por defecto). Cada transacción elige la siguiente vencida y se puede interrumpir sin dejar libros parciales. La retención general se procesa en lotes de hasta 1 000 por tabla. Cada llamada a `purge_due_account()` o `purge_retention()` se ejecuta en una transacción con `SET LOCAL statement_timeout = '120s'`. El contexto de Go permite 130 segundos para que PostgreSQL pueda revertir y confirmar el aplazamiento. La conexión recupera su límite normal de cinco segundos al salir. El worker mantiene el latido cada diez segundos mientras espera. Los envíos pueden retrasarse mientras se procesa el lote.

Una purga fallida revierte el borrado de la cuenta y registra el siguiente intento a 1, 2, 4, 8, 16 y después 24 horas, sin límite de intentos. Cada intento consume un puesto del lote. La próxima ejecución selecciona solo cuentas elegibles. Un fallo de conexión o del propio registro de aplazamiento puede abortar la transacción y detener ese lote. El ciclo siguiente vuelve a evaluar las fechas.

### Alerta de purga

Configurar en el colector del worker una alerta por la primera aparición del nivel ERROR con `msg` igual a `account purge deferred`, `account purge failed` o `retention purge failed`. Agrupar durante una hora por entorno y mensaje, sin UUID, correos, texto de errores SQL ni payloads. Avisar a operaciones y privacidad. Escalar a guardia si se repite en el siguiente ciclo o si no se puede confirmar la recuperación en 24 horas.

Comprobar ejecución del worker, versión de esquema, contención y capacidad de la base. Revisar el atraso de notificaciones y las entregas agotadas antes de 30 días. Si persiste, reproducir con datos sintéticos y desplegar una corrección revisada. Nunca cambiar las fechas, desactivar triggers ni borrar filas manualmente. Verificar que la cola vuelve a avanzar y documentar la resolución en el expediente restringido.

Para medir el límite en PostgreSQL 19 de pruebas, desde backend con las conexiones de integración aisladas ejecutar `AMUNIVA_TEST_LARGE_PURGE=1 go test -race -tags integration -count=1 -v -run '^TestAccountDeletionLargeLedger$' ./cmd/api`. La prueba genera 80 000 movimientos por la función contable del dominio, compara la ejecución del rol con la del worker y comprueba que la conexión recupera el límite de cinco segundos. La variante normal genera 2 000.

### Caducidad de las copias

Las copias diarias caducan a los 14 días y las semanales a los 56 por reglas del bucket (ADR-077). Una copia hecha antes de actualizar sigue la caducidad diaria. No se ha medido la caducidad efectiva del bucket. Verificar poda, versiones y copias extraordinarias en cada ensayo. La supresión llega a las copias por expiración. Tras restaurar una copia aislada, conciliar las solicitudes y cancelaciones posteriores con el registro restringido, impedir accesos y envíos, reaplicar los cierres y las purgas vencidas y verificar el resultado antes de reabrir. Si no es posible reconstruir las bajas de forma fiable, no reabrir y escalar a seguridad.

## Despliegue y primer Owner de consola (ADR-070)

1. Aplicar goose hasta 00073 y desplegar API, worker y proxy de la misma versión antes de habilitar la consola. Evitar instancias antiguas que consulten códigos sin distinguir propósito. Conservar la clave TOTP externa y respaldarla de forma cifrada.
2. En local abrir `http://console.localhost:8449`. Compose publica el segundo listener Caddy en loopback y deriva el origen del puerto `CONSOLE_HOST_PORT`. Se probó en Chromium. Si el navegador rechaza Secure en HTTP local, usar HTTPS local sin relajar las cookies.
3. En [Cloudflare](#dns-en-cloudflare-adr-075) crear o comprobar el registro A con Host `console`. Sin proxy, `console.amuniva.com` debe resolver a la IPv4 pública del VPS. Con el proxy activo resuelve a Cloudflare. En Coolify asignar `https://console.amuniva.com:8081` al servicio `proxy` y comprobar el certificado de Traefik. Dirigir el dominio web a `proxy:8080` y exclusivamente el de consola a `proxy:8081`. Conservar el Host original. Configurar `CONSOLE_ORIGIN=https://console.amuniva.com` en la API sin ruta ni barra final. En staging se usa el registro A `console-staging` y `CONSOLE_ORIGIN=https://console-staging.amuniva.com` (ADR-033). El binario sin esta variable rechaza las rutas de consola. El Compose de producción la exige. Mantener privados API, PostgreSQL y el listener 8090 del túnel.
4. Verificar que el host administrativo entrega la CSP con `default-src 'none'`, solo sirve recursos propios y rechaza `/api/v1/ping`. Comprobar 401 sin sesión en `/console/api/v1/me` y que el host web no reenvía rutas administrativas. Revisar TLS y la cadena de proxies en staging antes de producción.
5. Con una cuenta existente, activa y de correo verificado, ejecutar desde el servidor el job de migración con un único correo por stdin. En una terminal del proyecto Compose seleccionado, usar el nombre explícito de ese entorno.

```bash
read -r -p 'Correo verificado: ' address
printf '%s\n' "$address" | docker compose -p "$COMPOSE_PROJECT_NAME" run --rm -T migrate bootstrap-console
unset address
```

El comando falla si ya hay asignaciones. El primer Owner debe enrolar de inmediato el autenticador de consola, custodiar los códigos fuera de línea y asignar otro Owner. Con contraseña y un código de respaldo se puede dar de alta un autenticador nuevo. Perder también el lote requiere intervención operativa con verificación de identidad. El bootstrap no sirve para recuperar acceso.

### Recuperación de emergencia del único Owner

Reservar este procedimiento para la pérdida del acceso del único Owner cuando no se puede recuperar con sus credenciales y códigos. Si queda otro Owner, usar la gestión ordinaria de roles. La transferencia retira el rol anterior y sustituye cualquier rol del sucesor por Owner. Conserva los factores y códigos de ambas cuentas y no modifica el acceso personal.

1. Abrir un incidente restringido. Dos responsables distintos deben comprobar y aprobar el cambio. Verificar por un canal interno previamente registrado la identidad del titular y del sucesor autorizado, su vinculación con la organización y la pérdida de acceso. Si se sospecha una toma de cuenta o no se puede acreditar la solicitud, detener el procedimiento y escalar a seguridad. No confiar únicamente en el correo de la petición ni solicitar contraseñas, TOTP o códigos de recuperación.
2. Verificar el entorno de destino. Cotejar los dos UUID de cuenta con el registro de personal autorizado y la asignación vigente. Comprobar que la cuenta sucesora es distinta, está activa, tiene el correo verificado y su titular controla su contraseña y su autenticador si ya estaba enrolado. Registrar en el incidente el folio, operador, aprobador, hora y UUID aprobados, sin secretos. Restringir el acceso al job de migraciones.
3. Desde una terminal de servidor de confianza, ejecutar el job puntual de la imagen **migrate** de la misma versión con la red privada y el secreto de `app_migrator`. Utilizar stdin sin trazas de shell, con dos UUID canónicos en minúsculas, uno por línea. Primero el Owner saliente y después el sucesor.

```bash
read -r -p 'UUID del único Owner: ' previous
read -r -p 'UUID de la cuenta sucesora: ' successor
printf '%s\n' "$previous" "$successor" | docker compose -p "$COMPOSE_PROJECT_NAME" run --rm -T migrate console-recover
unset previous successor
```

4. Ante un error o resultado incierto, comprobar el estado y el historial antes de repetir. El comando exige que el primer UUID siga siendo el único Owner. No cambiar tablas a mano. La transacción revoca las sesiones CONSOLE y los desafíos de ambas cuentas. No crea una sesión.
5. El sucesor inicia sesión con su contraseña y su TOTP de consola, enrolándolo primero si procede. Verificar en Auditoría los eventos `OWNER_GRANTED` del sucesor y `OWNER_REMOVED` del titular anterior, ambos con actor `CLI`, rol Owner y fecha de la intervención. Conciliarlos con el folio y notificar el cambio a ambos por los canales registrados. Asignar otro Owner de respaldo y cerrar el incidente.

**Reversión de 00073.** Solo en desarrollo o CI sin asignaciones, eventos, factores ni códigos de consola puede ejecutarse un down de goose. La migración rechaza descartar esos datos bajo bloqueo y restaura los triggers e índice anteriores. Los factores y códigos USER preexistentes mantienen su propósito por defecto. En un entorno compartido retirar el enrutamiento de consola, mantener el backend consciente de ambos propósitos y corregir hacia adelante con una nueva migración. Ensayar cualquier restauración de respaldo en una base aislada.

### Operar Usuarios en consola (AMU-087 y AMU-088)

Aplicar 00074 con goose antes de desplegar juntos API, consola y proxy. Comprobar la recarga de `/users` en el host administrativo. Localizar por correo exacto o UUID, comprobar el UUID objetivo y confirmar solo la acción autorizada. Si la respuesta es incierta, volver a consultar la ficha y pedir a Admin u Owner que compruebe Auditoría antes de repetir.

- Para suspender, usar una justificación breve sin datos personales. Un Owner debe perder primero su rol mediante el procedimiento ordinario con otro Owner. Tras una reactivación, cualquier nuevo acceso administrativo requiere asignación expresa.
- Ante `HOUSEHOLD_STATE_CONFLICT`, verificar si hace falta otro ADMIN activo o liberar un cupo. Si el hogar está archivado, escalar el caso sin modificar membresías ni tablas directamente. El cierre de sesiones USER sigue disponible independientemente del cambio de estado.
- Respetar `Retry-After`. La confirmación de reenvío acredita el encolado. Para investigar entregas, seguir la operación del worker sin copiar direcciones, enlaces ni payloads al incidente.

**Reversión de 00074.** En desarrollo y CI, el Down restaura primero el catálogo anterior de acciones. Si hay cualquier evento de soporte, la validación aborta la transacción y conserva motivos, índices y permisos. En un entorno compartido retirar la función del proxy y de la API, preservar el historial y corregir hacia adelante. Revertir la interfaz no reactiva cuentas ni restaura sesiones.

### Soporte y panel operativo (00075)

Aplicar 00075 con goose antes de actualizar worker, API y proxy con la consola. Verificar Inicio y la recarga de `/support` en el host administrativo. Revisar con un Viewer que el panel funcione y Soporte se deniegue. Comprobar con Support una creación, asignación, nota y cierre de prueba en un entorno aislado. Ante un resultado incierto comprobar listado, historial y auditoría antes de repetir.

Revisar semanalmente casos antiguos, resueltos y sin asignar. Reasignar los de personal que pierda acceso, también al cambiar a Viewer. Cerrar tras confirmar la resolución. El cierre es terminal. El ciclo de retención del worker llama a `purge_tickets()` y elimina hasta 100 casos cerrados hace más de 365 días con su historial por ejecución. Una interrupción del worker retrasa la eliminación. Tras una restauración, comprobar desvinculaciones de cuentas y ejecutar de nuevo la retención antes de habilitar consultas.

Si aumentan los pendientes o la antigüedad, revisar el worker y la disponibilidad del proveedor sin exponer destinatarios ni payloads. Los agotados corresponden a entregas retenidas tras consumir intentos. La consola incluye `plus.receipt`, `plus.week`, `plus.day` y `plus.expiry` con las mismas reglas de atraso. La verificación de cobros se mide en el outbox general. Actualizar la lista de correo de `console_health()` mediante migración cuando cambie el registro de entregas del worker. Revisar por separado reintentos de purga según ADR-067. Para 5xx y pánicos usar Owlee cuando esté configurado según el documento 07 de monitoreo. Las sondas de disponibilidad no dan un histórico de errores.

**Reversión de 00075.** Solo en desarrollo o CI sin tickets ni eventos asociados. El Down bloquea las tablas, rechaza descartar expedientes y revalida el catálogo anterior de eventos antes de retirar funciones, índices y tablas. En entornos compartidos deshabilitar las rutas, conservar el worker compatible y corregir hacia adelante con otra migración. Un Down no restaura contenido purgado.

## Planes por espacio y cortesías (00076, ADR-071)

1. Aplicar con goose la migración 00076 antes de desplegar la API. Publicar ambas SPA con el contrato actualizado. Mantener `PLAN_LIMITS_ENFORCED=false` durante la beta. Tanto Compose local como Coolify usan ese valor por omisión. Solo se admiten las cadenas exactas `true` y `false`. Cualquier otro valor impide iniciar la API.
2. Owner o Admin busca el usuario o el hogar en Usuarios, revisa la ficha y confirma la concesión con motivo interno sin datos privados. La fecha opcional usa la hora local del operador y se transmite como instante UTC. Debe quedar dentro de los próximos diez años. Si se omite, el regalo es indefinido. El motivo se conserva 365 días en auditoría en ambos casos. Solo Owner puede gestionar regalos propios, incluidos los de su hogar. Para revocar, confirmar el regalo vigente con otro motivo. Ante conflicto, consultar la ficha actual antes de volver a decidir.
3. Al comenzar el cobro, tras revisar los términos y validar la comunicación a los usuarios, fijar `PLAN_LIMITS_ENFORCED=true` en el servidor y recrear todas las instancias de API de forma coordinada. Verificar en la ficha y en la respuesta de plan el indicador activo. Evitar servir escrituras simultáneamente con dos configuraciones distintas. El interruptor por sí solo no realiza ningún cobro.
4. La activación afecta también a usuarios existentes. Los excedentes se mantienen. Las altas y reactivaciones del tipo lleno quedan bloqueadas hasta bajar del tope. Desactivar y recrear las API vuelve a admitirlas sin cambiar concesiones ni histórico. Al reactivar una cuenta suspendida, la API conserva su membresía aunque supere el tope comercial. El servidor Go siempre comprueba el máximo estructural de seis bajo `lock_household`.
5. En desarrollo vacío, Down elimina la vista, tabla y trigger y restaura los CHECK anteriores. Aborta atómicamente si quedan concesiones o eventos nuevos. En despliegues con datos, desactivar límites, revertir el código compatible y mantener el esquema. Corregir hacia delante. Evitar desplegar una versión de consola que no reconozca las nuevas acciones de auditoría.

## Operar el registro privado (00077, ADR-073)

1. Aplicar 00077 con goose. Desplegar worker, API y ambas SPA compatibles, con `WEB_BASE_URL` apuntando a la web y `EMAIL_SUPPORT=support@amuniva.com`. **Reconstruir y volver a desplegar la landing** para publicar la retención de invitaciones en ambas políticas de privacidad. Se mantiene la versión legal 2026-12-21 porque la aplicación aún no admite usuarios reales.
2. En una instalación vacía, antes de exponer la aplicación, restringir el acceso al operador por red privada. Solo durante ese arranque aislado usar `REGISTRATION_INVITE_REQUIRED=false` para crear la cuenta inicial, verificar su buzón y seguir el procedimiento de primer Owner de ADR-070. Volver a `true` y recrear todas las API antes de abrir el acceso. Si ya hay Owner no hace falta esta excepción.
3. Durante la beta mantener `REGISTRATION_INVITE_REQUIRED=true` y `PLAN_LIMITS_ENFORCED=false`. El binario y ambos Compose requieren invitación si se omite la variable. Solo admiten las cadenas exactas `true` y `false` en la API. Una cadena vacía impide arrancar. El ejemplo local elige `false` para desarrollo. El contrato de Compose de Coolify comprueba que omitir el ajuste mantiene la beta cerrada. La prueba e2e crea sus fixtures en abierto, activa el requisito para consola y Mailpit y vuelve al modo abierto al iniciar la suite web. No copiar el valor de desarrollo al despliegue.
4. Verificar `GET /api/v1/auth/registration`, el aviso de beta sin enlace y un alta sintética en un entorno aislado. En Invitaciones elegir correo e idioma. Revisar entregas pendientes y agotadas en el panel. Reenviar invalida el enlace anterior. Tras cancelación o reenvío, un mensaje ya en tránsito puede llegar con el enlace inutilizable. El ciclo de retención elimina hasta 100 filas de más de 720 horas por ejecución. Comprobar el atraso tras interrupciones o restauraciones.
5. Para abrir al público fijar `REGISTRATION_INVITE_REQUIRED=false`, recrear conjuntamente todas las API y verificar la política y el registro. Revisar entonces los textos de la landing y los correos de beta. El cambio no activa límites comerciales ni modifica cuentas existentes.

**Reversión.** Solo en desarrollo vacío. El Down bloquea las tablas y aborta si quedan invitaciones de beta, consumos de registro de hogar, eventos de entrega de beta o acciones nuevas de auditoría. Restaura el catálogo y la función de salud anteriores. En un entorno compartido conservar el esquema y corregir hacia adelante. No volver a una API sin control de invitación con el registro expuesto.

## Activación gradual de Wompi (ADR-078)

1. Aplicar 00081 con goose. Con `BILLING_ENABLED=false` Coolify monta `/dev/null` para ambos secretos y no requiere archivos nuevos en el host. Para activar, aprovisionar el ID y el secreto en archivos protegidos y configurar sus rutas absolutas del host en `WOMPI_CLIENT_ID_PATH` y `WOMPI_SECRET_PATH`. Los contenedores los reciben en `/run/secrets/wompi_client_id` y `/run/secrets/wompi_secret` mediante `WOMPI_CLIENT_ID_FILE` y `WOMPI_SECRET_FILE`. API y worker rechazan archivos vacíos al activar.
2. Usar bases, secretos y aplicativos independientes. En staging cargar los valores de prueba por el canal de secretos, sin trazas ni argumentos de proceso. Fijar `WOMPI_MODE=test`, `PLAN_LIMITS_ENFORCED=true`, `BILLING_ENABLED=true` y el mismo origen público HTTPS en `API_ALLOWED_ORIGIN` y `WEB_BASE_URL`. En Coolify establecer también `WOMPI_NETWORK_INTERNAL=false` y recrear la red dedicada `billing_api` al cambiar su atributo interno. Por defecto es interna. Solo la API se conecta a ella. El worker conserva su salida por `egress`. Restringir en el perímetro las salidas de pago a HTTPS hacia `id.wompi.sv` y `api.wompi.sv`. `WOMPI_SIMULATOR` es exclusivo del stack de desarrollo local y no se expone en Coolify.
3. Validar la configuración de Compose sin imprimir secretos, desplegar API y worker juntos y comprobar arranque, correo, una compra de prueba y el historial de la misma sesión. Nunca activar `WOMPI_MODE=test` en la base de producción. API y worker impiden cambiar de modo si existen pagos confirmados del modo anterior. Las órdenes sin confirmar de otro modo se ignoran. Si se confirmó una compra de prueba en la base equivocada, aislar la base y revisar el incidente antes de activar producción. La validación de configuración es local. La autenticación remota se realiza bajo demanda.
4. Staging puede mantener Basic Auth en todo el sitio y confirmar por retorno autenticado. Para probar avisos externos es opcional excluir de Basic Auth únicamente el método POST y la ruta exacta `/api/v1/billing/wompi/webhook`. Mantener TLS, límite de tamaño y firma. Verificar que proxy, CDN y WAF entreguen los bytes intactos y preserven la cabecera con guion bajo `wompi_hash`. Ambos Caddyfiles declaran `expected_underscore_headers wompi_hash` en `servers`. No eximir prefijos, retornos ni otras rutas. Desactivar registro de consultas de retorno, cuerpos y firmas en toda la cadena.
5. Antes de producción resolver los pendientes de los documentos 10 y legal, habilitar el comercio, disponer de un procedimiento de atención de duplicados y validar entrega de webhooks y consultas de conciliación. Repetir el despliegue con credenciales de producción y `WOMPI_MODE=production`. Nunca promover la base de staging. La landing y los documentos publicados requieren su propio proceso de publicación.

**Prueba local opcional** Compose local crea los archivos vacíos al inicializar. Con `APP_ENV=development` y modo `test` se admite el origen `http://localhost` con puerto local. Para una prueba autorizada con la pasarela externa, establecer `API_INTERNET_ACCESS=true` y recrear la red local `api_access` para habilitar el enmascaramiento de salida. Está desactivado por defecto. Mantener `WOMPI_SIMULATOR=false` en esa prueba. El E2E utiliza únicamente el simulador.

**Operación** Revisar `SELECT review,total FROM amuniva.plus_review_counts` mediante el rol de lectura y vigilar antigüedad de órdenes pendientes, fallos de conciliación y reintentos de `plus.verify` y correo. Los WARN clasifican errores de pasarela, encolado y motivos de revisión. Investigar `unknown_order` y `order_mismatch` en el portal autorizado. La tarea de retención retira enlaces y órdenes disociadas sin cobro tras 90 días aunque las ventas estén apagadas. Esa limpieza no requiere acceso a Wompi ni envía correos. Evitar identificadores como etiquetas. Si falta una aprobación, contrastar en el portal autorizado y revisar el outbox antes de sugerir otro intento. En test los listados no permiten recuperar un pago si faltan retorno y webhook. Tras la devolución manual, registrar el reembolso en Pagos como se indica abajo. No modificar cargos mediante SQL.

**Interrupción y reversión** Para una pausa con cobros en curso bloquear primero el POST de checkout en el borde. Mantener retorno, webhook y worker operativos para liquidar pendientes. Desactivar la función en ambos servicios también detiene las verificaciones y avisos, por lo que hay que revisar eventos pendientes antes y después y reanudar con el mismo modo. Los períodos existentes siguen proyectándose hasta vencer. Si se rota el secreto coordinar el cambio de ambos servicios y conciliar los avisos firmados con la clave anterior. Conservar el esquema cuando existan órdenes o avisos. El Down vacío restaura la vista de 00076.

### Atender pagos y registrar una devolución manual (AMU-089)

Aplicar 00082 con goose antes de actualizar API, worker y proxy con consola. Las interfaces de 00081 y las columnas originales siguen disponibles para la imagen anterior. Terminar el despliegue de todos los lectores antes de registrar el primer reembolso. La versión anterior del historial y de la exportación desconoce ajustes. Comprobar la recarga de `/payments` y de un detalle. Con `BILLING_ENABLED=false` la atención de pagos sigue disponible sin claves de Wompi. Los envíos y las verificaciones siguen en pausa.

1. Entrar con contraseña y TOTP de consola. Abrir Inicio y seguir **Pagos en revisión**, o ir a **Pagos**. También se puede abrir Pagos desde una ficha de usuario. El panel puede tardar hasta 30 segundos en reflejar un cierre. El listado admite filtros por estado, modo del cobro y días UTC, ambos inclusive.
2. Billing, Admin u Owner contrastan el ID de transacción exacto con el panel autorizado de Wompi. Support localiza los pagos desde la ficha del usuario o con los demás filtros y deriva la búsqueda por ID a esos roles. El adaptador guarda `idTransaccion`. El número de autorización del comprobante es otro dato: en modo de prueba, consultar la transacción con él devuelve 404. Si solo se dispone del comprobante, localizar la operación en el panel del comercio y obtener su ID. Nunca pedir tarjeta, contraseña o código de seguridad. No pegar documentos, enlaces, referencias de pasarela ni información privada en notas o tickets.
3. Comprobar titular si existe, período, fecha, modo e importe. Support puede consultar el estado y derivar el caso a Billing, Admin u Owner. Solo Owner puede registrar la devolución de su compra. En revisión no se otorgó Plus. Seguir el procedimiento del motivo de la tabla. Si hay dudas sobre un cobro real o la devolución, escalar al comercio y mantener la revisión abierta.
4. Verificar en el panel de Wompi si ya se devolvió el cargo correcto. Si procede y todavía no se hizo, tramitar allí la devolución completa una sola vez y comprobar su resultado. Para operaciones de prueba usar solo el entorno correspondiente. La consola no mueve dinero ni admite devoluciones parciales.
5. En el detalle elegir **Registrar reembolso**. Leer el efecto sobre la compra, los períodos posteriores, la gracia y las cortesías. El siguiente período sustituye al devuelto desde ahora o desde la frontera futura que quede libre. Un período ya iniciado conserva su fecha. Cada período adelantado conserva uno o doce meses de calendario UTC. Por la longitud de los meses se acepta una diferencia de hasta tres días. Si la devolución cambia el último período, se reactivan solo avisos descartados por renovación con ventana abierta o futura. No reenviar correos manualmente. Otros integrantes pueden mantener Plus para el hogar.
6. Seleccionar solicitud del comprador (`REQUEST`), duplicado (`DUPLICATE`) o error (`ERROR`). La nota interna es opcional y se borra al disociar la compra. No se admite si ya no hay comprador. Confirmar que ya se hizo la devolución en Wompi. En solicitudes a más de 168 horas del registro de pago se requiere además confirmar la excepción. Confirmar el registro y comprobar el estado Reembolsado. Es la única manera de cerrar una revisión.
7. Si se pierde la respuesta, consultar el estado antes de reintentar. Nunca repetir la operación externa por un fallo de consola. El mismo registro es idempotente. Ante conflicto actualizar el detalle y revisar el efecto. Si hay correo en curso esperar a que termine la entrega. Ante 429 respetar la espera. En 15 minutos las consultas admiten 100 operaciones de pagos por actor y el POST de búsqueda admite 300 peticiones por IP. El POST de reembolso conserva su límite de 20 por IP. El registro es irreversible. Ante un error solicitar a Admin u Owner una cortesía según ADR-071 y documentar la incidencia sin datos privados.

| Motivo | Comprobación y acción |
|---|---|
| MODE | Comprobar los entornos del enlace, del cargo y del comercio. Separar simulaciones y dinero real. Localizar y devolver el cargo en su entorno antes de registrarlo. |
| AMOUNT | Comparar el importe aprobado con el período contratado. Devolver todo el importe realmente cobrado y escalar la discrepancia. |
| DUPLICATE | Distinguir por ID la operación adicional. Conservar la que sí otorgó cobertura y devolver únicamente el duplicado. |
| PURGED | Conciliar y devolver por referencia de comercio. La cuenta ya no existe. No reconstruir la identidad del comprador. |
| METHOD | Comprobar el medio en el portal del comercio, devolver el pago no admitido y revisar la configuración del enlace. |

**Reversión de 00082** En desarrollo aislado y sin actividad administrativa de pagos, Down restaura las vistas y funciones de 00081 incluso con compras previas. Se niega bajo bloqueo si existen devoluciones, ajustes, eventos administrativos de pagos o descartes comprobados por renovación. En un entorno compartido detener nuevas operaciones de consola, conservar los lectores compatibles y corregir hacia adelante.
