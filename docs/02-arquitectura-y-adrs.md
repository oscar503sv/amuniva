# Arquitectura y registro de decisiones (ADR)

## Diagrama lógico

```mermaid
flowchart TB
  ROOT[amuniva.com] --> LANDING[Caddy estático independiente]
  WEB[app.amuniva.com · Web SPA React + Vite] --> PROXY[Proxy TLS + estáticos]
  CONSOLE[console.amuniva.com · Console SPA React + Vite] --> PROXY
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
  cmd/migrate                     goose y operaciones de servidor, incluidos bootstrap-console y console-recover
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
apps/landing                      HTML bilingüe generado en build (ADR-072)
apps/web                          React + Vite + TanStack Router/Query, TypeScript
apps/console                      consola React + Vite + TanStack (ADR-070)
packages/api-client               cliente TS generado desde api/openapi.yaml (AMU-107)
packages/ui                       sistema visual Amuniva
packages/design-tokens            tokens Soft Organic en CSS y TypeScript
pnpm-workspace.yaml               incluye apps/* y packages/*
infrastructure/docker             dockerfiles, compose, backup, runbooks
```

Los nombres exactos se fijan en DB-01; lo importante son los límites: el dominio no importa paquetes HTTP, `financialrules` no hace I/O y ningún módulo lee tablas de otro módulo sin pasar por su servicio. Cada módulo expone su API de servicio en el paquete raíz `internal/<módulo>`; sus paquetes privados (repositorio, internals del dominio) viven bajo `internal/<módulo>/internal/...`, de modo que la regla `internal` de Go impide que otro módulo los importe. Los handlers HTTP viven en `internal/<módulo>/httpapi`.

### Preferencia de idioma en la web

La web pública abre en español aunque el navegador use otro idioma. Un único parámetro `lang` con valor exacto `es` o `en` tiene prioridad sobre la elección manual guardada en el dispositivo. El selector del pie público y el de renovación legal guardan solo ese código en `localStorage`. Los enlaces, incluidas las invitaciones, conservan su idioma en `sessionStorage` para continuar en la misma pestaña cuando no hay una elección manual guardada. Si el almacenamiento está bloqueado, el enlace y el selector siguen funcionando durante la visita. El registro envía el idioma visible.

Al abrir la aplicación autenticada, usa `preferredLocale` del perfil. Un cambio desde el pie de la aplicación se aplica de inmediato en la interfaz y se confirma con `PATCH /api/v1/me/profile`. Si el guardado falla, la interfaz recupera el último idioma confirmado. La preferencia del perfil prevalece en la app y al abrir la invitación de hogar con sesión, y no se escribe en el almacenamiento del navegador. En «Perfil y preferencias» el selector se muestra una sola vez dentro del formulario y se guarda junto con el resto de los cambios. Los enlaces legales del pie abren el texto en el idioma seleccionado mediante el parámetro de consulta `lang` (ADR-069).

La renovación legal mantiene el título y la estructura pública mientras comprueba la sesión. Solo habilita el formulario tras confirmar la sesión en esa visita. Si falla una actualización posterior, conserva el formulario y su idioma, salvo que reciba un 401, que redirige al inicio de sesión. Usa el idioma de la cuenta para el documento, el formulario, la sección de seguridad y el pie. En esa pantalla una selección manual prevalece durante la revisión, se mantiene al cerrar sesión y se recuerda para otras visitas públicas sin modificar el perfil. Al confirmar un cambio de idioma en Perfil o en el pie de la aplicación autenticada, la SPA descarta las consultas financieras inactivas y actualiza las activas para mostrar los nombres vigentes.

La SPA divide el JavaScript por rutas y precarga sus módulos al enfocar o señalar enlaces. La navegación efectiva valida la sesión en `/app`. Los skeletons aparecen tras 175 ms de carga inicial y se conservan los datos visibles al actualizar en segundo plano.

AMUNI-141 organiza la navegación autenticada en «Dinero» y «Planificación». En escritorio la barra lateral cubre todo el documento y mantiene visible la navegación con desplazamiento interno. El menú del avatar está en la cabecera contextual tanto en escritorio como en móvil. Entre 768 y 1023 px presenta un riel de iconos. En móvil la cabecera compacta abre un `dialog` modal para la navegación. Las preferencias de colapso y apertura de grupos se guardan localmente como booleanos. El contador de Pagos observa la misma caché que la campana sin realizar consultas ni refrescos propios.

AMUNI-140 aplica el modo privacidad en la cabecera de escritorio y en la barra compacta móvil. El ajuste de `sessionStorage` prevalece sobre `hideAmountsByDefault` del perfil durante la sesión de la pestaña. El formateador común conserva el signo y la moneda y reemplaza la magnitud por cuatro puntos. En Mi espacio y Presupuestos se ocultan los importes y las proporciones del presupuesto, pero se conserva la etiqueta de estado con icono y texto. Es una ocultación visual. La API sigue enviando las cifras y los campos editables las conservan.

## Reglas de capas

`handler (net/http) -> application service -> domain -> repository (sqlc/pgx)`. Validación y autorización en servidor; ningún endpoint permite construir partidas arbitrarias. `transactions` coordina con `ledger` para registrar asientos dentro de la misma transacción `pgx.Tx`. `sharedexpenses` no lee sin autorización cuentas personales. El manejo de transacciones DB vive en la capa de aplicación, no en los handlers.

## ADR-016 — Saldos negativos por tipo de cuenta

**Estado:** Aprobado.

| Tipo de cuenta financiera | ¿Puede quedar con saldo negativo? |
|---|---|
| CASH | No. Se permite llegar exactamente a cero. |
| BANK | Sí, por sobregiro. |
| OTHER_ASSET | Sí, por sobregiro. |
| RECEIVABLE | No. Se permite llegar exactamente a cero; cobrar más de lo pendiente se rechaza. |
| CREDIT_CARD | Sí, un sobrepago deja un crédito a favor. |
| OTHER_LIABILITY | Sí, un sobrepago deja un crédito a favor. |
| LOAN | Sí, un sobrepago deja un crédito a favor (saldo a favor). |
| INFORMAL_DEBT | Sí, un sobrepago deja un crédito a favor (saldo a favor). |

PostgreSQL aplica la regla a todo asiento que afecte una cuenta CASH o RECEIVABLE, incluidas las transferencias y reversiones, bajo el bloqueo de la fila de saldo. Revertir un ingreso ya gastado puede exigir revertir primero los gastos posteriores. El saldo se interpreta como débitos menos créditos para activos y créditos menos débitos para pasivos.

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
5. **Reglas de depguard.** Las reglas de `backend/.golangci.yml` cubren lo que el compilador no puede: `financialrules` sin I/O, `net/http` solo en el transporte (`cmd/**`, `internal/infra/httpx/**`, `internal/<módulo>/httpapi/**`) y en los adaptadores de Resend y Wompi (ADR-029 y ADR-078), prohibición de ORMs y drivers legacy, y `dbgen` solo desde la capa de base de datos o los paquetes privados de un módulo.
6. **Pruebas negativas por endpoint.** Todo endpoint HTTP lleva pruebas de acceso cruzado (un usuario ajeno → 404/403), tabuladas sobre todos los endpoints.
7. **Checkpoint antes de la beta pública.** Reevaluar RLS en las tablas personales más sensibles (`financial_accounts`, `journal_entries`, `journal_postings`) como defensa en profundidad; añadirla después es incremental porque ya llevan `space_id`.

## ADR-029: correo transaccional con Resend

**Estado:** Aprobado.

- El worker usa la API HTTP de Resend por HTTPS con el cliente estándar de Go. La excepción de correo de `depguard` para `net/http` se limita a `internal/infra/email/resend/**`. El worker utiliza `egress` y es el único que monta la clave de envío.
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

**Estado:** Aprobado para la parte local y para la decisión de staging (2026-12-18, por el usuario); El Compose de producción está definido en ADR-046. El despliegue en VPS, la CIDR de la red del recurso, la red `proxy_api` y el TLS de Coolify se validaron en staging y producción el 2026-12-24 (detalle en doc 07). Falta la verificación externa con `testssl.sh`. La petición original se llamó ADR-032, pero ese número pasó a AMU-113; este ADR usa el 033.

- **Proxy elegido: Caddy 2.11.9.** Imagen oficial fijada por tag y digest (`caddy:2.11.9-alpine@sha256:003a97808e781aa9f7e75cc2f43d34d461099031faf5e20faefb9f61126836f0`). Se elige Caddy para servir la SPA, aplicar CSP/cabeceras y hacer de reverse proxy de `/api/*`; en producción queda detrás de Coolify/Traefik, que termina TLS y ACME. Alternativas consideradas: nginx (requiere más configuración y no aporta nada sobre Caddy aquí) y Traefik como proxy de aplicación (duplicaría el proxy de Coolify y complicaría la política de cabeceras/errores). No se necesita DNS-01 ni ACME en Caddy para producción.
- **Mismo origen y topología local.** El proxy sirve la SPA compilada de `apps/web` y hace de reverse proxy de `/api/*` hacia `api-internal:8080` (alias de `api` solo en la red interna `amuniva`, para que el peer directo de la API sea la IP de confianza del proxy). `/health/*` no se publica en Internet: el catch-all de la SPA no reenvía esas rutas a la API. En local, `proxy` pertenece al perfil por defecto, escucha HTTP en el puerto 8080 del contenedor y Compose lo publica solo en `127.0.0.1:${PROXY_HOST_PORT:-8448}`; no activa TLS ni HSTS para no emitir HSTS sobre HTTP local. El puerto 8080 de la API sigue publicado solo en loopback por el flujo de desarrollo actual (`task web:dev` usa Vite en `localhost:5173` con proxy hacia `127.0.0.1:8080`); en producción no debe publicarse. `API_ALLOWED_ORIGIN` y `WEB_BASE_URL` de desarrollo conservan `http://localhost:5173`; para el origen local del proxy (`http://localhost:8448`) la comprobación de mismo origen del navegador (`Sec-Fetch-Site: same-origin`) es suficiente, y en producción ambos deben fijarse al origen público HTTPS.
- **Red local e IP del cliente (H-1, L-B, L-C).** La red `amuniva` usa la subred `172.30.110.0/24` con `ip_range` `172.30.110.32/27` y `proxy` tiene la IP estática `172.30.110.10` fuera de ese rango dinámico; Docker no reserva la `.10`, por eso el `ip_range` la excluye y se verificó que ningún contenedor dinámico la recibe. Compose configura `API_TRUSTED_PROXY_CIDRS=172.30.110.10/32` (solo esa /32, nunca toda la subred que comparten API, worker, PostgreSQL y Mailpit). `API_TRUSTED_PROXY_CIDRS` es una lista separada por comas, vacía por defecto (comportamiento previo), se valida al arrancar y rechaza CIDR inválidas, `/0`, elementos vacíos y prefijos demasiado amplios (IPv4 < `/8` o IPv6 < `/32`, incluida la notación 4-in-6 revalidada después de `Unmap()`: `::ffff:0:0/96` y `::ffff:0:0/97` se rechazan). Para cambiar de red si choca con otra red del host se cambian a la vez `AMUNIVA_NETWORK_SUBNET`, `AMUNIVA_NETWORK_IP_RANGE`, `PROXY_INTERNAL_IP` y `API_TRUSTED_PROXY_CIDRS` (la IP del proxy no puede quedar dentro del `ip_range`); al aplicar este cambio de red hay que recrear la red local con `docker compose up`/`down` sin borrar volúmenes (ver doc 07). En producción no se depende de una IP fija: `proxy` y `api` comparten una red interna dedicada `proxy_api` (subred configurable `PROXY_API_SUBNET`, por defecto `172.30.111.0/24`, solo esos dos servicios) y `api` expone allí el alias `api-coolify`; la API confía en toda esa CIDR porque solo Caddy y la API están en ella, más la CIDR de la red del recurso del stack (donde Coolify une automáticamente a Traefik). El proxy conserva la .10 en `amuniva` para local; en producción la comunicación Caddy→API va por `api-coolify`.
- **IP del cliente y proxy de confianza (H-1).** La API ignora `X-Forwarded-For` si el peer directo no está en una CIDR de confianza; si lo está, recorre las entradas de derecha a izquierda descartando proxies confiables y toma la primera IP no confiable. Si la cabecera falta o está malformada, usa el peer. Todos los limitadores de autenticación y recuperación usan el mismo helper (`clientip.go`). En local no se configura `trusted_proxies` en Caddy. En producción, Caddy usa `servers { trusted_proxies static {$PROXY_TRUSTED_PROXY_CIDRS}; trusted_proxies_strict }`: solo si el peer directo es Traefik/Coolify conserva y aumenta el `X-Forwarded-For` recibido; fuera de esa CIDR lo sustituye por el peer directo. La cadena esperada es cliente → Traefik → Caddy → API y el XFF que llega a la API es `cliente, traefik` (o similar); por eso `API_TRUSTED_PROXY_CIDRS` en producción debe incluir la subred de `proxy_api` (Caddy) y la CIDR de la **red del recurso** del stack (donde está Traefik), acotada y nunca `/0`. `PROXY_TRUSTED_PROXY_CIDRS` debe ser esa misma CIDR de la red del recurso (Traefik se une automáticamente a ella), **no** la subred de la red compartida `coolify`: si el stack activa «Connect to predefined network», otro recurso conectado a `coolify` podría falsificar `X-Forwarded-For` y elegir su IP de cuota. La red del recurso incluye también al worker y a postgres del propio stack. Sin `API_TRUSTED_PROXY_CIDRS` en producción la API usa el peer Caddy para todos y todas las cuotas caen en un único bucket global (fail-closed, pero bloquea a todos tras 20 intentos), y la API emite un warning de arranque si escucha en una dirección no loopback sin CIDRs de confianza. No se implementa `CF-Connecting-IP` (decisión futura si se activa Cloudflare proxied).
- **Producción con Coolify/Traefik (investigación y decisión).** Fuentes oficiales consultadas: [Docker Compose en Coolify](https://coolify.io/docs/applications/builds/docker-compose), [Networking in Coolify](https://coolify.io/docs/core/networking-in-coolify), [Destinations](https://coolify.io/docs/core/networking/destinations/overview), [Servicios: networking](https://coolify.io/docs/services/configuration/networking), [Traefik overview](https://coolify.io/docs/core/networking/proxy/traefik/overview), [Caddy overview](https://coolify.io/docs/core/networking/proxy/caddy/overview), [Dominios](https://coolify.io/docs/core/networking/domains), [Variables de entorno](https://coolify.io/docs/applications/configuration/environment-variables) y [Aplicaciones ven la IP del gateway](https://coolify.io/docs/troubleshoot/applications/wrong-client-ip). Coolify despliega un Docker Compose de un repositorio Git (build pack Compose, Base Directory y Docker Compose Location) creando una red específica del recurso, añadiendo etiquetas de proxy gestionadas y conectando el proxy a las redes del recurso; por defecto Traefik (`coolify-proxy`) recibe 80/443, enruta por dominio a un puerto interno del servicio y resuelve TLS/ACME con Let's Encrypt (HTTP-01); Caddy también existe como proxy integrado, pero usamos el Caddy de la aplicación detrás de Traefik para mantener CSP/cabeceras/`handle_errors`. Coolify crea la red de destino `coolify` (attachable, con IPv4 y, si Docker puede, IPv6; sin subred universal documentada) y cada stack Compose usa por defecto su red de recurso; se puede activar «Connect to predefined network» para unir el stack a `coolify`, pero no se debe confiar en la subred compartida `coolify` para XFF porque otros recursos podrían falsificarlo; la confianza de Traefik debe ser la CIDR de la red del recurso (que incluye worker y postgres del propio stack) y la de `proxy_api` para Caddy. Coolify inyecta variables `${VAR}` del Compose en su UI de Environment Variables, con valores por defecto/requeridos, variables bloqueadas, compartidas y gestores de secretos; añade su propio `.env` al final del entorno de los servicios. Sobre IPs fijas: Coolify no documenta subred ni IP fija para Traefik en redes gestionadas/destinos (hay una petición abierta para ello); las redes personalizadas declaradas en el Compose usan el IPAM estándar de Docker (subred/IP estática posibles en Compose), pero Coolify añade además su red de recurso y advierte de conflictos si se intenta reproducir la red de destino, así que no se considera contrato garantizado y debe validarse en el Coolify real. Por eso producción no usa IP fija para la confianza de la API: usa la red dedicada `proxy_api` (solo Caddy+API) con CIDR acotada y confía en la CIDR de la red del recurso (donde está Traefik); `PROXY_TRUSTED_PROXY_CIDRS` se obtiene de la red del recurso real del servidor (no hay subred universal) y `API_TRUSTED_PROXY_CIDRS` incluye `PROXY_API_SUBNET` + la CIDR de esa red del recurso; nunca la red `coolify` compartida si el stack está conectado a ella. Queda pendiente validar en Coolify real que la subred de `proxy_api` y el orden de redes del deployable Compose sean los esperados, y el aprovisionamiento de los secretos persistentes definido en ADR-046.
- **Caddy de producción detrás de Traefik.** `Caddyfile.prod` escucha HTTP interno en `:8080` (`auto_https off`), sin ACME, sin dominio ni certificados: TLS y ACME los terminan Coolify/Traefik. Ambos Caddyfiles se hornean en la imagen del proxy y `compose.coolify.yaml` fija `/etc/caddy/Caddyfile.prod`; no depende de un bind del repositorio en Coolify. Requiere `PROXY_TRUSTED_PROXY_CIDRS` con la CIDR de la red del recurso (separada por espacio si hay IPv4/IPv6; si falta, Caddy no confía en Traefik y no preserva XFF). Mantiene CSP, `nosniff`, Referrer-Policy, Permissions-Policy, `handle_errors`, sin `Server`/`Via` en `/api`, timeouts, límite de cuerpo y cache. `Strict-Transport-Security: max-age=31536000` se emite desde Caddy en producción: el tramo Traefik→Caddy es HTTP, pero el cliente recibe la respuesta por HTTPS a través de Traefik y Traefik reenvía la cabecera; no se emite en local.
- **Build multi-stage.** Etapa `web-build` con `node:26.14.0-alpine` fijado por tag y digest, `pnpm@12.26.0` fijado, `pnpm install --frozen-lockfile` y `pnpm build`; la imagen final copia `apps/web/dist` en `/srv` y el `Caddyfile` en `/etc/caddy/Caddyfile`. Vite usa `build.assetsInlineLimit: 0` para no incrustar fuentes `data:`; todas las fuentes quedan como archivos `/assets/*`. `index.html` y el fallback SPA se sirven con `Cache-Control: no-cache`; `/assets/*` (nombres con hash de Vite) con `public, max-age=31536000, immutable`. Las rutas que no son `/api/*` caen a `index.html`.
- **Cabeceras de seguridad.** `Content-Security-Policy`: `default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; font-src 'self'; connect-src 'self'; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'`. No se usa `'unsafe-inline'` ni `'unsafe-eval'`: la SPA no tiene scripts inline (Vite emite módulos externos), no usa atributos `style` inline y Plus Jakarta Sans se sirve desde fontsource en el propio bundle. `vite.config.ts` fija `build.assetsInlineLimit: 0` porque Vite incrustaba una fuente de Fontsource como `data:`; así todas las fuentes son archivos `/assets/*` y `font-src 'self'` se mantiene sin `data:`. Si en el futuro se necesita un estilo inline concreto, se evaluará antes `style-src-attr` acotado o hashes/nonces en lugar de abrir `style-src` entero. Se añaden `X-Content-Type-Options: nosniff`, `Referrer-Policy: no-referrer`, `Permissions-Policy` restrictiva (`camera=(), microphone=(), geolocation=(), payment=(), usb=()`) y se elimina la cabecera `Server`, así como `Via` en las respuestas de `/api`. `handle_errors` reaplica el mismo juego de cabeceras (y HSTS en producción) a los errores generados por Caddy, como 413, 404 y errores de handlers; los 431 y 400 de parseo HTTP los emite el servidor Go subyacente antes del router de Caddy y no pueden recibir cabeceras propias con `handle_errors` (tampoco envían `Server`).
- **Límites y timeouts.** `request_body max_size` usa `PROXY_MAX_BODY_BYTES` con valor por defecto 1048576 (1 MiB), alineado con `API_MAX_BODY_BYTES` que Compose pasa a la API y al proxy; la API admite hasta 8 MiB configurable y el proxy debe moverse con ella. Timeouts del servidor: lectura de cabeceras 5s, cuerpo 15s, escritura 30s, inactividad 60s; cabeceras máximas 32 KiB; en el transporte hacia la API, `dial_timeout` 5s, `response_header_timeout` 30s y `expect_continue_timeout` 5s. Un cuerpo por encima del límite se rechaza en el proxy con 413 antes de llegar a la API.
- **Endurecimiento del contenedor y red.** `read_only: true`, `cap_drop: [ALL]` (sin `NET_BIND_SERVICE` en local porque escucha en 8080), `no-new-privileges:true`, usuario `1000:1000`, `mem_limit: 128m`, `pids_limit: 128`, `/tmp` y `/config` en tmpfs, volumen `caddy_data` para `/data` y healthcheck con `curl` contra `/`. El `proxy` se conecta a `amuniva`, `proxy_api` y `host_access`: esta última es necesaria para publicar el puerto en loopback desde Compose y le da salida a internet, el mismo tradeoff aceptado para la API y Mailpit (una red `internal` aislada no publica puertos en el host en esta versión de Docker/Compose). Se acepta solo en local/desarrollo; en producción se revisará firewall y red de ingreso dedicada.
- **Staging (APROBADO por el usuario el 2026-12-18).** Se aprueba staging ligero bajo demanda en `staging.amuniva.com`, aislado de producción, adaptado a Coolify: otro proyecto o entorno de Coolify con su propio recurso Compose, base PostgreSQL, volúmenes, secretos, correo y dominio propios; datos sintéticos; `X-Robots-Tag: noindex` mediante la opción de dominio de Coolify; acceso restringido (Basic Auth o allowlist); nunca compartiendo base, secretos ni volumen con producción. Si producción y staging comparten VPS con Coolify, cada uno debe usar una `PROXY_API_SUBNET` distinta y CIDRs de confianza propias. Queda pendiente de ejecución, no desplegado.
- **Producción y verificación pendientes.** El despliegue en VPS con Coolify, DNS de `app.amuniva.com` y `console.amuniva.com`, TLS/ACME real de Traefik, provisión de secretos, validación de CIDRs de Traefik/`proxy_api`, `testssl.sh` y su evidencia quedan pendientes de ejecución (runbook doc 07). `www.amuniva.com` no está configurado: si se decide publicar, añadir dominio/DNS y redirección en Coolify de forma explícita.
- **Riesgos y pendientes conocidos.** (1) Validar en Coolify real la subred de `proxy_api`, la conectividad Traefik→Caddy y los CIDR que se configuren; si Cloudflare proxied se activa delante de Traefik, habrá que revisar la cadena de proxies y decidir sobre `CF-Connecting-IP`/IP real (hoy no se implementa). Las cuotas por IP siguen siendo en memoria y por instancia de API. (2) El Compose local publica en loopback para desarrollo. En producción, verificar que el deployable de `compose.coolify.yaml` conserva la ausencia de `ports:`. (3) Validar el aprovisionamiento de secretos persistentes con ADR-046 en Coolify real. (4) Traefik/coolify pueden tener IPv4 e IPv6; incluir las CIDR reales de la **red del recurso** (no la red compartida `coolify` si «Connect to predefined network» está activo) en `PROXY_TRUSTED_PROXY_CIDRS` y `API_TRUSTED_PROXY_CIDRS`. Verificar con `docker network inspect` que la red del recurso no es la compartida y revisar que el proxy de Coolify no tenga `forwardedHeaders.insecure`.

## ADR-034 — Presupuestos mensuales por espacio (AMU-034/035/036)

**Estado:** Aprobado (2026-12-18, por el usuario).

- El titular administra el presupuesto de su espacio personal en `planning`. La clave de negocio es espacio y mes civil (`YYYY-MM`). En PostgreSQL se guarda el primer día como `date` para reutilizar los rangos de fechas efectivas y ordenar los meses sin conversiones de zona horaria. La zona IANA del perfil determina el mes actual al validar el alta. El modelo referencia tipo y moneda del espacio para una futura extensión a hogares.
- Cada mes se crea explícitamente, hasta 60 meses atrás y 12 adelante del mes actual, inclusive. La copia toma las asignaciones de categorías activas y el tope del último presupuesto anterior, aunque haya meses intermedios sin presupuesto. Sin origen crea un presupuesto sin asignaciones. Un tope explícito prevalece sobre el copiado. Las asignaciones existentes sobreviven al archivo de su categoría y siguen siendo editables y eliminables. Copiar una asignación crearía una nueva, por lo que las archivadas se omiten.
- Un mes pasado sin presupuesto se puede crear para comparar el gasto. La web indica que el mes ya terminó y destaca la vuelta al mes actual, en el espacio personal y en el hogar (aprobado por el usuario el 2026-12-24).
- El gasto se calcula con la categoría vigente de los movimientos `EXPENSE` del espacio, incluidas las compras con tarjeta y las condonaciones de cuentas por cobrar (ADR-042), y con `interest_minor + fees_minor` de `LOAN_PAYMENT` no revertidos (ADR-041). Una reversión completa anula el gasto del mes del original, independientemente de cuándo se registró. Ingresos, transferencias, pagos de tarjeta, aperturas, capital y desembolsos de préstamo quedan fuera. El gasto sin categoría o sin asignación integra el total y se muestra también como gasto sin presupuesto.
- El tope total es opcional e independiente de las asignaciones. Cuando existe, el disponible total es el tope menos el gasto total. La suma de asignaciones puede superarlo y activa `allocationsExceedTotal`. Los disponibles pueden ser negativos. Los disponibles y gastos de un mes jamás se trasladan al siguiente.
- La eliminación borra el presupuesto y sus asignaciones. Los cambios efectivos se auditan en la transacción con los identificadores del presupuesto, espacio, actor y solicitud. La creación reserva su clave idempotente en la misma transacción. Una repetición devuelve los metadatos vigentes del mismo presupuesto y, tras eliminarlo, devuelve 404 durante la vigencia de la clave.
- La migración 00019 permite Down en bases vacías de desarrollo y CI. Si existe un presupuesto o quedan eventos de auditoría presupuestaria, el Down falla atómicamente. En un despliegue se revierte el código y se conserva el esquema. Cualquier corrección de esquema se aplica con una migración hacia adelante. Para recuperar datos se usa un respaldo verificado en una instancia aislada.

## ADR-035 — Corrección del saldo inicial (AMUNI-135)

**Estado:** Aprobado 2026-12-18.

- El titular activo del espacio personal puede corregir el saldo inicial de una cuenta activa hasta que tenga un movimiento visible o actividad contable distinta de aperturas y sus correcciones, incluso si la operación se revierte. La búsqueda incluye ambos lados de transferencias y pagos de tarjeta, gastos compartidos, reembolsos y usos de metas (00061).
- La corrección usa un POST contable dedicado con idempotencia. El PATCH de cuenta conserva su función de editar metadatos. El replay devuelve la cuenta actual y no añade otro asiento ni evento. El hash incluye espacio, cuenta e importe normalizado.
- Una fachada SQL bloquea la cuenta financiera, comprueba su historial y revierte la apertura vigente con una referencia al asiento original. Para un valor positivo contabiliza una apertura frente a `OPENING_EQUITY`; al corregir a cero solo escribe la reversión. Una apertura desde cero crea directamente el nuevo asiento.
- Se descartaron mutar el asiento original y archivar o recrear la cuenta porque perderían la trazabilidad del saldo o la continuidad del recurso. Se eligió una reversión enlazada en lugar de un ajuste por diferencia para identificar la apertura vigente y conservar la historia completa.
- La reversión, la nueva apertura si corresponde, la auditoría con ambos importes y la referencia idempotente confirman juntas. Los importes se guardan en columnas restringidas a esa acción de auditoría y se excluyen de logs. El Down de 00021 se detiene de forma atómica si existen correcciones auditadas.

## ADR-036 — Obligaciones recurrentes y vínculo con movimientos

**Estado:** Aprobado 2026-12-18.

- El titular activo de un espacio personal configura importe esperado, calendario, estado, categoría de gasto y cuenta sugerida opcionales. El intervalo de 1 a 12 cubre ciclos comunes como el trimestre y hasta 12 semanas, meses o años según la frecuencia. Este tope acota la configuración inicial. El periodo que contiene la fecha de inicio ancla la cadencia. La semana empieza el lunes. Las fechas inicial y final son inclusivas. El día mensual se ajusta al último del mes y el 29 de febrero anual pasa al 28 cuando corresponde.
- **Enmienda 2026-12-18 (aprobada).** Las obligaciones activas recuperan vencimientos pendientes desde el mayor de la fecha inicial, el día siguiente a la cobertura ya materializada y hoy menos 366 días. La proyección termina en hoy + 90 días o en la fecha de fin si llega antes. El marcador de cobertura incluye los días evaluados sin vencimientos y se actualiza con las inserciones en la misma transacción. Listar aplica la recuperación cuando el rango intersecta la ventana, incluso si está completamente en el pasado. Las reglas ya cubiertas se excluyen antes de adquirir bloqueos de fila; si todas están cubiertas, listar no bloquea obligaciones ni inserta vencimientos. La pausa y el archivo no recuperan fechas. Al reanudar una pausa, la proyección comienza en el día actual. La fecha de hoy sale de la zona IANA del perfil y se opera con fechas civiles para evitar desplazamientos por horario de verano. Los vencimientos materializados siguen disponibles fuera de la ventana.
- **Enmienda 2026-12-20 (resumen de Pagos, aprobada).** El resumen y el listado comparten autorización y recuperación en la zona del perfil. Si cualquiera de los dos rangos intersecta la ventana, se extienden una sola vez las reglas activas sin cobertura, en orden de ID. Una consulta agrupa los pendientes por moneda y cuenta los atrasos. La web reutiliza el resumen durante 30 segundos e invalida la consulta tras escrituras. El selector de vínculos usa `obligationPayment` del historial de movimientos.
- La pausa suspende la generación y conserva los vencimientos existentes. El archivo es terminal y retira los pendientes posteriores a hoy. Un PATCH que repite los valores de una obligación archivada, incluido `null` cuando el campo ya era `null`, conserva el recurso y devuelve 204. Un cambio efectivo devuelve 409. Un cambio de regla descarta solo los pendientes posteriores a hoy que quedan fuera de la nueva proyección. Una fecha pendiente que coincide conserva su ID y su importe individual ajustado. Cambiar el importe base actualiza los pendientes posteriores a hoy que conservan el valor de la obligación. Pagados y omitidos conservan su historial.
- El alta, la materialización, los ajustes, la omisión y los vínculos con movimientos existentes operan sobre planificación. El pago directo crea un `EXPENSE` normal y lo vincula en una transacción con la clave idempotente y la auditoría. Los presupuestos cuentan ese gasto una vez. Un movimiento compatible vigente del mismo espacio y moneda puede pagar un solo vencimiento, aunque su cuenta esté archivada. El importe real se lee del movimiento; revertirlo exige reactivar las cuentas archivadas según ADR-030.
- Vincular y revertir bloquean el movimiento antes del vencimiento. La reversión toma primero los bloqueos compartidos de cuentas según el orden de movimientos y, antes de contabilizar, devuelve el vencimiento a `PENDING` y audita ambos identificadores. El pago directo bloquea el vencimiento antes de crear su movimiento nuevo. Desvincular conserva el movimiento y permite vincularlo de nuevo con otra clave. La regla futura de gastos compartidos de ADR-032 sigue vigente.
- **Enmienda 2026-12-18 (pago y vínculo visible).** El pago directo admite `description` opcional con la misma validación que los movimientos (gráficos, NFC, recortada, 1–500 caracteres); si falta, usa el nombre de la obligación. La descripción normalizada entra en el hash de idempotencia y nunca se registra en logs. El listado y el detalle de movimientos exponen `obligationPayment: { occurrenceId, obligationId, obligationName, dueDate } | null`, resuelto con LEFT JOIN acotado por espacio sobre el índice único de vencimiento por movimiento, sin ampliar la autorización de la ruta. El enum `ErrorCode` del contrato incluye `OBLIGATION_STATE_CONFLICT`.
- **Enmienda 2026-12-18 (préstamos, ADR-041).** La obligación admite `loanAccountId` opcional, FK compuesta al espacio y limitado a cuentas `LOAN` o `INFORMAL_DEBT` activas del mismo espacio. `POST .../obligation-occurrences/{occurrenceId}/loan-payment` contabiliza un `LOAN_PAYMENT` contra ese préstamo y marca el vencimiento pagado en la misma transacción e idempotencia, con descripción opcional que si falta usa el nombre de la obligación. `transactions.LockObligationPayment` admite movimientos `LOAN_PAYMENT`; vincular, desvincular y revertir funcionan como con gastos, y revertir el pago reabre el vencimiento.
- **Enmienda 2026-12-19 (tarjeta, AMUNI-144).** La obligación admite `cardAccountId` opcional, FK compuesta al espacio, trigger que exige una cuenta `CREDIT_CARD` del mismo espacio y CHECK que lo hace excluyente con `loanAccountId`; Go valida en alta y edición que la tarjeta esté activa y devuelve 404/400 como con `loanAccountId`. `POST .../obligation-occurrences/{occurrenceId}/card-payment` acepta `{accountId, amount, effectiveDate?, description?}`, contabiliza un `CARD_PAYMENT` hacia la tarjeta de la obligación y marca el vencimiento pagado en la misma transacción e idempotencia, con la misma validación de origen activo `ASSET`, grupo `ledger`, CSRF antes del limitador e `transactions.LockObligationPayment` ampliado a `CARD_PAYMENT`. Cada ocurrencia y recordatorio expone `cardInstallmentsDue`: suma determinista de cuotas no revertidas de esa tarjeta que vencen en el mismo mes civil que `dueDate` (factor común en `financialrules/loan`, sin `float64` y cargado por página en una sola consulta acotada por espacio); es `null` si no hay tarjeta o cuotas ese mes. La obligación de tarjeta muestra las cuotas como mínimo comprometido del mes sin alterar libro ni presupuesto y sin modificar el importe esperado. La migración `00032_obligation_card_account.sql` se protege en su Down si existen obligaciones con tarjeta. El detalle de una cuenta `CREDIT_CARD` expone `paymentObligationId` con la obligación `ACTIVE` ligada a esa tarjeta (si hay varias, la de menor id interno), para que la UI decida la acción sin depender de una página del listado.
- **Enmienda 2026-12-20 (tipo de pago).** `/pay` solo admite obligaciones sin `cardAccountId` ni `loanAccountId`. Dentro de la transacción idempotente bloquea la obligación (FOR SHARE) antes del vencimiento, con el mismo orden que las ediciones de calendario, y rechaza tarjetas, préstamos y deudas informales con 422 `OBLIGATION_PAYMENT_TYPE_MISMATCH` sin crear asiento. Esta validación precede a la de estado: repetir `/pay` sobre un vencimiento especial ya pagado devuelve 422, no 409. Vincular un movimiento existente sigue siendo conciliación y no contabiliza. La web resuelve la obligación por ID antes de mostrar cualquier formulario de pago.
- **Enmienda aprobada el 2026-12-20 por el usuario (vínculo por tipo y destino).** Para vincular se bloquea primero la obligación, luego el movimiento y finalmente el vencimiento. Una obligación ordinaria admite únicamente `EXPENSE`, incluida una compra con tarjeta. Con `cardAccountId` se exige `CARD_PAYMENT` a esa tarjeta. Con `loanAccountId` se exige `LOAN_PAYMENT` a ese préstamo o deuda informal. Una discrepancia devuelve 422 `OBLIGATION_PAYMENT_TYPE_MISMATCH` y revierte la reserva. Los vínculos anteriores se conservan. La web consulta la obligación por ID y filtra los candidatos por tipo y destino.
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
| `ledger` | 60/min | `POST /api/v1/spaces/{spaceId}/transactions`; `POST /api/v1/spaces/{spaceId}/transactions/{transactionId}/reversal`; `POST /api/v1/spaces/{spaceId}/accounts`; `PATCH /api/v1/spaces/{spaceId}/accounts/{accountId}/loan`; `POST /api/v1/spaces/{spaceId}/accounts/{accountId}/loan/payments`; `POST /api/v1/spaces/{spaceId}/accounts/{accountId}/loan/disbursements`; `POST /api/v1/spaces/{spaceId}/accounts/{accountId}/opening-balance-correction`; `POST /api/v1/spaces/{spaceId}/accounts/{accountId}/balance-adjustment`; `PATCH /api/v1/spaces/{spaceId}/accounts/{accountId}/receivable`; `POST /api/v1/spaces/{spaceId}/accounts/{accountId}/receivable/collections`; `POST /api/v1/spaces/{spaceId}/accounts/{accountId}/receivable/lendings`; `POST /api/v1/spaces/{spaceId}/obligation-occurrences/{occurrenceId}/loan-payment`; `POST /api/v1/spaces/{spaceId}/obligation-occurrences/{occurrenceId}/card-payment` |
| `general` | 60/min | `POST /api/v1/auth/logout-all`; `PATCH /api/v1/me/profile`; `PATCH /api/v1/spaces/{spaceId}/accounts/{accountId}`; `POST .../accounts/{accountId}/archive`; `POST .../accounts/{accountId}/reactivate`; `PATCH /api/v1/spaces/{spaceId}/transactions/{transactionId}`; `POST/PATCH/DELETE /api/v1/spaces/{spaceId}/budgets...` y `PUT/DELETE .../budgets/{budgetId}/allocations/{categoryId}`, además de las escrituras de `.../household-budgets` (ADR-064) |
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

- El titular del espacio personal indica el saldo real de una cuenta activa que ya tiene movimientos. ADR-035 sigue rigiendo las cuentas sin actividad ajena a la apertura y sus correcciones. Una cuenta archivada requiere reactivación y devuelve 409 `ACCOUNT_ARCHIVED`.
- Para activos, el saldo expresa fondos y un saldo negativo indica sobregiro cuando ADR-016 lo permite. Para tarjetas y otros pasivos, el valor positivo expresa deuda y el negativo expresa crédito a favor. El efectivo exige saldo no negativo.
- La fachada `adjust_financial_account_balance` bloquea primero la cuenta financiera con `FOR NO KEY UPDATE`, asegura la contrapartida y bloquea ambos saldos materializados con `FOR UPDATE` en orden ascendente de ID, el mismo orden de contabilización y reversión. Calcula saldo real menos saldo vigente según la clase. Si coincide devuelve 409 `BALANCE_UNCHANGED`. La contrapartida `BALANCE_ADJUSTMENT` es patrimonio interno separado de `OPENING_EQUITY`. Se crea perezosamente al primer ajuste válido por espacio, con el índice único de cuentas de sistema y sin backfill.
- El tipo visible `ADJUSTMENT` usa el tipo homónimo del libro mayor. El movimiento guarda la magnitud del ajuste y una nota opcional como descripción. La API deriva `adjustment.direction` de la partida inmutable de la cuenta y de su clase. El contraasiento presenta la dirección opuesta. Aparece en Actividad, admite reversión auditada y queda fuera de presupuestos y de los totales de ingresos y gastos. La auditoría del alta registra identificadores sin importes ni nota.
- La reserva idempotente, el asiento, el movimiento y su auditoría confirman juntos. Omitir la fecha deja un valor distinto en la huella que enviarla explícitamente, incluso si coincide con hoy. El patrón de OpenAPI conserva hasta dos decimales para USD. El Down de 00027 se protege ante datos de ajuste y en ese caso se corrige hacia adelante.

## ADR-041 — Préstamos y otras deudas (AMUNI-138)

**Estado:** Aprobado 2026-12-18.

- **Catálogo de cuentas.** Se añaden los tipos `LOAN` (préstamo formal) e `INFORMAL_DEBT` (deuda informal), ambos de clase `LIABILITY`. Se conserva `OTHER_LIABILITY`; `INCOME`, `TRANSFER` y `CARD_PAYMENT` siguen rechazando pasivos. El selector de cuentas de la UI para gastos ordinarios excluye `LOAN` e `INFORMAL_DEBT`; la API sigue aceptando un `EXPENSE` genérico con cuenta primaria de préstamo como cargo explícito (por ejemplo interés capitalizado): la fachada SQL de movimientos no lo bloquea.
- **Metadatos `amuniva.loan_details`.** Relación 1:1 con `financial_accounts`, FK compuestas por espacio y tipo. `creditor` (1–120 normalizado) y `original_minor` (1..10^14) son obligatorios. Para `LOAN` también los son `annual_rate_e4` (tasa anual «%» × 10^4, 0..9 999 999, es decir hasta 999.9999 %, representada en JSON como string decimal de hasta 4 decimales), `term_months` (1..600), `payment_day` (1..31; en meses cortos se usa el último día) y `start_date`; `installment_minor` es opcional y positivo. Para `INFORMAL_DEBT` todos los opcionales admiten `NULL` (tasa ausente = sin interés). El alta de cuenta acepta `loan: {creditor, originalAmount, annualRate?, termMonths?, installment?, paymentDay?, startDate?, disbursementAccountId?}`. Si se indica `disbursementAccountId` (cuenta activa `ASSET` del espacio), `openingBalance` debe ser cero, no se contabiliza apertura y en la misma transacción se registra un `LOAN_DISBURSEMENT` por `originalAmount`; si no, la apertura `OPENING` existente representa la deuda vigente. `PATCH .../loan` edita metadatos con `LOAN_DETAILS_UPDATED` auditado sin valores solo en cambios efectivos.
- **Movimientos y contabilización.** Se añaden `LOAN_PAYMENT` y `LOAN_DISBURSEMENT` a los CHECK de tipos de asiento y movimientos, con `other_account_id` obligatorio apuntando al préstamo. La fachada `SECURITY DEFINER` `amuniva.record_loan_movement` valida titularidad, cuentas activas por clase (activo pagador/receptor y pasivo `LOAN`/`INFORMAL_DEBT`), categoría `EXPENSE` activa del espacio y bloquea las cuentas `FOR SHARE` en orden ascendente; contabiliza con `write_journal_entry` (bloqueos de saldos en orden ascendente) y omite piernas en cero. `LOAN_PAYMENT` debita el pasivo por capital, debita la cuenta de sistema `EXPENSE` por interés y cargos, y acredita el activo por el total; total entre 1 y 10^14 calculado en `numeric`. `LOAN_DISBURSEMENT` debita el activo y acredita el pasivo, sin categoría, y no es ingreso. `loan_payment_details` guarda el desglose y la categoría `EXPENSE` (la FK de `financial_transactions` no admite categoría en `LOAN_PAYMENT`), es inmutable y solo `app_runtime` la lee; la escritura ocurre en la fachada. `Movement` expone `loanPayment: {principal, interest, fees, categoryId}` en `LOAN_PAYMENT` y en su `REVERSAL`. La reversión completa existente invierte las líneas, conserva el enlace y, si había vencimiento, lo reabre.
- **Gastos, presupuestos y saldos.** Las agregaciones de gasto y `GetBudgetBreakdown` suman únicamente `interest_minor + fees_minor` de `LOAN_PAYMENT` no revertidos con la categoría del detalle; capital y desembolsos nunca cuentan como gasto ni ingreso. El filtro de historial por categoría encuentra `LOAN_PAYMENT` por la categoría del detalle. No se rechaza que el capital supere la deuda vigente: el saldo del pasivo puede quedar a favor (negativo) como en tarjetas; la UI lo muestra como «saldo a favor».
- **Cálculos deterministas.** Tasa y amortización viven en `internal/financialrules/loan` con `big.Rat`/`big.Int`, nunca `float64`: interés mensual `round_half_up(pendiente × tasa/12)`, tasa `NULL` = 0; cuota configurada o francesa `P·r/(1−(1+r)^−n)` con `n` = cuotas restantes según `start_date`/`term_months` (mínimo 1); capital = `min(cuota − interés, pendiente)` nunca negativo; cargos sugeridos 0. `GET .../loan` resume saldo pendiente del libro mayor, `% pagado` con 2 decimales acotado 0–100, totales pagados no revertidos, cuotas restantes estimadas, próxima fecha de pago y cuota sugerida. `.../loan/suggestion?date=` y `.../loan/schedule` (máximo 600 filas) son informativos y no escriben en el libro mayor.
- **API, idempotencia y límites.** Se añaden las rutas de cuentas `GET/PATCH .../loan`, `GET .../loan/suggestion`, `GET .../loan/schedule`, `POST .../loan/payments` y `POST .../loan/disbursements`, más `POST .../obligation-occurrences/{occurrenceId}/loan-payment`. Todas exigen titularidad del espacio personal y sesión; accesos cruzados a préstamo, cuenta pagadora, categoría u obligación devuelven 404. Las mutaciones usan CSRF/same-origin, el grupo `ledger` de ADR-038 (60/min por usuario) e idempotencia obligatoria en `POST` con la tabla existente; omitir `effectiveDate` y enviarlo explícitamente produce huellas distintas como en ADR-040. Un conflicto transitorio de PostgreSQL (`40P01`, `40001`, `55P03`) se mapea a 503 `TRANSIENT_CONFLICT` con `Retry-After: 1`. La auditoría registra `FINANCIAL_TRANSACTION_RECORDED` sin importes y `LOAN_DETAILS_UPDATED` sin valores; los logs no incluyen importes ni descripciones financieras.
- **Obligaciones y migración.** `obligations.loan_account_id` es opcional, con FK compuesta al espacio, trigger que restringe a `LOAN`/`INFORMAL_DEBT` y grant columnar mínimo. Al crear o editar la obligación, Go valida que la cuenta exista, sea `LOAN`/`INFORMAL_DEBT` y esté activa; si se archiva después, pagar el vencimiento devuelve el error de cuenta archivada. La migración `00028_loans.sql` crea tablas, funciones y CHECKs nuevos sin modificar migraciones previas; su Down se detiene atómicamente si existen datos de préstamos y, en despliegues con datos, se corrige hacia adelante. Se acreditan pruebas sobre PostgreSQL 19 real de invariantes, validación, idempotencia, concurrencia con `-race`, IDOR y cobertura del limitador.

## ADR-042 — Cuentas por cobrar personales («me deben») (AMUNI-142)

**Estado:** Aprobado 2026-12-19.

- **Cuenta y política de saldo.** Se añade el tipo `RECEIVABLE`, de clase `ASSET`, para dinero que deben a la persona. La política de piso cero de ADR-016 se aplica a `RECEIVABLE` igual que a `CASH`: bajo el bloqueo de saldo ningún asiento puede dejar saldo negativo, incluidas transferencias, condonaciones y reversiones. Cobrar, condonar, transferir o revertir más de lo pendiente devuelve 422 `RECEIVABLE_OVERPAYMENT` (SQLSTATE `AM122` en la fachada). El ajuste de saldo también rechaza un saldo negativo en esas cuentas con `AM122` y la UI mantiene disponible «Ajustar saldo» con validación de no negativo.
- **Metadatos `amuniva.receivable_details`.** Relación 1:1 con `financial_accounts`, FKs compuestas por espacio y tipo. `debtor` (1–120 normalizado NFC) y `original_minor` (1..10^14) son obligatorios; `expected_date` (1900-01-01 a 9999-12-31) y `note` (≤500) son opcionales. Las columnas clave son inmutables mediante `prevent_immutable_columns`. `PATCH .../receivable` edita metadatos y audita `RECEIVABLE_DETAILS_UPDATED` sin valores solo en cambios efectivos; `expectedDate` y `note` admiten `null`.
- **Alta y préstamo.** El alta acepta `receivable: {debtor, originalAmount, expectedDate?, note?, sourceAccountId?}`. Sin `sourceAccountId`, `openingBalance` representa lo que ya se debía y no puede superar `originalAmount`; la apertura usa la ruta `OPENING` existente. Con `sourceAccountId`, `openingBalance` debe ser cero, la cuenta se crea sin apertura y en la misma transacción se registra un `TRANSFER` desde la cuenta activa `ASSET` no `RECEIVABLE` por `originalAmount`, con fecha de hoy del perfil y la política de efectivo. El replay idempotente restituye la cuenta y su saldo. `POST .../receivable/lendings` registra un `TRANSFER` adicional equivalente. Las transferencias hacia o desde `RECEIVABLE` no son ingreso ni gasto. `record_loan_movement` rechaza una cuenta `RECEIVABLE` como activo pagador o receptor con `AM113`.
- **Cobro.** Se añade el movimiento `RECEIVABLE_COLLECTION` a los CHECK de tipos y a `other_account_id` (apunta a la cuenta por cobrar; la primaria es el activo que recibe). La fachada `SECURITY DEFINER` `record_receivable_collection` valida titularidad, cuentas activas (activo receptor no `RECEIVABLE` y cuenta `RECEIVABLE`), categoría `INCOME` activa opcional y total 1..10^14; bloquea las cuentas financieras `FOR SHARE` en orden ascendente y contabiliza con `write_journal_entry` (bloqueos de saldos en orden ascendente): débito al activo por el total, crédito a la cuenta por cobrar por el capital y crédito a `INCOME` por el interés, omitiendo piernas en cero. `receivable_collection_details` guarda capital, interés y categoría `INCOME`, es inmutable y solo `app_runtime` la lee. El capital nunca es ingreso; el interés sí, con su categoría. `Movement` expone `receivableCollection: {principal, interest, categoryId}` en el original y en su `REVERSAL`; la reversión completa existente restaura saldos y resumen. Conflictos `40P01`, `40001` o `55P03` devuelven 503 `TRANSIENT_CONFLICT` con `Retry-After: 1`.
- **Condonación.** Condonar es un `EXPENSE` genérico con la cuenta por cobrar como primaria y una categoría de gasto; reduce el saldo pendiente, cuenta en presupuestos y el resumen lo agrega como `forgivenAmount`. La UI lo ofrece solo como acción explícita «Condonar».
- **Ingresos e historial.** El interés de `RECEIVABLE_COLLECTION` no revertido con la categoría del detalle se suma a las agregaciones de ingreso existentes (la cuenta de sistema `INCOME` recibe el crédito) y el filtro de historial por categoría lo encuentra. No existe otra agregación de ingresos por categoría en el MVP; el capital nunca es ingreso. La UI excluye `RECEIVABLE` de los selectores ordinarios de gasto, ingreso y origen de transferencia, salvo como destino de «Prestar»; la API rechaza `INCOME` hacia `RECEIVABLE` y acepta `EXPENSE` (condonación) y `TRANSFER` con `RECEIVABLE`, que no crean ingreso ni gasto.
- **API, idempotencia y límites.** Se añaden `GET/PATCH .../receivable`, `POST .../receivable/collections` y `POST .../receivable/lendings`. Las mutaciones exigen mismo origen, el grupo `ledger` de ADR-038 e idempotencia obligatoria en los `POST`; las fechas futuras devuelven 400. Accesos cruzados a cuenta, cuenta receptora u origen, categoría o espacio devuelven 404. Las rutas genéricas rechazan crear `RECEIVABLE_COLLECTION`. La auditoría registra `FINANCIAL_TRANSACTION_RECORDED` y `RECEIVABLE_DETAILS_UPDATED` sin importes, deudor, notas ni descripciones; los logs no incluyen datos privados.
- **Migración y UI.** `00029_receivables.sql` crea tablas, CHECKs, triggers, grants, las fachadas y actualiza `write_journal_entry`, `record_financial_transaction` y `adjust_financial_account_balance`; su Down se detiene atómicamente si existen datos de cuentas por cobrar. La UI ofrece el alta «Me deben» con deudor, monto, fecha esperada, nota y origen; el detalle muestra pendiente, progreso, capital/interés cobrados, condonado y aviso de fecha vencida; acciones «Registrar cobro», «Prestar más», «Condonar» y «Editar datos»; Actividad etiqueta «Cobro» y «Préstamo otorgado» con desglose.

## ADR-043 — Compras a cuotas en tarjeta de crédito (AMUNI-143)

**Estado:** Aprobado 2026-12-19.

- **Decisión de producto.** La compra a cuotas se registra como un `EXPENSE` normal sobre una cuenta `CREDIT_CARD` activa por el importe total en la fecha de compra; el libro mayor y los presupuestos cuentan el gasto completo al comprar (sin asientos ni gasto derivados). El plan es metadato inmutable para seguimiento; el interés real lo carga el banco y se registra como gasto o cargo normal de la tarjeta.
- **Esquema `amuniva.card_installment_plans`.** Relación 1:1 con `financial_transactions` por `(transaction_id, space_id)` (PK `transaction_id`, FK compuesta), `installment_count` 2..60, `installment_minor` 1..10^14, `first_installment_date` civil, `annual_rate_e4` opcional 0..9 999 999 (NULL o 0 = tasa cero) y `created_at`. Un trigger valida en insert que el movimiento sea `EXPENSE` con cuenta primaria `CREDIT_CARD` del mismo espacio; triggers `prevent_event_mutation` impiden update/delete/truncate. `app_runtime` solo tiene SELECT; la escritura ocurre en `amuniva.create_card_installment_plan`, fachada `SECURITY DEFINER` con `search_path` fijo y EXECUTE concedido a `app_runtime`, invocada en la misma transacción que el alta del movimiento.
- **Cálculo determinista.** En Go (`financialrules/loan`, `math/big`, sin `float64`): con tasa cero la cuota por defecto es `floor(total / n)` y la última absorbe el resto (la suma es exactamente el total y la cuota debe dejar resto positivo); con tasa positiva la sugerencia es la cuota francesa informativa. El usuario puede sobrescribir `installment` con un importe positivo. `firstInstallmentDate` por defecto es la próxima fecha de pago de `credit_card_details.due_day` desde hoy del perfil (o el mismo día del mes siguiente si la tarjeta no tiene día de pago). Los derivados usan el día civil del perfil: cuotas vencidas = fechas `first_installment_date + k meses` (con ajuste a fin de mes) ≤ hoy, acotadas a `n`; pendientes, importe pendiente (principal restante; tasa cero descuenta cuotas pagadas, tasa positiva aplica la amortización informativa) y próxima fecha/cuota. Un plan cuya compra fue revertida se considera anulado y se excluye de listados y resumen; no se edita: para corregirlo se revierte la compra y se registra de nuevo.
- **API, UI y límites.** `POST /api/v1/spaces/{spaceId}/accounts/{accountId}/installment-purchases` acepta `{amount, installments, firstInstallmentDate?, annualRate?, installment?, categoryId?, effectiveDate?, description?}`, crea movimiento y plan en una transacción con la misma idempotencia de movimientos, rechaza fechas efectivas futuras, usa el grupo `ledger` de ADR-038 con CSRF antes del limitador y devuelve 404 uniforme ante tarjeta inexistente, ajena o no `CREDIT_CARD`. `GET .../installment-purchases` lista compras activas con cursor opaco ligado a espacio y tarjeta (`pageSize` 1..100, por defecto 20) y `GET .../accounts/{accountId}` expone el resumen `installments {monthlyDue, activePlans, pendingAmount, pendingInstallments}`; la cuota del mes suma las cuotas de compras no revertidas que vencen en el mes en curso, incluida la última cuota de un plan que termina ese mes. `Movement` expone `installmentPlan {installments, installment, firstInstallmentDate, paidInstallments, annualRate}` en la compra. La UI ofrece «Pagar en cuotas» en el alta de gasto sobre tarjeta con vista previa del calendario y cuota sugerida editable, muestra «Compras a cuotas» y «Cuotas de este mes» en el detalle de la tarjeta y un badge «Cuotas N/M» en Actividad. La migración `00030_card_installment_plans.sql` se protege en su Down si existen planes; no añade acciones de auditoría (reutiliza `FINANCIAL_TRANSACTION_RECORDED`/`REVERSED`).
- **Enmienda 2026-12-19 (obligación de pago, AMUNI-144).** El cálculo de cuotas por mes civil se factoriza en `financialrules/loan.SumDueInMonth`, compartido con el resumen de la tarjeta y con `cardInstallmentsDue` de las ocurrencias y recordatorios de obligaciones ligadas a tarjeta. La cuota informativa se muestra como mínimo comprometido del mes en el pago de la tarjeta; no crea asientos, gastos ni presupuesto adicionales ni altera el importe esperado de la obligación.

## ADR-044 — Verificación y reconstrucción de saldos materializados (AMU-024)

**Estado:** Aprobado 2026-12-19.

- **Verificación global.** `amuniva.verify_ledger_balances()` es `SECURITY DEFINER`, `STABLE`, `search_path = pg_catalog, pg_temp` y `EXECUTE` solo para `app_worker` y `app_migrator`. Agrega una vez las `journal_postings` por cuenta y devuelve `accounts_checked`, `mismatched_accounts` (filas existentes cuyos totales no coinciden) y `missing_balance_rows` (cuentas sin fila de saldo). No escribe ni repara.
- **Worker.** `LEDGER_VERIFY_INTERVAL` (por defecto `24h`; `0` deshabilita) dispara la verificación tras un retraso inicial aleatorio corto y luego periódicamente, con `statement_timeout` acotado de 15 s. Registra los conteos sin importes ni identificadores: `INFO` si no hay divergencias y `ERROR` si las hay; un fallo de consulta solo registra el tipo. No repara automáticamente.
- **Reconstrucción operativa.** `amuniva.rebuild_ledger_balances(p_space_id uuid, p_dry_run boolean)` es `SECURITY DEFINER` y `EXECUTE` solo para `app_migrator` (el rol del contenedor de migración, que actúa como `amuniva_owner`). `p_space_id` es obligatorio (`NULL` devuelve error `22004`): el modo global pertenece solo al comando, que itera espacios personales en una transacción por espacio (`--space` para uno concreto) con timeout de 2 minutos por espacio y un mismo `run_id` para los espacios ya confirmados. Por espacio: en modo real inserta saldos faltantes con `ON CONFLICT DO NOTHING`, bloquea todas las filas de saldo del espacio `FOR UPDATE` en orden ascendente de `ledger_account_id` (mismo orden que `post_journal_entry`/`reverse_journal_entry`) y, en una sentencia posterior, recalcula los totales desde `journal_postings`; si no es dry-run actualiza las divergencias y registra cada reparación en `ledger_balance_repairs` con `run_id`, cuenta, espacio, totales anteriores y nuevos. En dry-run no escribe, pero toma los mismos bloqueos brevemente como ensayo fiel. El comando se detiene en el primer espacio fallido e imprime en la salida JSON el índice del espacio fallido, los conteos ya procesados y el SQLSTATE; mapea `40P01`/`40001`/`55P03` a un error transitorio claro; usa `lock_timeout` de 2 s. `ledger_account_balances` no tiene trigger de protección de escritura (solo privilegios de runtime de solo lectura), por lo que no se necesita marca de sesión.
- **Auditoría e inmutabilidad.** `amuniva.ledger_balance_repairs` es append-only con triggers `prevent_event_mutation` para UPDATE/DELETE/TRUNCATE; sin grants DML; `SELECT` solo para `app_migrator`. Los logs del comando solo incluyen conteos, `run_id`, `dry_run`, índice y SQLSTATE, sin importes.
- **Migración y reversión.** `00031_ledger_balance_rebuild.sql` crea tabla, funciones, grants y triggers. Su Down falla atómicamente si existen reparaciones; en desarrollo/CI vacío se usa `up → down → up`. En producción se revierte el código y se corrige hacia adelante. Runbook en docs/04.

## ADR-045 — Materialización programada de vencimientos (AMUNI-146)

**Estado:** Aprobado 2026-12-19.

- El worker extiende hasta hoy + 90 días civiles las obligaciones activas de espacios personales cuyo calendario sigue vigente. Usa la zona IANA de `users.time_zone` del titular y el mismo cálculo de recurrencia que la API, con un piso de hoy − 366 días. Los listados de vencimientos y recordatorios conservan su materialización perezosa.
- `claim_obligation_schedules` descubre un lote sin bloquear priorizando la cobertura más atrasada y, al recibir un espacio concreto, vuelve a verificar la elegibilidad y bloquea sus calendarios por ID interno ascendente con `FOR NO KEY UPDATE SKIP LOCKED`. La ruta perezosa usa ese mismo orden. Se confirma una transacción por espacio con una instantánea consistente de la zona del perfil.
- `materialize_obligation_occurrences` vuelve a bloquear y valida la obligación activa en el mismo espacio, acota fechas y tamaño del lote, copia moneda e importe esperado en SQL e inserta de forma idempotente. La categoría reside en la obligación y se sigue resolviendo mediante esa relación. El marcador solo avanza. Ambas funciones fijan `search_path = pg_catalog, pg_temp` y se conceden a `app_worker` mediante `EXECUTE`.
- El barrido comparte la cancelación del dispatcher. Los conflictos transitorios se contabilizan para reintentar en el siguiente ciclo. La migración 00033 agrega las dos funciones. Su Down puede usarse en desarrollo y CI y conserva el estado de los vencimientos. En producción se puede deshabilitar el barrido y corregir hacia adelante.

## ADR-046 — Compose de producción para Coolify (AMUNI-148)

**Estado:** Propuesto 2026-12-19. En uso en staging y producción desde el 2026-12-24, con la topología, los secretos y la migración previa comprobados.

- Coolify toma un archivo por aplicación Git mediante Docker Compose Location.
  Se usa `compose.coolify.yaml` independiente con API, worker, proxy, PostgreSQL
  y migrador. Conserva el endurecimiento del Compose local. El proxy y la API
  se unen a `proxy_api` con IPAM parametrizable; la red `amuniva` es interna y
  solo el worker tiene `egress` explícito. Coolify gestiona el ingreso público
  hacia Caddy. Validar la topología efectiva en `Show Deployable Compose`.
  [Docker Compose en Coolify](https://coolify.io/docs/applications/builds/docker-compose)
- Los secretos son `file:`, con rutas bajo `AMUNIVA_SECRETS_DIR` requerido y
  fuera del repositorio. Son los únicos bind mounts del host. Compose agregó
  `secrets.*.environment` en 2.6.1; Compose 5.8.1 rechaza su inyección en
  servicios `read_only`. Se conservan las raíces de solo lectura y los
  contratos `*_FILE`. Compose usa los permisos y el propietario del host para
  los secretos de archivo. Los archivos son `0444` dentro de un directorio
  administrativo `0700` y se montan individualmente. La validación rechaza
  variables requeridas ausentes y los demás binds. Verificar la versión
  instalada con `docker compose version`: el instalador de Coolify instala
  el plugin sin fijar su versión y la documentación exige 2.25+ para
  `include`, función que no usa este archivo. Ensayo local con Compose 5.8.1.
  [Compose 2.6.1](https://github.com/docker/compose/releases/tag/v2.6.1)
  [Implementación de secretos en Compose 5.8.1](https://github.com/docker/compose/blob/v5.8.1/pkg/compose/secrets.go)
  [Secretos de servicios](https://docs.docker.com/reference/compose-file/services/#secrets)
  [Instalador de Coolify](https://github.com/coollabsio/coolify/blob/cd400c4d1364390b203de10fed508b63a067990b/scripts/install.sh)
- El target `postgres` mantiene PostgreSQL 19 y el digest local. Incorpora
  la configuración y el init de roles en la imagen. El init corre solo
  con un volumen vacío. Las migraciones siguen el orden PostgreSQL saludable
  → `migrate` exitoso → nueva API y nuevo worker. La condición de Docker
  Compose verifica el código de salida. El código de Coolify excluye del
  estado agregado servicios con `restart: "no"` o `exclude_from_hc: true`.
  Se usa `restart: "no"`, válido directamente para Docker Compose.
  Comprobado en Coolify real el 2026-12-24: el job finalizado con 0 queda
  excluido y vuelve a ejecutarse al desplegar. Falta ensayar un código distinto de 0.
  [Orden de arranque en Docker Compose](https://docs.docker.com/compose/how-tos/startup-order/)
  [Health checks en Coolify](https://coolify.io/docs/applications/builds/docker-compose#health-checks)
  [Cálculo del estado en Coolify](https://github.com/coollabsio/coolify/blob/cd400c4d1364390b203de10fed508b63a067990b/app/Traits/CalculatesExcludedStatus.php)
- **Riesgo aceptado: conexiones PostgreSQL sin TLS en el VPS dedicado.**
  `amuniva` y `proxy_api` son redes internas de un solo stack. PostgreSQL
  solo pertenece a `amuniva`, carece de puertos publicados y autentica
  con SCRAM-SHA-256. El tráfico SQL sigue sin cifrar dentro de esa red.
  Queda pendiente TLS interno con `hostssl` y `sslmode=verify-full` (doc 10).
- **Riesgo aceptado: secretos de roles montados en PostgreSQL.** Igual que en
  local, los archivos de los roles de aplicación se necesitan durante el init
  de un volumen vacío y siguen montados durante la ejecución normal. Un
  proceso con acceso al contenedor de PostgreSQL puede leerlos.
- El runbook de doc 07 cubre aprovisionamiento, rotación, backups cifrados,
  actualización compatible, reversión por restauración y staging aislado.
  Quedan por validar en Coolify real los backups, la restauración, la
  inyección por Persistent Storage y el flujo completo de despliegue.

## ADR-047 — Metas financieras con progreso declarado (AMU-042/043)

**Estado:** Aprobado 2026-12-19.

- El titular del espacio personal administra metas USD en `planning`. Los aportes y retiros son registros declarados independientes del libro mayor. El sistema deriva «lograda» cuando el progreso alcanza el objetivo y mantiene la meta editable. Archivar conserva el historial e impide nuevas escrituras de progreso hasta la reactivación.
- PostgreSQL suma los registros vigentes. Alta y anulación bloquean la meta antes de leer el agregado. Rechazan todo cambio que deje el progreso por debajo de cero o exceda el rango de `int64`. Los aportes conservan sus datos originales después de anularse.
- Las altas usan la idempotencia existente. Las mutaciones pertenecen al grupo `general` (ADR-038). Se auditan creación, edición efectiva, archivado, reactivación y anulación mediante identificadores. La API devuelve 404 uniforme para recursos ajenos. Los límites de planes corresponden a EP-10.
- El Down de 00035 se reserva para desarrollo y CI sin datos. Ante una reversión de despliegue se conserva el esquema y cualquier corrección se aplica hacia adelante.

- Enmienda AMU-047 (aprobada). El titular puede fijar una sola meta activa por espacio. Cambiarla o archivarla libera el destacado en la misma transacción. El resumen muestra primero la fijada. Entre las activas no logradas, prioriza la fecha objetivo más próxima a partir de hoy en la zona del perfil y, si todas las fechas vencieron, la vencida más reciente. Cuando no hay fechas elegibles, muestra la activa creada más recientemente. El modo privacidad oculta importes y porcentaje.

## ADR-048 — Un hogar activo por usuario y un administrador activo por hogar (AMU-051/054/056)

**Estado:** Propuesto 2026-12-19.

- Un índice único parcial sobre `space_memberships(user_id)` para membresías `HOUSEHOLD` activas resuelve carreras entre altas o futuras reactivaciones. Las membresías retiradas conservan su historial y liberan el cupo del usuario. Una migración futura puede eliminar el índice para admitir varios hogares.
- El alta crea espacio, hogar, membresía ADMIN, evento y auditoría en la misma transacción idempotente. Usa la moneda del espacio personal del creador según ADR-022. El hogar conserva el modelo de ADR-021.
- El servicio bloquea la fila de `households` antes de volver a consultar la membresía del actor y contar ADMIN activos. Todas las escrituras futuras que puedan cambiar ese recuento deben seguir el mismo orden. El límite de seis integrantes se comprobará bajo el mismo bloqueo en la aceptación de invitaciones.
- La migración 00037 mantiene los grants sobre tablas. Su función de bloqueo tiene `search_path` fijo y permiso de ejecución solo para el rol de aplicación `app_runtime`. Tras registrar eventos de hogar, el Down falla al restaurar los catálogos de auditoría anteriores y conserva los datos. En despliegues con datos se revierte el código y se corrige el esquema hacia adelante.
- **Enmienda 2026-12-19 (AMU-052/053 — invitaciones de hogar).** Solo ADMIN invita con `Idempotency-Key`; la caducidad es de 7 días y la aceptación crea o reactiva una membresía `MEMBER`. La capacidad `activos + PENDING vigentes < 6` se comprueba bajo `lock_household` al invitar y se revalida al aceptar; un correo de integrante activo devuelve 409 y la API no distingue si un correo tiene cuenta. La lista de ADMIN muestra solo PENDING vigentes y la revocación pasa a `REVOKED`. El reenvío marca la invitación actual `REVOKED` o `EXPIRED` e inserta otra con vencimiento y token nuevos en la misma transacción; aplica enfriamiento de 60 s por `(hogar, correo)` y máximo 5 envíos por hogar en una hora con 429 y `Retry-After`, sin mutar la invitación si se rechaza. Los endpoints de token comparten el grupo autenticado más estricto existente (`reminders`, 30/min); el resto usa `general`.
- El token de invitación sigue el patrón worker-only de AMU-011: el worker deriva 32 bytes por HMAC-SHA256 con `email_token_key`, propósito `HOUSEHOLD_INVITATION` y el UUID del evento del outbox, y solo PostgreSQL guarda su SHA-256. La huella idempotente de invitar incluye el hogar (misma clave en otro hogar devuelve 409 `IDEMPOTENCY_KEY_REUSED`) y retirar a un integrante revoca las invitaciones PENDING del hogar dirigidas a su correo en la misma transacción. La migración 00038 permite `token_hash` nulo hasta la primera emisión; el runtime carece de grant `UPDATE` sobre esa columna y su `INSERT` queda limitado por columnas explícitas sin `token_hash`, y el trigger AM001 rechaza cualquier cambio posterior a la emisión. Solo `amuniva.issue_household_invitation` (`SECURITY DEFINER`, `EXECUTE` para `app_worker`) fija el hash una vez para el evento reclamado. El enlace usa `/household-invitations?lang=es#token=…` o su variante en inglés. La función de emisión prioriza el idioma de la cuenta activa invitada, luego el de quien invita y por último español. El outbox solo guarda `invitation_id`; los rechazos de token inválido, vencido, usado o de otro correo comparten 404 `NOT_FOUND`, y un correo sin verificar devuelve 403 `EMAIL_NOT_VERIFIED`. Aceptar bloquea hogar y luego invitación, rechaza `HOUSEHOLD_LIMIT_REACHED` si el actor ya tiene otro hogar activo y registra `JOINED` o `REJOINED`. La auditoría añade `HOUSEHOLD_INVITATION_CREATED`, `HOUSEHOLD_INVITATION_RESENT`, `HOUSEHOLD_INVITATION_REVOKED`, `HOUSEHOLD_INVITATION_ACCEPTED` y `HOUSEHOLD_INVITATION_DECLINED` con el tipo `HOUSEHOLD_INVITATION`, solo con identificadores. Los logs omiten correos, tokens y nombres de hogar o invitador. El Down de 00038 restaura el catálogo y el trigger previos y falla atómicamente si existen tokens sin emitir o eventos nuevos de auditoría; en despliegues con datos se corrige hacia adelante.

## ADR-017 — Anulación y corrección de gastos compartidos (AMU-114)

**Estado:** Propuesto.

Un gasto compartido conserva su descripción, fecha, pagador, regla y asignaciones desde el alta. Para corregirlo antes de cualquier reembolso o liquidación, el pagador solicita la anulación, o la solicita el registrador mientras el gasto esté en `PENDING_PAYER`. La anulación conserva el original y permite registrar un gasto de reemplazo con su propia identidad. Un rechazo del pagador deja el gasto en `REJECTED`, sin asientos. Un rechazo de un participante deja el gasto en `DISPUTED` para que el pagador pueda anularlo y registrar el reemplazo.

La solicitud revierte el asiento del pagador, si existe, con el mecanismo auditado de reversión. Las partes pendientes o rechazadas se cierran. Cada parte aceptada queda en `VOID_PENDING` y solo su titular puede confirmar la anulación y revertir su asiento personal, si existe. El gasto permanece en `VOIDING` mientras queden confirmaciones y pasa a `VOIDED` al completar la última. Las restricciones contables de la reversión siguen vigentes. Una operación que falle conserva el estado previo para permitir un nuevo intento. La reversión personal ordinaria rechaza asientos de este flujo (ADR-032).

EP-09 bloquea la anulación cuando existe una aplicación vigente de reembolso. La comprobación y el registro de pagos se serializan bajo el bloqueo del hogar. Para un gasto con un pago confirmado se conserva la liquidación original y se registra un ajuste vinculado. Cada titular contabiliza su diferencia según la enmienda de ajustes de este ADR.

ADR-065 concreta la edición atómica con reaceptación y los bloqueos posteriores a EP-09.

FIN-016 debe comprobar la anulación sin liquidación, la reversión coordinada de partes aceptadas y la conservación del original. EP-09 debe cubrir bloqueo tras liquidación parcial y total, carrera liquidación contra anulación, ajuste aceptado por todos, rechazo y reintento, y conservación de los asientos y del historial de pagos originales.

## ADR-049 — Registro compartido y aceptación individual (EP-08)

**Estado:** Propuesto.

- Cualquier integrante activo puede registrar un gasto USD para un solo pagador activo y uno o más participantes activos. El pagador puede quedar fuera del reparto. Si otra persona registra el gasto, el estado inicial es `PENDING_PAYER`. El pagador puede confirmar o rechazar y las partes solo se pueden responder después de la confirmación.
- Con una cuenta propia activa de banco, efectivo, ahorro u otro activo financiero elegible, el pagador debita Gasto por su parte y Por cobrar (hogar) por lo adelantado y acredita la cuenta por el total. Se admite una tarjeta de crédito propia y activa siguiendo ADR-016 y ADR-023. El crédito aumenta el pasivo de la tarjeta por la compra y el pago posterior de la tarjeta conserva su tratamiento de transferencia entre activo y pasivo. Una parte propia de cero omite el débito de Gasto.
- Cada participante conserva su decisión individual y, si acepta, debita Gasto y acredita Por pagar (hogar) en su espacio. Una parte redondeada a cero queda respondida al confirmar el pagador y carece de asiento. Cada gasto personal contabilizado usa una categoría de gasto activa del titular.
- El método y los parámetros forman parte de la instantánea del gasto. `EQUAL` divide entre los participantes seleccionados, `PERCENT` exige puntos básicos no negativos que sumen 10 000 y `AMOUNTS` exige importes positivos que sumen el total. Se calcula el piso en unidades menores y se entrega un centavo a cada integrante en orden de prioridad hasta agotar el sobrante. En `PERCENT`, los pesos de 0 % quedan fuera del sobrante. El pagador tiene prioridad si es elegible, seguido por `joined_at` y UUID del integrante. Se conservan las asignaciones históricas. Los importes JSON son strings.
- Un ADMIN puede editar la regla de prellenado. Por defecto es `EQUAL`; `PERCENT` guarda pesos por integrante. La creación valida de nuevo la selección y los pesos efectivos. Un cambio de regla carece de efecto retroactivo. EP-08 usa exclusivamente `REIMBURSE`. La política `NO_REIMBURSEMENT` corresponde a EP-09.
- Pagado, asignado y neto (`pagado - asignado`) son magnitudes distintas. La API de hogar usa una proyección explícita de hechos compartidos y nombres visibles. Cuenta de origen, categoría, identificadores contables y saldos privados quedan en el espacio personal. Todo integrante activo puede ver el total, las asignaciones y los deltas de ajustes de los gastos del hogar, incluidos los registrados antes de su ingreso y aquellos en los que no participa. Tras salir, conserva únicamente sus tareas personales habilitadas y sus liquidaciones con las contrapartes. Las tareas personales tras la salida omiten el total del gasto y el delta global. Las rutas del hogar devuelven 404 a los retirados y a los extraños.
- Los comandos serializan hogar, gasto, asignación y cuentas personales. El libro mayor bloquea los saldos en orden ascendente de cuenta. El retiro revoca acceso de inmediato y bloquea las partes y confirmaciones pendientes del integrante mientras permanezca inactivo. El titular de una operación de corrección conserva las mismas exigencias de membresía. ADR-056 define el cierre administrativo auditado para gastos `PENDING_PAYER` o `VOIDING` bloqueados por un retiro. El diseño debe preservar la autorización del titular para cualquier reversión en su libro personal.
- La idempotencia vincula clave, actor, hogar, operación, recurso y entrada canónica. Los eventos internos y auditoría conservan identificadores y tipo de operación. Se confirman junto con el comando y los asientos que corresponda.

**Enmienda del 2026-12-20, decisión del usuario.** El pagador financia desde una cuenta o tarjeta propia activa. El registro propio y la confirmación exigen `accountId`. La migración 00048 conserva los gastos históricos con financiación externa.

## ADR-050 — Consumo compartido en presupuesto e historial personal

**Estado:** Propuesto.

La migración 00047 incorpora dos funciones de lectura sobre los vínculos contables privados de EP-08. Ambas comprueban al titular activo del espacio personal y usan el débito a la cuenta `EXPENSE` del asiento original como importe de consumo. El presupuesto agrega por categoría y fecha efectiva del titular y excluye el original cuando existe su contraasiento. Las obligaciones Por pagar, los anticipos Por cobrar y la financiación quedan fuera del consumo.

El historial general incorpora una proyección identificada por el mismo UUID de movimiento que la actividad de EP-08. La referencia `sharedExpense` identifica el gasto y su hogar. El movimiento conserva su cuenta propia de fondeo cuando existe, su categoría y los vínculos entre original y reversión. La lectura mantiene el orden de cada origen e intercala por fecha, con los movimientos ordinarios primero en un mismo día. Un cursor solo se resuelve en el espacio del titular. La actividad específica (`shared-expense-activity`) se mantiene: conserva el importe financiado además del consumo y comparte el UUID con el historial, por lo que no se duplica ninguna fila persistida.

El diseño preserva los asientos y sus referencias, evita duplicar filas de `financial_transactions` y permite retirar la proyección sin eliminar historia.

**Enmienda del 2026-12-20, decisión del usuario.** Los gastos nuevos usan una cuenta o tarjeta propia activa. La parte positiva del pagador se contabiliza al confirmar y entra en su presupuesto e historial. Los gastos históricos con financiación externa conservan la proyección de las partes que sí fueron contabilizadas.

**Actualización de EP-09 (00055 y 00060).** El consumo propio se calcula como débito menos crédito de `EXPENSE`. Antes de limitar originales y reversiones, el historial descarta los adelantos sin consumo propio y resuelve la cuenta de financiación en ambas direcciones. La devolución aparece como `ADJUSTMENT` con `sharedExpense` e importe negativo. Su reversión conserva ese importe y el enlace al original. La actividad contable específica calcula los signos de cada asiento, incluida la financiación desde la cuenta personal. El permiso de lectura sigue siendo exclusivo del titular.

**Rendimiento.** El detalle resuelve el asiento original por UUID. El historial materializa los vínculos filtrados por titular en `shared_expense_postings` y busca cada asiento por su clave o por la referencia de reversión. Ordena y limita cada rama antes de enriquecer la página. El presupuesto también parte de los vínculos del titular y comprueba fecha y reversión por asiento. El trabajo crece con los vínculos de ese titular.

En PostgreSQL 19.0, la base sintética partió de 90 000 asientos ordinarios y llegó a 94 814 tras añadir los casos compartidos. La tabla compara medianas de tres ejecuciones calientes de `EXPLAIN (ANALYZE, BUFFERS, TIMING OFF)`. La página tiene un límite de 50 y el presupuesto mide noviembre de 2026.

| Datos del espacio | Historial antes → después | Presupuesto antes → después |
|---|---:|---:|
| Denso, 34 830 asientos y 4 000 vínculos compartidos | 8,906 → 9,219 ms | 9,884 → 17,048 ms |
| Disperso, 30 044 asientos y 12 vínculos compartidos | 0,437 → 0,264 ms | 0,090 → 0,086 ms |

En el caso disperso, el plan anterior de esta corrida recorrió las reversiones de otros espacios y descartó 800 filas. El nuevo plan usó `shared_expense_postings_personal_idx` para obtener 12 vínculos y efectuó búsquedas puntuales de originales y reversiones. El presupuesto denso es más lento en esta muestra porque recorre los vínculos y comprueba sus reversiones individualmente.

Para reproducirlo, extraer la versión anterior en un archivo y copiarlo al proyecto de pruebas aislado. Ejecutar lo siguiente con `postgres_test` recién migrado y vacío.

```bash
git show 9fabb12:backend/db/migrations/00047_shared_expense_consumption_projection.sql > /tmp/baseline-47.sql
SYNTH_USERS=1000 SYNTH_LIGHT_PER_SPACE=30 SYNTH_HEAVY_1=30000 SYNTH_HEAVY_2=30000 \
  SYNTH_IDEMPOTENCY=0 SYNTH_OUTBOX_PROCESSED=0 SYNTH_OUTBOX_PENDING=0 SYNTH_OUTBOX_LEASED=0 task db:synthetic
task db:explain-shared -- /tmp/baseline-47.sql
```

La tarea compara los cuerpos SQL bajo un plan personalizado y falla si el plan nuevo vuelve a un recorrido global de `journal_entries`. Desde 00060 también mide las consultas completas de sqlc para historial compartido y desglose presupuestario con ocho ejecuciones por modo de plan. Al terminar revierte los datos compartidos y presupuestos de medición.

**Reversión (Down).** El Down de 00047 elimina solo las dos funciones, sin tocar asientos, vínculos ni datos. Antes de ejecutarlo hay que retirar la versión del backend que invoca esas funciones, porque su presupuesto, su historial y el detalle de movimientos fallarían sin ellas. Con el backend anterior desplegado, el Down es seguro en cualquier momento.

**Despliegue de 00048.** La revisión y las migraciones 00041–00046 solo se han ejecutado en bases locales. Aplicar la migración y desplegar el backend juntos, con el tráfico pausado. La migración retira la firma de 15 argumentos y el backend nuevo usa la de 14. Los reintentos que lleguen a la reserva con una clave anterior al cambio devuelven `409 IDEMPOTENCY_KEY_REUSED` porque cambió la huella al retirar `ExternalPayment`. Una confirmación histórica sin cuenta devuelve `400 VALIDATION_FAILED` en `accountId` antes de consultar la reserva.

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
| 017 | Anulación y corrección de gastos compartidos, incluidos los liquidados (AMU-114) | Propuesto |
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
| 033 | Proxy Caddy con SPA y API en el mismo origen, CSP restrictiva, HSTS, IP de cliente desde proxies de confianza y despliegue con Coolify; staging aprobado 2026-12-18 | Aprobado 2026-12-18 para la parte local y staging; validado en Coolify real el 2026-12-24, falta `testssl.sh`; Compose definido en ADR-046 |
| 034 | Presupuestos mensuales, asignaciones por categoría y gasto neto del mes del original | Aprobado 2026-12-18 por el usuario |
| 035 | Corrección auditada del saldo inicial de cuentas activas sin movimientos | Aprobado 2026-12-18 |
| 036 | Obligaciones recurrentes y vínculo con movimientos | Aprobado 2026-12-18 |
| 037 | Recordatorios in-app derivados de vencimientos, estado en el vencimiento, snooze acotado y preferencia global | Aprobado 2026-12-18 |
| 038 | Rate limit en memoria por usuario en todas las mutaciones autenticadas, con grupos `ledger`, `general`, `obligations` y `reminders`, CSRF antes del limitador y relación con los límites por IP | Aprobado 2026-12-18 |
| 039 | Perfil personal, paleta por nombres y avatar genérico | Aprobado 2026-12-18 |
| 040 | Ajuste de saldo en cuentas con movimientos (AMUNI-136) | Aprobado 2026-12-18 |
| 041 | Préstamos y otras deudas personales (AMUNI-138): cuentas LOAN e INFORMAL_DEBT, fachada `record_loan_movement`, desglose inmutable y presupuestos solo con interés y cargos | Aprobado 2026-12-18 |
| 042 | Cuentas por cobrar personales (AMUNI-142): cuenta RECEIVABLE con piso cero, fachada `record_receivable_collection`, interés como ingreso con categoría, condonación como gasto | Aprobado 2026-12-19 |
| 043 | Compras a cuotas en tarjeta de crédito (AMUNI-143): gasto total al comprar, plan inmutable en tabla propia y derivados sin ledger | Aprobado 2026-12-19 |
| 044 | Verificación periódica de saldos desde `journal_postings` en el worker y reconstrucción operativa auditada con dry-run, bloqueo ordenado y tabla `ledger_balance_repairs` append-only (AMU-024) | Aprobado 2026-12-19 |
| 045 | Materialización periódica de vencimientos por espacio con privilegios mínimos y respaldo perezoso (AMUNI-146) | Aprobado 2026-12-19 |
| 046 | Compose de producción para Coolify con secretos persistentes y migración previa al arranque (AMUNI-148) | Propuesto 2026-12-19; en uso desde 2026-12-24 |
| 047 | Metas financieras con progreso declarado, aportes, retiros y anulaciones (AMU-042/043) | Aprobado 2026-12-19 |
| 048 | Un hogar activo por usuario y al menos un ADMIN activo por hogar (AMU-051/054/056) | Propuesto 2026-12-19 |
| 049 | Registro compartido y aceptación individual (EP-08) | Propuesto |
| 050 | Consumo compartido en presupuesto e historial personal | Propuesto |
| 058 | Emisión de eventos de movimientos personales cuando exista un consumidor | Aprobado 2026-12-20 |
| 060 | Categorías de correo, consentimiento y baja con un clic | Propuesto |
| 061 | Privacidad de las sesiones y cambios de credenciales | Propuesto |
| 064 | Presupuesto mensual del hogar y aportes de quienes pagan (AMUNI-155) | Propuesto 2026-12-21 |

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

## ADR-051 — Apartados para metas en cuentas personales (AMUNI-149)

**Estado** Propuesto.

Enmienda ADR-047. Cada aporte nuevo reserva dinero de una cuenta activa de banco, efectivo u otro activo del espacio personal. El retiro reduce lo reservado para esa meta en la cuenta indicada. Los aportes anteriores conservan su historial y su efecto en el progreso. Se pueden anular incluso si la meta está archivada. El progreso suma el neto de los aportes anteriores y los apartados vigentes por cuenta. ADR-057 incorpora además el dinero usado.

El apartado es planificación. El dinero sigue en su cuenta real y su saldo contable se conserva. Crear una cuenta contable por meta duplicaría la representación de los fondos. La reserva no crea movimientos ni consume presupuesto. El disponible es el saldo menos los apartados de todas las metas en la cuenta. Si una contabilización posterior reduce el saldo por debajo del apartado, se conserva el movimiento y se muestra el déficit.

Las altas y anulaciones con cuenta toman el bloqueo de la meta y luego el de la cuenta antes de leer los agregados. La contabilización y el archivo de cuenta coordinan con el mismo bloqueo de cuenta. Se exige liberar los apartados antes de archivar una meta o cuenta. Deshacer un retiro vuelve a reservar fondos y comprueba el disponible.

La migración 00049 agrega una FK compuesta con el espacio y conserva nula la cuenta de los registros anteriores. El Down se puede ejecutar en desarrollo y CI sin historial vinculado. Con registros vinculados, incluso anulados, falla de forma atómica. Si se requiere una reversión de despliegue con datos, se conserva la migración y se corrige hacia adelante. El código anterior volvería a admitir aportes sin cuenta, por lo que no se debe restaurar ese escritor sin un parche.

Anular un retiro vuelve a apartar dinero. Si su cuenta está archivada, se devuelve 409 `ACCOUNT_ARCHIVED` y se pide reactivarla. Un trigger de inserción con los permisos del invocador y `search_path` fijo comprueba y bloquea la cuenta vinculada, que debe estar activa y ser de un tipo admitido. Los importes de apartado y disponible son nulos para los tipos de cuenta que carecen de esa capacidad.

Las migraciones 00047 y 00048 deben integrarse antes de 00049. Goose se ejecuta sin `-allow-missing`.

El trigger valida los vínculos al insertar. La inmutabilidad posterior de `financial_account_id` se mantiene mediante los grants por columna, que excluyen su actualización por `app_runtime`. Aportar desde una cuenta archivada devuelve 409 `ACCOUNT_ARCHIVED`. Anular un aporte de una cuenta archivada devuelve 422 `INSUFFICIENT_EARMARK` porque su neto debe ser cero. Las cuentas por cobrar se incluyen en el total de activos del resumen. Los totales de apartado y disponible incluyen solo los tipos de cuenta que admiten apartados.

## ADR-052 — Saldos del hogar por pareja (EP-09)

**Estado:** Propuesto.

El hogar conserva los hechos compartidos. El saldo por pareja se calcula a partir de las partes aceptadas de gastos confirmados y se presenta desde la perspectiva del solicitante. Por ejemplo, una parte aceptada de 50 centavos a favor de Ana y otra de 20 en sentido contrario dejan 30 por cobrar para Ana y 30 por pagar para la contraparte. Se omiten los pares con neto cero. La consulta exige una membresía activa y solo devuelve pares del solicitante.

Las aportaciones del hogar conservan su significado en EP-08: resumen del importe financiado y del reparto registrado. Los pagos confirmados y los ajustes aceptados se incorporan al saldo por pareja. Las aplicaciones no canceladas reservan la capacidad de pago conforme a ADR-053.

## ADR-053 — Contabilización y conciliación de reembolsos (EP-09)

**Estado** Propuesto.

Cada pago enlaza al deudor y al acreedor mediante los registros compartidos. El hogar se bloquea antes de contabilizar. Las aplicaciones reservan en orden de ID interno las partes aceptadas de gastos confirmados de ese par. Cada aplicación consume un importe específico de una parte. Las reservas de pagos pendientes y disputados reducen la capacidad para registrar otro pago. Solo el efectivo confirmado modifica el neto visible. Un gasto con aplicaciones vigentes conserva la obligación que respalda esas aplicaciones. La anulación y los cambios de estado que retirarían esa obligación quedan bloqueados.

Cada titular usa una cuenta activa de banco, efectivo u otro activo en su propio espacio. La tarjeta queda excluida porque un pago de reembolso registra salida y recepción de fondos. La compensación de créditos cruzados debita Por pagar y acredita Por cobrar por la misma cuantía en ambos libros, cada uno cuando actúa su titular. El registro debita Por pagar contra el activo pagador. La confirmación debita el activo del receptor contra Por cobrar. Una cancelación invierte el asiento original del deudor y libera sus aplicaciones. Se conservan eventos con estado, actor y referencia al asiento. La reversión conserva la fecha efectiva de su asiento original. Un pago disputado solo admite cancelación. Una corrección usa la cancelación y un pago nuevo. La pareja admite hasta diez pagos abiertos, incluidos los disputados.

| Estado actual | Deudor | Acreedor |
|---|---|---|
| Sin pago | Registrar | |
| PENDING_CONFIRMATION | Cancelar | Confirmar o disputar |
| DISPUTED | Cancelar | |
| CONFIRMED | | |
| CANCELLED | | |

Para cada titular y hogar, la prueba concilia el neto compartido con estas fuentes:

- El libro aporta Por cobrar menos Por pagar, calculado como débitos menos créditos en las dos cuentas de sistema del hogar del titular.
- La diferencia de exigibilidad es el efecto neto de los asientos propios vigentes de gastos compartidos menos la obligación exigible del titular según las partes `ACCEPTED` de gastos `CONFIRMED`. Incluye el Por cobrar provisionado de partes pendientes o rechazadas y lo que permanezca contabilizado durante `DISPUTED` o `VOIDING`. Una parte `VOID_PENDING` puede dejar una corrección negativa mientras su titular aún conserva el Por pagar. Una vez contabilizada la reversión, el asiento original deja de contribuir. Los regalos y ajustes se concilian con el signo de sus asientos propios vigentes.
- El efecto en tránsito es la suma de pagos salientes `PENDING_CONFIRMATION` y `DISPUTED` del titular. El asiento del deudor ya reduce Por pagar. Un pago cancelado queda fuera por su contraasiento. La compensación cruzada aporta cero al neto de cada libro.

Al restar al neto del libro la diferencia de exigibilidad y el efecto en tránsito, queda la suma de netos por pareja. La fecha efectiva se valida según la zona IANA del actor al reservar una clave nueva. La lectura de pagos permite ver los pendientes y disputados sin acceder a cuentas, partidas ni categorías de terceros.

## ADR-054 — Salida y liquidación personal tras la salida (EP-09)

**Estado** Propuesto.

La salida registra un evento `LEFT` y revoca la membresía en la misma transacción que bloquea el hogar. Un administrador debe designar a otro si quedan integrantes. Si sale el único integrante, el hogar se archiva y se revocan las invitaciones pendientes. El archivo conserva la fila del hogar, sus membresías históricas y sus hechos compartidos.

El acceso desde una sesión ya abierta depende de la membresía activa y se pierde al confirmarse la salida. La remoción por administrador conserva el mismo acceso personal a los saldos y al historial de pagos propios. Las partes pendientes quedan bloqueadas hasta una eventual reincorporación. La liquidación personal verifica el vínculo histórico, la contraparte y el rol respecto del pago. Expone el identificador del hogar como referencia de liquidación y excluye nombres del hogar, gastos, categorías y cuentas.

## ADR-055 — Perdón de partes de un gasto compartido (EP-09)

**Estado** Propuesto.

El pagador puede marcar una parte como `NO_REIMBURSEMENT` al financiar el gasto o después. Se rechaza si una aplicación de reembolso vigente ya consume parte de esa obligación. Se serializa con los pagos bajo el mismo bloqueo de hogar. El snapshot de reparto se conserva y la parte queda cerrada para el cálculo del saldo y para la aceptación. La política `NO_REIMBURSEMENT` y el estado `CLOSED` son hechos compartidos visibles en el hogar.

Para un importe positivo, el titular del adelanto debita Gasto y acredita Por cobrar en su propio espacio, con categoría de gasto. El asiento se atribuye a la fecha del gasto. Una parte pendiente queda cerrada sin asiento del participante. Si se había aceptado, el participante recibe en su bandeja personal una confirmación pendiente, incluso tras salir del hogar. Su presupuesto y libro conservan el cargo hasta que esa persona confirme o autorice la reversión por el flujo de anulación. Si nunca confirma, la deuda sigue cerrada y el asiento personal sigue vigente. Así se preserva su consentimiento.

La conciliación agrega la reclasificación vigente al efecto de asientos propios del gastador y excluye las partes perdonadas de la obligación exigible. Para quien recibió el perdón, la diferencia de exigibilidad conserva el Por pagar mientras su reversión esté pendiente. El Down se detiene si existen hechos de perdón.

## ADR-056 — Cierre administrativo de gastos bloqueados (EP-09)

**Estado** Propuesto.

Un administrador puede cerrar un gasto `PENDING_PAYER` si su pagador salió. El snapshot pasa a `REJECTED` y las partes pendientes quedan cerradas. Puede cerrar un gasto `VOIDING` si salió un titular pendiente de confirmar. El snapshot pasa a `VOIDED` y el sistema guarda una tarea por cada titular cuya reversión aún no se contabilizó. El hecho de cierre registra el administrador, el gasto, la fecha y el estado anterior.

El cierre no contabiliza en ningún espacio personal. Cada titular puede confirmar desde su bandeja personal, incluso después de salir. Solo ese titular autoriza el contraasiento de su espacio. Una reversión confirmada en el flujo de perdón también satisface la tarea pendiente del mismo asiento.

### ADR-017 · Ajustes de gastos liquidados

**Estado de la implementación EP-09** Propuesto.

Un pago confirmado y aplicado protege el gasto original. El pagador puede registrar un nuevo snapshot vinculado con un delta positivo por un cobro adicional o negativo por una devolución. Usa una cuenta propia activa y autoriza su asiento al registrar. Se conserva el reparto original si no se envía otro. Un reparto original por importes fijos se reutiliza como proporción, con redondeo determinista.

Cada participante acepta su delta y contabiliza su propio asiento en la misma operación. El saldo exigible cambia por esa parte desde la aceptación. El rechazo disputa el ajuste sin retirar los deltas ya aceptados. También se puede rechazar la parte pendiente de un gasto original con pagos aplicados. Sus partes aceptadas siguen exigibles mientras exista una aplicación vigente. Un pago cancelado no mantiene exigible el gasto disputado. La corrección del gasto liquidado usa un ajuste, porque una aplicación vigente impide la anulación. Si el pagador lo anula, cada parte aceptada conserva su efecto exigible hasta la confirmación de su reversión. Las aplicaciones de reembolso se reservan sobre partes disponibles para liquidar. Un delta en reversión conserva su efecto en el neto, pero su parte no admite una nueva aplicación mientras se revierte.

Un cobro adicional usa el asiento ordinario de EP-08. Una devolución debita la cuenta que recibió la devolución, acredita el gasto propio y acredita Por pagar por las partes de los participantes. Cada participante que acepta debita Por cobrar y acredita su gasto. La conciliación resta con signo los movimientos propios todavía no exigibles. La validación bajo el bloqueo del hogar impide un total o una parte negativos al registrar y al aceptar una devolución, y al rechazar o anular un incremento. El tope parte del reparto aceptado o propio del pagador, excluye los perdones y reserva las devoluciones pendientes. Un incremento con partes pendientes o rechazadas queda fuera de la capacidad de devolución hasta que todas sus partes se acepten. Esto permite anular un incremento rechazado. En una devolución con el reparto por defecto, las partes aceptadas y activas se ponderan por su capacidad restante después de descontar devoluciones aceptadas y reservas. Se redondea hacia abajo y se entrega el sobrante primero al pagador si conserva capacidad y luego por orden de membresía. El reparto por defecto también omite a quienes salieron. Incluirlos explícitamente devuelve 400.


## ADR-057 — Gasto personal con dinero apartado para una meta (AMUNI-150)

**Estado** Propuesto.

El gasto se registra mediante el servicio ordinario de movimientos, con su autorización, reserva idempotente y auditoría. La fachada SQL `record_goal_use` bloquea la meta y luego la cuenta antes de leer el apartado. Invoca `record_financial_transaction` para contabilizar un `EXPENSE` por el importe total con categoría activa. Registra un `USE` por el menor valor entre el gasto y el apartado vigente, con FK compuesta al movimiento del espacio. El excedente exige disponible libre y el libro comprueba el piso de efectivo. El contraasiento, el presupuesto y Actividad conservan la semántica del gasto ordinario.

El progreso es la suma del neto anterior sin cuenta, los apartados vigentes y lo usado. La parte pagada sigue contando para el objetivo y una meta lograda conserva `achieved` mientras el progreso cubra su objetivo. Un retiro reduce el progreso. El uso reduce el apartado y aumenta lo usado por el mismo importe.

La fachada pública de reversión delega la contabilización al núcleo existente. Para gastos vinculados, toma los bloqueos en orden meta, cuenta y libro. Tras el contraasiento comprueba el disponible para reconstruir el apartado y anula el uso dentro de la misma transacción. Una cuenta o meta archivada debe reactivarse antes, como al anular un retiro vigente con cuenta (ADR-051). La llamada directa al núcleo queda reservada al dueño de las funciones y un trigger exige que exista la reversión antes de anular el uso.

El replay conserva la respuesta del momento de la creación. Guarda una copia privada vinculada por FK a la reserva idempotente. La purga de la reserva elimina la copia y conserva el historial de la meta y del movimiento. Los importes y las descripciones quedan fuera de logs y auditoría.

El Down de 00059 se admite cuando aún no existe historial de usos. Falla atómicamente si hay algún uso, incluso revertido. Con datos, se mantiene 00059 y se corrige hacia adelante. La fachada de reversión en la base conserva el reapartado ante solicitudes de un backend anterior. Las lecturas anteriores calculan mal el progreso de una meta con usos, por lo que un rollback de aplicación requiere conservar la lectura compatible antes de volver a exponer las metas.

## ADR-058 — Outbox de movimientos personales

**Estado** Aprobado por el usuario el 2026-12-20.

Hoy ningún consumidor procesa eventos de movimientos personales. Se difiere su emisión, incluidas las reversiones, hasta incorporar el primer consumidor. El asiento, el movimiento, la auditoría y la referencia idempotente se confirman juntos. Al incorporar el consumidor, el evento se insertará en esa misma transacción con identificadores mínimos y entrega idempotente. La decisión mantiene las garantías de las operaciones que ya emiten eventos.

## ADR-059 — Eventos y proyectos (AMUNI-151, AMUNI-167 y AMUNI-168)

**Estado** Aprobado por el usuario el 2026-12-24 para el espacio personal y el hogar. Amplía ADR-034, ADR-064 y ADR-071.

### Producto y consumo

Presupuestos conserva el mensual y añade «Eventos y proyectos» / “Events and projects”. Cada evento tiene nombre, inicio, fin igual o posterior al inicio y objetivo positivo en la moneda del espacio. Las fechas civiles orientan la ordenación y las sugerencias. Admitimos anticipos y pagos fuera del intervalo. La fecha de fin no archiva el evento. Pueden archivarlo o reactivarlo el titular personal o los integrantes activos del hogar, según el espacio.

En el espacio personal, un movimiento pertenece a lo sumo a un evento por asignación explícita. Conserva su categoría y consumo mensual. Los dos presupuestos son vistas independientes, sin traspaso de sobrante. Cuenta el importe completo de `EXPENSE`, incluidas tarjetas, compras a cuotas y condonaciones registradas como gasto. En `LOAN_PAYMENT` se suman únicamente intereses y cargos positivos. Se excluyen capital puro, desembolsos, cobros, ingresos, transferencias, pagos de tarjeta, aperturas, ajustes, reembolsos y reversiones. Una reversión conserva el vínculo histórico con aporte cero e impide volver a asignar el original. El disponible puede ser negativo. La suma SQL usa numeric y conversión comprobada a bigint. Go comprueba la resta int64 y entrega importes decimales como texto.

Las proyecciones personales de EP-08 (00044, 00047 y 00055) identifican asientos, no filas de `financial_transactions`. El consumo propio procede de la partida EXPENSE con signo, según `get_shared_expense_budget_consumption`. La financiación completa del pagador puede diferir de esa parte y los ajustes pueden devolver dinero. Se rechazan estas proyecciones con `EVENT_EXPENSE_SHARED`. El presupuesto personal mensual mantiene ADR-050. El hogar usa el gasto compartido de ADR-064, con un vínculo independiente.

### Escrituras personales, plan y privacidad

Solo el titular activo tiene acceso. Se revalida en cada transacción. El alta reserva la clave idempotente antes del control de plan y devuelve el evento vigente en una repetición, o 404 tras su eliminación. El alta de un gasto ordinario o a cuotas admite `eventBudgetId` en la misma transacción. El UUID forma parte de la huella solo cuando se envía. El replay no reasigna un gasto ya movido. El contrato y los cursores se detallan en el documento 06.

En altas ordinarias y compras a cuotas, una vez resuelta la idempotencia se bloquea el evento activo antes de las cuentas y los saldos. El gasto recién creado se vincula dentro de esa transacción. Una repetición ya confirmada devuelve el movimiento incluso si el evento se archivó o eliminó. Ninguna escritura adquiere el bloqueo del evento después de contabilizar. Las reversiones y los pagos de préstamo no bloquean eventos. La purga de una cuenta cerrada (00071) elimina los vínculos al borrar movimientos y los eventos al borrar el espacio.

Para asignar, trasladar o quitar un gasto existente se bloquea el evento de destino y después el movimiento. Una lectura posterior en READ COMMITTED comprueba la reversión y el vínculo. Un único UPSERT por movimiento hace atómico el traslado. Quitar comprueba también el evento para que un reintento antiguo no borre un vínculo nuevo. Un evento archivado conserva los gastos, admite quitarlos y rechaza nuevas asignaciones. Eliminarlo borra solo el plan y sus vínculos. Los cambios efectivos de nombre, fechas, objetivo o estado rotan la versión UUIDv7 y se exige `Budget-Version` también al eliminar. El consumo cambia independientemente de esa versión. La auditoría guarda identificadores y acción, sin nombres, descripciones ni importes.

Free admite un evento ACTIVE por espacio y Plus no impone tope. Solo crear y reactivar consumen cupo bajo el bloqueo de ADR-071. La beta mantiene `PLAN_LIMITS_ENFORCED=false`. Al volver a Free se conservan edición, asignación, lectura y archivo de todos los eventos existentes. El plan de cada espacio informa de su uso independiente.

### Eventos del hogar (AMUNI-168)

**Decisión de producto aprobada.** ADMIN y MEMBER activos tienen las mismas facultades que en el presupuesto mensual del hogar. Se puede añadir, mover o quitar un gasto desde el detalle y elegir un evento activo al registrar el gasto. La fecha no limita la elección. Cada pago confirmado o en disputa aporta su importe completo con el signo de ADR-064, también en el presupuesto mensual correspondiente. El reparto, las aceptaciones individuales y los reembolsos entre integrantes no añaden importes al evento.

**Criterios de implementación propuestos.** Un gasto en PENDING_PAYER puede asignarse y figura pendiente con aporte cero. Confirmarlo activa su aporte. Rechazarlo o iniciar su anulación lo deja a cero con vínculo histórico que puede quitarse. Una edición de ADR-065 traslada el vínculo al reemplazo en la misma transacción. Cada ajuste hereda al crearse el evento del original, incluso archivado, y desde entonces se clasifica por separado. Cambiar el vínculo del original después no mueve sus ajustes. Estas correcciones mantienen la historia económica aunque el archivo impida nuevas asignaciones manuales. Borrar el evento retira sus vínculos y conserva gastos y libro.

Cada escritura toma primero `lock_household` y revalida la membresía. Una creación resuelve el reintento antes del cupo. El registro del gasto resuelve la clave antes de validar y bloquear el evento y antes de financiarlo. Una repetición devuelve el identificador guardado aunque se haya archivado o borrado el evento. Asignar desde el detalle ya está serializado por el hogar y solo bloquea el evento de destino. La salida, el cambio de plan, las ediciones y las anulaciones participan en ese orden. La versión protege los datos y el estado del plan, independientemente del consumo. La auditoría reutiliza las acciones de 00079.

Desplegar 00080 antes de la API. El cierre del hogar archiva los eventos y conserva los vínculos comunes. La purga personal no afecta a la historia del hogar. El Down toma bloqueo exclusivo sobre las dos tablas y aborta con eventos o auditoría del hogar. Solo se admite en desarrollo o CI vacío. Con datos, conservar el esquema y corregir hacia delante.

### Migración y reversión del espacio personal

Aplicar 00079 con goose antes del backend. Las tablas nuevas no reescriben el libro. Reemplazar los CHECK de auditoría exige ACCESS EXCLUSIVE sobre `audit_events` durante la validación de las filas existentes. Programar con poca carga y medir en una copia representativa. El límite de espera de cinco segundos acota la adquisición del bloqueo, no la duración del escaneo. El catálogo conserva 00057, 00067 y DATA_EXPORTED de 00070. El Down se limita a desarrollo o CI, bloquea las tablas y falla atómicamente con eventos o auditoría de eventos. Con datos, conservar el esquema al revertir el código y corregir hacia delante. La purga y la exportación se describen en 03 y 05.

## ADR-060 — Categorías de correo, consentimiento y baja con un clic

**Estado** Propuesto el 2026-12-21.

Los mensajes de cuenta y las novedades comerciales tienen finalidades distintas. Clasificamos cada plantilla antes del envío y rechazamos cualquier tipo desconocido.

| Categoría | Finalidad | Control |
|---|---|---|
| `transactional` | Verificación inicial o de cambio de correo, recuperación, invitación y bienvenida sin promociones | Obligatorio, sin baja |
| `security` | Avisos de cambio de contraseña y de correo | Obligatorio, sin baja ni enlaces de acción |
| `notification` | Entradas, reincorporaciones, salidas y retiros del hogar | Activo inicialmente, baja independiente |
| `marketing` | Futuras novedades y ofertas | Desactivado inicialmente, requiere consentimiento explícito. Sin campañas ni plantillas activas |

El GET y PATCH autenticados de `/api/v1/me/profile` usan exclusivamente al titular de la sesión. Cambiar la preferencia del hogar no concede permiso comercial. El consentimiento en Perfil es voluntario. La casilla empieza vacía y solo refleja una selección anterior si se guardó. En la misma transacción que cada cambio comercial se añade evidencia con fecha, decisión, origen y versión del texto. Los reintentos con el mismo valor conservan la evidencia original.

Texto `profile-v1` en español e inglés, respectivamente.

- «Quiero recibir por correo novedades y ofertas de Amuniva. Puedo darme de baja cuando quiera.»
- “I want to receive news and offers from Amuniva by email. I can unsubscribe at any time.”

Cada cambio de membresía genera un evento de outbox por destinatario dentro de la transacción. La persona afectada conoce su propio retiro. El resto ve una salida sin identificar quién la decidió. Se usan solo el nombre del hogar y el nombre visible, con un texto genérico si este último falta. Cada entrega requiere una cuenta activa y verificada. El worker vuelve a comprobar la preferencia y la membresía antes de enviar. El ID del evento es la clave de idempotencia. Una baja no puede retirar un mensaje ya entregado al proveedor.

Para ambas categorías opcionales, el adaptador comprueba el permiso e incluye un enlace visible y las dos cabeceras de [RFC 8058](https://www.rfc-editor.org/rfc/rfc8058.html). El POST público admite formularios simples y multipart, comprueba una firma HMAC-SHA256 de propósito exclusivo ligada al usuario y a la categoría, y no depende de cookies ni de Origin. La respuesta es uniforme para usuarios inexistentes, firmas inválidas y bajas repetidas. GET únicamente presenta la confirmación. Se limita el tráfico por IP y globalmente. El token no caduca mientras se conserve la clave. Un enlace reenviado permite retirar ese permiso, nunca activarlo ni consultar la cuenta.

### Referencias para revisión legal y operativa

Esta guía técnica no constituye asesoría legal. **Se requiere revisión legal antes de enviar marketing**, incluyendo jurisdicción, base jurídica, conservación de evidencia, textos vigentes, aviso de privacidad, dirección postal y ejercicio de derechos.

- Para El Salvador, revisar el consentimiento expreso, informado y demostrable conforme a la [Ley para la Protección de Datos Personales, decreto 144, arts. 26–28](https://agenciadeciberseguridad.gob.sv/documentos/decretos/decreto_144_proteccion_datos.pdf#page=15).
- Si resultan aplicables, revisar la prueba y retirada del consentimiento del [RGPD, arts. 7 y 21](https://eur-lex.europa.eu/eli/reg/2016/679/oj/eng) y las reglas nacionales de comunicaciones comerciales derivadas de [ePrivacy, art. 13](https://eur-lex.europa.eu/eli/dir/2002/58/oj/eng).
- Para EE. UU., evaluar identificación del remitente, asunto, dirección postal válida y baja conforme a la [guía CAN-SPAM de la FTC](https://www.ftc.gov/business-guidance/resources/can-spam-act-compliance-guide-business).
- Verificar en mensajes reales autenticación, alineación, baja y reputación según las guías para remitentes masivos de [Gmail](https://support.google.com/a/answer/81126) y [Yahoo](https://senders.yahooinc.com/faqs/). La firma DKIM debe cubrir ambas cabeceras de baja. Las pruebas locales de MIME no acreditan esa firma.


## ADR-061 — Privacidad de las sesiones y cambios de credenciales (AMUNI-153)

**Estado** Propuesto el 2026-12-21.

Para reconocer y cerrar sesiones, el titular necesita distinguirlas sin convertir el perfil en un registro de localización. Cada sesión tiene un UUIDv7 independiente del secreto de la cookie y del ID interno. Al iniciar sesión se conserva únicamente la familia aproximada del navegador en una lista cerrada. Los clientes desconocidos y las sesiones anteriores aparecen como «Otro navegador». El User-Agent es falsificable y queda fuera de las decisiones de acceso. Omitimos la IP, la versión, el sistema operativo y la cadena original. El límite por IP sigue usando memoria temporal del proceso. Las fechas de creación y actividad aprovechan el refresco condicional de cinco minutos y la purga de sesiones existentes.

El perfil lista y cierra sesiones USER propias. Los cambios de contraseña y correo conservan la sesión que ejecuta el cambio, con su vencimiento original, y revocan todas las demás, incluidas las de consola. Confirmar el correo exige una sesión de la cuenta solicitante y una acción explícita sobre el enlace. Se puede iniciar sesión en la propia página con la dirección anterior. Un lector automático de correo no puede consumir el enlace al abrirlo.

La huella idempotente usa HMAC-SHA256 y una clave derivada de la cookie con un prefijo exclusivo. Incluye operación, clave de idempotencia, contraseña actual y nuevo valor. La web conserva la clave y la huella del intento solo en memoria hasta resolverlo o cerrar la sesión. Una recarga de página pierde esa continuidad.

Durante 60 minutos desde la reserva, un reintento exacto en la misma sesión válida devuelve el resultado guardado (204 para contraseña y 202 para correo). El servidor vuelve a validar la sesión, pero omite Argon2id porque no ejecuta el cambio, no revoca sesiones y no encola correo. Una contraseña distinta cambia la huella y produce un conflicto. Tras vencer, la clave devuelve 409 hasta la purga. Una vez borrada la reserva, la petición vuelve a requerir autenticación con la contraseña vigente.

La ventana de una hora cubre reintentos transitorios y conserva íntegra la cuota de tres solicitudes de cambio de correo por hora, calculada con esas mismas reservas. Acortarla permitiría recuperar cuota antes de tiempo. El worker purga las reservas vencidas al arrancar y en ciclos de hasta cinco minutos. Una parada o un retraso del worker puede prolongar la presencia de la huella en la tabla, sin ampliar la ventana de reintento. Las demás operaciones mantienen sus plazos.

**Riesgos residuales aceptados**

- Un volcado de la base de datos por sí solo carece de la clave HMAC. Si se obtiene además la cookie correspondiente y se conocen los demás campos, la huella permite comprobar contraseñas fuera de línea sin el coste de Argon2id. La retención corta reduce la exposición. La purga no elimina copias ya extraídas ni respaldos. Una derivación lenta aplicada solo a la cookie tendría un coste único por sesión para quien ya posee ambos datos y añadiría trabajo a cada petición.
- Quien controla la dirección de destino puede inferir su disponibilidad por la llegada del mensaje, igual que en el registro. El estado HTTP y la cuota son iguales para destinos libres y ocupados.
- El perfil web omite las sesiones de consola y no permite cerrarlas individualmente ni con el cierre masivo de sesiones web. Los cambios de contraseña y de correo sí las revocan.
- La máscara del aviso enviado al correo anterior conserva la inicial y revela el dominio completo del nuevo correo para facilitar su reconocimiento.

La solicitud y el aviso guardan los datos de entrega fuera del payload del outbox. La solicitud se elimina al sustituirla, consumirla o cambiar la contraseña. La purga del evento procesado a los 30 días elimina por cascada cualquier dato de entrega restante. Un evento agotado requiere revisión operativa y conserva sus datos hasta su resolución.

## ADR-062 — Monitoreo de errores y disponibilidad (AMUNI-158)

**Estado** Propuesto, 2026-12-21. Piloto en el VPS de Coolify. [Operación y retirada](07-owlee.md).

**Decisión.** Probar Owlee en un recurso separado del mismo VPS, con SQLite y límites de recursos. Usar los SDK oficiales de Sentry en Go y el navegador. Un único DSN público por entorno y la etiqueta `component` distinguen API, worker y web. La falta de `SENTRY_DSN` desactiva el cliente, el túnel y la ampliación de CSP. No se reemplazan los logs de `slog` ni se exportan a Owlee.

**Señales.** Capturar pánicos HTTP y de handlers del outbox, 5xx inesperados de la API y excepciones de la web (globales, promesas sin manejar y límites de error del router). Excluir los 4xx, los conflictos transitorios previstos y el 503 de readiness, que vigila una sonda. Un pánico que produce un 500 genera un único evento. Su huella incluye componente, clase, plantilla de ruta cuando existe y agrupación por defecto del SDK para distinguir las pilas de los handlers. Los fallos del proveedor no cambian la respuesta ni los reintentos del worker. La entrega es de mejor esfuerzo, con hasta dos segundos de vaciado al cerrar los clientes Go.

**Datos permitidos.** Reconstruir el evento en `BeforeSend` o `beforeSend` con ID aleatorio del evento, hora, plataforma, gravedad, componente, clase técnica o estado HTTP, entorno, release, versión de Go o familia de navegador y plantilla compilada de la ruta (`Request.Pattern` o `match.fullPath`). Se permiten metadatos de protocolo del SDK, agrupación por fallo, funciones y líneas de código Go sin rutas absolutas y posiciones numéricas de JS sin URL. El valor del pánico y el texto original de la excepción se descartan incluso cuando parecen inocuos.

**Datos excluidos.** Nunca enviar importes, saldos, descripciones o notas financieras, nombres de cuentas, hogares o personas, correos, identificadores de usuario, sesión o recurso, credenciales, tokens (incluidos fragmentos `#token=`), cookies, autorización, cabeceras del cliente, cuerpos de petición o respuesta, query strings, IP del usuario, User-Agent completo, contenido del DOM, variables locales o adjuntos. Ningún identificador estable, ni siquiera opaco. La ruta y la release permiten agrupar regresiones sin vincular actividad individual. Sin `sendDefaultPii`, con recolección explícitamente restringida, sin breadcrumbs, replay, sesiones, logs del SDK ni tracing. El muestreo de trazas es cero por coste en el VPS y por el riesgo de propagar información de navegación.

**Web.** Vite no tiene configuración pública dinámica previa. El proxy valida el DSN HTTPS sin contraseña y genera un meta en la copia temporal del HTML al arrancar. La web comprueba otra vez el DSN, entorno y release antes de importar el SDK. Go, proxy y web admiten puertos del 1 al 65535. La aplicación importa `@sentry/browser` en tiempo ocioso o tras `load` y habilita solo los manejadores globales. Se conserva el protocolo oficial y el presupuesto inicial. Se pierden errores previos a la carga y fallos del propio chunk. La CSP solo suma el origen HTTPS extraído del DSN.

**Control de ingesta.** El navegador envía envelopes sin credenciales al túnel del mismo origen. El DSN es público y cualquier cliente puede fabricar una petición. Antes de reenviar, Caddy consulta la cuota en la API mediante la forma expandida de `forward_auth` para omitir el método y la URI originales. La subpetición interna viaja sin cuerpo y comunica únicamente la IP resuelta por el proxy. La API exige un par confiable y rechaza consultas o cabeceras de método y URI reenviados. Caddy entrega el evento si recibe un 204. Reutiliza el limitador en memoria con ventanas fijas de 5 por minuto y 50 por 24 h por IPv4 o prefijo IPv6 /64. Así se usa la imagen estándar de Caddy y se descarta el exceso antes de consumir la cuota común del colector. Hay límites de capacidad, reinicio de contadores por despliegue y riesgo de abuso distribuido. Vigilar 429 y descartes es obligatorio.

**Red.** La API conserva exclusivamente redes internas. En Compose su SDK usa un transporte HTTP en `httpx/sentrytunnel` hacia `sentry-proxy:8090` por `proxy_api`, sin redirecciones. El puerto queda sin publicar y exige el par TCP de esa subred. Ambos túneles limitan el cuerpo a 32 KiB y fijan proyecto y destino mediante el DSN. Caddy borra consulta y cabeceras, incluidas las de reenvío, antes del salto HTTPS. La prueba con un receptor TLS comprueba las cabeceras recibidas tras cada actualización. El ingreso de Owlee puede añadir sus propias cabeceras de proxy y se configura sin confiar en ellas. Se amplía ADR-046 con salida por `egress` desde Caddy en Coolify, incluso con el cliente desactivado. El worker envía directamente y es el único que monta la clave de Resend. PostgreSQL y el migrador siguen aislados.

**Disponibilidad y retención.** Caddy publica dos alias mínimos para las sondas existentes, `/healthz` y `/readyz`. El monitor comparte CPU, disco, red y fallos del VPS con el producto. Un monitor externo gratuito debe alertar por `/healthz` de forma independiente. Retener eventos brutos y muestras de uptime 14 días, copias cifradas externas siete días adicionales como máximo. Los grupos activos pueden conservar contadores hasta que expiren sus últimos eventos. Revisar las alertas y eliminar los mensajes del canal a los 14 días.

**Salida.** Si el piloto no resulta fiable, comprobar primero retención, región, tratamiento de datos y cuotas de Sentry Cloud. Sustituir solo el DSN y recrear los servicios. No se migra el histórico. Mantener las sondas externas y trasladar la de readiness antes de retirar Owlee.

## ADR-063 — Verificación opcional en dos pasos para la web (AMUNI-154)

**Estado** Propuesto el 2026-12-21.

### Alta y manejo de credenciales

La sesión USER revalidada y la contraseña actual autorizan un alta durante diez minutos. Iniciar otra sustituye la pendiente. El primer código válido de esa misma sesión confirma el factor y consume el paso. Un factor pendiente nunca restringe el login. El worker purga altas y desafíos caducados en lotes junto a las sesiones. La API comprueba los plazos aunque el worker esté detenido.

Usamos [RFC 6238](https://www.rfc-editor.org/rfc/rfc6238) con HMAC-SHA-1, seis cifras, intervalos de 30 segundos y tolerancia de un paso en cada sentido. El secreto de 20 bytes procede de `crypto/rand`. La biblioteca estándar de Go permite verificarlo sin dependencias adicionales y comprobar los vectores del RFC. AES-256-GCM con nonce aleatorio incorporado autentica el usuario, la sesión de alta y la versión de clave `web-totp-v1`. El secreto solo sale de la API durante el alta por HTTPS. La SPA genera la URI otpauth y el SVG en el dispositivo con `qrcode.react` 4.2.0, fijado en el lockfile, sin dependencias de ejecución adicionales aparte de React. Se carga bajo demanda. No hay llamadas a terceros, estilos inline, imágenes data ni cambios de CSP.

Cada lote incluye diez códigos de 128 bits aleatorios en Base32 sin relleno. Solo se conserva el SHA-256 del valor canónico en mayúsculas. La regeneración sustituye todo el lote. La desactivación elimina el factor y los códigos. Ambas exigen contraseña y TOTP o recuperación. Activar y desactivar cierran las demás sesiones USER y cancelan cambios de correo pendientes. La consola sigue separada. ADR-070 separa también los códigos y el índice de factor activo por propósito.

El patrón de ADR-061 incluye el código en la huella HMAC cuando se aporta. Las reservas duran una hora. Un reintento exacto de desactivación devuelve 204. Para alta, confirmación y regeneración ya completadas devuelve 409 sin duplicar efectos ni guardar la respuesta secreta. Si se pierde la respuesta, consultar el estado y reiniciar el alta o regenerar el lote con prueba fresca. La web mantiene las claves de reintento en memoria y descarta los secretos al cerrar el panel. Las respuestas llevan `Cache-Control: no-store`.

### Inicio de sesión y protección de cambios

Solo una contraseña válida en una cuenta activa desbloqueada permite distinguir el 202 con desafío del 204 con sesión. Los demás casos mantienen el 401 genérico y el trabajo de Argon2id de ADR-008. Quien ya conoce las credenciales puede inferir que hay 2FA. Un desafío de 32 bytes aleatorios se entrega en la cookie `__Host-amuniva_challenge` con Secure, HttpOnly, SameSite=Strict, Path=/ y sin Domain. Evita exponerlo a JavaScript y al almacenamiento de la SPA. Las dos escrituras exigen mismo origen. El hash SHA-256, el usuario y el correo de la primera pantalla vinculan el segundo paso. Repetir el primer paso reemplaza el desafío de la cuenta, incluso en otra pestaña.

La contraseña por sí sola no crea sesión, no revoca la anterior y no limpia el contador cuando hay 2FA. El desafío vence a los cinco minutos o cinco intentos. Ambos pasos tienen cuotas separadas de 20 intentos por IP cada 15 minutos. Las escrituras de seguridad comparten además diez por usuario y minuto. Los fallos de contraseña y de código comparten el bloqueo progresivo de 1, 5, 15 y 60 minutos por cada cinco fallos. Los errores del segundo paso son genéricos. Tras vincular el desafío y el correo a la cuenta, se comprueba el bloqueo temporal antes de gastar un intento. Bajo el bloqueo de usuario se vuelve a validar el desafío y se exige un paso estrictamente superior al último aceptado o el consumo único de un código de recuperación. Consumo, eliminación del desafío, sesión con marca MFA y evento se confirman juntos.

Cambiar contraseña o solicitar cambio de correo exige además el factor activo porque ambas credenciales permiten tomar control de la cuenta. La confirmación de correo conserva el enlace y la sesión de ADR-061. El restablecimiento por correo conserva el factor confirmado, invalida desafíos y sesiones y exige un nuevo login con 2FA. Cada consumo de un código de recuperación produce un aviso obligatorio de seguridad ES/EN, tanto en el login como al reautenticarse. La misma transacción registra cuántos códigos quedan en ese lote justo después del consumo, antes de sustituirlo o eliminarlo. El alta, la baja y la regeneración producen sus propios avisos. Ninguno contiene acciones sensibles. El payload del outbox solo contiene el ID del usuario. El contador queda ligado al evento y se purga en cascada. El worker solo puede resolver eventos reclamados y reutiliza el ID de evento como clave de entrega.

### Riesgos y recuperación manual

- El phishing en tiempo real, el control del navegador y el robo simultáneo de la BD y la clave quedan fuera de la protección de TOTP. El desfase de reloj puede obligar a esperar al siguiente paso. Sincronizar el host y vigilar los errores sin registrar secretos.
- Una respuesta de códigos perdida exige otro factor válido. Perder el dispositivo y todos los códigos puede impedir recuperar la cuenta. Soporte debe abrir un expediente restringido, avisar a la dirección ya registrada, comprobar titularidad mediante evidencia independiente previamente disponible y escalar para revisión humana de seguridad. No pedir contraseñas, secretos, códigos ni saldos. El correo por sí solo no autoriza retirar el factor. Si la evidencia es insuficiente, mantener el bloqueo. Una intervención excepcional requiere autorización explícita, procedimiento auditado, revocación de sesiones y aviso al titular. Este cambio no habilita ninguna operación administrativa de retirada.
- Las cuotas en memoria son por proceso. Un atacante con la contraseña puede interrumpir desafíos y agotar la cuota. La purga lógica no borra respaldos. La rotación de la clave con factores activos requiere un procedimiento de recifrado revisado antes de reemplazarla (doc 07).

## ADR-064 — Presupuestos mensuales del hogar (AMUNI-155)

**Estado** Propuesto el 2026-12-21.

### Acceso y modelo

Toda membresía activa ADMIN o MEMBER puede consultar, crear, copiar, modificar y eliminar el presupuesto del hogar, sus asignaciones y la clasificación de los gastos. Esto incluye meses previos al ingreso, como en ADR-049. La API exige sesión, comprueba el tipo de espacio y revalida la membresía en la transacción. Toda búsqueda de recursos incluye el hogar. Un tercero, una persona retirada o un recurso de otro espacio reciben el mismo 404. Las escrituras requieren mismo origen y aplican la cuota general de ADR-038.

La migración 00039 reserva `budgets` a PERSONAL y 00004 hace lo mismo con `transaction_categories`. La 00067 conserva ambas restricciones. `household_budgets` referencia al hogar y admite un único presupuesto por hogar y mes. Su moneda procede del espacio. Las claves compuestas de `household_budget_allocations` y `household_expense_categories` impiden cruzar espacios. La creación inicial aprovisiona siete categorías con UUIDv7 propios del hogar y nombres traducibles. Clasificar un gasto compartido cambia únicamente su vínculo con una categoría del hogar. Se permite reclasificar gastos vigentes del mes, incluidos los históricos, y quitar la categoría. El borrado del presupuesto conserva la clasificación, el gasto y la auditoría.

Se aplican la ventana civil, el tope opcional, el cálculo de disponible y la copia desde el último mes anterior de ADR-034. Se copian el tope y las asignaciones del mismo hogar. Cada mes calcula su propio consumo. La creación reserva la clave idempotente por actor y operación, con el hogar en la huella canónica. Una repetición tras el borrado devuelve 404 mientras siga vigente la reserva.

### Consumo, aporte y privacidad

El hogar mide cuánto se pagó por las compras comunes. El aporte se atribuye a quien financió el pago completo, incluso si otra persona lo registró o el pagador quedó fuera del reparto. El reparto determina obligaciones individuales y su aceptación podría ocurrir en otro mes. Sumar partes aceptadas dejaría temporalmente incompleto el consumo o lo duplicaría al combinarlo con el pago.

Se suma una vez cada pago de EP-08 en el mes civil de `expense_date` mientras el gasto esté en `CONFIRMED` o `DISPUTED`. Una disputa de reparto conserva el pago. Se excluyen pendientes, rechazados y anulaciones desde `VOIDING`, incluidas las cerradas administrativamente. Un ajuste contabilizado entra en su propia fecha y categoría, con signo negativo en una devolución. El reembolso entre integrantes, el perdón de una parte, el pago de tarjeta y las transferencias no añaden consumo. La clasificación ausente o sin asignación contribuye al total y a `unbudgeted`. Gastos netos y disponibles pueden ser negativos.

El detalle lee un único snapshot y deriva los totales y el desglose de los mismos pagos con aritmética comprobada. Las sumas por pagador cuadran con cada categoría y con el total del mes. Para distinguir integrantes activos con nombres repetidos o ausentes se deriva una clave estable con SHA-256 sobre los UUID binarios del hogar y del usuario. Se proyectan esa clave y el nombre visible cuando existe. La clave sirve solo para identificar la fila dentro del hogar y no concede acceso. Quienes salieron se agregan juntos como «Antiguo integrante» o “Former member”, sin identificadores. Una reincorporación vuelve a usar el nombre vigente. Para clasificar se entregan UUID público del gasto compartido, fecha, importe y categoría del hogar. La lectura excluye correos, datos de financiación, asientos, movimientos, saldos y categorías personales. El presupuesto personal mantiene su propia atribución según ADR-050.

### Edición concurrente y auditoría

Las escrituras bloquean primero el hogar como en EP-08 y después revalidan la membresía. Se compara la versión UUIDv7 del detalle con la cabecera `Budget-Version` dentro del bloqueo. Cada cambio efectivo de tope, asignación o clasificación genera una versión nueva. Un valor ausente, ambiguo o desactualizado devuelve 409 `BUDGET_VERSION_CONFLICT`. La web conserva la versión de apertura del formulario, recarga al detectar el conflicto y requiere revisar los cambios antes de volver a enviar. El borrado concurrente devuelve 404. Una creación simultánea para el mismo mes con otra clave devuelve 409 `BUDGET_PERIOD_EXISTS`.

La versión protege la edición del plan. Los pagos, anulaciones y cambios de membresía se reflejan al releer y no modifican el plan. Cada cambio efectivo registra acción, actor, hogar, presupuesto y solicitud en la misma transacción. Se conservan las acciones de ADR-034 y se añade `BUDGET_EXPENSE_CLASSIFIED` para cambiar o quitar la categoría compartida.

### Riesgos y reversión

El bloqueo del hogar puede producir contención con EP-08. El tamaño del detalle crece con los pagos del mes. Conviene medir ese coste antes de separar o paginar la clasificación. Los nombres repetidos o ausentes pueden ser ambiguos. La agrupación de antiguos integrantes evita identificarlos directamente en el desglose, pero los hechos ya compartidos pueden permitir inferencias.

La migración amplía el catálogo de auditoría bajo un límite de espera de bloqueo de cinco segundos. Aplicar con goose antes de desplegar. El Down se limita a desarrollo y CI vacíos y falla atómicamente si hay presupuestos, categorías o historial del hogar. En un despliegue, volver al código anterior conservando el esquema y corregir con una migración hacia delante. Si hace falta recuperar datos, restaurar un respaldo verificado en una instancia aislada.

## ADR-065 — Edición de un gasto compartido con reaceptación (AMUNI-156)

**Estado** Propuesto el 2026-12-21. Extiende ADR-017 y ADR-049.

### Autorización y estados

La edición conserva el pagador y genera un nuevo UUIDv7. El actor indica descripción, fecha, importe y reparto completo entre integrantes activos. Solo el pagador aporta cuenta o tarjeta activa propia y su categoría personal de gasto si consume una parte positiva. El formulario recupera la financiación en una lectura de su espacio personal que exige también pertenencia activa al hogar. Ambos identificadores quedan fuera de las respuestas del hogar.

| Situación | Acción y efecto en el mismo commit |
|---|---|
| Original en `PENDING_PAYER` | El registrador puede editar y dejar otro `PENDING_PAYER`. Si edita el pagador, financia el reemplazo y queda `CONFIRMED`. El anterior pasa a `VOIDED` sin asientos. |
| Original en `CONFIRMED` o `DISPUTED` | Solo edita el pagador. Se revierte su asiento, se cierran las partes pendientes, rechazadas o sin cargo y cada aceptación positiva pasa a `VOID_PENDING`. El original queda `VOIDING` mientras haya confirmaciones, después `VOIDED`. Se contabiliza el reemplazo `CONFIRMED` con respuestas nuevas. |
| Nueva parte positiva pendiente | `ACCEPT_EDIT` sobre el reemplazo revierte la parte anterior pendiente del actor y contabiliza la nueva como `ACCEPTED` con su categoría activa. Si falla cualquier paso, conserva ambas situaciones anteriores. |
| Rechazo de la nueva parte | `REJECT_EDIT` confirma la reversión anterior, deja la parte nueva `REJECTED` sin asiento y el reemplazo `DISPUTED`. La última confirmación cierra el original incluso al rechazar. |
| Participante nuevo o sin aceptación anterior | Responde al reemplazo sin contraasiento. Si salió del reparto o su nueva parte es cero, solo confirma la reversión que le quede. |
| Salida del hogar | Se revoca el acceso, también al replay. La parte nueva queda bloqueada mientras dure la baja. ADR-056 permite al administrador cerrar la anulación bloqueada. La tarea personal sigue disponible tras la salida y solo su titular puede revertir. Si vuelve con ambas decisiones pendientes, puede resolverlas juntas. |

Se rechazan estados terminales, gastos en anulación, ajustes y gastos con perdones de ADR-055. Toda aplicación vigente de EP-09, aun pendiente o disputada, impide editar. Tras un pago confirmado se usa el ajuste vinculado. Una cancelación libera la reserva. Un reemplazo admite otra edición únicamente cuando ha terminado la anulación anterior, incluidas las reversiones administrativas pendientes.

La bandeja unifica las dos decisiones en «Gasto editado» y compara fecha, descripción, total y parte propia. Solo se puede responder a una nueva parte pendiente con `ACCEPT_EDIT` o `REJECT_EDIT` y con el reemplazo en `CONFIRMED`. Los comandos ordinarios `ACCEPT` y `REJECT` nunca son válidos para responder a un reemplazo. Cuando corresponde la acción combinada, el servidor impide confirmar por separado la anulación de la parte original.

**Decisión de producto.** En cuanto un participante rechaza su nueva parte, el reemplazo pasa a `DISPUTED`. Los demás participantes ya no pueden aceptar ni rechazar sus nuevas partes. Solo pueden confirmar la anulación pendiente de su parte original. Para volver a pedir el consentimiento de todos, el pagador debe esperar a que termine la anulación anterior y editar de nuevo el gasto en disputa. Esa edición inicia otra anulación y crea otro reemplazo, conforme a ADR-017.

Si se anula el reemplazo o se perdona la nueva parte, el participante también puede confirmar por separado la anulación pendiente de su parte original.

El historial compartido conserva ambas filas. La actividad personal conserva originales y contraasientos con sus fechas y enlaza a la cadena solo para integrantes activos. Cada detalle permite recorrer un paso en cada sentido con `replaces` y `replacedBy`.

### Transacción e integridad

Se comprueba el permiso sobre el recurso y se bloquea el hogar antes de revalidar la membresía y reservar la clave del actor y operación. La huella incluye hogar, actor, acción, UUID del recurso y entrada canónica con descripción recortada, importes enteros y participantes ordenados por UUID. La misma solicitud devuelve el identificador guardado. Un cambio de entrada con la misma clave de operación devuelve 409. La excepción del registrador se revalida bajo bloqueo para una reserva nueva. La transacción guarda la referencia de idempotencia, ambos eventos de negocio, auditoría y outbox por cada cambio efectivo. No se guardan valores privados en los eventos.

El orden es hogar, gastos por ID, asignaciones y cuentas del titular. Se bloquea el conjunto de cuentas de financiación de ambos asientos en orden de ID y sus saldos por cuenta contable antes de revertir. Las nuevas filas del reemplazo son privadas de la transacción. El bloqueo inicial es común con EP-08, EP-09, bajas y clasificación de ADR-064. La fachada delega en los comandos existentes y conserva las comprobaciones del libro. El enlace inmutable exige dos FK del mismo hogar, unicidad en ambos extremos e ID interno estrictamente creciente. Así se evitan bifurcaciones y ciclos.

### Presupuestos, riesgos y reversión

ADR-064 excluye el pago anterior desde `VOIDING` y cuenta el nuevo al financiarse en el mes de su fecha. Se copia la clasificación del hogar si existía, incluso al cambiar de mes. La edición no modifica el plan ni su versión. En ADR-050 cada titular conserva el consumo original hasta su propio contraasiento. La respuesta sustituye o retira ese consumo en un solo commit. Un cambio de fecha retira el gasto del mes anterior y lo atribuye al nuevo. Ningún lector de un mismo snapshot suma ambos cargos.

Puede haber contención por hogar, una cuenta archivada puede impedir revertir y una salida puede demorar indefinidamente una reversión personal. Se conserva el consentimiento del titular y la conciliación de ADR-053. Desplegar 00068 con goose antes de la API y actualizar la web coordinadamente, pues un cliente anterior desconoce las nuevas acciones. El Down bloquea la tabla de enlaces, aborta con historial y restaura la fachada anterior solo en desarrollo vacío. Con datos se corrige hacia delante.

## ADR-066 — Protección de invitaciones y reintentos del hogar (AMUNI-157)

**Estado** Propuesto el 2026-12-21.

Cada destinatario normalizado por `identity.NormalizeEmail` admite cinco invitaciones PENDING sin vencer y diez altas en las últimas 24 horas, entre todos los hogares. El historial incluye respuestas, revocaciones y reenvíos. Al reenviar se descuenta la invitación que se va a sustituir solo del recuento de pendientes. Un replay idempotente devuelve el resultado original sin consumir cuota.

Después de autorizar al administrador y bloquear su hogar según ADR-048, la transacción toma un bloqueo asesor de PostgreSQL sobre el hash del correo con prefijo de operación. Una colisión solo serializa solicitudes independientes. Una sentencia posterior en READ COMMITTED cuenta las filas por correo exacto y ve cualquier alta confirmada durante la espera. El bloqueo dura hasta el fin de la transacción. Tanto el alta como el reenvío verifican la cuota antes de modificar invitaciones o crear eventos. Se conserva el 429 `RATE_LIMITED` de ADR-048. La espera global sugerida es de 60 segundos, ampliable por la cuota local del propio hogar. La respuesta omite identidad, contadores, otros hogares y fechas de terceros. Una cuota ocupada puede retrasar invitaciones legítimas hasta una respuesta o caducidad.

**Riesgo aceptado.** Aunque el error es uniforme, la espera de `pg_advisory_xact_lock` puede permitir inferir por latencia que hay otra invitación en curso hacia el mismo destinatario. Se acepta este riesgo para impedir que envíos concurrentes superen la cuota.

**Límite de la normalización.** Como en el modelo de identidad, cada dirección normalizada tiene su propia cuota. No agrupamos alias con `+tag` ni eliminamos puntos según el proveedor. Varias direcciones que llegan a un mismo buzón pueden consumir cuotas independientes.

Aplicar 00069 con goose antes de actualizar todas las instancias de API. El índice por correo y fecha complementa el índice parcial de pendientes de 00038. Su creación puede bloquear escrituras, por lo que conviene desplegar en baja actividad. El Down en desarrollo elimina solo el índice. En despliegues con datos, conservarlo y corregir hacia delante.

### Reintentos de escrituras con clave

La web conserva en memoria un intento por usuario, espacio, operación, recurso y huella del cuerpo canónico. Si una respuesta se pierde y se envía otro cuerpo, volver al primero reutiliza su clave. El mecanismo se comparte con los demás formularios de `idempotentWrite` y `personalWrite` porque siguen el mismo contrato de resolución. Una respuesta satisfactoria o un rechazo definitivo retira solo la clave correspondiente. Los intentos caducan en 24 horas y se limpian al cerrar sesión o revocar el hogar. El almacenamiento de pestaña, cuando se permite, conserva únicamente el último intento por destino con su HMAC y fecha.

El servidor ya vincula la clave y el contenido al actor y a la operación en la transacción contable. Una clave nueva puede representar otra compra idéntica. No se impone unicidad por importe, fecha o descripción. Para cubrir varios intentos tras una recarga cabría conservar más huellas firmadas en la pestaña, previa revisión de retención y privacidad.

## ADR-067 — Cierre, retención y anonimización de cuentas (AMU-115 y AMU-094)

**Estado** Propuesto, 2026-12-21. Requiere aprobación de producto y revisión jurídica antes de la beta.

### Estados y autorización

- Una salida ordinaria conserva la identidad, el espacio personal, los comprobantes propios y la posibilidad de liquidar después de salir (ADR-054). Una membresía histórica no autoriza a consultar el hogar.
- Desde ACTIVE, el titular confirma expresamente con sesión USER, contraseña actual y, si está activo, TOTP fresco o código de recuperación (ADR-061 y ADR-063). El servidor bloquea usuario, sesión y hogares en orden de UUID, también los anteriores. Revalida saldos por pareja, reembolsos en disputa o por confirmar, reparto, perdón, edición y reversión pendientes. Un ADMIN debe designar otro si quedan integrantes activos. SUSPENDED y CLOSED no cuentan entre los seis integrantes ni para el mínimo de administradores.
- El cierre atómico registra la salida LEFT y archiva el último hogar vacío. Cancela invitaciones pendientes enviadas o dirigidas al correo actual, enlaces de recuperación y verificación, cambio de correo, alta incompleta y desafíos MFA. Revoca todas las sesiones, retira permisos de correo opcional y recordatorios y registra la retirada comercial cuando corresponde. Encola un aviso obligatorio ES/EN con el canal de soporte. Se omite un recordatorio adicional para reducir envíos tras el cierre.
- CLOSED con `deletion_scheduled_at` representa la gracia de 720 horas. Mantiene el identificador, correo y credenciales para poder restaurar. No permite login, recuperación ni acceso personal. Antes del límite, únicamente el comando de soporte devuelve la cuenta a ACTIVE y deja evidencia con operador y motivo. Las sesiones, invitaciones, preferencias desactivadas y membresías del hogar siguen revocadas. La restauración y la purga compiten por la misma fila. En el instante límite ya no se permite restaurar, aunque se retrase el worker.
- CLOSED con `purged_at` es terminal. Una cuenta CLOSED sin esas marcas no es una orden de borrado. La purga libera el correo, lo reemplaza por un UUID aleatorio bajo `deleted.invalid` con unicidad SQL, borra verificación, nombre y avatar y restablece las preferencias restantes a los valores comunes. El UUID original solo sigue identificando la fila anónima y los vínculos compartidos. La interfaz muestra «Cuenta eliminada» o “Deleted account”.

### Integridad y camino privilegiado

Cada invocación de `purge_due_account()` elige una sola cuenta vencida con bloqueo y SKIP LOCKED. No acepta identificadores, fechas ni SQL. El worker confirma cada cuenta por separado. Un fallo dentro de la purga revierte la subtransacción completa. Bajo el mismo bloqueo registra solo el contador y el próximo intento, con espera exponencial de una hora hasta un máximo de 24 horas. Las demás cuentas vencidas siguen disponibles. El límite SQL local para ambas purgas es de 120 segundos por invocación (doc 07). `purge_retention()` limita cada tabla a 1 000 filas por transacción. Ambas funciones son SECURITY DEFINER del dueño sin login, con search_path fijo a pg_catalog y pg_temp, objetos cualificados y EXECUTE solo para app_worker entre los roles de aplicación. No hay permisos directos de purga. Un registro privado ligado a la transacción habilita únicamente las excepciones de los triggers durante estas funciones. La API no controla esa marca. TRUNCATE sigue prohibido.

La purga elimina el libro personal entero junto con su titular, sin alterar un asiento de un libro superviviente. Las FK compuestas fijan espacio y moneda de partidas y asientos. El hogar no tiene libro. Se eliminan los puentes de contabilización propios, se desvinculan referencias privadas de perdones y eventos de pago y se conserva cada pago final con prueba por FK de la purga de su deudor en lugar del asiento saliente. Un pago cancelable siempre exige asiento. Los asientos de los demás espacios permanecen inmutables y equilibrados. Se impide crear una nueva confirmación de perdón o reversión para alguien ya cerrado.

La purga borra también los eventos de salida ligados a la dirección eliminada. La FK con ON DELETE CASCADE cancela las solicitudes de cambio de correo cuyo `new_email` coincide con esa dirección, incluidas las iniciadas desde otras cuentas. Así se eliminan la dirección y los enlaces pendientes antes de liberarla. La cuenta del solicitante conserva su dirección actual y puede iniciar un cambio nuevo.

### Plazos técnicos propuestos

| Datos | Conservación |
|---|---|
| Espacio personal completo, cuentas, categorías, movimientos, libro y reparaciones, presupuestos, metas, obligaciones, credenciales, MFA, tokens y sesiones | Hasta la purga a partir del día 30. Las caducidades anteriores siguen vigentes, incluidas las sesiones a siete días de revocación o vencimiento. |
| Hogar, membresías y eventos históricos, gastos, aplicaciones, pagos, ajustes y liquidaciones | Mientras exista el historial compartido, incluso archivado. Se mantienen los hechos que explican los saldos de terceros. |
| auth_events | 90 días o antes al purgar al titular. |
| audit_events y account_deletion_events | 365 días. La purga anticipa el borrado de los registros vinculados y deja un hecho PURGED sin titular. |
| auth_login_throttles | 30 días sin actualización, con bloqueo vencido, o antes al purgar. |
| Outbox | 30 días desde procesamiento o agotamiento. Pendientes hasta su resolución. La purga retira entregas propias y datos auxiliares. Las huellas de reautenticación caducan en una hora. |
| Evidencia de consentimiento comercial | Durante la vida de la cuenta, incluida la gracia, hasta la purga. Nunca inferir consentimiento al restaurarla. |
| Respaldos cifrados | Doc 07 prevé 14 diarios, 8 semanales y copias de actualización hasta cerrar la ventana de reversión. La eliminación se propaga al expirar y podar cada copia. Verificar la configuración efectiva antes de prometer un límite. |

Los plazos son de producto y operación. Un worker detenido, un bloqueo o una transacción grande pueden retrasar la ejecución física. Una copia ya enviada a un proveedor queda sujeta a su ciclo de vida. La conservación del UUIDv7 y del contexto colectivo es seudonimización frente a quien pueda correlacionarlos. Los textos compartidos escritos por personas pueden contener datos identificables y requieren revisión de privacidad individual.

### Pendiente de revisión legal

La [Ley para la Protección de Datos Personales, Decreto 144](https://www.asamblea.gob.sv/leyes-y-decretos/view/6054) y su [reforma, Decreto 659](https://www.jurisprudencia.gob.sv/DocumentosBoveda/R/2/2020-2029/2024/11/11685F.HTML) sustentan el procedimiento del doc 05. Las siguientes preguntas requieren dictamen jurídico.

- ¿Qué bases y plazos corresponden a registros compartidos, auditoría, consentimiento, expedientes y copias externas? ¿Cuándo son necesarias una reserva legal o una suspensión de purga?
- ¿Cómo tramitar cancelación u oposición si hay deudas, disputas, terceros o solicitudes durante la gracia? ¿Requiere algún caso anticipar la supresión?
- ¿Qué evidencia y representación son suficientes para validar al titular y qué notificaciones requieren proveedores, receptores y transferencias internacionales?
- ¿Cómo reducir el riesgo de reidentificación en UUID, textos compartidos, hogares archivados y copias restauradas? ¿Cuándo debe terminar su conservación?

## ADR-068 — Exportación personal en ZIP (AMU-092)

**Estado** Propuesto el 2026-12-21.

El titular solicita en Perfil, desde «Cuenta y seguridad» o desde la confirmación de eliminación, un ZIP v1 con CSV por entidad, un JSON completo y una guía bilingüe. La sesión USER es la única fuente de identidad. Cada intento exige la contraseña actual y, si hay factor activo, TOTP o un código de recuperación. Se reutilizan el bloqueo del usuario, la revalidación de sesión, los contadores de fallos y el consumo de códigos de ADR-061/063. Una descarga exige una prueba nueva incluso después de una desconexión. No hay clave de idempotencia ni respuesta secreta almacenada.

Bajo el bloqueo de usuario se cuentan autorizaciones en ventanas móviles de una y 24 horas (3 y 10). Antes de entregar bytes se confirman juntos la prueba, la auditoría `DATA_EXPORTED` y el aviso obligatorio `security` de ADR-060. El hecho auditado es el inicio autorizado. El servidor no puede comprobar que el navegador guardó el archivo. La API del MVP reserva una sola descarga simultánea por usuario en el proceso. La cuota persistente funciona entre procesos.

### Generación y límites

Elegimos generación síncrona. Evita custodiar copias descargables y enlaces temporales y simplifica la revocación. Un trabajo asíncrono exigiría almacenamiento privado, cifrado, caducidad, purga y autorización al retirar el resultado. Se reconsiderará para historiales que superen los límites.

Después de liberar los bloqueos de autenticación, una transacción PostgreSQL `REPEATABLE READ READ ONLY` vuelve a comprobar cuenta, sesión y propiedad PERSONAL activa. Las consultas pgx parametrizadas recorren las filas incrementalmente con `Rows.Next`. Se realizan dos recorridos del mismo snapshot porque cada entrada ZIP debe cerrarse antes de iniciar la siguiente. El coste son dos lecturas, una conexión durante la entrega y el historial MVCC retenido mientras dure. Go solo conserva la fila, el directorio ZIP, la guía y buffers de codificación. La web recibe el blob en memoria y revoca su URL tras iniciar la descarga.

Presupuesto de 25 segundos para autorizar y generar, con los límites de sentencia del runtime y de escritura HTTP vigentes. Tope conjunto de 64 MiB sin comprimir, incluidos CSV, JSON y guía. Un fallo antes de la primera escritura admite error HTTP. Tras iniciarla se aborta el transporte, sin cerrar un ZIP incompleto como válido ni intercalar JSON de error.

### Alcance y representación

- Perfil y preferencias, historial de aceptaciones legales (ADR-069), evidencia de altas y bajas comerciales y todo el espacio personal, incluido historial archivado, recurrencias, vencimientos y apartados. Incluimos asientos y partidas para reconstruir el libro y comprobar reversiones. Usamos UUID públicos y referencias locales `L1`, `L2` para cuentas del mayor sin UUID. El consumo compartido enlaza su asiento y categoría personal. La financiación y los reembolsos no son consumo adicional.
- En hogares actuales y anteriores se incluyen nombre, rol y fechas propios, cambios de membresía, gastos donde el titular paga o participa, su parte, pagos, ajustes, perdones, reembolsos, aplicaciones y netos propios. Solo el pagador recibe el total. Se excluyen descripciones libres compartidas, asignaciones ajenas, planes colectivos e invitaciones. La regla vigente solo incluye el peso del titular activo. Las contrapartes se designan con un alias derivado por HMAC con clave aleatoria efímera por archivo. Es estable entre CSV y JSON y no expone perfiles, correos ni UUID de terceros. Los textos del espacio personal y el nombre del hogar se conservan tal como se registraron.
- Quedan fuera secretos, sesiones, entregas, cachés idempotentes, auditoría interna y registros operativos. `TestExportInventory` exige una decisión por cada tabla real del esquema, incluso si el runtime carece de acceso.
- USD en texto decimal fijo con dos posiciones, convertido desde enteros. Solo el valor generado por el formateador monetario conserva el signo negativo como número en CSV. Todo texto iniciado por `=`, `+`, `-`, `@`, tabulador, CR o LF recibe apóstrofo. JSON conserva el original. Fechas civiles ISO en la zona del perfil, instantes RFC 3339 en UTC. La guía documenta archivos, columnas, unidades y vínculos.

### Interacción con el cierre (ADR-067)

Solo ACTIVE con sesión vigente puede iniciar la descarga. Una cuenta CLOSED no puede hacerlo durante la gracia ni tras la purga. La restauración exige iniciar una sesión nueva. El cierre no retira copias ya entregadas ni interrumpe un flujo que ya obtuvo una instantánea autorizada.

La auditoría `DATA_EXPORTED` vence a los 365 días o antes al purgar al titular. La purga también retira el aviso `identity.data_exported` de la cola. No existe un ZIP persistente en el servidor que haya que borrar. Se excluyen del ZIP las referencias de operador y expediente de `account_deletion_events` y la autorización transaccional privada de `retention_scope`. Las marcas `deletion_scheduled_at`, `purged_at`, `purge_attempts` y `purge_next_attempt_at` describen el proceso interno de purga. Tampoco se exporta `household_reimbursements.debtor_purged_at`, que revelaría la fecha de eliminación de un tercero. El hecho económico compartido se conserva con el alias de la contraparte.

### Despliegue y reversión

Aplicar `00070_data_export.sql` con goose después de 00069 y antes de actualizar el worker y la API. Amplía el CHECK de auditoría instalado conservando las acciones precedentes. Las fachadas de lectura con `search_path` fijo acotan las proyecciones del runtime y el destinatario de un evento reclamado por el worker. No se otorgan permisos directos sobre las tablas privadas. El Down solo se usa en desarrollo vacío. La validación del CHECK impide retirarlo si hay exportaciones auditadas. En despliegues con datos, deshabilitar la ruta, mantener el consumidor de avisos y corregir hacia delante.

## ADR-069 — Textos públicos y aceptación versionada (AMU-101)

**Estado** Propuesto, 2026-12-21. Pendiente de dictamen antes de la beta. [Preguntas para revisión legal](legal/preguntas-abogado.md).

### Documentos y alcance

`/terms` y `/privacy` son páginas públicas sin sesión. Los catálogos de [español](../apps/web/src/legal/es.ts) e [inglés](../apps/web/src/legal/en.ts) se cargan bajo demanda. Una fecha ISO identifica y pone en vigor el par en ambos idiomas. En el registro y la renovación, los enlaces de la casilla abren un diálogo en el idioma elegido sin salir del formulario. Conservan su URL pública para abrir otra pestaña con un clic modificado o desde el propio diálogo. Los enlaces del pie y de Perfil abren otra pestaña. El worker usa por defecto esas rutas sobre el origen web HTTPS y respeta las URL explícitas de correo. En HTTP local se omiten los enlaces predeterminados.

El responsable es Oscar Aragón, persona natural bajo la marca Amuniva. El contacto único es support@amuniva.com. El servicio se reserva a personas de 18 años en adelante sin recopilar fecha de nacimiento. Alojamiento en Hetzner Online GmbH, Alemania (UE), y correo vía Resend en EE. UU. El buzón de contacto usa Zoho Mail, con datos en EE. UU. Se añadió al aviso del 2026-12-21 antes de su primera publicación, por lo que conserva esa fecha. Owlee se autoaloja en el mismo VPS cuando se habilita. Sentry Cloud queda como alternativa condicionada a revisión previa. Omitimos Wompi porque la beta gratuita no procesa pagos ni le transmite datos. Revisar y versionar antes de activar cobros, nuevas transferencias o analítica.

### Evidencia y acceso

- La casilla obligatoria empieza vacía y envía `acceptedLegalVersion` solo con una acción afirmativa. El servidor exige la versión exacta. El alta registra origen `registration` en la misma transacción de provisión y outbox. Un correo duplicado revierte la provisión desechable completa sin cambiar la cuenta existente. El permiso comercial de ADR-060 continúa desactivado por defecto e independiente en Perfil.
- La migración 00072 no presume aceptaciones históricas. La consulta de sesión comprueba por clave primaria el par usuario y versión en cada petición. El middleware compara el patrón registrado por Go con la [lista cerrada de excepciones](06-api-y-contratos.md#aceptación-legal-amu-101). Fuera de ella responde 403 antes de acceder al dominio. También cubre sesiones emitidas antes del cambio.
- La SPA dirige a `/legal-acceptance` al recibir `LEGAL_ACCEPTANCE_REQUIRED`. Mantiene lectura, descarga, solicitud de cierre, cambio de contraseña y salida. Se conserva el desafío TOTP de entrada y la prueba adicional para operaciones sensibles. Los bloqueos del hogar de ADR-067 siguen vigentes. Sin aceptar, el titular puede pedir intervención por correo. No se concede acceso excepcional al hogar.
- La renovación exige mismo origen y sesión activa, limita intentos por usuario y vuelve a validar la sesión bajo bloqueo del titular. El origen `renewal` y el titular los fija el servidor. Un conflicto en la clave conserva la primera fecha y origen, incluso con dos pestañas. El runtime solo puede leer e insertar las columnas autorizadas. La base asigna la hora. No se guarda IP, agente de usuario ni una copia del cuerpo.
- ADR-068 incluye el historial propio en `legal_acceptances.csv` y `data.json`. La FK a la credencial permanente enlaza la purga de ADR-067 por cascada. Cambiar la contraseña actualiza esa fila. Solo se elimina al purgar, después de la gracia. Si cambia el modelo de credenciales habrá que revisar esta dependencia.

### Publicación y reversión

1. Revisar juntos ambos idiomas, preservar la revisión anterior en Git, asignar una fecha nueva sin reutilizar versiones y actualizar `identity.LegalVersion`, `LegalVersion` de OpenAPI, `apps/web/src/lib/legal.ts` y las pruebas de contrato y de interfaz que fijan la fecha. Las pruebas E2E y el script que prepara una cuenta con aceptación antigua importan la versión vigente de la web. Regenerar el cliente con `pnpm --filter @amuniva/api-client generate`. El literal generado comprueba el valor de la web en compilación.
2. Aplicar 00072 con goose antes de la primera actualización. Desplegar API y SPA coordinadas, sin mezclar réplicas que exijan versiones distintas. La versión entra en efecto al desplegar. Verificar alta, sesión antigua, renovación, descarga, cierre y vínculos desde correos. Un cliente desactualizado debe recargar y revisar la nueva versión. Nunca reenviar automáticamente una aceptación de otra fecha.
3. En desarrollo vacío, Down bloquea la tabla y rechaza perder evidencia. Con datos, conservarla y corregir hacia delante. Si hay que retirar textos, publicar una versión corregida. No revertir a un servidor que permita el acceso sin verificar la aceptación.

## ADR-070 — Consola administrativa separada (AMU-085, AMU-086 y AMU-090)

**Estado** Propuesto el 2026-12-21. Complementa ADR-008, ADR-012, ADR-033, ADR-061, ADR-063, ADR-067 y ADR-069.

La identidad personal conserva su contraseña y su estado. Una asignación independiente habilita la consola para una cuenta activa con dirección verificada. Exigir la verificación evita conceder acceso a quien registró una dirección ajena. El primer Owner se crea únicamente desde `migrate bootstrap-console`, con el rol de migraciones y el correo por entrada estándar. Se reutilizan el binario operativo, los secretos de servidor y el aislamiento de `restore-account`. La función solo admite una tabla de roles vacía. La API carece de permiso para ejecutarla.

Si el único Owner pierde sus credenciales y sus códigos, operaciones puede transferir la titularidad a otra cuenta activa y verificada mediante `migrate console-recover`. El comando recibe por entrada estándar los UUID del Owner actual y de su sucesor, para que un cambio de dirección no redirija la autorización. Solo `app_migrator` tiene permiso de ejecución entre los roles de aplicación. El procedimiento de verificación de identidad está en el documento 07. La operación retira el acceso anterior, revoca las sesiones y los desafíos administrativos de ambos y registra dos eventos CLI en una transacción. Mantiene los factores, códigos y sesiones personales. También conserva los factores y códigos de consola. El sucesor debe iniciar sesión con su contraseña y confirmar su propio TOTP. No hay ruta HTTP para la transferencia de emergencia.

La sesión administrativa exige contraseña y TOTP propio. La primera contraseña correcta habilita el alta del factor. La consola se sirve en otro host con CSP propia y cookies exclusivas. `identity` valida credenciales, desafíos y factores y emite la sesión. El transporte de identidad reutiliza validación JSON, límites por IP y lectura estricta de cookies. `platform` construye el actor administrativo desde la sesión y aplica esta lista cerrada de permisos en cada ruta.

| Rol | self · sesión y salida | roles.manage · listar, asignar y revocar | audit.read · últimos 100 eventos |
|---|---|---|---|
| Owner | Sí | Sí | Sí |
| Admin | Sí | No | Sí |
| Support | Sí | No | No |
| Billing | Sí | No | No |
| Viewer | Sí | No | No |

Las operaciones de facturación requieren permisos y pruebas propios. Ninguna asignación concede acceso personal o de hogar. La aceptación de los textos B2C sigue siendo obligatoria para las rutas USER de ADR-069. La consola desempeña funciones internas sin operar en espacios y queda fuera de esa aceptación. No registra consentimientos por cuenta del usuario.

La escritura de roles exige un Owner distinto del objetivo. PostgreSQL bloquea las cuentas del actor y del objetivo por orden de UUID antes del candado asesor de roles y vuelve a comprobar sesión, rol del actor y destino antes de escribir. El cierre de cuenta ya tiene bloqueado al usuario cuando revoca sus sesiones y toma el mismo candado. Así se evita esperar la sesión de un actor en pleno cierre mientras se retiene el candado de roles. La desactivación de la cuenta retira el rol y rechaza dejar la consola sin Owner. El perfil comunica `DELETION_LAST_OWNER`. Restaurar la cuenta no restaura la asignación. Los cambios de rol revocan sesiones y desafíos de consola. Se conserva el factor confirmado ante una posible reasignación, hasta la purga de credenciales de ADR-067.

El historial administrativo se guarda en la misma transacción que cada cambio. Mantiene los UUID seudónimos durante 365 días incluso tras anonimizar la cuenta, para conservar la atribución de actuaciones privilegiadas. Este plazo requiere la revisión de privacidad prevista en ADR-067. Las decisiones de autenticación y retención se detallan en el documento 05 y el despliegue y la reversión en el 07.

### Enmienda de ADR-070 — Soporte de cuentas y hogares (AMU-087 y AMU-088)

**Estado** Alcance y permisos aprobados el 2026-12-21. Detalles operativos propuestos.

| Rol | `directory.read` · buscar usuarios y hogares | `users.support` · cerrar sesiones USER y reenviar verificación | `users.moderate` · suspender y reactivar |
|---|---|---|---|
| Owner y Admin | Sí | Sí | Sí |
| Support | Sí | Sí | No |
| Billing | Sí | No | No |
| Viewer | No | No | No |

- La página Usuarios acepta un correo exacto normalizado por identidad o un UUID de usuario. También permite abrir un hogar por UUID o desde las membresías de la ficha. Las búsquedas usan POST para mantener el correo fuera de URLs e historial. No existe listado general, búsqueda parcial ni paginación del directorio.
- La ficha muestra estado y borrado programado, alta, correo y verificación, TOTP confirmado de la app, último login USER disponible durante la retención de 90 días, sesiones USER vigentes, última aceptación legal y hogares actuales e históricos. El hogar muestra nombre, creación y membresías con UUID, rol, fecha y estado. Los recuentos corresponden a las listas completas, incluido el historial. Tras la purga no hay ficha de usuario y se omite el UUID del integrante, presentado como «Cuenta eliminada». El directorio no consulta datos financieros, ni siquiera compartidos.
- Se protege a todos los Owner y se prohíbe la autosuspensión. Solo se admite ACTIVE → SUSPENDED → ACTIVE. Suspender revoca ambas clases de sesión y los desafíos de acceso. El trigger de 00073 retira la asignación de consola. Reactivar no la recupera. CLOSED, incluida la gracia, sigue exclusivamente la política de ADR-067.
- Las transacciones bloquean actor y objetivo por UUID, revalidan la sesión CONSOLE y el rol y aplican el permiso específico. Si cambia el estado de una cuenta con membresía activa, se bloquea también el hogar y se vuelve a leer la membresía según ADR-048. Se impide dejar a otros integrantes sin ADMIN, superar los seis activos o dar acceso a un hogar archivado. La consola no reasigna integrantes ni altera membresías.
- Los motivos de suspensión y reactivación se guardan en el propio evento de éxito para conservar la misma atribución, inmutabilidad y caducidad de 365 días. El personal debe omitir datos personales y financieros. Los eventos de rechazo prescinden del texto recibido. El documento 05 detalla las cuotas y la auditoría.

### Enmienda de ADR-070 — Tickets y panel operativo (AMU-091 y AMU-093)

**Estado** Alcance y matriz aprobados el 2026-12-21. Retención, tratamiento de derechos y definiciones de métricas propuestos.

| Roles | operations.read | tickets.read (incluye comentar) | tickets.manage (crear, asignar y cambiar estado) |
|---|---|---|---|
| Owner, Admin y Support | Sí | Sí | Sí |
| Billing | Sí | Sí | No |
| Viewer | Sí | No | No |

El personal resume el correo entrante en Soporte. El MVP no incorpora buzón, adjuntos, respuestas al cliente ni apertura desde la app. La prioridad inicial es NORMAL o HIGH. El enlace opcional a una cuenta existente admite ACTIVE y SUSPENDED, y el enlace a un hogar exige su UUID de hogar. Se admiten hogares archivados para atender incidencias históricas sin reactivar la membresía ni el hogar. Son referencias independientes. Abrir una ficha vuelve a pasar por la búsqueda exacta, permisos, cuota por actor y auditoría de la enmienda anterior. Un enlace no otorga acceso al espacio.

| Estado | Destinos permitidos |
|---|---|
| OPEN (inicial) | PENDING, RESOLVED |
| PENDING | OPEN, RESOLVED |
| RESOLVED | OPEN, CLOSED |
| CLOSED | Ninguno. Solo lectura. |

El cambio de estado se serializa con asignaciones y notas bajo bloqueo del ticket. El responsable se identifica por UUID y debe tener un rol con acceso a Soporte al asignarlo. Al retirar la asignación de consola se libera el ticket por FK. La historia conserva la atribución al personal. Cada cambio efectivo añade una entrada tipada y un evento administrativo dentro de la misma transacción. Repetir la asignación de un responsable todavía elegible o desasignar un ticket ya libre devuelve 204 sin duplicar registros. Un intento de escritura denegado por rol solo genera un evento administrativo con resultado negativo. La auditoría identifica el ticket, sin copiar el asunto, la nota ni los UUID del cliente o del hogar.

**Privacidad y derechos.** ADR-067 desvincula al titular en la misma transacción de purga mediante un trigger sobre `purged_at`. Durante la gracia se conserva la referencia previa. Se eliminan el ticket completo y su historial 365 días después del cierre para acotar la retención durante la revisión de incidencias. El evento administrativo vence por separado a los 365 días de su emisión. El contenido libre puede identificar a terceros incluso después de desvincular la cuenta. Revisar periódicamente expedientes sin cerrar y evitar datos identificativos desde el alta.

ADR-068 excluye ambas tablas del ZIP automático por su finalidad interna, por la atribución al personal y por el riesgo de divulgar información de terceros o de otras cuentas mencionadas en un caso. La exclusión técnica no resuelve una solicitud de acceso, rectificación o supresión. Tramitarla individualmente según el documento 05 y revisar los datos pertinentes y los derechos de terceros con asesoría jurídica antes de entregar una copia. Véase la pregunta 12 del cuestionario legal.

**Métricas.** El panel cuenta usuarios ACTIVE con evidencia de sesión USER en 30 días. Une el último uso de sesiones conservadas con inicios correctos registrados durante ese periodo, sin duplicar usuarios. Una sesión ya purgada cuyo login sea anterior a la ventana puede quedar fuera. Un hogar activo es un hogar sin archivar. Cada semana comienza el lunes UTC. Las ocho semanas incluyen la actual y cuentan altas por creación y bajas definitivas por purga. Una solicitud reversible aparece en purgas programadas o en reintento. La purga retira los eventos REQUESTED del titular, por lo que no serían una serie histórica estable. Los inicios de exportación autorizados se cuentan en los últimos siete días según la evidencia aún conservada.

El panel separa OPEN, PENDING y RESOLVED. La salud del correo usa solo los tipos de entrega del registro del worker, con pendientes, antigüedad en segundos, agotados y último agotamiento retenido. Las purgas fallidas son cuentas en reintento. No hay histórico consultable de 5xx ni de pánicos en la aplicación. Se indica dónde consultar Owlee cuando se ha configurado (ADR-062). Suscriptores queda sin cifra hasta Planes y Wompi. El servidor limita las consultas a dos segundos por petición. Cada proceso de la API conserva una única copia de los agregados durante 30 segundos y serializa las recargas simultáneas. El plazo se cuenta desde la última carga correcta. Un acierto no prolonga el plazo y un fallo no permite reutilizar valores caducados. La comprobación de cuenta, sesión CONSOLE y rol bajo bloqueo precede a cada consulta de la caché. La respuesta HTTP mantiene `no-store`. Actualizar el panel puede devolver los mismos contadores durante ese intervalo.

### Enmienda de ADR-070 — Atención operativa y navegación de soporte

**Estado** Alcance aprobado el 2026-12-24. Umbrales y definiciones operativas propuestos. Complementa ADR-071 y ADR-073.

El panel conserva la revalidación de actor antes de consultar la caché de 30 segundos, el límite de dos segundos, los ocho lunes UTC y las restricciones de Plus manual. No hay sondeo. Se oculta la cifra de suscripciones mientras no exista una fuente. Viewer solo recibe agregados.

| Aviso | Condición | Destino |
|---|---|---|
| Envíos agotados | Al menos uno conservado en el outbox | Correo y purgas |
| Cola atrasada | Al menos un pendiente y antigüedad máxima de 900 segundos o más. Se muestra el total pendiente | Correo y purgas |
| Soporte | Al menos un OPEN sin responsable | Lista con ambos filtros si posee `tickets.read` |
| Beta | Una o más invitaciones conservadas sin aceptar ni cancelar por grupo. Próximas si faltan más de cero y hasta 48 horas inclusive, vencidas desde el instante de expiración | Pendientes o vencidas con `beta.manage` |
| Purgas | Al menos una cuenta en reintento | Correo y purgas |

El avance usa generaciones conservadas creadas hace menos de 720 horas. «Enviadas» cuenta direcciones normalizadas distintas encoladas, incluso si después se cancelaron o reenviaron. No acredita entrega SMTP. «Registrados» cuenta UUID de cuentas distintas vinculadas por aceptación directa o indirecta, excluidas las cerradas y purgadas. «Con correo verificado» exige además verificación actual. «Activos en 7 días» restringe ese grupo a ACTIVE con último uso de sesión USER o login correcto en las últimas 168 horas, incluido el límite inferior. La unión deduplica sesiones y eventos. El worker puede purgar sesiones siete días después de vencer por inactividad o revocarse y eventos de autenticación a los 90 días. El cierre retira antes las invitaciones según ADR-073. Una dirección puede cambiar de titular. Se muestran recuentos independientes sin porcentajes ni históricos reconstruidos.

La lista de responsables requiere `tickets.manage`. Incluye Owner, Admin, Support y Billing activos porque todos pueden atender casos y añadir notas. Billing filtra por asignación propia o vacante sin descargar el equipo. Las fichas y cronologías identifican por correo actual únicamente a participantes elegibles. Al perder acceso se conserva la atribución interna y la interfaz usa una etiqueta neutra. La búsqueda de una cuenta desde una invitación aceptada o una membresía requiere una acción explícita y sigue el mismo POST auditado del directorio.

## ADR-071 — Catálogo, límites por espacio y Plus manual (AMU-076, AMU-077 y AMU-082)

**Estado** Propuesta del 2026-12-21. Decisiones de producto confirmadas y detalles técnicos propuestos. Amplía ADR-009, 030, 034, 036, 047, 048, 059, 064 y 066 a 070.

### Producto confirmado

La beta es gratuita y tiene los límites comerciales desactivados. Plus tiene como referencia USD 6.99 al mes o USD 59.99 al año. Este incremento no procesa pagos ni necesita importes en el catálogo de capacidades. Las concesiones de cortesía seguirán disponibles cuando haya cobros.

Con los límites apagados, Perfil y Hogar omiten el nombre del plan, su uso y los avisos comerciales. El hogar conserva el indicador estructural de integrantes activos sobre seis de la beta. La carga o el fallo de la consulta de plan no añade esqueletos ni errores a esas pantallas. Con límites activos, el listado de espacios marca los hogares con `planLimitsEnforced` para ocultar el indicador estructural desde la primera carga y si falla una actualización del plan. La web separa la caché de uso por rol. En ambos modos, la API informa a MEMBER y ADMIN del número de metas y eventos activos del hogar. El recuento de integrantes para MEMBER incluye solo a los activos. Para ADMIN suma también las invitaciones pendientes vigentes para decidir si puede invitar. El plan personal incluye cuentas, metas, obligaciones y eventos activos. Los movimientos son ilimitados y se omite su recuento.

| Recurso | Free | Plus |
|---|---:|---:|
| Cuentas activas, incluidas tarjetas de crédito, excluidos préstamos y cuentas por cobrar | 5 | Sin límite |
| Metas activas por espacio | 4 | Sin límite |
| Obligaciones activas | 10 | Sin límite |
| Eventos y proyectos activos por espacio (personal y hogar, ADR-059) | 1 | Sin límite |
| Integrantes del hogar | 2 | 6 |
| Movimientos | Sin límite | Sin límite |

El presupuesto mensual personal y del hogar permanece gratuito y sin límite comercial, uno por período y espacio. Los eventos tienen cupo propio desde AMUNI-167. El recurso `eventBudgets` es una capacidad adicional para Free y Plus v1, incluidas las concesiones vigentes. Los límites anteriores se conservan.

Al activar los límites o volver a Free por vencimiento o revocación, los recursos existentes siguen visibles y utilizables. Ningún proceso elimina, archiva o altera operaciones, asientos, saldos, integrantes ni recursos excedentes. Al alcanzar o superar un tope se impide únicamente crear, reactivar o desarchivar recursos de ese tipo hasta liberar espacio. Se mantienen las reglas de integridad anteriores para edición, movimientos, reversiones, pagos, archivo, cierre y salida.

### Resolución y versiones propuestas

El beneficiario es un espacio. El espacio personal y el hogar tienen planes independientes. El catálogo tipado en Go (módulo spaces) versiona conjuntamente las capacidades de cada plan. Es pequeño, se prueba con el código de las acciones y evita tablas de precios o de facturación sin consumidores. Las SPA reciben las capacidades por API.

Cada concesión fija su versión de Plus. Las definiciones publicadas son inmutables. Para añadir una versión se amplía el CHECK, se despliegan los lectores de ambas versiones y solo entonces se cambia la versión emitida. Migrar concesiones anteriores requiere una decisión y migración explícitas. El valor Free por omisión también va versionado en la vista y cambiarlo para espacios sin concesión requiere una migración explícita. Un par desconocido falla al validar las capacidades.

La vista space_plans resuelve la fuente MANUAL vigente sobre Free en el instante de la sentencia, con inicio inclusivo y fin exclusivo. Una futura suscripción pagada aportará otra fuente independiente a la misma proyección. Mientras exista alguna fuente de Plus vigente prevalecerá Plus. Cada revocación actúa solo sobre su propia fuente. Antes de introducir versiones simultáneas distintas deberá decidirse cómo combinar beneficios. No se infieren suscripciones a partir de regalos.

Cada concesión tiene su propio UUID, autor, inicio, vencimiento opcional y, si se revoca, fecha y autor de la revocación. Sin fecha es indefinida. Si se indica una fecha, Go y el CHECK de 00076 exigen un instante futuro a lo sumo diez años naturales después del inicio en UTC. Un índice único parcial reserva como máximo un registro abierto por espacio. Una fila vencida deja de dar beneficios de inmediato. En la siguiente alta la transacción marca esa fila como vencida y libera la reserva. Un trigger impide anticipar esa transición o reescribir la revocación. Revocar exige el UUID de la concesión vista para proteger un nuevo regalo de una ficha desactualizada.

### Inventario y serialización propuestos

- Solo cuentan financial_accounts ACTIVE de tipo CASH, BANK, OTHER_ASSET y CREDIT_CARD. Se comprueba al crear y al reactivar. Se excluyen LOAN, INFORMAL_DEBT, OTHER_LIABILITY, RECEIVABLE y todas las cuentas técnicas del mayor.
- Las metas cuentan en ACTIVE dentro de su espacio. Free admite cuatro en el personal y otras cuatro en cada hogar. Plus permite metas ilimitadas en el espacio beneficiario. Alcanzar el objetivo es un cálculo de progreso que puede cambiar, sin estado terminal. Se comprueban el alta y el cambio de ARCHIVED a ACTIVE.
- Los eventos cuentan en ACTIVE, sin filtro por fecha. El alta y la reactivación aplican CheckIncrease bajo el bloqueo de concesiones y revocaciones del espacio, asesor en el personal y `lock_household` en el hogar. Un replay resuelto no consume otro cupo. Archivar o eliminar libera cupo.
- Las obligaciones cuentan en ACTIVE, incluso las vinculadas a tarjetas y préstamos. No hay estado de terminación automático por fecha. PAUSED no consume cupo y ARCHIVED es definitivo. Se comprueban el alta activa y el cambio de PAUSED a ACTIVE.
- En el hogar cuentan las membresías ACTIVE con usuario ACTIVE, incluido el ADMIN inicial. La creación del hogar siempre empieza con uno. Invitar y reenviar comprueban activos más pendientes vigentes, descontando la invitación sustituida. Aceptar por enlace o UUID, incluso al volver, comprueba solo activos. Go aplica el máximo estructural de seis integrantes bajo lock_household.
- Reactivar una cuenta suspendida en consola restablece una membresía existente y conserva el acceso al espacio personal. Se comprueban el estado del hogar, el máximo estructural de seis activos y la presencia de ADMIN. El límite comercial no se aplica a esta recuperación, incluso cuando otra persona ocupó el cupo durante la suspensión o el hogar volvió a Free. Los integrantes excedentes conservan acceso.
- Las operaciones personales revalidan al titular, resuelven la idempotencia cuando corresponde y toman un candado asesor transaccional por UUID de espacio antes del recuento. La sentencia posterior en READ COMMITTED ve la última confirmación. La concesión y revocación personal toman el mismo candado. En el hogar se reutiliza lock_household de ADR-048 para altas, membresías y concesiones. Cuando se bloquean usuarios van primero y por UUID (00073). Se conserva el orden hogar, invitación y cuota del destinatario en los envíos.
- Un conflicto con el estado actual devuelve 409 PLAN_LIMIT_REACHED con recurso y límite. Un cambio del uso puede resolverlo sin modificar los permisos. HOUSEHOLD_FULL conserva la capacidad estructural de seis. Al aceptar por enlace o UUID con límites activos, tanto el máximo estructural como el comercial devuelven INVITATION_UNAVAILABLE sin detalles para la persona invitada. Con límites apagados la aceptación mantiene HOUSEHOLD_FULL. La reactivación incompatible con las reglas estructurales de la consola mantiene HOUSEHOLD_STATE_CONFLICT.

### Administración y privacidad propuestas

Owner y Admin tienen plans.manage. Owner puede conceder y revocar Plus en su propio espacio personal y en el hogar donde mantiene una membresía activa, siempre con motivo. Admin tiene prohibidas ambas acciones en esos espacios. Las acciones propias de concesión y revocación se distinguen en console_events mediante SELF_USER_PLUS_GRANT, SELF_USER_PLUS_REVOKE, SELF_HOUSEHOLD_PLUS_GRANT y SELF_HOUSEHOLD_PLUS_REVOKE. Incluyen las denegaciones a Admin y los rechazos por motivo inválido, sin almacenar el texto rechazado. La restricción reduce el abuso casual, pero no ofrece separación completa de funciones. Un Admin podría unirse después a un hogar beneficiado o usar otra cuenta. La auditoría es el control principal.

Support y Billing consultan el plan y la vigencia en la ficha. Viewer carece de acceso a fichas y al agregado de Plus manual. El panel cuenta espacios con concesión vigente con la caché de 30 segundos de ADR-070.

Las rutas de consola exigen sesión CONSOLE, Origin, cuota, permiso y revalidación con LockConsoleActor. El destino personal siempre se identifica por usuario. Los eventos exitosos y los rechazos de permiso o dominio se auditan en console_events. Únicamente el éxito incluye el motivo obligatorio con las reglas de moderación (3 a 120 caracteres imprimibles, sin arroba, sin datos privados). El motivo solo se guarda en la auditoría durante 365 días, incluso cuando la concesión es indefinida. El historial conserva los UUID seudónimos de los operadores para atribución. Revisar ese plazo con la política de privacidad antes de producción.

ADR-067 conserva la concesión personal durante la gracia. La purga del espacio elimina sus concesiones por FK. Los regalos de un hogar pertenecen al hogar y sobreviven a la salida o purga de un integrante. La purga de un operador no elimina regalos de terceros. ADR-068 añade al ZIP personal el plan efectivo y la historia propia, sin motivos, autores, UUID de concesión ni datos de planes colectivos. Los textos de la beta gratuita siguen vigentes y requieren revisión antes de introducir cobros.

## ADR-072 — Landing estática y separación de dominios

**Estado** Propuesta del 2026-12-21. Complementa ADR-005, ADR-012, ADR-033, ADR-069 y ADR-070. Desplegada.

Publicar la presentación en `amuniva.com` como recurso Compose independiente en Coolify. La SPA y su API comparten `app.amuniva.com`, la consola usa `console.amuniva.com` y staging bajo demanda conserva `staging.amuniva.com`. No cambia el correo de envío ni el monitor. Sesiones y desafíos siguen limitados al host que los emite. La API acepta el origen de la web y verifica por separado el de consola. Configurar el worker con el origen de la web para los enlaces de correo.

Vite compila CSS y genera HTML en español e inglés con componentes de React solo durante la compilación. Reutiliza paisaje, iconos, tokens, fuente y los catálogos de ADR-069 directamente. El sitio no ejecuta scripts, recoge correos ni necesita la API. La beta es gratuita y los planes anunciados en el documento 01 no activan cobros ni cuotas. Las cuatro páginas legales se publican junto con la landing y deben reconstruirse al versionar los textos de la web.

La imagen sirve los archivos mediante Caddy sin privilegios, sin secretos ni red de la API. Traefik gestiona TLS. El recurso se puede publicar o retirar por separado según el [procedimiento de operaciones](07-docker-despliegue-y-operaciones.md#publicar-solo-la-landing-en-coolify-adr-072). El coste es coordinar la publicación de las revisiones legales en dos recursos. Vitest y Playwright comprueban que ambas lenguas coincidan con la fuente compartida.

## ADR-073 — Registro por invitación en la beta privada (AMUNI-160)

**Estado** Propuesta del 2026-12-21. Amplía ADR-008, 029, 048 y 066 a 072.

Durante la beta, el servidor exige una invitación de beta o de hogar vigente. Solo el valor literal `false` de `REGISTRATION_INVITE_REQUIRED` abre el registro. Esta decisión es independiente de `PLAN_LIMITS_ENFORCED=false`. No hay lista de espera ni consulta pública de destinatarios.

### Prueba y consumo

El worker aplica el mecanismo de ADR-048 con propósito independiente `BETA_INVITATION`. Deriva 256 bits seudoaleatorios por HMAC-SHA256 con la clave aleatoria del worker y el UUID del evento. Así un reintento reconstruye el mismo enlace sin persistir un secreto recuperable en la base. El outbox solo lleva el UUID de la invitación. Una función restringida al worker comprueba el evento reclamado y permite fijar el SHA-256 del token base64url una sola vez. El enlace usa `/register?lang=en#token=…` o su variante en español. El formulario envía su idioma visible para inicializar el perfil, las categorías y los correos de la cuenta nueva. La SPA lo retira del historial y lo mantiene en memoria. El enlace de hogar conserva su paso por el almacenamiento de pestaña de ADR-048.

El alta normaliza la dirección y mantiene el trabajo Argon2id, la provisión y la espera mínima, incluso ante un enlace inválido. En modo privado debe acreditar una invitación vigente de hogar o beta para ese mismo correo. El índice único de correo arbitra el alta concurrente. Un duplicado o una falta de autorización revierte también el evento de verificación y responde el mismo 202. La pantalla con enlace y su confirmación muestran siempre el plazo común de siete días, la restricción por correo y el contacto configurado. La web solo consulta la política global. Nunca consulta la validez del enlace.

Para admitir por hogar, el registro identifica el enlace por hash y correo, bloquea al invitante activo y después al hogar mediante `lock_household`. Una nueva sentencia comprueba que el hogar siga abierto y la membresía del invitante siga activa antes de marcar `registered_at` en una invitación pendiente y vigente. La decisión de unirse sigue pendiente y la aceptación para cuentas existentes conserva sus reglas.

En la misma transacción el alta toma el bloqueo por destinatario de la consola y vuelve a leer la generación vigente de beta. Salvo admisión por hogar o registro abierto, solo la acepta si coincide el hash. Si la cuenta se crea por otra vía, la invitación vigente también queda aceptada y vinculada a la cuenta, aunque el worker aún no haya emitido el enlace. `accepted_indirectly` distingue este caso. Se conserva una cancelación o un vencimiento previo. Si gana el reenvío se evalúa la generación nueva. Si gana el registro, la consola ya no puede reenviar o cancelar esa invitación.

**La invitación no verifica el correo.** Un enlace reenviado por el destinatario podría estar en manos de otra persona durante siete días. Exigir un segundo mensaje al crear la cuenta preserva la comprobación actual de control del buzón y evita conceder acceso al hogar o a la consola desde una invitación.

### Consola y minimización de datos

| Rol | Listar destinatarios y estados | Invitar, reenviar y cancelar |
|---|---|---|
| Owner, Admin | Sí | Sí |
| Support, Billing, Viewer | No | No |

El permiso único `beta.manage` se limita a quienes administran el acceso. El directorio por sí solo no habilita un listado de correos. Cada operación exige sesión CONSOLE, control de origen de ADR-070 y revalidación mediante `LockConsoleActor`. El historial de `console_events` conserva acción, actor, objetivo, resultado e instante durante 365 días. El objetivo es el UUID de la invitación creada o afectada, o el propio operador para la consulta y las solicitudes sin destinatario elegible. No se copian correos, tokens ni motivos. Si ya existe una cuenta se responde 204 sin enviar. Solo los dos roles que ya pueden buscar ese correo exacto pueden observar la ausencia de un alta en la lista.

Las escrituras conservan las cuotas por IP de consola. Se proponen 60 operaciones de beta por actor en 15 minutos, un minuto entre envíos y cinco envíos por dirección en 24 horas. El bloqueo del actor y un bloqueo asesor transaccional por correo normalizado preceden al recuento. Repetir un alta con invitación vigente conserva la fila. Reenviar sustituye la generación anterior por otra con nuevo UUID, evento y plazo de 168 horas en una sola transacción. Las órdenes sobre el UUID cancelado no afectan al reemplazo. La web bloquea el doble envío. Como el 429 no distingue las cuotas, la consola aplica la espera al correo al invitar y a la acción de cada fila al reenviar o cancelar. Una espera de envío permite cancelar. El servidor sigue aplicando la cuota global. Se usa esta idempotencia por estado porque los comandos no devuelven secretos ni resultados que haya que almacenar.

El worker purga cada generación a las 720 horas de crearla, incluso si se aceptó. El plazo acota el almacenamiento de correos de personas sin cuenta y permite revisar entregas recientes. El cierre elimina antes las invitaciones aceptadas por el titular y las no aceptadas dirigidas a su correo actual. El ZIP incluye solo las fechas de las aceptadas vinculadas por UUID de usuario. La invitación es transaccional y se entrega en el idioma seleccionado. El mensaje explica la gratuidad de la beta y los futuros planes sin precios.

## ADR-074 — Metas del hogar y uso mediante gasto compartido (AMUNI-161)

**Estado** Propuesta. Amplía ADR-047 a 057, 064 a 069 y 071. El producto requiere metas comunes, apartados propios y gasto con aceptación individual antes de abrir la beta.

### Autoridad y privacidad

Una meta USD vive en el hogar. Cualquier integrante activo puede crearla, aportar desde sus propios activos elegibles, retirar lo suyo o pagar con una cuenta o tarjeta propia. Solo su creador activo o un ADMIN activo puede cambiar sus datos, archivar o reactivar. No se archiva con dinero apartado, incluidas las reservas pendientes. No hay notas ni destacado comunes. Con PLAN_LIMITS_ENFORCED activo, Free admite cuatro metas activas por hogar, independientes de las cuatro personales. Plus no limita las metas. Con la opción desactivada por omisión no se aplican cupos comerciales. El alta tras resolver reintentos y la reactivación comprueban el plan dentro de la transacción, bajo el bloqueo del hogar. Exceder el cupo permite seguir aportando, retirando, usando, editando y archivando.

El hogar ve el nombre, objetivo, fecha opcional, progreso, aportes originales por persona y fecha, importes aún apartados, comprometidos y usados. Se conserva la historia compartida, también para integrantes que se incorporen después. La referencia a la cuenta pertenece a la proyección del titular. Ni la lectura compartida ni el pago consultan el saldo o la cuenta de otra persona. El pago solo valida el fondeo del pagador. Los reintentos guardan una huella y una referencia, nunca la cuenta en el resultado común. No se envían nuevos correos.

### Reserva, reparto y consumo

Cada aporte origina un lote. El retiro usa primero los lotes libres más antiguos por orden de registro en la cuenta indicada. El pago toma los lotes libres en el mismo orden por persona, incluyendo sus distintas cuentas. Para el reparto se agregan primero los aportes libres de cada participante activo. Se exige algún centavo libre. La porción cubierta se reparte por peso, con producto entero de doble precisión y cociente truncado. Los centavos restantes van primero al pagador si aporta y luego por fecha de ingreso y UUID, omitiendo pesos cero. El excedente usa la regla vigente de ADR-049. Se guarda la suma como AMOUNTS y el vínculo de cada porción cubierta con su lote. Una persona que adelanta todo sin parte propia no necesita categoría contable.

El pago registra el gasto habitual, consume la porción cubierta del pagador y deja las demás en HELD. Estos importes siguen reduciendo el disponible. La aceptación cambia HELD a USED y registra consumo y deuda en el libro del participante. Al rechazar, el gasto pasa a DISPUTED y ya no admite respuestas. En la misma transacción todas sus porciones HELD pasan a CANCELLED, incluso si el pagador salió o ya hubo un reembolso. El dinero sigue apartado y puede usarse o retirarse. Una aceptación que se confirmó antes conserva USED. Si ganó el rechazo, la aceptación devuelve conflicto. Anular cancela también las porciones pendientes. Los reembolsos ordinarios liquidan únicamente deudas exigibles.

Las partes usadas siguen en el progreso hasta revertir su asiento. El pagador revierte al anular. Cada participante aceptado revierte al confirmar, incluso si primero hubo cierre administrativo. La reversión cambia USED a REVERSED y deja libre el importe. **No se vuelve a apartar automáticamente**, aun si hay fondos. Así se evita consultar el saldo para anular, revelar su suficiencia mediante el resultado o el tiempo y bloquear dinero sin una nueva decisión del titular. La vista privada avisa al titular mientras siga en el hogar y hasta su siguiente aporte a la misma meta, desde cualquier cuenta. Al revertir se marca el mayor ID de lote de esa persona en la meta bajo el bloqueo del hogar. Un ID posterior retira el aviso, aunque la fecha declarada sea anterior. La sustitución de ADR-065 anula el uso anterior conforme se confirman las reversiones y crea un gasto ordinario independiente que requiere reaceptación. Para usar de nuevo la meta se anula y se registra un nuevo pago desde ella. El perdón pendiente desbloquea la reserva. Si ya se aceptó, la reversión personal del perdón retira el uso. Ajustes posteriores a la liquidación conservan la instantánea original y solo corrigen gasto y deuda por el delta.

### Ciclo de vida y serialización

La salida, expulsión o cierre cancela los compromisos pendientes del saliente y libera sus apartados sin asiento. No recrea reservas al reingresar. El gasto y las tareas personales se mantienen según ADR-054 y 056. El cierre del último hogar libera también los apartados de suspendidos y archiva las metas. La suspensión conserva los apartados y compromisos, impide operar y excluye de nuevos repartos mientras dure. Si la regla porcentual incluye a una persona suspendida, el excedente se reparte por igual entre los activos, sin modificar la regla guardada. La purga elimina los vínculos privados y conserva los importes y fechas de la historia común bajo la identidad anonimizada. El ZIP incluye solo apartados, lotes y usos propios. El listado agrega en SQL por persona sobre la historia completa y el detalle devuelve 50 aportes por página. El nombre se conserva durante la suspensión, sin difundir el estado. Al cerrar la cuenta se oculta y se señala accountDeleted.

Se respeta el orden de ADR-048 y 067. Los flujos que bloquean usuario, como cierre, lo hacen antes del hogar. Las escrituras de la meta toman el bloqueo del hogar, revalidan membresía, bloquean la meta y, para el aporte o retiro, la cuenta propia. El registro del uso obtiene el bloqueo del hogar y de meta antes de delegar en el gasto, cuenta y saldos del libro en orden de ID. Las respuestas de EP-08 y las salidas, bajo el mismo bloqueo del hogar, actualizan lotes sin bloquear cuentas ajenas. No necesitan volver a bloquear la meta. Los cambios se confirman con la orden original. La lectura de progreso usa una instantánea repetible. La idempotencia de alta, aporte, retiro y pago vincula actor, operación, hogar, recurso y campos canónicos. El pago reserva antes de derivar el reparto para repetir el resultado original aunque los aportes hayan cambiado. PUT expresa el estado deseado.

El aviso de privacidad ES/EN explicita los aportes compartidos. La revisión 2026-12-22 requiere coordinar API, SPA y landing y renovar la aceptación según ADR-069.

## ADR-075 — Cloudflare delante de Traefik (AMUNI-164)

**Estado** Dirección pedida por el usuario el 2026-12-23. Activo y validado en staging, producción y landing desde el 2026-12-24. Amplía ADR-033 y ADR-072.

Mover la zona DNS de Namecheap a Cloudflare y activar su proxy en los hosts web. Mitiga ataques de saturación y evita publicar la IP del origen en consultas nuevas. La IP ya fue pública, así que no se trata como secreta: el origen debe resistir el acceso directo.

- Cloudflare termina TLS y ve el tráfico descifrado, incluidos datos financieros y credenciales en tránsito. El aviso de privacidad ES/EN lo declara desde la versión 2026-12-23. No activar el proxy antes de publicarla.
- TLS **Full (strict)** entre Cloudflare y Traefik.
- La IP del cliente se sigue obteniendo de `X-Forwarded-For` con CIDR de confianza explícitos. No se usa `CF-Connecting-IP` y no hay cambios de código.
- La consola de staging pasa a `console-staging.amuniva.com`. El certificado gratuito cubre un solo nivel de subdominio.
- Se descartan las funciones que insertan scripts o cookies.

**Validación (2026-12-24)** Desde fuera: la cuota por IP se aplica a la dirección real por Cloudflare y directo al origen, y un `X-Forwarded-For` falsificado no la evita. Los registros de correo no cambiaron. Durante la activación, una errata en `trustedIPs` detuvo Traefik y dejó sin servicio todos los sitios unos 15 minutos, sin pérdida de datos. El procedimiento corregido está en doc 07.

**Riesgos abiertos** Un cambio en la configuración estática de Traefik afecta a todo el servidor. Falta comprobar una renovación real de certificados con el proxy activo. Dependencia de un tercero adicional, transferencia internacional por revisar con asesoría jurídica y rangos de IP que cambian. El origen todavía acepta conexiones directas en 80 y 443. Valorar restringirlas en el cortafuegos o autenticar al origen cuando se confirme que ningún otro sitio del servidor depende de ese acceso.

**Reversión** Volver a **DNS only** en Cloudflare y mantener los certificados de Traefik.

## ADR-076 — Imágenes compiladas en GitHub y VPS de 4 GB (AMUNI-164)

**Estado** Propuesta 2026-12-23. En uso en staging y producción desde el 2026-12-24. Sustituye el build en el servidor de ADR-046.

Al decidirlo, el VPS tenía 2 vCPU y 4 GB, compartidos con otros servicios. Compilar Go y las SPA allí puede agotar la memoria y afectar al resto. Después se amplió a 4 vCPU y 8 GB. Se mantienen las imágenes compiladas y los límites, porque el servidor sigue siendo compartido y staging y producción conviven en él.

- `images.yml` compila y publica en GHCR las cinco imágenes de cada commit de `main`, solo cuando su ejecución de CI termina bien. El permiso `packages: write` existe solo en ese job. Los PR nunca publican.
- Cada imagen lleva como etiqueta el SHA completo. No hay `latest`. `AMUNIVA_IMAGE_TAG` es obligatoria, y producción usa la misma imagen que se probó en staging.
- El repositorio es público y las imágenes no contienen secretos: el servidor las descarga sin credenciales.
- Todos los servicios tienen `mem_limit` y `pids_limit`. PostgreSQL arranca con `shared_buffers=256MB`, ajustable por variable. Go recibe `GOMEMLIMIT` por debajo de su tope.

**Medición local (2026-12-23)** Con los límites aplicados, el conjunto usó unos 70 MiB en reposo. Con 60 inicios de sesión simultáneos (20 procesados y 40 rechazados por cuota) los picos fueron API 379 MiB, PostgreSQL 157 MiB y worker 9 MiB, sin procesos terminados por memoria. En el VPS, los cuatro contenedores de staging usaron unos 63 MiB en reposo. Falta medir con uso real.

**Riesgos abiertos** Dependencia de GHCR para desplegar. Las etiquetas pueden sobrescribirse si se repite el workflow. Valorar fijar por digest y firmar las imágenes.

**Reversión** Volver a desplegar un SHA anterior compatible con el esquema.

## ADR-077 — Respaldos cifrados en Cloudflare R2 (AMUNI-164)

**Estado** Propuesta 2026-12-24.

- Cifrado con `age` en el VPS antes de subir. El VPS tiene solo la clave pública, así que quien lo comprometa no puede leer las copias anteriores.
- R2 porque queda fuera de Hetzner y ya se usa Cloudflare. El script admite otro destino compatible con S3.
- `pg_dump` se ejecuta dentro del contenedor con el administrador y una sesión de solo lectura. Se descarta el rol `backup_reader` previsto antes: `root` del host ya controla Docker, y otro rol con `pg_read_all_data` añadiría una contraseña con acceso a toda la base sin reducir el riesgo.
- La caducidad la aplican las reglas del bucket. Un bloqueo de siete días impide borrar las copias recientes con la credencial del VPS.
- Clave X25519 clásica: el `age` de Ubuntu 24.04 no admite las poscuánticas. Revisarlo al actualizar el sistema.
- Las claves de aplicación se guardan cifradas en un prefijo separado. Sin `totp_key` nadie con 2FA podría entrar a una base restaurada.

**Validación local** Respaldo, subida y restauración completos con un servidor S3 desechable y una base vacía migrada a la versión 78. Se rechazan una copia truncada, otra identidad, credenciales erróneas, un proyecto inexistente y una configuración con permisos abiertos.

**Validación en producción (2026-12-24)** Instalado en el VPS con R2. Una copia real se descargó, se descifró con la identidad guardada fuera del VPS y se restauró en 5 segundos: esquema 78, 74 tablas y ledger sin diferencias. Pendiente comprobar la primera ejecución automática del temporizador.

**Riesgos abiertos** Se puede perder hasta un día de datos. La misma identidad `age` abre las copias y las claves. Un fallo se detecta por la falta de aviso a `HEARTBEAT_URL`, configurada en producción. Falta ensayar esa alerta. El aviso de privacidad ES/EN declara desde la versión 2026-12-24 que Cloudflare guarda las copias cifradas.

**Reversión** Desactivar el temporizador y borrar el token. Las copias existentes siguen siendo utilizables con la identidad.

## ADR-078 — Períodos prepagados de Plus con Wompi El Salvador

**Estado** Producto aprobado el 2026-12-29. Diseño técnico propuesto e implementado con activación opcional. Adapta AMU-078 a AMU-081, AMU-083 y AMU-084. Sustituye la recurrencia y el beneficiario fijo de ADR-009. Complementa ADR-067, ADR-068 y ADR-071.

**Decisión** Una orden personal UUIDv7 compra un mes por 699 centavos o doce por 5999, siempre USD. La API fija el precio y PostgreSQL lo comprueba. Se paga una vez en la página de Wompi con tarjeta. No hay suscripción, widget, credenciales de tarjeta ni cargos programados. Estas operaciones comerciales son independientes del libro mayor doméstico. El despliegue exige límites activos, modo explícito y credenciales de archivo. Se separan las bases de prueba y producción. API y worker rechazan al arrancar pagos confirmados en el otro modo. Órdenes sin pago y aprobaciones en revisión no conceden cobertura ni impiden el arranque.

**Frontera del proveedor** El servicio de cobros define el enlace y el pago normalizado. El adaptador traduce estados y montos a centavos, valida referencias externas, destinos y firmas. Los IDs externos son texto acotado, único por proveedor. Las devoluciones y los mensajes apuntan a claves internas. Hoy solo se admite WOMPI. Añadir otro proveedor requiere ampliar las restricciones, integrar sus credenciales, comprobar la identidad del proveedor al despachar cada operación y adaptar sus notificaciones y comprobación remota. Períodos, gracia, proyección, avisos e historial siguen siendo responsabilidad del dominio. Quedan fuera otros proveedores, las suscripciones automáticas y la ejecución de devoluciones.

**Creación y recuperación** Bajo bloqueo del usuario y del plan personal se reserva la clave de idempotencia del actor con el período canónico. Hay una orden pendiente por comprador, reutilizable durante 30 minutos para el mismo período. Un cambio la sustituye y se intenta desactivar el enlace anterior. Hay un máximo de 12 órdenes por comprador en cualquier intervalo de 24 horas. Una reserva nueva posee el derecho exclusivo a crear el enlace después del commit. Si falla el token o la conexión antes de obtener transporte, el siguiente intento puede reclamar ese derecho en la misma orden. Los rechazos 4xx salvo 408 permiten reintentar la misma reserva a petición del comprador. Solo un 401 explícito permite una renovación automática del token por operación. Un 408, un 5xx, una respuesta ilegible o un fallo después de conectar dejan la creación incierta. En caso incierto solo se busca por `Nombre` y se valida `resultado[].nombreEnlace`, modo y destino HTTPS. Una respuesta ambigua se rechaza. Si el proceso se interrumpe entre commit y envío sin evidencia, la reserva puede permanecer pendiente hasta vencer. Se evita repetir un POST que el comercio acepta aun con la misma referencia. El POST dispone de 20 segundos, cada consulta corta de 5, la ruta de 28 y los servidores HTTP de 30. El navegador espera la respuesta con el botón bloqueado. Ninguna llamada HTTP mantiene una transacción SQL abierta.

**Confirmación** El webhook solo encola un UUID después de verificar el HMAC del cuerpo original. El retorno comprueba firma, titular y enlace. Ambos y la conciliación comparten la consulta de la transacción por ID. Se exige aprobación explícita, resultado exitoso, referencia propia en `datosAdicionales.orden`, importe exacto, pago normal y concordancia de `esReal`, orden y modo. Se leen decimales como texto y se toleran solo ceros tras la segunda cifra decimal. Se descartan los datos del cliente. Una orden vencida o sustituida sigue siendo cobrable. Cada aprobación tiene una clave única de transacción. Solo la primera válida por orden puede generar un período. Aprobaciones adicionales, modo, método o importe incorrectos y órdenes ya disociadas quedan en revisión sin beneficios. Las referencias desconocidas o ajenas no revelan estado al cliente.

**Tiempo** Se serializan confirmaciones por comprador y orden, con el bloqueo asesor del regalo personal. Se toma el reloj de la base después de esperar. El inicio es el último fin pagado mientras no hayan pasado sus 72 horas de gracia, y la confirmación en los demás casos. Renovar durante la gracia continúa desde el vencimiento, por lo que los días de gracia usados forman parte del nuevo período. Una cortesía personal con fecha puede coincidir con el período pagado y no difiere su inicio. Se advierte al comprador antes de pagar. Una cortesía indefinida impide abrir la compra. Se honra cualquier aprobación válida de una orden anterior. El plazo se suma una vez en meses de calendario UTC, conservando la hora y ajustando al último día disponible (31 de enero a 28 o 29 de febrero). Cada renovación usa el fin resultante. Los intervalos incluyen el inicio y excluyen el final. La gracia se calcula sobre el último fin, sin acumular días extra.

**Proyección y privacidad** `space_plans` mantiene las columnas y la versión del regalo manual, con versión 1 por defecto. Se obtiene Plus por regalo de ese espacio o cobertura pagada vigente, incluida la gracia, de un miembro activo con usuario activo. En el personal solo cuenta el titular. En el hogar basta uno y la pertenencia se evalúa al consultar. Un regalo personal por sí solo nunca se extiende al hogar. La compra da cobertura al hogar aunque haya una cortesía personal y la conserva si esta se revoca. La métrica manual sigue filtrando por `manual_grant_id`. Se mantienen los límites sin eliminación de ADR-071. Al cancelar una eliminación se recupera la cobertura que siga vigente, sin detener el reloj. La purga quita comprador, URL y avisos. Las órdenes que se sabe que nunca se enviaron se borran. Para admitir pagos tardíos se conserva el ID de enlace y la orden disociada durante 90 días desde la purga. Se programa de inmediato su inspección y desactivación y se repite a diario. Una aprobación tardía pasa a revisión PURGED. Al terminar el plazo la tarea de retención del worker, incluso con ventas desactivadas, borra en lotes las órdenes sin cobro y retira el ID de enlace de las pagadas. Se conservan referencias seudónimas de orden y transacción, importe, moneda, fechas, modalidad y revisión para contabilidad, conciliación, devoluciones y deduplicación. Definir retención con asesoría antes de vender. La exportación personal incluye solo compras propias sin identificadores del proveedor.

**Entregas** La misma transacción inserta confirmación y avisos únicos por orden y tipo. Cada envío usa el ID estable del evento como clave de idempotencia de Resend. Al reclamar se vuelven a comprobar vigencia del usuario, reembolso y renovaciones. Cada aviso tiene una ventana de 24 horas desde su fecha programada. El worker descarta los avisos superados y la app muestra solo el estado actual del último período. La unicidad lógica se garantiza en PostgreSQL. La entrega física ante pérdida de respuesta depende de la deduplicación del transporte. El correo y la pantalla muestran fecha y hora locales del perfil. Las ventanas se calculan sobre instantes UTC. El atraso excluye los avisos futuros sin intentos. Se conserva la programación original de los avisos para medir los reintentos y se marcan por separado los eventos en recuperación horaria.

**Recuperación** El webhook asocia el identificador de la pasarela a una verificación interna única. Un reenvío autenticado o retorno pendiente reactiva el mismo evento agotado, procesado o en espera si falta el pago, sin romper un arrendamiento activo. Si la pasarela está caída o se desactiva la función, el worker conserva los eventos Plus y, al agotar el ciclo ordinario, los reintenta cada hora. Así una interrupción de días conserva la referencia aunque Wompi no muestre la operación en listados. Al reanudar se descartan avisos vencidos. La conciliación reclama hasta diez órdenes con `SKIP LOCKED` cada diez segundos. Se intenta recuperar el enlace a partir de diez segundos y de nuevo a intervalos de quince segundos. Después se aplica espera progresiva de 5 a 320 minutos hasta siete días desde el vencimiento. También se revisan las pagadas para detectar duplicados. Una orden sustituida se comprueba cada doce horas. Cada inspección dispone de 25 segundos.

**Reversión** Apagar ventas y preservar la base. La migración 00081 solo permite Down sin órdenes ni eventos Plus, bajo bloqueo. Si existe historial se corrige con una migración posterior. Véase la secuencia de operación en el documento 07.

### Enmienda de ADR-078 — Atención de pagos y devoluciones completas (AMU-089, AMUNI-111)

**Estado** Efecto de producto aprobado. Implementación técnica propuesta en 00082. Sustituye la propuesta de reconstruir desde la hora de compra original. Complementa ADR-070 y ADR-071.

| Rol | Panel | `payments.read` | `payments.refund` |
|---|---|---|---|
| Owner | Conteo | Detalle completo | Sí, incluso en compras propias |
| Admin y Billing | Conteo | Detalle completo | Sí, excepto compras propias |
| Support | Conteo | Estado y motivo de revisión, modo, fechas, período y acceso al directorio | No |
| Viewer | Conteo | No | No |

La consola usa su propia sesión con TOTP, incluso con ventas apagadas. Consulta únicamente las aprobaciones registradas. Busca por POST con igualdad del ID de transacción o del titular, fechas UTC inclusivas y páginas de 50 por fecha de registro e ID descendentes. La ficha del titular vuelve a exigir la operación de directorio. Las funciones con privilegios de propietario comprueban la sesión administrativa y el rol antes de devolver campos restringidos o registrar una devolución. Nadie obtiene acceso a los recursos financieros del titular. El panel conserva la caché de 30 segundos de ADR-070. Support no puede buscar por referencia externa. El listado y el detalle consultan la cuota de 100 operaciones de pagos por actor en 15 minutos, que también cuenta los intentos de devolución auditados. El POST de búsqueda admite 300 solicitudes por IP en ese intervalo para permitir operadores con una salida compartida. El inicio de sesión y la devolución conservan sus límites de 20 por IP. Los filtros y la página se mantienen en memoria mientras se navega entre la lista y el detalle. La referencia no aparece en la URL ni en el almacenamiento del navegador.

**Registro** Cada pago admite una única devolución completa, incluso si estaba en revisión. La clave natural es el UUID del pago. Repetir con igual actor, motivo y nota devuelve 204 sin otro evento de éxito. Cambiar cualquiera de esos datos devuelve 409. El registro guarda motivo, hora de la base, actor y nota opcional separados de la auditoría de consola. La auditoría conserva actor, operación y resultado con el UUID interno del pago en detalle y reembolso. El listado usa el actor como objetivo. Ningún evento copia la referencia externa, el importe ni la nota. Las notas internas no se exportan. Al disociar la orden, incluso durante la purga del comprador, se borran las notas de todos sus pagos y ya no se aceptan otras. Al purgar al operador se conserva su UUID seudónimo igual que en `console_events`. La limpieza de la auditoría después de 365 días quita el actor de la devolución al retirar su evento de éxito. No se intenta ejecutar ni verificar una devolución en Wompi.

**Cobertura** La orden de compra y el pago original mantienen sus fechas. Cada cambio de período agrega una revisión en `plus_adjustments` vinculada a la devolución. `plus_effective` toma el último ajuste o las fechas iniciales. `plus_periods` excluye devoluciones y revisiones y alimenta planes, gracia y renovaciones. Historial, exportación y correo consultan la misma proyección. La web obtiene plan e historial con una sola instantánea y omite la cobertura anulada. La exportación conserva el último intervalo junto a la fecha de devolución.

La vista previa y la escritura usan `plus_refund_plan`. Una versión vincula pago, titular, estado, cortesía, períodos relevantes y límites temporales. Bajo bloqueo de cuentas en orden de UUID, sesión, plan personal, pago y orden se vuelve a evaluar con el reloj de PostgreSQL. Si una renovación u otra devolución cambió el efecto, hay que revisar la ficha. La confirmación de Wompi ya comparte el bloqueo del comprador y del plan. Una revisión o una cuenta purgada no desplaza períodos. Una devolución durante la gracia retira la fuente correspondiente. Nunca se reinicia un período ya iniciado.

Si el período devuelto sigue activo, el siguiente comienza al registrar la devolución. Si todavía era futuro, el siguiente comienza en la frontera que deja libre, sin solaparse con el período anterior. Solo se recorre la cadena contigua desde el fin efectivo anulado. Cada eslabón conserva su plazo de uno o doce meses de calendario UTC desde el nuevo inicio. Se acepta que el tiempo transcurrido pueda variar hasta tres días por la distinta longitud de los meses. Restar días fijos alteraría las duraciones según el mes y reconstruir desde la compra original consumiría tiempo aún no disfrutado. La gracia de 72 horas parte del último fin restante. La suspensión o el cierre no detienen el reloj. Los regalos y coberturas de otros miembros siguen siendo independientes.

**Avisos** La transacción retira entregas pendientes de la compra anulada y sustituye los avisos pendientes de períodos adelantados con nuevos UUID y fechas. Conserva los recibos de las compras desplazadas. Si al devolver la renovación vuelve a quedar un último período anterior, se reactivan los avisos descartados por esa renovación cuya ventana de 24 horas siga abierta o sea futura. `plus_notice` marca `plus_skipped` en la propia fila del outbox antes de devolver un destinatario al worker. Solo un descarte comprobado por renovación permite rearmar un evento procesado. Una entrega posible, aunque se pierda la confirmación del transporte, impide marcarlo después como descartado. No se reconstruyen eventos ausentes o procesados sin evidencia en versiones anteriores. Una revisión duplicada no retira los correos de la aprobación válida de la misma orden. Se bloquean las filas afectadas en orden y una entrega reclamada devuelve conflicto hasta que el worker termine o expire el arrendamiento. El envío comprueba de nuevo el ID del evento, el vencimiento efectivo, ambos extremos de la ventana, estado, renovaciones y devolución. Se mantienen las limitaciones de entrega física de ADR-078.
