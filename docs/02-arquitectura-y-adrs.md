# Arquitectura y registro de decisiones (ADR)

## Diagrama lógico

```mermaid
flowchart TB
  WEB[Web SPA React + Vite] --> PROXY[Proxy TLS + estáticos]
  CONSOLE[Console SPA React + Vite] --> PROXY
  PROXY --> API[API Go net/http]
  API --> PG[(PostgreSQL 19)]
  API --> OUTBOX[(Outbox transaccional)]
  WORKER[Worker Go] --> OUTBOX
  WORKER --> EMAIL[Proveedor correo]
  WORKER --> BILL[Proveedor pagos]
  API --> MON[Errores y métricas redactadas]
```

**Topología inicial:** Docker Compose en VPS 4 vCPU/8 GB. Servicios web, console, api, worker, postgres en contenedores; PG solo red interna. Respaldos fuera del VPS; proxy TLS; monitorización. No confundir Docker con alta disponibilidad. Separación de DB cuando métricas/continuidad lo exijan.

**Mismo sitio para web y API:** el proxy publica la API bajo el mismo dominio que la web (por ejemplo `/api/*`) para que las cookies de sesión sean de primer partido y el control CSRF sea simple. Evitar API en un dominio distinto salvo decisión explícita.

## Código

```text
backend/                          módulo Go único (go.mod)
  cmd/api                         binario HTTP
  cmd/migrate                     launcher de goose para el job de migración
  cmd/worker                      binario outbox / correos / webhooks
  internal/identity               registro, autenticación y ciclo de vida de sesión USER
    httpapi                       rutas de autenticación, middleware de sesión y límite por IP
    internal/password             PHC y presupuesto de concurrencia de Argon2id
    internal/repository           transacciones de identidad y provisión personal mediante sqlc
  internal/audit                  contrato tipado de eventos de auditoría de cambios sensibles
    internal/repository           escritor sqlc; recibe siempre la transacción del llamador
  internal/spaces                 espacios, membresías, hogares, invitaciones
  internal/ledger                 cuentas contables, asientos, partidas, reversiones
  internal/transactions           movimientos visibles, categorías, tarjetas
  internal/sharedexpenses         gastos compartidos y liquidaciones
  internal/planning               presupuestos, obligaciones, metas
  internal/billing                planes, suscripciones, webhooks
  internal/platform               consola, auditoría administrativa
  internal/financialrules         cálculos deterministas sin I/O (redondeo, repartos, importes)
  internal/<módulo>               API de servicio del módulo (paquete raíz)
  internal/<módulo>/internal/...  repositorio e internals del dominio; Go prohíbe importarlos
  internal/<módulo>/httpapi       handlers net/http del módulo (transporte)
  internal/infra/config           carga y validación de variables de entorno
  internal/infra/httpx            middleware, errores JSON y registro de acceso HTTP
  internal/infra/requestid        transporte del request ID por contexto, sin net/http
  internal/infra/{db,auth,logging,outbox,email}
  db/migrations                   migraciones SQL goose
  db/queries                      consultas SQL para sqlc
  sqlc.yaml
api/openapi.yaml                  contrato HTTP fuente de verdad
apps/web                          React + Vite + TanStack Router/Query, TypeScript
apps/console                      consola React + Vite + TanStack (pendiente)
packages/api-client               cliente TS generado desde api/openapi.yaml (AMU-107)
packages/ui                       sistema visual Amuniva
packages/design-tokens            tokens Soft Organic en CSS y TypeScript
pnpm-workspace.yaml               incluye apps/* y packages/*
infrastructure/docker             dockerfiles, compose, backup, runbooks
```

Los nombres exactos se fijan en DB-01; lo importante son los límites: el dominio no importa paquetes HTTP, `financialrules` no hace I/O y ningún módulo lee tablas de otro módulo sin pasar por su servicio. Cada módulo expone su API de servicio en el paquete raíz `internal/<módulo>`; sus paquetes privados (repositorio, internals del dominio) viven bajo `internal/<módulo>/internal/...`, de modo que la regla `internal` de Go impide que otro módulo los importe. Los handlers HTTP viven en `internal/<módulo>/httpapi`.

### Preferencia de idioma en la web

Sin sesión, la SPA parte del idioma del navegador y conserva la selección manual en memoria durante la visita. Al abrir el espacio personal, usa `preferredLocale` del perfil. Un cambio con sesión se aplica de inmediato en la interfaz y se confirma con `PATCH /api/v1/me/profile`. Si el guardado falla, la interfaz recupera el último idioma confirmado. La preferencia no se escribe en el almacenamiento del navegador.

AMUNI-141 organiza la navegación autenticada en «Dinero» y «Planificación». En escritorio usa una barra lateral fija y una cabecera contextual por página. Entre 768 y 1023 px presenta un riel de iconos. En móvil la cabecera compacta abre un `dialog` modal para la navegación. Las preferencias de colapso y apertura de grupos se guardan localmente como booleanos. El contador de Pagos observa la misma caché que la campana sin realizar consultas ni refrescos propios.

AMUNI-140 aplica el modo privacidad en la cabecera de escritorio y en la barra compacta móvil. El ajuste de `sessionStorage` prevalece sobre `hideAmountsByDefault` del perfil durante la sesión de la pestaña. El formateador común conserva el signo y la moneda y reemplaza la magnitud por cuatro puntos. Las barras de presupuesto conservan la proporción y el estado, mientras sus descripciones accesibles ocultan los importes. Es una ocultación visual. La API sigue enviando las cifras y los campos editables las conservan.

## Reglas de capas

`handler (net/http) -> application service -> domain -> repository (sqlc/pgx)`. Validación y autorización en servidor; ningún endpoint permite construir partidas arbitrarias. `transactions` coordina con `ledger` para registrar asientos dentro de la misma transacción `pgx.Tx`. `sharedexpenses` no lee sin autorización cuentas personales. El manejo de transacciones DB vive en la capa de aplicación, no en los handlers.

## ADR-016 — Saldos negativos por tipo de cuenta

**Estado:** Aprobado.

| Tipo de cuenta financiera | ¿Puede quedar con saldo negativo? |
|---|---|
| CASH | No. Se permite llegar exactamente a cero. |
| BANK | Sí, por sobregiro. |
| OTHER_ASSET | Sí, por sobregiro. |
| CREDIT_CARD | Sí, un sobrepago deja un crédito a favor. |
| OTHER_LIABILITY | Sí, un sobrepago deja un crédito a favor. |

PostgreSQL aplica la regla a todo asiento que afecte una cuenta CASH, incluidas las transferencias y reversiones, bajo el bloqueo de la fila de saldo. Revertir un ingreso ya gastado puede exigir revertir primero los gastos posteriores. El saldo se interpreta como débitos menos créditos para activos y créditos menos débitos para pasivos.

## ADR-019 — Contrato OpenAPI y cliente TypeScript generado

**Estado:** Aprobado 2026-12-18.

- `api/openapi.yaml` (OpenAPI 3.1) es la fuente de verdad del contrato HTTP y documenta exactamente las rutas registradas por el backend.
- `packages/api-client` (`@amuniva/api-client`) genera `src/schema.d.ts` con `openapi-typescript` (versión fijada) y expone un cliente fino con `openapi-fetch` (`credentials: 'same-origin'`) y helper del sobre de error; se consume con TanStack Query.
- La prueba Go `TestOpenAPIContractMatchesRegisteredRoutes` compara los patrones `(método, ruta)` registrados en el mux real con el contrato. CI ejecuta esa prueba y el check de regeneración/lint del cliente, y falla ante divergencia.
- La generación de tipos Go con `oapi-codegen` sigue siendo opcional y no se adoptó en AMU-107.

## ADR-028: autorización tipada y límites de módulos

**Estado:** Aprobado 2026-12-08. Complementa ADR-025 (sin RLS) y se apoya en las reglas de `depguard` de `backend/.golangci.yml`.

1. **Refuerzo de ADR-025.** La RLS no habría detenido a unas credenciales `app_runtime` filtradas: quien las tenga puede fijar también la variable de sesión que la política usaría. Su valor real es una segunda barrera contra errores IDOR en los servicios. ADR-028 aporta esa barrera en Go.
2. **Autorización tipada.** Los repositorios y servicios de dominio nunca reciben un uuid de espacio crudo para datos personales o del hogar; reciben un valor `AuthorizedSpace` (campos no exportados: id de espacio, tipo, usuario actor y rol) que solo puede construir el servicio de espacios/autorización tras verificar membresía o propiedad. Olvidar autorizar entonces no compila. El tipo vive en el paquete raíz `internal/spaces`. Su servicio lo construye tras verificar una membresía activa y el transporte `internal/spaces/httpapi` lo propaga mediante el contexto HTTP. Los consumidores deben exigir el valor devuelto por el servicio o verificar la presencia del contexto autorizado. `AuthorizedSpace` refleja la membresía y el rol en el momento de la consulta. A partir de AMU-016, las rutas que modifican datos deben volver a validar la membresía activa y el rol dentro de la transacción de escritura para evitar carreras con revocaciones o reducciones de permisos.
3. **El actor viene de la sesión.** Ningún DTO de entrada lleva `user_id`/`actor_id`; el actor siempre se toma de la sesión autenticada. Se verificará con pruebas y lint cuando exista la capa HTTP.
4. **Límites de módulo por el compilador.** Cada módulo `internal/<módulo>/` expone su API de servicio en el paquete raíz y deja sus paquetes privados (repositorio, internals del dominio) bajo `internal/<módulo>/internal/...`; la regla `internal` de Go impide que otro módulo los importe. Las llamadas entre módulos pasan por el servicio del paquete raíz. `internal/infra/*` y `internal/financialrules` son compartidos. Los handlers HTTP viven en `internal/<módulo>/httpapi`. Limitación conocida: el paquete generado por sqlc `internal/infra/db/dbgen` es compartido por todos los módulos, así que «ningún módulo lee tablas de otro» sigue siendo una regla de revisión hasta que (o salvo que) se separe la salida de sqlc por módulo.
5. **Reglas de depguard.** Las reglas de `backend/.golangci.yml` cubren lo que el compilador no puede: `financialrules` sin I/O, `net/http` solo en el transporte (`cmd/**`, `internal/infra/httpx/**`, `internal/<módulo>/httpapi/**`) y en el adaptador de salida de Resend (ADR-029), prohibición de ORMs y drivers legacy, y `dbgen` solo desde la capa de base de datos o los paquetes privados de un módulo.
6. **Pruebas negativas por endpoint.** Todo endpoint HTTP lleva pruebas de acceso cruzado (un usuario ajeno → 404/403), tabuladas sobre todos los endpoints.
7. **Checkpoint antes de la beta pública.** Reevaluar RLS en las tablas personales más sensibles (`financial_accounts`, `journal_entries`, `journal_postings`) como defensa en profundidad; añadirla después es incremental porque ya llevan `space_id`.

## ADR-029: correo transaccional con Resend

**Estado:** Aprobado.

- El worker usa la API HTTP de Resend por HTTPS con el cliente estándar de Go. La excepción de `depguard` para `net/http` se limita a `internal/infra/email/resend/**`. El worker es el único servicio conectado a `egress` y el único que monta la clave de envío.
- La clave de idempotencia de Resend es el `event_id` del outbox. AMU-105 prepara los adaptadores y plantillas ES/EN. AMU-011 conecta los eventos y la consulta de destinatarios con privilegios mínimos.
- El driver `log` es el predeterminado en desarrollo y CI. Simula la entrega y registra solo el tipo de correo, el idioma y la clave de idempotencia.
- Se consideraron Postmark como alternativa especializada, SES como opción que añade operación en AWS y SMTP propio, que exige operar colas y reputación de envío. Resend cubre el envío inicial mediante una API HTTPS con idempotencia y una clave limitada al dominio, sin añadir un SDK.

[API de envío de Resend](https://resend.com/docs/api-reference/emails/send-email)

## ADR-030 — Ciclo de vida de cuentas financieras personales

**Estado:** Aprobado.

- La edición parcial modifica nombre, visibilidad en el resumen y datos de tarjeta. Las operaciones explícitas de archivo y reactivación sincronizan la cuenta financiera y la contable en la misma transacción. El archivo admite cualquier saldo y conserva las referencias, el historial y los saldos. Las cuentas de sistema se mantienen activas.
- El archivo es idempotente. El listado muestra cuentas activas por omisión y permite consultar las archivadas. Cada edición y cada cambio efectivo de estado se registra en la misma transacción, con identificadores y sin valores privados.
- Tras revalidar la titularidad, la edición y el cambio de estado bloquean la cuenta financiera con `FOR NO KEY UPDATE`. Las fachadas de alta y reversión validan el estado bajo `FOR SHARE` y ordenan por ID de cuenta financiera antes de contabilizar. Las cuentas archivadas rechazan nuevas altas y reversiones con `AM106`.
- El Down de 00016 restaura la fachada previa y el catálogo anterior de auditoría. Si existen eventos nuevos, el Down falla de forma atómica para preservar su integridad. En una base con eventos de gestión, corregir hacia adelante mediante otra migración.

## ADR-031 — Sandbox local de correo con Mailpit

**Estado:** Aprobado (2026-12-18, por el usuario; propuesto 2026-12-17).

- **Problema:** inspeccionar los correos transaccionales en desarrollo (verificación de email, restablecimiento de contraseña) sin escribir tokens en los logs, prohibido por `AGENTS.md`.
- **Driver SMTP de sandbox:** `EMAIL_DRIVER=smtp` en el worker, implementado solo con la librería estándar (`net/smtp`, `mime`, `mime/multipart`, `mime/quotedprintable`), sin dependencias nuevas y sin AUTH ni TLS. Envía `multipart/alternative` (texto y HTML) con las plantillas existentes, `EMAIL_FROM`, `Message-ID` y respeta la interfaz `email.Sender` y la clave de idempotencia del outbox.
- **Bloqueo fail-closed:** el arranque falla si el entorno no es de desarrollo (`APP_ENV=development`; ausencia o cualquier otro valor se considera no desarrollo) o si `SMTP_ADDR` no apunta a `mailpit` en la red interna de Compose o a loopback (`localhost`, `127.0.0.0/8`, `::1` y la forma IPv4-mapeada `[::ffff:127.0.0.1]`, aceptada de forma intencional) con un puerto TCP válido. La comparación de nombres es ASCII estricta (no usa plegado Unicode). Compose asume `production` cuando `APP_ENV` no está definido; `.env.example` deja `APP_ENV=development` comentado para que activar el sandbox sea una acción explícita junto con `EMAIL_DRIVER=smtp` y `SMTP_ADDR`.
- **Clasificación de errores:** `internal/infra/email` expone `IsPermanent(err)` e `IsRetryable(err)` sobre sentinelas comunes envueltos por ambos adaptadores (Resend y SMTP). El worker usa esa clasificación para descartar `send_permanent` en el primer intento (incluidos los 5xx SMTP) y reintentar solo fallos transitorios.
- **Privacidad:** destinatario, `From` y asunto se validan contra inyección CRLF y caracteres de control. El log del envío solo registra `email_kind`, `locale` e `idempotency_key`, igual que el driver `log`, y nunca incluye destinatario, asunto, cuerpo ni tokens. Los errores del servidor SMTP no reenvían direcciones ni contenido.
- **Mailpit local:** servicio `mailpit` de Compose bajo el perfil `dev` (no arranca por defecto), imagen fijada por tag y digest, UI publicada solo en `127.0.0.1:${MAILPIT_UI_HOST_PORT:-8025}`, SMTP `1025` sin publicar en el host, sin persistencia (memoria), `read_only`, `cap_drop: [ALL]`, `no-new-privileges`, usuario sin privilegios y límite de memoria. Se gestiona con `task dev:mail:up` y `task dev:mail:down`. No se usa en producción ni en entornos compartidos.
- **Riesgo aceptado de red (`host_access`):** para publicar la UI en loopback, `mailpit` también se conecta a `host_access` (mismo tradeoff que la API), porque Docker/Compose no publica puertos desde una red `internal` aislada. Eso da salida a internet vía `host_access` y hace que `1025` sea alcanzable por IP desde otros contenedores de esa red, aunque no exista publicación en el host. Se acepta solo para desarrollo; alternativas son bloquear la salida con firewall en el host o ejecutar Mailpit fuera de Compose con `SMTP_ADDR=127.0.0.1:1025`.
- **Alternativas descartadas:** registrar tokens o enlaces en logs (prohibido); MailHog u otras herramientas menos mantenidas; servicios SMTP de terceros para desarrollo (introducen red externa y credenciales); usar Resend en local (no permite inspección sin correo real). Resend sigue siendo el driver de producción (ADR-029).

## ADR-032 — Edición auditada de movimientos confirmados

**Estado:** Aprobado (2026-12-18, por el usuario).

- AMU-113 permite cambiar la categoría de ingresos y gastos y la descripción de ingresos, gastos, transferencias y pagos de tarjeta. Quitar una categoría usa `null`. La descripción, cuando se envía, cumple la validación del alta. ADR-023 permite editar estos metadatos sin modificar asientos, partidas ni saldos.
- El importe, la fecha efectiva, las cuentas y el tipo se corrigen con una reversión completa y un movimiento nuevo. Se bloquea toda edición de una reversión o de un original revertido para conservar el contexto que tenía al revertirse. Se bloquea también si la cuenta primaria o la contraparte está archivada. La reactivación explícita restablece la edición si el movimiento sigue vigente, en línea con ADR-030.
- La edición revalida al titular del espacio personal y bloquea el movimiento con `FOR NO KEY UPDATE`, al igual que la reversión al insertar el vínculo. El estado de cuentas y categoría se valida bajo `FOR SHARE`. El PATCH aplica asignaciones parciales sin clave de idempotencia, versión ni `If-Match`. Una repetición con los mismos valores normalizados no crea una segunda auditoría. Si dos solicitudes cambian el mismo campo, prevalece la última en obtener el bloqueo.
- Cada cambio efectivo deja un evento en la misma transacción. La acción identifica si cambió la categoría, la descripción o ambas. El evento guarda identificadores de actor, espacio, recurso y solicitud, sin valores anteriores o nuevos.
- Las obligaciones personales siguen ADR-036. La reversión desvincula el vencimiento pagado dentro de la misma transacción, antes de generar el asiento inverso. Para gastos compartidos (EP-08 / AMU-114) se mantiene la regla futura de bloquear la reversión hasta que el flujo de corrección pueda gestionar el vínculo.
- La migración 00018 concede al runtime únicamente `UPDATE` sobre categoría y descripción. El Down restaura los triggers y el catálogo de acciones previos. Si ya hay eventos de edición, falla de forma atómica para conservarlos. En ese caso se corrige hacia adelante con otra migración.

## ADR-033 — Proxy TLS, mismo origen, CSP y despliegue con Coolify (AMU-110)

**Estado:** Aprobado para la parte local y para la decisión de staging (2026-12-18, por el usuario); Propuesto en todo lo que depende de validar en un Coolify real (despliegue en VPS, CIDR de la red del recurso/Traefik, red `proxy_api`, TLS/ACME de Coolify y verificación externa con `testssl.sh`). La petición original se llamó ADR-032, pero ese número pasó a AMU-113; este ADR usa el 033.

- **Proxy elegido: Caddy 2.11.9.** Imagen oficial fijada por tag y digest (`caddy:2.11.9-alpine@sha256:003a97808e781aa9f7e75cc2f43d34d461099031faf5e20faefb9f61126836f0`). Se elige Caddy para servir la SPA, aplicar CSP/cabeceras y hacer de reverse proxy de `/api/*`; en producción queda detrás de Coolify/Traefik, que termina TLS y ACME. Alternativas consideradas: nginx (requiere más configuración y no aporta nada sobre Caddy aquí) y Traefik como proxy de aplicación (duplicaría el proxy de Coolify y complicaría la política de cabeceras/errores). No se necesita DNS-01 ni ACME en Caddy para producción.
- **Mismo origen y topología local.** El proxy sirve la SPA compilada de `apps/web` y hace de reverse proxy de `/api/*` hacia `api-internal:8080` (alias de `api` solo en la red interna `amuniva`, para que el peer directo de la API sea la IP de confianza del proxy). `/health/*` no se publica en Internet: el catch-all de la SPA no reenvía esas rutas a la API. En local, `proxy` pertenece al perfil por defecto, escucha HTTP en el puerto 8080 del contenedor y Compose lo publica solo en `127.0.0.1:${PROXY_HOST_PORT:-8448}`; no activa TLS ni HSTS para no emitir HSTS sobre HTTP local. El puerto 8080 de la API sigue publicado solo en loopback por el flujo de desarrollo actual (`task web:dev` usa Vite en `localhost:5173` con proxy hacia `127.0.0.1:8080`); en producción no debe publicarse. `API_ALLOWED_ORIGIN` y `WEB_BASE_URL` de desarrollo conservan `http://localhost:5173`; para el origen local del proxy (`http://localhost:8448`) la comprobación de mismo origen del navegador (`Sec-Fetch-Site: same-origin`) es suficiente, y en producción ambos deben fijarse al origen público HTTPS.
- **Red local e IP del cliente (H-1, L-B, L-C).** La red `amuniva` usa la subred `172.30.110.0/24` con `ip_range` `172.30.110.32/27` y `proxy` tiene la IP estática `172.30.110.10` fuera de ese rango dinámico; Docker no reserva la `.10`, por eso el `ip_range` la excluye y se verificó que ningún contenedor dinámico la recibe. Compose configura `API_TRUSTED_PROXY_CIDRS=172.30.110.10/32` (solo esa /32, nunca toda la subred que comparten API, worker, PostgreSQL y Mailpit). `API_TRUSTED_PROXY_CIDRS` es una lista separada por comas, vacía por defecto (comportamiento previo), se valida al arrancar y rechaza CIDR inválidas, `/0`, elementos vacíos y prefijos demasiado amplios (IPv4 < `/8` o IPv6 < `/32`, incluida la notación 4-in-6 revalidada después de `Unmap()`: `::ffff:0:0/96` y `::ffff:0:0/97` se rechazan). Para cambiar de red si choca con otra red del host se cambian a la vez `AMUNIVA_NETWORK_SUBNET`, `AMUNIVA_NETWORK_IP_RANGE`, `PROXY_INTERNAL_IP` y `API_TRUSTED_PROXY_CIDRS` (la IP del proxy no puede quedar dentro del `ip_range`); al aplicar este cambio de red hay que recrear la red local con `docker compose up`/`down` sin borrar volúmenes (ver doc 07). En producción no se depende de una IP fija: `proxy` y `api` comparten una red interna dedicada `proxy_api` (subred configurable `PROXY_API_SUBNET`, por defecto `172.30.111.0/24`, solo esos dos servicios) y `api` expone allí el alias `api-coolify`; la API confía en toda esa CIDR porque solo Caddy y la API están en ella, más la CIDR de la red del recurso del stack (donde Coolify une automáticamente a Traefik). El proxy conserva la .10 en `amuniva` para local; en producción la comunicación Caddy→API va por `api-coolify`.
- **IP del cliente y proxy de confianza (H-1).** La API ignora `X-Forwarded-For` si el peer directo no está en una CIDR de confianza; si lo está, recorre las entradas de derecha a izquierda descartando proxies confiables y toma la primera IP no confiable. Si la cabecera falta o está malformada, usa el peer. Todos los limitadores de autenticación y recuperación usan el mismo helper (`clientip.go`). En local no se configura `trusted_proxies` en Caddy. En producción, Caddy usa `servers { trusted_proxies static {$PROXY_TRUSTED_PROXY_CIDRS}; trusted_proxies_strict }`: solo si el peer directo es Traefik/Coolify conserva y aumenta el `X-Forwarded-For` recibido; fuera de esa CIDR lo sustituye por el peer directo. La cadena esperada es cliente → Traefik → Caddy → API y el XFF que llega a la API es `cliente, traefik` (o similar); por eso `API_TRUSTED_PROXY_CIDRS` en producción debe incluir la subred de `proxy_api` (Caddy) y la CIDR de la **red del recurso** del stack (donde está Traefik), acotada y nunca `/0`. `PROXY_TRUSTED_PROXY_CIDRS` debe ser esa misma CIDR de la red del recurso (Traefik se une automáticamente a ella), **no** la subred de la red compartida `coolify`: si el stack activa «Connect to predefined network», otro recurso conectado a `coolify` podría falsificar `X-Forwarded-For` y elegir su IP de cuota. La red del recurso incluye también al worker y a postgres del propio stack. Sin `API_TRUSTED_PROXY_CIDRS` en producción la API usa el peer Caddy para todos y todas las cuotas caen en un único bucket global (fail-closed, pero bloquea a todos tras 20 intentos), y la API emite un warning de arranque si escucha en una dirección no loopback sin CIDRs de confianza. No se implementa `CF-Connecting-IP` (decisión futura si se activa Cloudflare proxied).
- **Producción con Coolify/Traefik (investigación y decisión).** Fuentes oficiales consultadas: [Docker Compose en Coolify](https://coolify.io/docs/applications/builds/docker-compose), [Networking in Coolify](https://coolify.io/docs/core/networking-in-coolify), [Destinations](https://coolify.io/docs/core/networking/destinations/overview), [Servicios: networking](https://coolify.io/docs/services/configuration/networking), [Traefik overview](https://coolify.io/docs/core/networking/proxy/traefik/overview), [Caddy overview](https://coolify.io/docs/core/networking/proxy/caddy/overview), [Dominios](https://coolify.io/docs/core/networking/domains), [Variables de entorno](https://coolify.io/docs/applications/configuration/environment-variables) y [Aplicaciones ven la IP del gateway](https://coolify.io/docs/troubleshoot/applications/wrong-client-ip). Coolify despliega un Docker Compose de un repositorio Git (build pack Compose, Base Directory y Docker Compose Location) creando una red específica del recurso, añadiendo etiquetas de proxy gestionadas y conectando el proxy a las redes del recurso; por defecto Traefik (`coolify-proxy`) recibe 80/443, enruta por dominio a un puerto interno del servicio y resuelve TLS/ACME con Let's Encrypt (HTTP-01); Caddy también existe como proxy integrado, pero usamos el Caddy de la aplicación detrás de Traefik para mantener CSP/cabeceras/`handle_errors`. Coolify crea la red de destino `coolify` (attachable, con IPv4 y, si Docker puede, IPv6; sin subred universal documentada) y cada stack Compose usa por defecto su red de recurso; se puede activar «Connect to predefined network» para unir el stack a `coolify`, pero no se debe confiar en la subred compartida `coolify` para XFF porque otros recursos podrían falsificarlo; la confianza de Traefik debe ser la CIDR de la red del recurso (que incluye worker y postgres del propio stack) y la de `proxy_api` para Caddy. Coolify inyecta variables `${VAR}` del Compose en su UI de Environment Variables, con valores por defecto/requeridos, variables bloqueadas, compartidas y gestores de secretos; añade su propio `.env` al final del entorno de los servicios. Sobre IPs fijas: Coolify no documenta subred ni IP fija para Traefik en redes gestionadas/destinos (hay una petición abierta para ello); las redes personalizadas declaradas en el Compose usan el IPAM estándar de Docker (subred/IP estática posibles en Compose), pero Coolify añade además su red de recurso y advierte de conflictos si se intenta reproducir la red de destino, así que no se considera contrato garantizado y debe validarse en el Coolify real. Por eso producción no usa IP fija para la confianza de la API: usa la red dedicada `proxy_api` (solo Caddy+API) con CIDR acotada y confía en la CIDR de la red del recurso (donde está Traefik); `PROXY_TRUSTED_PROXY_CIDRS` se obtiene de la red del recurso real del servidor (no hay subred universal) y `API_TRUSTED_PROXY_CIDRS` incluye `PROXY_API_SUBNET` + la CIDR de esa red del recurso; nunca la red `coolify` compartida si el stack está conectado a ella. Queda pendiente validar en Coolify real que la subred de `proxy_api` y el orden de redes del deployable Compose sean los esperados, y provisionar los secretos de archivo `.env.secrets` (no están en Git) mediante el mecanismo de secretos/volumen que se elija.
- **Caddy de producción detrás de Traefik.** `Caddyfile.prod` escucha HTTP interno en `:8080` (`auto_https off`), sin ACME, sin dominio ni certificados: TLS y ACME los terminan Coolify/Traefik. Ambos Caddyfiles se hornean en la imagen del proxy y el de producción se selecciona con `PROXY_CONFIG=/etc/caddy/Caddyfile.prod`; no depende de un bind del repositorio en Coolify. Requiere `PROXY_TRUSTED_PROXY_CIDRS` con la CIDR de la red del recurso (separada por espacio si hay IPv4/IPv6; si falta, Caddy no confía en Traefik y no preserva XFF). Mantiene CSP, `nosniff`, Referrer-Policy, Permissions-Policy, `handle_errors`, sin `Server`/`Via` en `/api`, timeouts, límite de cuerpo y cache. `Strict-Transport-Security: max-age=31536000` se emite desde Caddy en producción: el tramo Traefik→Caddy es HTTP, pero el cliente recibe la respuesta por HTTPS a través de Traefik y Traefik reenvía la cabecera; no se emite en local.
- **Build multi-stage.** Etapa `web-build` con `node:26.14.0-alpine` fijado por tag y digest, `pnpm@12.26.0` fijado, `pnpm install --frozen-lockfile` y `pnpm build`; la imagen final copia `apps/web/dist` en `/srv` y el `Caddyfile` en `/etc/caddy/Caddyfile`. Vite usa `build.assetsInlineLimit: 0` para no incrustar fuentes `data:`; todas las fuentes quedan como archivos `/assets/*`. `index.html` y el fallback SPA se sirven con `Cache-Control: no-cache`; `/assets/*` (nombres con hash de Vite) con `public, max-age=31536000, immutable`. Las rutas que no son `/api/*` caen a `index.html`.
- **Cabeceras de seguridad.** `Content-Security-Policy`: `default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; font-src 'self'; connect-src 'self'; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'`. No se usa `'unsafe-inline'` ni `'unsafe-eval'`: la SPA no tiene scripts inline (Vite emite módulos externos), no usa atributos `style` inline y Plus Jakarta Sans se sirve desde fontsource en el propio bundle. `vite.config.ts` fija `build.assetsInlineLimit: 0` porque Vite incrustaba una fuente de Fontsource como `data:`; así todas las fuentes son archivos `/assets/*` y `font-src 'self'` se mantiene sin `data:`. Si en el futuro se necesita un estilo inline concreto, se evaluará antes `style-src-attr` acotado o hashes/nonces en lugar de abrir `style-src` entero. Se añaden `X-Content-Type-Options: nosniff`, `Referrer-Policy: no-referrer`, `Permissions-Policy` restrictiva (`camera=(), microphone=(), geolocation=(), payment=(), usb=()`) y se elimina la cabecera `Server`, así como `Via` en las respuestas de `/api`. `handle_errors` reaplica el mismo juego de cabeceras (y HSTS en producción) a los errores generados por Caddy, como 413, 404 y errores de handlers; los 431 y 400 de parseo HTTP los emite el servidor Go subyacente antes del router de Caddy y no pueden recibir cabeceras propias con `handle_errors` (tampoco envían `Server`).
- **Límites y timeouts.** `request_body max_size` usa `PROXY_MAX_BODY_BYTES` con valor por defecto 1048576 (1 MiB), alineado con `API_MAX_BODY_BYTES` que Compose pasa a la API y al proxy; la API admite hasta 8 MiB configurable y el proxy debe moverse con ella. Timeouts del servidor: lectura de cabeceras 5s, cuerpo 15s, escritura 30s, inactividad 60s; cabeceras máximas 32 KiB; en el transporte hacia la API, `dial_timeout` 5s, `response_header_timeout` 30s y `expect_continue_timeout` 5s. Un cuerpo por encima del límite se rechaza en el proxy con 413 antes de llegar a la API.
- **Endurecimiento del contenedor y red.** `read_only: true`, `cap_drop: [ALL]` (sin `NET_BIND_SERVICE` en local porque escucha en 8080), `no-new-privileges:true`, usuario `1000:1000`, `mem_limit: 128m`, `pids_limit: 128`, `/tmp` y `/config` en tmpfs, volumen `caddy_data` para `/data` y healthcheck con `curl` contra `/`. El `proxy` se conecta a `amuniva`, `proxy_api` y `host_access`: esta última es necesaria para publicar el puerto en loopback desde Compose y le da salida a internet, el mismo tradeoff aceptado para la API y Mailpit (una red `internal` aislada no publica puertos en el host en esta versión de Docker/Compose). Se acepta solo en local/desarrollo; en producción se revisará firewall y red de ingreso dedicada.
- **Staging (APROBADO por el usuario el 2026-12-18).** Se aprueba staging ligero bajo demanda en `staging.amuniva.com`, aislado de producción, adaptado a Coolify: otro proyecto o entorno de Coolify con su propio recurso Compose, base PostgreSQL, volúmenes, secretos, correo y dominio propios; datos sintéticos; `X-Robots-Tag: noindex` mediante la opción de dominio de Coolify; acceso restringido (Basic Auth o allowlist); nunca compartiendo base, secretos ni volumen con producción. Si producción y staging comparten VPS con Coolify, cada uno debe usar una `PROXY_API_SUBNET` distinta y CIDRs de confianza propias. Queda pendiente de ejecución, no desplegado.
- **Producción y verificación pendientes.** El despliegue en VPS con Coolify, DNS de `amuniva.com`, TLS/ACME real de Traefik, provisión de secretos, validación de CIDRs de Traefik/`proxy_api`, `testssl.sh` y su evidencia quedan pendientes de ejecución (runbook doc 07). `www.amuniva.com` no está configurado: si se decide publicar, añadir dominio/DNS y redirección en Coolify de forma explícita.
- **Riesgos y pendientes conocidos.** (1) Validar en Coolify real la subred de `proxy_api`, la conectividad Traefik→Caddy y los CIDR que se configuren; si Cloudflare proxied se activa delante de Traefik, habrá que revisar la cadena de proxies y decidir sobre `CF-Connecting-IP`/IP real (hoy no se implementa). Las cuotas por IP siguen siendo en memoria y por instancia de API. (2) El Compose sigue publicando puertos en loopback para desarrollo; en producción hay que retirar explícitamente los `ports:` de `api` y `proxy` con un override/Compose de Coolify y verificar que el deployable no los publica (Coolify recomienda no publicar `ports:` salvo necesidad). (3) Los secretos de archivo `.env.secrets` no están en Git; falta definir su provisión en Coolify. (4) Traefik/coolify pueden tener IPv4 e IPv6; incluir las CIDR reales de la **red del recurso** (no la red compartida `coolify` si «Connect to predefined network» está activo) en `PROXY_TRUSTED_PROXY_CIDRS` y `API_TRUSTED_PROXY_CIDRS`. Verificar con `docker network inspect` que la red del recurso no es la compartida y revisar que el proxy de Coolify no tenga `forwardedHeaders.insecure`.

## ADR-034 — Presupuestos mensuales por espacio (AMU-034/035/036)

**Estado:** Aprobado (2026-12-18, por el usuario).

- El titular administra el presupuesto de su espacio personal en `planning`. La clave de negocio es espacio y mes civil (`YYYY-MM`). En PostgreSQL se guarda el primer día como `date` para reutilizar los rangos de fechas efectivas y ordenar los meses sin conversiones de zona horaria. La zona IANA del perfil determina el mes actual al validar el alta. El modelo referencia tipo y moneda del espacio para una futura extensión a hogares.
- Cada mes se crea explícitamente, hasta 60 meses atrás y 12 adelante del mes actual, inclusive. La copia toma las asignaciones de categorías activas y el tope del último presupuesto anterior, aunque haya meses intermedios sin presupuesto. Sin origen crea un presupuesto sin asignaciones. Un tope explícito prevalece sobre el copiado. Las asignaciones existentes sobreviven al archivo de su categoría y siguen siendo editables y eliminables. Copiar una asignación crearía una nueva, por lo que las archivadas se omiten.
- El gasto se calcula con la categoría vigente de los movimientos `EXPENSE` del espacio, incluidas las compras con tarjeta. Una reversión completa anula el gasto del mes del original, independientemente de cuándo se registró. Ingresos, transferencias, pagos de tarjeta y aperturas quedan fuera. El gasto sin categoría o sin asignación integra el total y se muestra también como gasto sin presupuesto.
- El tope total es opcional e independiente de las asignaciones. Cuando existe, el disponible total es el tope menos el gasto total. La suma de asignaciones puede superarlo y activa `allocationsExceedTotal`. Los disponibles pueden ser negativos. Los disponibles y gastos de un mes jamás se trasladan al siguiente.
- La eliminación borra el presupuesto y sus asignaciones. Los cambios efectivos se auditan en la transacción con los identificadores del presupuesto, espacio, actor y solicitud. La creación reserva su clave idempotente en la misma transacción. Una repetición devuelve los metadatos vigentes del mismo presupuesto y, tras eliminarlo, devuelve 404 durante la vigencia de la clave.
- La migración 00019 permite Down en bases vacías de desarrollo y CI. Si existe un presupuesto o quedan eventos de auditoría presupuestaria, el Down falla atómicamente. En un despliegue se revierte el código y se conserva el esquema. Cualquier corrección de esquema se aplica con una migración hacia adelante. Para recuperar datos se usa un respaldo verificado en una instancia aislada.

## ADR-035 — Corrección del saldo inicial (AMUNI-135)

**Estado:** Aprobado 2026-12-18.

- El titular activo del espacio personal puede corregir el saldo inicial de una cuenta activa hasta que tenga un movimiento visible, incluso si ese movimiento se revierte. La búsqueda incluye ambos lados de transferencias y pagos de tarjeta.
- La corrección usa un POST contable dedicado con idempotencia. El PATCH de cuenta conserva su función de editar metadatos. El replay devuelve la cuenta actual y no añade otro asiento ni evento. El hash incluye espacio, cuenta e importe normalizado.
- Una fachada SQL bloquea la cuenta financiera, comprueba su historial y revierte la apertura vigente con una referencia al asiento original. Para un valor positivo contabiliza una apertura frente a `OPENING_EQUITY`; al corregir a cero solo escribe la reversión. Una apertura desde cero crea directamente el nuevo asiento.
- Se descartaron mutar el asiento original y archivar o recrear la cuenta porque perderían la trazabilidad del saldo o la continuidad del recurso. Se eligió una reversión enlazada en lugar de un ajuste por diferencia para identificar la apertura vigente y conservar la historia completa.
- La reversión, la nueva apertura si corresponde, la auditoría con ambos importes y la referencia idempotente confirman juntas. Los importes se guardan en columnas restringidas a esa acción de auditoría y se excluyen de logs. El Down de 00021 se detiene de forma atómica si existen correcciones auditadas.

## ADR-036 — Obligaciones recurrentes y vínculo con movimientos

**Estado:** Aprobado 2026-12-18.

- El titular activo de un espacio personal configura importe esperado, calendario, estado, categoría de gasto y cuenta sugerida opcionales. El intervalo de 1 a 12 cubre ciclos comunes como el trimestre y hasta 12 semanas, meses o años según la frecuencia. Este tope acota la configuración inicial. El periodo que contiene la fecha de inicio ancla la cadencia. La semana empieza el lunes. Las fechas inicial y final son inclusivas. El día mensual se ajusta al último del mes y el 29 de febrero anual pasa al 28 cuando corresponde.
- **Enmienda 2026-12-18 (aprobada).** Las obligaciones activas recuperan vencimientos pendientes desde el mayor de la fecha inicial, el día siguiente a la cobertura ya materializada y hoy menos 366 días. La proyección termina en hoy + 90 días o en la fecha de fin si llega antes. El marcador de cobertura incluye los días evaluados sin vencimientos y se actualiza con las inserciones en la misma transacción. Listar aplica la recuperación cuando el rango intersecta la ventana, incluso si está completamente en el pasado. Las reglas ya cubiertas se excluyen antes de adquirir bloqueos de fila; si todas están cubiertas, listar no bloquea obligaciones ni inserta vencimientos. La pausa y el archivo no recuperan fechas. Al reanudar una pausa, la proyección comienza en el día actual. La fecha de hoy sale de la zona IANA del perfil y se opera con fechas civiles para evitar desplazamientos por horario de verano. Los vencimientos materializados siguen disponibles fuera de la ventana.
- La pausa suspende la generación y conserva los vencimientos existentes. El archivo es terminal y retira los pendientes posteriores a hoy. Un PATCH que repite los valores de una obligación archivada, incluido `null` cuando el campo ya era `null`, conserva el recurso y devuelve 204. Un cambio efectivo devuelve 409. Un cambio de regla descarta solo los pendientes posteriores a hoy que quedan fuera de la nueva proyección. Una fecha pendiente que coincide conserva su ID y su importe individual ajustado. Cambiar el importe base actualiza los pendientes posteriores a hoy que conservan el valor de la obligación. Pagados y omitidos conservan su historial.
- El alta, la materialización, los ajustes, la omisión y los vínculos con movimientos existentes operan sobre planificación. El pago directo crea un `EXPENSE` normal y lo vincula en una transacción con la clave idempotente y la auditoría. Los presupuestos cuentan ese gasto una vez. Un movimiento vigente de tipo `EXPENSE` o `CARD_PAYMENT` del mismo espacio y moneda puede pagar un solo vencimiento, aunque su cuenta esté archivada. El importe real se lee del movimiento; revertirlo exige reactivar las cuentas archivadas según ADR-030.
- Vincular y revertir bloquean el movimiento antes del vencimiento. La reversión toma primero los bloqueos compartidos de cuentas según el orden de movimientos y, antes de contabilizar, devuelve el vencimiento a `PENDING` y audita ambos identificadores. El pago directo bloquea el vencimiento antes de crear su movimiento nuevo. Desvincular conserva el movimiento y permite vincularlo de nuevo con otra clave. La regla futura de gastos compartidos de ADR-032 sigue vigente.
- **Enmienda 2026-12-18 (pago y vínculo visible).** El pago directo admite `description` opcional con la misma validación que los movimientos (gráficos, NFC, recortada, 1–500 caracteres); si falta, usa el nombre de la obligación. La descripción normalizada entra en el hash de idempotencia y nunca se registra en logs. El listado y el detalle de movimientos exponen `obligationPayment: { occurrenceId, obligationId, obligationName, dueDate } | null`, resuelto con LEFT JOIN acotado por espacio sobre el índice único de vencimiento por movimiento, sin ampliar la autorización de la ruta. El enum `ErrorCode` del contrato incluye `OBLIGATION_STATE_CONFLICT`.
- El Down de 00023 se usa en desarrollo y CI vacíos. La presencia de obligaciones o sus eventos de auditoría impide el Down atómicamente. En despliegues con datos se conserva el esquema y se corrige hacia adelante. Si hay que revertir el código, se debe conservar el paso que reabre vencimientos antes de permitir reversiones de movimientos.

## ADR-037 — Recordatorios in-app de obligaciones (AMU-041)

**Estado:** Aprobado 2026-12-18 (alcance de AMU-041).

- Un recordatorio es la vista de un vencimiento `PENDING` de una obligación `ACTIVE` con recordatorio habilitado cuando, en la fecha civil de hoy de la zona IANA del perfil, `today >= due_date - reminder_days`. Los vencimientos atrasados (`due_date < today`) también aparecen, primero y marcados como `overdue`, con `daysUntilDue` negativo. Se deriva al leer; no hay outbox, email ni push en el MVP. La lectura reutiliza la materialización perezosa de obligaciones activas con piso de 366 días y horizonte de 30 días, el máximo de antelación configurable.
- El estado del recordatorio vive en dos columnas del propio vencimiento: `reminder_dismissed_at` y `reminder_snoozed_until` (fecha civil). Se descartó una tabla separada porque la relación es 1:0..1 con el vencimiento, comparte su transacción y su borrado al regenerar vencimientos pendientes evita recordatorios fantasma. Editar la regla elimina los pendientes futuros fuera de la nueva proyección y crea los nuevos con el estado limpio. Pagar u omitir cambia el estado y lo saca de la lista sin tocar el libro mayor. Una reversión que reabre la ocurrencia a `PENDING` limpia ambos campos en la misma sentencia, de modo que el recordatorio vuelve a aparecer.
- `POST .../reminders/{occurrenceId}/dismiss` fija el descarte de forma terminal mientras la ocurrencia siga pendiente; una reversión que la reabre lo reinicia. `POST .../reminders/{occurrenceId}/snooze` acepta únicamente `{ "days": 1..7 }`: la fecha objetivo es `today + days` en la zona del perfil y se rechaza con 400 si supera `due_date`. No se admite `until` libre para acotar la entrada. Por la misma regla, el UI solo ofrece posponer cuando el vencimiento es futuro; los atrasados o del día se descartan con «Entendido». Repetir descartar o posponer con los mismos datos deja el mismo estado; ambas operaciones son idempotentes y no exigen `Idempotency-Key`. Posponer un vencimiento ya descartado no lo revive. Ambas rutas solo aceptan una ocurrencia `PENDING` de una obligación `ACTIVE` con `reminder_enabled` y preferencia global activa; cualquier otro caso devuelve el mismo 404 que un recurso inexistente, sin escritura ni auditoría. No se comprueba la ventana de antelación en la mutación.
- La lista usa paginación keyset con cursor opaco, `pageSize` de 20 por defecto y máximo 100. Ordena por atrasados primero, luego `due_date` y `public_id`. El cursor liga el espacio autorizado, el día civil de hoy en la zona del perfil, `due_date` y el UUID público; un cursor manipulado, de otro espacio o de otro día devuelve 400 `VALIDATION_FAILED` en `cursor`, y la SQL siempre filtra por el espacio autorizado sin confiar en el cursor para autorización. `count` se calcula con una consulta separada sobre el mismo filtro para reflejar el total real; `nextCursor` es `null` en la última página. El frontend usa `useInfiniteQuery` con «Cargar más» y anuncio accesible.
- La preferencia global `users.reminders_enabled` (booleano, por defecto `true`) se expone y edita en `PATCH /api/v1/me/profile` como `remindersEnabled` y se audita como `PROFILE_CHANGED` desde el ADR-039. Desactivada, la API de recordatorios devuelve `{ reminders: [], count: 0 }` sin materializar ni listar, y el UI mantiene la campana en estado «desactivado» con la acción para reactivarla. Los cambios de un vencimiento (descartar/posponer) registran `OCCURRENCE_REMINDER_DISMISSED` y `OCCURRENCE_REMINDER_SNOOZED` solo cuando el estado cambia, siguiendo el patrón de auditoría de las mutaciones de vencimiento; los reintentos idempotentes no duplican eventos.
- Todas las rutas exigen sesión y titular activo del espacio personal. Accesos cruzados, espacios del hogar, UUID malformados o vencimientos ajenos devuelven 404. Los handlers y logs no incluyen nombres, importes ni cuerpos privados. La respuesta de lista incluye `occurrenceId`, `obligationId`, `obligationName`, `dueDate`, `expectedAmount` como string, `currency`, `overdue`, `daysUntilDue`, `count` y `nextCursor`.
- La migración 00024 añade las columnas y los grants mínimos por columna para `app_runtime`, amplía el CHECK de acciones de `audit_events` y deja `TestSchemaGrants` alineado. Su `Down` bloquea las tablas y aborta atómicamente si existe estado de recordatorio, una preferencia desactivada o eventos nuevos de auditoría; solo se usa en desarrollo/CI. En despliegues con datos se conserva el esquema y se corrige hacia adelante.
- El frontend muestra una campana en la barra superior con badge y nombre accesible con el conteo, abre un diálogo nativo con la lista, fecha relativa e importe, y acciones Pagar (diálogo existente de Pagos), Posponer y Entendido, enlace a «Ver todos los pagos» y el interruptor global. El diálogo devuelve el foco a la campana al cerrar, se cierra con Escape y respeta `prefers-reduced-motion`; sin estilos inline para la CSP. TanStack Query refresca al enfocar la ventana y cada cinco minutos, con `staleTime` de un minuto, e invalida el espacio financiero tras pagar, omitir, descartar, posponer o cambiar la preferencia global. La tarjeta de inicio resalta los próximos pagos con recordatorio activo sin duplicar la lista.

## ADR-038 — Rate limit por usuario en mutaciones autenticadas

**Estado:** Aprobado 2026-12-18 (petición del usuario).

- El limitador genérico de ventana fija vive en `internal/infra/ratelimit`, con límite, ventana, capacidad y reloj inyectables. `ratelimit.New` valida que límite, ventana y capacidad sean positivos y falla al construirse ante configuración inválida. Los límites de identidad conservan sus constantes y comportamiento (20 intentos por IP y 15 minutos, capacidad 4096, límites globales configurables); solo reutilizan el algoritmo y el helper común `httpx.WriteRateLimit`, que responde 429 `RATE_LIMITED` con `Retry-After`.
- Las mutaciones autenticadas se limitan por usuario tras `RequireSession` y antes de leer el cuerpo: clave = UUID interno del principal + grupo de ruta. `RequireSameOrigin` se ejecuta antes del limitador en todas las cadenas, de modo que una petición cross-origin no consume la cuota de la víctima. Un usuario no consume la cuota de otro ni comparte cubos entre grupos. El rechazo no escribe auditoría ni datos de dominio y no registra identificadores de usuario en logs.
- El limitador es en memoria y por proceso: se reinicia al desplegar y no se comparte entre réplicas. En el MVP hay un único proceso API en el VPS, por lo que el límite protege por instancia; si se escala horizontalmente habrá que revisar esta decisión o usar un almacén compartido.

| Grupo | Límite | Rutas autenticadas |
|---|---|---|
| `ledger` | 60/min | `POST /api/v1/spaces/{spaceId}/transactions`; `POST /api/v1/spaces/{spaceId}/transactions/{transactionId}/reversal`; `POST /api/v1/spaces/{spaceId}/accounts`; `POST /api/v1/spaces/{spaceId}/accounts/{accountId}/opening-balance-correction`; `POST /api/v1/spaces/{spaceId}/accounts/{accountId}/balance-adjustment` |
| `general` | 60/min | `POST /api/v1/auth/logout-all`; `PATCH /api/v1/me/profile`; `PATCH /api/v1/spaces/{spaceId}/accounts/{accountId}`; `POST .../accounts/{accountId}/archive`; `POST .../accounts/{accountId}/reactivate`; `PATCH /api/v1/spaces/{spaceId}/transactions/{transactionId}`; `POST/PATCH/DELETE /api/v1/spaces/{spaceId}/budgets...` y `PUT/DELETE .../budgets/{budgetId}/allocations/{categoryId}` |
| `obligations` | 60/min | `POST/PATCH/DELETE /api/v1/spaces/{spaceId}/obligations...`; `PATCH .../obligation-occurrences/{occurrenceId}`; `POST/DELETE .../link`; `POST .../pay`; `POST/DELETE .../skip` |
| `reminders` | 30/min | `POST .../reminders/{occurrenceId}/dismiss`; `POST .../reminders/{occurrenceId}/snooze` |

- Los grupos se comparten entre módulos mediante un registro por proceso que inyecta `registerRoutes`; así todas las rutas del mismo grupo consumen la misma cuota por usuario. Los límites por IP de identidad siguen protegiendo las rutas anónimas (registro, login, recuperación y verificación) y sus cuotas por sesión; la ruta autenticada de reenvío de verificación conserva su limitador de identidad existente. Todas las rutas autenticadas que declaran 429 en el contrato tienen limitador real, y un test de contrato exige 429 en toda mutación con `sessionCookie`.
- Las mutaciones de libro mayor cubren cualquier ruta que pueda escribir asientos: alta de movimiento, reversión, creación de cuenta con apertura, corrección de saldo inicial y ajuste de saldo. Las mutaciones generales cubren cuentas sin asiento, presupuestos, perfil, metadatos de movimiento, cierre de todas las sesiones y las rutas equivalentes del resto de módulos.

## ADR-039 — Perfil personal y avatar genérico (AMUNI-139)

**Estado:** Aprobado 2026-12-18.

- El avatar usa un icono SVG local opcional o las iniciales sobre verde de marca. El perfil prescinde de fotos y de la captura, almacenamiento o tratamiento de datos biométricos.
- El icono y el color se persisten por nombre validado en Go y PostgreSQL. Los colores de la paleta `skin` comparten tokens de fondo y primer plano con contraste AA y quedan disponibles para la tarjeta virtual (AMUNI-137).
- Se conservan idioma, zona IANA y recordatorios globales. El usuario puede guardar lunes o domingo como inicio de semana y una preferencia para ocultar importes al abrir. AMUNI-140 aplica la preferencia al abrir la web.
- Cada PATCH efectivo registra un único `PROFILE_CHANGED` en la misma transacción, sin valores de perfil. Los eventos por campo anteriores se conservan como historial.

## ADR-040 — Ajuste de saldo (conciliación) (AMUNI-136)

**Estado:** Aprobado 2026-12-18.

- El titular del espacio personal indica el saldo real de una cuenta activa que ya tiene movimientos. ADR-035 sigue rigiendo las cuentas sin movimientos visibles. Una cuenta archivada requiere reactivación y devuelve 409 `ACCOUNT_ARCHIVED`.
- Para activos, el saldo expresa fondos y un saldo negativo indica sobregiro cuando ADR-016 lo permite. Para tarjetas y otros pasivos, el valor positivo expresa deuda y el negativo expresa crédito a favor. El efectivo exige saldo no negativo.
- La fachada `adjust_financial_account_balance` bloquea primero la cuenta financiera con `FOR NO KEY UPDATE`, asegura la contrapartida y bloquea ambos saldos materializados con `FOR UPDATE` en orden ascendente de ID, el mismo orden de contabilización y reversión. Calcula saldo real menos saldo vigente según la clase. Si coincide devuelve 409 `BALANCE_UNCHANGED`. La contrapartida `BALANCE_ADJUSTMENT` es patrimonio interno separado de `OPENING_EQUITY`. Se crea perezosamente al primer ajuste válido por espacio, con el índice único de cuentas de sistema y sin backfill.
- El tipo visible `ADJUSTMENT` usa el tipo homónimo del libro mayor. El movimiento guarda la magnitud del ajuste y una nota opcional como descripción. La API deriva `adjustment.direction` de la partida inmutable de la cuenta y de su clase. El contraasiento presenta la dirección opuesta. Aparece en Actividad, admite reversión auditada y queda fuera de presupuestos y de los totales de ingresos y gastos. La auditoría del alta registra identificadores sin importes ni nota.
- La reserva idempotente, el asiento, el movimiento y su auditoría confirman juntos. Omitir la fecha deja un valor distinto en la huella que enviarla explícitamente, incluso si coincide con hoy. El patrón de OpenAPI conserva hasta dos decimales para USD. El Down de 00027 se protege ante datos de ajuste y en ese caso se corrige hacia adelante.

## Registro ADR

| ADR | Decisión | Estado |
|---|---|---|
| 001 | Monolito modular | Aprobado |
| 002 | API independiente de clientes | Aprobado |
| 003 | PostgreSQL fuente de verdad | Aprobado |
| 004 | Libro mayor doble entrada simplificado e inmutable | Aprobado |
| 005 | Frontend SPA: React + TypeScript + Vite, TanStack Router y TanStack Query, para web y consola; sin SSR (reemplaza Next.js) | Aprobado 2026-12-02 |
| 006 | Backend en **Go** con `net/http` de la librería estándar (reemplaza Express 5 + TS) | Aprobado 2026-12-02 |
| 007 | Acceso a datos con `sqlc` + `pgx`; migraciones SQL con `goose` (reemplaza Drizzle) | Aprobado 2026-12-02 |
| 008 | Autenticación propia en Go: Argon2id, sesiones opacas en PG, cookies, TOTP en consola | Aprobado 2026-12-02; diseño detallado pendiente (ver doc 05) |
| 009 | Proveedor de pagos: **Wompi El Salvador** (reemplaza a Paddle como candidato). Restricciones conocidas en doc 10 | Aprobado 2026-12-02; integración condicionada a confirmar con Wompi los puntos abiertos |
| 010 | Docker + Docker Compose | Aprobado |
| 011 | Worker Go + outbox en PG para MVP, mismo módulo que la API | Aprobado 2026-12-02 |
| 012 | Consola administrativa separada | Aprobado |
| 013 | PostgreSQL autogestionado sin Supabase en VPS inicial | Aprobado |
| 014 | Redis opcional, no requisito inicial | Recomendado |
| 015 | UUIDv7 público + BIGINT IDENTITY interno de alto volumen | Aprobado |
| 016 | Política de saldo negativo por tipo de cuenta (AMU-112) | Aprobado |
| 017 | Corrección de gasto compartido liquidado | Pendiente de especificación |
| 018 | Moneda inicial y soporte FX | Aprobado 2026-12-02: MVP solo USD (lanzamiento en El Salvador), sin FX; catálogo extensible para la expansión regional |
| 019 | Contrato HTTP en `api/openapi.yaml`; cliente TS generado (`openapi-typescript`) y consumido con TanStack Query; en Go, handlers con `net/http` y generación opcional de tipos (`oapi-codegen`, modo std-http) | Aprobado 2026-12-18; contrato y `packages/api-client` con check de divergencia en CI |
| 020 | Representación de dinero en Go: `int64` en unidades menores con aritmética que detecta desbordamiento, string decimal en JSON | Propuesto |
| 021 | Gasto compartido en el espacio personal: cada persona registra su parte como gasto; lo adelantado es cuenta por cobrar y lo adeudado cuenta por pagar. El hogar no tiene libro mayor en el MVP (doc 04) | Aprobado 2026-12-02 |
| 022 | Moneda del hogar frente a monedas personales de sus miembros | No aplica en MVP (todo USD); decidir antes de habilitar una segunda moneda |
| 023 | Categorías como dimensión de `financial_transactions`, no como cuentas del ledger; tres cuentas de sistema por espacio personal: OPENING_EQUITY (EQUITY), INCOME y EXPENSE. Recategorizar no exige reversión (doc 04) | Aprobado 2026-12-03 con INCOME y EXPENSE. Enmienda aprobada 2026-12-08: se añade OPENING_EQUITY |
| 024 | Contabilización mediante `post_journal_entry` y reversión mediante `reverse_journal_entry` (`SECURITY DEFINER`, grants mínimos), validación inmediata del balance y saldos materializados síncronos en `ledger_account_balances` con bloqueo ordenado (doc 04) | Aprobado 2026-12-03; aclaración aprobada 2026-12-08: solo el dueño ejecuta las funciones de asientos. `app_runtime` ejecuta las fachadas `record_financial_transaction` y `reverse_financial_transaction`, que derivan las partidas en SQL |
| 025 | Sin Row Level Security en el MVP: aislamiento por FKs compuestas, autorización en servicio y pruebas negativas; reevaluar si hay acceso a la BD fuera de la API (doc 03) | Aprobado 2026-12-03 |
| 026 | Plan de migraciones y herramientas de DB: goose con numeración secuencial, solo hacia adelante en producción, nunca al arrancar la app; roles `amuniva_owner`/`app_migrator`/`app_runtime`/`app_readonly`/`app_worker` y schema `amuniva` (doc 03, «Roles y privilegios» y «Política de migraciones»). Herramientas (goose, sqlc, golangci-lint, task) fijadas en un módulo aparte `backend/tools/go.mod` para no contaminar las dependencias de la app | Propuesto 2026-12-07 (DB-01) |
| 027 | PostgreSQL **19** (lanzado 2026-11-19) en lugar de 18 como versión mayor del proyecto, desde el inicio y antes de datos reales. Evaluación, aprovechamiento y riesgos en `docs/11-postgresql-19.md`. Obliga a fijar tag patch y a repetir en 19 las pruebas de ADR-024 | Aprobado 2026-12-07 (instrucción del titular); riesgo de versión .0 documentado |
| 028 | Autorización tipada (`AuthorizedSpace`) y límites de módulos impuestos por el compilador como refuerzo de ADR-025 (sin RLS); `depguard` cubre lo que el compilador no puede y checkpoint de RLS antes de la beta pública | Aprobado 2026-12-08 |
| 029 | Correo transaccional con Resend, idempotencia por evento y salida de red exclusiva del worker | Aprobado |
| 030 | Ciclo de vida de cuentas financieras personales | Aprobado |
| 031 | Sandbox local de correo con Mailpit y driver SMTP fail-closed solo en desarrollo | Aprobado 2026-12-18 |
| 032 | Edición auditada de categoría y descripción de movimientos confirmados | Aprobado 2026-12-18 por el usuario |
| 033 | Proxy Caddy con SPA y API en el mismo origen, CSP restrictiva, HSTS, IP de cliente desde proxies de confianza y despliegue con Coolify; staging aprobado 2026-12-18 | Aprobado 2026-12-18 para la parte local y staging; Propuesto para validación en Coolify real |
| 034 | Presupuestos mensuales, asignaciones por categoría y gasto neto del mes del original | Aprobado 2026-12-18 por el usuario |
| 035 | Corrección auditada del saldo inicial de cuentas activas sin movimientos | Aprobado 2026-12-18 |
| 036 | Obligaciones recurrentes y vínculo con movimientos | Aprobado 2026-12-18 |
| 037 | Recordatorios in-app derivados de vencimientos, estado en el vencimiento, snooze acotado y preferencia global | Aprobado 2026-12-18 |
| 038 | Rate limit en memoria por usuario en todas las mutaciones autenticadas, con grupos `ledger`, `general`, `obligations` y `reminders`, CSRF antes del limitador y relación con los límites por IP | Aprobado 2026-12-18 |
| 039 | Perfil personal, paleta por nombres y avatar genérico | Aprobado 2026-12-18 |
| 040 | Ajuste de saldo en cuentas con movimientos (AMUNI-136) | Aprobado 2026-12-18 |

## Herramientas Go (fijadas en DB-01)

- Versión de Go: `go 1.27.5` en `backend/go.mod`; con esa directiva el toolchain queda fijado (Go 1.27 elimina como redundante una línea `toolchain go1.27.5` idéntica). La imagen Docker debe usar la misma versión.
- Herramientas de desarrollo (`task`, `goose`, `sqlc`, `golangci-lint`, `govulncheck`): directivas `tool` en `backend/tools/go.mod` (módulo separado). Se ejecutan con `go tool -modfile=tools/go.mod <herramienta>` desde `backend/`; el Taskfile ya lo hace.
- Calidad: `gofmt`, `go vet`, `golangci-lint` (configuración en `backend/.golangci.yml`) y `govulncheck` (`task vulncheck`), todos ejecutados en CI.
- Pruebas: `go test -race`, PostgreSQL 19 real en el servicio `postgres_test` de Docker Compose, con conexiones `pgx` separadas en `READ COMMITTED` para concurrencia.
- Validación de entrada: funciones explícitas por DTO; evaluar `go-playground/validator` solo si reduce código sin ocultar reglas de dinero.
- Comandos de proyecto: `Taskfile.yml` en la raíz (`task --list`). Requiere el binario `task` en el PATH; se obtiene con `go install github.com/go-task/task/v3/cmd/task@<versión de backend/tools/go.mod>` o con el gestor de paquetes del sistema.
- `sqlc generate` y `sqlc diff` fallan mientras no existan consultas ni migraciones; empiezan a ser exigibles con DB-03.

## Criterios no funcionales

- Integridad: ninguna entrada contabilizada descuadrada, idempotencia y reversión.
- Privacidad: verificaciones cruzadas negativas, no exposición en logs/soporte.
- Recuperación: objetivos preliminares RPO 15 min y RTO 4 h **no garantizados** hasta implantar PITR y ensayarlos.
- Performance: medir con 1M y 10M partidas antes de optimizaciones como particionamiento.
- Disponibilidad: VPS único es punto único de falla explícito; no anunciar HA.
- Evolución: API versionada, migraciones auditadas y despliegues reversibles (sin suponer rollback simple de datos).
