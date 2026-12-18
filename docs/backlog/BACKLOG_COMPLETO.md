# Amuniva — Backlog completo del MVP (115 historias)

**Fuentes:** roadmap de 12 sprints definido en Fase 6; ampliación técnica Fase 6.2 en `docs/09-plan-fase-6-2.md`. **Este archivo es fuente canónica para crear tareas en Orbit.**

**Mapeo:** `AMU-001..AMU-115` son **IDs externos de planificación**, NO identificadores nativos de Orbit. Crear las tareas en Orbit (proyecto `AMUNI`) e incluir `AMU-xxx` en el título para deduplicar. No asumir que Orbit permite elegir su ID.

**Estados iniciales:** Backlog. **Prioridad:** P0 esencial / P1 deseable para beta / P2 posterior. **Estimaciones:** sin story points comprometidos; estimar junto al responsable tras primera iteración. **Sprints:** orientativos y ajustar por capacidad.

**Reglas de importación:** primero crear 12 épicas como proyectos o issues parent (según preferencias del equipo) y luego sus historias. Registrar dependencias al conocer los IDs reales (ver `README.md`). No crear duplicados si ya existe `AMU-xxx`.

**Definition of Done** global en [`../08-calidad-y-pruebas.md`](../08-calidad-y-pruebas.md). Cada historia incluye criterio específico adicional.


## EP-01 · Fundación técnica
**Sprint sugerido:** 1 · Infraestructura reproducible, CI y contrato inicial

### AMU-001 — Configurar monorepositorio y workspaces

- **Épica:** EP-01 · **Sprint sugerido:** 1 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** Ninguna (usa el módulo `backend/` creado en DB-01)
- **Criterio de aceptación:**
  - Árbol raíz documentado en `README.md`: `backend/`, `api/`, `infrastructure/`, `docs/`. AMU-002 incorpora `apps/web/`, `packages/*` y el workspace pnpm. La consola administrativa se ubicará en `apps/console/`.
  - `go.mod` con versión de Go y directiva `toolchain` fijadas; `go build ./...` y `go vet ./...` limpios.
  - Taskfile (o Makefile) raíz; `task --list` muestra cada comando con descripción. Ningún comando sobrescribe archivos ni borra datos sin confirmación explícita.
  - `.gitignore` excluye `.env`, binarios y artefactos; `.editorconfig` presente (`.gitattributes` ya existe).
  - Desde un clon limpio, siguiendo solo el README, el backend compila sin pasos no documentados.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-002 — Crear aplicación web React + Vite + TanStack

- **Épica:** EP-01 · **Sprint sugerido:** 3 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-001, DB-05
- **Criterio de aceptación:** SPA con Vite, TanStack Router y TanStack Query arranca, consume la API Go por `/api` (proxy en desarrollo) y muestra shell responsivo de Amuniva con i18n ES/EN configurado (sin textos hardcodeados).
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-003 — Crear API Go (net/http)

- **Épica:** EP-01 · **Sprint sugerido:** 1 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** Ninguna
- **Criterio de aceptación:**
  - `cmd/api` con `http.Server` y timeouts explícitos (`ReadHeaderTimeout`, `ReadTimeout`, `WriteTimeout`, `IdleTimeout`) y `MaxHeaderBytes`; límite de tamaño de cuerpo por defecto.
  - Router `net/http` (`ServeMux` con patrones por método) bajo `/api`; middlewares de request ID, recuperación de panics y log de acceso.
  - Errores con el formato único del doc 06 (`code`, `message`, `requestId`, `details`), incluidos 404 y 405; nunca expone stack, SQL ni detalles internos.
  - Configuración por variables de entorno validada al arrancar: falta o valor inválido → el proceso termina con un mensaje claro y sin imprimir secretos.
  - Apagado ordenado ante SIGTERM/SIGINT: deja de aceptar conexiones, termina las peticiones en curso dentro de un plazo configurable y cierra el pool de PG.
  - Pruebas `httptest`: formato de error, panic → 500 sin detalles al cliente, 405 con `Allow`, apagado ordenado.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-004 — Configurar PostgreSQL y migraciones

- **Épica:** EP-01 · **Sprint sugerido:** 1 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** Ninguna
- **Criterio de aceptación:**
  - DB-01, DB-02 y DB-03 cerradas con su DoD (`docs/09-plan-fase-6-2.md`).
  - `task db:migrate` aplica todas las migraciones desde base vacía como `app_migrator`; `up → down a 0 → up` deja el mismo esquema (DBT-001).
  - `sqlc generate` no produce diferencias.
  - Matriz de privilegios real = esperada y ninguna función ejecutable por `PUBLIC` (DBT-002).
  - PostgreSQL inaccesible desde fuera de la red interna de Compose.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-005 — Configurar Docker y Docker Compose

- **Épica:** EP-01 · **Sprint sugerido:** 1 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-003, AMU-004
- **Criterio de aceptación:**
  - `compose.yaml` con `api` y `postgres` (y `worker` cuando exista, AMU-106) en red interna; PG nunca publica puertos.
  - Dockerfile multi-stage: Go con `CGO_ENABLED=0`, imagen final distroless/static, usuario no root, sin shell; `.dockerignore` excluye `.git`, `.env` y `docs/`.
  - Healthchecks en cada servicio y `depends_on: condition: service_healthy`. Como la imagen no tiene shell ni curl, el healthcheck de la API usa un subcomando del propio binario.
  - Migraciones como servicio o tarea explícita con `app_migrator`, nunca en el arranque de la API.
  - `.env.example` documenta todas las variables sin valores reales; `.env` ignorado por Git.
  - Desde un clon limpio, `docker compose up` deja todos los servicios healthy.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-006 — Definir CI, pruebas y reglas de código

- **Épica:** EP-01 · **Sprint sugerido:** 1 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-001
- **Criterio de aceptación:**
  - Workflow en cada PR y en cada push a `main`: `gofmt` sin diferencias, `go vet`, `golangci-lint` (configuración versionada), `go test -race` contra PG19 real en el servicio `postgres_test` de Docker Compose, `sqlc` sin diferencias, migraciones desde cero (DBT-001) y `govulncheck`.
  - Acciones de terceros fijadas por SHA; token del workflow con permisos mínimos (`contents: read`).
  - `main` protegida: solo se integra con CI verde.
  - Typecheck, lint y tests del frontend se agregan al workflow con AMU-002.
  - Un PR con un fallo deliberado (test roto o `sqlc` desactualizado) queda en rojo.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-007 — Integrar tokens visuales Soft Organic

- **Épica:** EP-01 · **Sprint sugerido:** 3 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-002
- **Criterio de aceptación:** Tokens tipográficos, colores y espaciado reutilizables.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-008 — Preparar despliegue básico al VPS

- **Épica:** EP-01 · **Sprint sugerido:** 1 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-005
- **Criterio de aceptación:**
  - VPS endurecido: SSH solo con clave, sin login de root, firewall que solo abre 22, 80 y 443, actualizaciones de seguridad automáticas.
  - Despliegue desde imágenes etiquetadas por commit (nunca `latest`); runbook `infrastructure/runbooks/deploy.md` con despliegue y reversión a la versión anterior, ensayado al menos una vez.
  - Secretos solo en el VPS (archivo con permisos 600 o equivalente); ninguna credencial en Git ni dentro de las imágenes.
  - Migraciones como paso explícito antes de cambiar la versión de la API.
  - PG solo en la red interna. Los respaldos externos quedan para AMU-098 (S6).
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-009 — Crear health checks y logs estructurados

- **Épica:** EP-01 · **Sprint sugerido:** 1 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-003
- **Criterio de aceptación:**
  - `/health/live` responde sin tocar dependencias; `/health/ready` hace ping a PG con timeout corto y devuelve 503 si no está listo (doc 06).
  - Logs `log/slog` en JSON con nivel configurable; cada petición registra request ID, método, patrón de ruta, status y duración.
  - Nunca se registran cuerpos, query strings, cookies, cabecera `Authorization`, tokens, importes ni descripciones; una prueba envía una petición con datos sensibles y comprueba que no aparecen en el log.
  - `DATABASE_URL` y demás secretos no aparecen en logs de arranque ni de error.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.


### AMU-106 — Worker Go con outbox

- **Épica:** EP-01 · **Sprint sugerido:** 2 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-003, AMU-004
- **Criterio de aceptación:** Binario `cmd/worker` procesa `outbox_events` al menos una vez con consumidores idempotentes, reintentos con backoff y métricas de lag; sin payloads sensibles en logs.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-107 — Contrato OpenAPI y cliente TS generado

- **Épica:** EP-01 · **Sprint sugerido:** 3 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-002, AMU-003
- **Criterio de aceptación:** `api/openapi.yaml` versionado; cliente TS generado (`openapi-typescript`) y consumido con TanStack Query; CI falla si el contrato y el código divergen.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-110 — Proxy TLS, dominio y DNS

- **Épica:** EP-01 · **Sprint sugerido:** 1 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-005, AMU-008
- **Criterio de aceptación:**
  - Proxy elegido y documentado, con HTTPS, renovación automática de certificados, redirección HTTP → HTTPS y HSTS.
  - SPA y API bajo el mismo dominio (`/api`), para cookies `Secure` y `SameSite` sin CORS. Hasta AMU-002 sirve una página estática provisional.
  - Cabeceras: CSP restrictiva (`frame-ancestors 'none'`), `X-Content-Type-Options: nosniff`, `Referrer-Policy`, `Permissions-Policy`.
  - Límite de tamaño de cuerpo y timeouts también en el proxy.
  - Verificación externa de TLS (SSL Labs o testssl.sh) sin hallazgos de severidad alta; resultado guardado como evidencia.
  - Decisión sobre entorno de staging documentada.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

## EP-02 · Identidad y espacios
**Sprint sugerido:** 2 · Autenticación y aislamiento de recursos

### AMU-010 — Registro e inicio de sesión

- **Épica:** EP-02 · **Sprint sugerido:** 2 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-001, AMU-003
- **Criterio de aceptación:** Registro/login validados y protección de fuerza bruta básica.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-011 — Verificación de correo y recuperación de acceso

- **Épica:** EP-02 · **Sprint sugerido:** 2 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-010
- **Criterio de aceptación:** Tokens caducan y no permiten enumeración de cuentas.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-012 — Creación automática del espacio personal

- **Épica:** EP-02 · **Sprint sugerido:** 2 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-010, AMU-003, AMU-004
- **Criterio de aceptación:** Cada usuario obtiene exactamente un PERSONAL dentro de transacción segura.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-013 — Perfil, idioma y preferencias regionales

- **Épica:** EP-02 · **Sprint sugerido:** 2 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-010, AMU-012
- **Criterio de aceptación:** Usuario gestiona ES/EN y opciones sin afectar otros espacios.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-014 — Sesiones seguras y cierre de sesión

- **Épica:** EP-02 · **Sprint sugerido:** 2 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-010
- **Criterio de aceptación:** Revocación efectiva y cookies/tokens protegidos.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-015 — Middleware de autenticación y autorización

- **Épica:** EP-02 · **Sprint sugerido:** 2 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-014, AMU-012
- **Criterio de aceptación:** Solicitudes sin auth y con rol incorrecto son rechazadas.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-016 — Protección de rutas y recursos por espacio

- **Épica:** EP-02 · **Sprint sugerido:** 2 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-015
- **Criterio de aceptación:** Pruebas IDOR y cruces entre espacios devuelven acceso denegado.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-017 — Auditoría básica de acceso y cambios sensibles

- **Épica:** EP-02 · **Sprint sugerido:** 2 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-015
- **Criterio de aceptación:** Eventos con actor/recurso/acción sin secretos ni payload privado.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.


### AMU-105 — Proveedor de correo transaccional

- **Épica:** EP-02 · **Sprint sugerido:** 2 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-106
- **Criterio de aceptación:** Proveedor elegido y documentado; envío desde el worker vía outbox; plantillas ES/EN para verificación, recuperación e invitaciones; SPF/DKIM/DMARC configurados; sin datos financieros en correos.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

## EP-03 · Libro mayor y cuentas
**Sprint sugerido:** 3 · Integridad del dinero registrado

### AMU-018 — Diseñar esquema físico del libro mayor

- **Épica:** EP-03 · **Sprint sugerido:** 3 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-004, AMU-012
- **Criterio de aceptación:** PK/FK/índices y reglas de posting documentados, migrados y probados. Subtarea: DB-04.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-019 — Implementar cuentas contables internas

- **Épica:** EP-03 · **Sprint sugerido:** 3 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-018
- **Criterio de aceptación:** Clases ASSET/LIABILITY/EQUITY/INCOME/EXPENSE correctas.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-020 — Crear cuentas financieras del usuario

- **Épica:** EP-03 · **Sprint sugerido:** 3 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-018, AMU-019
- **Criterio de aceptación:** Cuenta visible pertenece a espacio y ledger compatibles.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-021 — Registrar saldos iniciales mediante asientos

- **Épica:** EP-03 · **Sprint sugerido:** 3 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-020
- **Criterio de aceptación:** Apertura crea asientos balanceados y no gasto/ingreso artificial.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-022 — Implementar partidas equilibradas

- **Épica:** EP-03 · **Sprint sugerido:** 3 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-018, AMU-019
- **Criterio de aceptación:** PG rechaza asientos con menos de dos postings o descuadrados. Subtarea: DB-05.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-023 — Implementar idempotencia transaccional

- **Épica:** EP-03 · **Sprint sugerido:** 3 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-022
- **Criterio de aceptación:** Requests repetidos no generan duplicados, incluida concurrencia. Subtarea: DB-06.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-024 — Consultar saldos y reconstruir proyecciones

- **Épica:** EP-03 · **Sprint sugerido:** 3 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-022
- **Criterio de aceptación:** Balances coinciden con postings y son reconstruibles.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-025 — Probar concurrencia, reversión y consistencia

- **Épica:** EP-03 · **Sprint sugerido:** 3 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-022, AMU-023, AMU-024
- **Criterio de aceptación:** Pruebas PG reales muestran rollback, reversión y cero inserciones tardías. Subtarea: DB-10.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.


### AMU-109 — Editar y archivar cuentas financieras y datos de tarjeta

- **Épica:** EP-03 · **Sprint sugerido:** 3 · **Prioridad:** P1 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-020
- **Criterio de aceptación:** Renombrar, archivar y reactivar cuentas sin borrar historial; datos de tarjeta (límite, día de corte y de pago) editables; cuentas archivadas no aceptan movimientos nuevos.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

## EP-04 · Movimientos y tarjetas
**Sprint sugerido:** 4 · Flujos de ingresos, gastos, transferencias y TC

### AMU-026 — Registrar ingresos y gastos

- **Épica:** EP-04 · **Sprint sugerido:** 4 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-020, AMU-022, AMU-015
- **Criterio de aceptación:** Postings correctos; valores monetarios exactos; autorización verificada.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-027 — Categorizar movimientos

- **Épica:** EP-04 · **Sprint sugerido:** 4 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-026
- **Criterio de aceptación:** Categoría válida y del mismo espacio/tipo.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-028 — Transferir dinero entre cuentas

- **Épica:** EP-04 · **Sprint sugerido:** 4 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-026, AMU-020
- **Criterio de aceptación:** No crea gasto/ingreso y preserva equivalencia moneda.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-029 — Consultar, filtrar y corregir historial

- **Épica:** EP-04 · **Sprint sugerido:** 4 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-026
- **Criterio de aceptación:** Paginación cursor; corrección mediante reversión auditada.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-030 — Registrar compras con tarjeta de crédito

- **Épica:** EP-04 · **Sprint sugerido:** 4 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-026, AMU-019
- **Criterio de aceptación:** Compra aumenta pasivo y gasto una sola vez.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-031 — Registrar pagos de tarjeta sin duplicar gastos

- **Épica:** EP-04 · **Sprint sugerido:** 4 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-030, AMU-028
- **Criterio de aceptación:** Pago reduce pasivo/activo; no aumenta gasto.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-032 — Construir formulario móvil de movimiento

- **Épica:** EP-04 · **Sprint sugerido:** 4 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-026
- **Criterio de aceptación:** UX validada con importes y errores sin duplicado por doble clic.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-033 — Crear vistas de cuentas y actividad

- **Épica:** EP-04 · **Sprint sugerido:** 4 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-026
- **Criterio de aceptación:** Saldo, detalle e historial autorizados y consistentes.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.


### AMU-108 — Categorías por defecto al crear un espacio

- **Épica:** EP-04 · **Sprint sugerido:** 4 · **Prioridad:** P1 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-012, AMU-027
- **Criterio de aceptación:** Cada espacio PERSONAL nuevo recibe un catálogo de categorías de ingreso y gasto en ES/EN, editable por el usuario y creado en la misma transacción.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-112 — Decidir política de saldos negativos (ADR-016)

- **Épica:** EP-04 · **Sprint sugerido:** 3 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-019
- **Criterio de aceptación:** ADR-016 aprobado: comportamiento por tipo de cuenta (efectivo, banco, tarjeta, otros) ante saldo insuficiente o sobregiro, con casos de prueba definidos.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-113 — Decidir edición de campos no monetarios y efectos de reversiones

- **Épica:** EP-04 · **Sprint sugerido:** 3 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-019
- **Criterio de aceptación:** ADR aprobado: qué campos de un movimiento confirmado se editan con auditoría y cuáles exigen reversión; efecto de revertir un movimiento vinculado a una obligación pagada o a un gasto compartido.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

## EP-05 · Presupuestos y obligaciones
**Sprint sugerido:** 5 · Planificación sin afectar saldo real antes de pago

### AMU-034 — Crear y editar presupuestos mensuales

- **Épica:** EP-05 · **Sprint sugerido:** 5 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-026
- **Criterio de aceptación:** Presupuesto por espacio/período editable y validado.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-035 — Asignar importes por categoría

- **Épica:** EP-05 · **Sprint sugerido:** 5 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-034
- **Criterio de aceptación:** No duplicar categoría en presupuesto y validar importes.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-036 — Calcular gasto y disponible presupuestario

- **Épica:** EP-05 · **Sprint sugerido:** 5 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-035, AMU-026
- **Criterio de aceptación:** Reportes corresponden a movimientos reales del período.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-037 — Crear obligaciones recurrentes

- **Épica:** EP-05 · **Sprint sugerido:** 5 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-026
- **Criterio de aceptación:** Frecuencia, fechas y estado configurables sin asiento inmediato.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-038 — Generar vencimientos sin afectar saldos

- **Épica:** EP-05 · **Sprint sugerido:** 5 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-037
- **Criterio de aceptación:** Ocurrencias idempotentes; ningún cambio de ledger.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-039 — Confirmar pagos y vincular movimientos

- **Épica:** EP-05 · **Sprint sugerido:** 5 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-038, AMU-026
- **Criterio de aceptación:** Vínculo con transacción autorizada del mismo espacio; no duplica.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-040 — Visualizar pagos próximos

- **Épica:** EP-05 · **Sprint sugerido:** 5 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-038
- **Criterio de aceptación:** Listado por fecha, estados y timezone correctos.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-041 — Recordatorios básicos dentro de la app

- **Épica:** EP-05 · **Sprint sugerido:** 5 · **Prioridad:** P1 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-038
- **Criterio de aceptación:** Notificación in-app evita duplicación y permite desactivar.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.


## EP-06 · Metas y dashboard
**Sprint sugerido:** 6 · Experiencia personal completa

### AMU-042 — Crear y editar metas financieras

- **Épica:** EP-06 · **Sprint sugerido:** 6 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-012
- **Criterio de aceptación:** Objetivos/metas por espacio; importes positivos y fechas opcionales.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-043 — Registrar progreso y aportaciones

- **Épica:** EP-06 · **Sprint sugerido:** 6 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-042
- **Criterio de aceptación:** Progreso declarado distinguido de balance bancario real.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-044 — Construir dashboard personal

- **Épica:** EP-06 · **Sprint sugerido:** 6 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-033, AMU-036, AMU-040
- **Criterio de aceptación:** Dashboard no incluye datos de hogares o terceros sin permisos.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-045 — Presentar saldos y actividad reciente

- **Épica:** EP-06 · **Sprint sugerido:** 6 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-044
- **Criterio de aceptación:** Balances y actividad reflejan última operación confirmada.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-046 — Mostrar estado presupuestario y próximos pagos

- **Épica:** EP-06 · **Sprint sugerido:** 6 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-044
- **Criterio de aceptación:** Diferenciar dinero disponible presupuestado de saldo financiero.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-047 — Mostrar progreso de una meta destacada

- **Épica:** EP-06 · **Sprint sugerido:** 6 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-044, AMU-043
- **Criterio de aceptación:** Porcentaje exacto, límites y estados accesibles.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-048 — Ocultar importes sensibles en pantalla

- **Épica:** EP-06 · **Sprint sugerido:** 6 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-044
- **Criterio de aceptación:** Preferencia de ocultación persistente y consistente.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-049 — Diseñar estados vacíos, carga y error

- **Épica:** EP-06 · **Sprint sugerido:** 6 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-044
- **Criterio de aceptación:** Pantallas útiles sin datos y errores comprensibles.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-050 — Validar experiencia móvil y accesibilidad

- **Épica:** EP-06 · **Sprint sugerido:** 6 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-044
- **Criterio de aceptación:** Flujos con teclado/lector de pantalla y tamaños móviles.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.


## EP-07 · Hogares y privacidad
**Sprint sugerido:** 7 · Pertenencia e invitaciones sin revelar finanzas personales

### AMU-051 — Crear un hogar compartido

- **Épica:** EP-07 · **Sprint sugerido:** 7 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-012, AMU-016
- **Criterio de aceptación:** Crea HOUSEHOLD sin migrar ni publicar datos privados.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-052 — Generar invitaciones con vencimiento

- **Épica:** EP-07 · **Sprint sugerido:** 7 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-051
- **Criterio de aceptación:** Token hasheado, caducidad, reenvío controlado.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-053 — Aceptar, rechazar y revocar invitaciones

- **Épica:** EP-07 · **Sprint sugerido:** 7 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-052
- **Criterio de aceptación:** Estados y límites consistentes en concurrencia.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-054 — Implementar roles Admin y Member

- **Épica:** EP-07 · **Sprint sugerido:** 7 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-051
- **Criterio de aceptación:** Acciones restringidas por rol y objeto, no solo UI.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-055 — Construir selector Mi espacio / Nuestro hogar

- **Épica:** EP-07 · **Sprint sugerido:** 7 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-051
- **Criterio de aceptación:** Contexto claramente visible al registrar movimiento.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-056 — Gestionar integrantes del hogar

- **Épica:** EP-07 · **Sprint sugerido:** 7 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-054
- **Criterio de aceptación:** Listar y administrar según permisos y límites.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-057 — Aislar cuentas privadas del hogar

- **Épica:** EP-07 · **Sprint sugerido:** 7 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-054, AMU-016
- **Criterio de aceptación:** Dashboard/listados no filtran cuentas ni saldos ajenos.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-058 — Crear pruebas de privacidad y permisos

- **Épica:** EP-07 · **Sprint sugerido:** 7 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-057
- **Criterio de aceptación:** IDOR, salida, roles y datos agregados ensayados.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.


## EP-08 · Gastos compartidos
**Sprint sugerido:** 8 · Registrar reparto y financiación sin duplicar gasto

### AMU-059 — Registrar un gasto como compartido

- **Épica:** EP-08 · **Sprint sugerido:** 8 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-051, AMU-026
- **Criterio de aceptación:** Gasto hogar vincula pago real autorizado o pago externo explícito. Asientos personales según ADR-021 (parte propia + Por cobrar), solo en el espacio de quien paga.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-060 — Seleccionar pagador y participantes

- **Épica:** EP-08 · **Sprint sugerido:** 8 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-059
- **Criterio de aceptación:** Solo miembros elegibles; no modifica cuentas ajenas.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-061 — Distribuir gastos en partes iguales

- **Épica:** EP-08 · **Sprint sugerido:** 8 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-060
- **Criterio de aceptación:** Redondeo de centavos determinista y exacto.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-062 — Distribuir mediante porcentajes

- **Épica:** EP-08 · **Sprint sugerido:** 8 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-060
- **Criterio de aceptación:** Porcentajes y centavos suman total bajo reglas definidas.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-063 — Distribuir mediante importes definidos

- **Épica:** EP-08 · **Sprint sugerido:** 8 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-060
- **Criterio de aceptación:** Importes positivos y suma igual al total.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-064 — Consultar aportaciones por integrante

- **Épica:** EP-08 · **Sprint sugerido:** 8 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-061, AMU-062, AMU-063
- **Criterio de aceptación:** Mostrar pagado, asignado, neto como cantidades distintas.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-065 — Conservar la regla aplicada históricamente

- **Épica:** EP-08 · **Sprint sugerido:** 8 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-059
- **Criterio de aceptación:** Cambiar regla futura no reescribe gastos confirmados.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-066 — Construir vista de gastos del hogar

- **Épica:** EP-08 · **Sprint sugerido:** 8 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-059
- **Criterio de aceptación:** No expone cuenta privada origen ni datos no autorizados.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-067 — Validar redondeos y evitar gastos duplicados

- **Épica:** EP-08 · **Sprint sugerido:** 8 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-059, AMU-061, AMU-062, AMU-063
- **Criterio de aceptación:** Tests de propiedades y reintentos demuestran sumas e idem.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.


### AMU-114 — Decidir corrección de gasto compartido liquidado (ADR-017)

- **Épica:** EP-08 · **Sprint sugerido:** 7 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** Ninguna (decisión previa a EP-08)
- **Criterio de aceptación:** ADR-017 aprobado: flujo de ajuste/reversión trazable para gastos compartidos con liquidaciones, con confirmaciones de los afectados y casos FIN-016 definidos.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

## EP-09 · Reembolsos y ciclo del hogar
**Sprint sugerido:** 9 · Liquidación, salida y retención histórica

### AMU-068 — Calcular saldos pendientes entre integrantes

- **Épica:** EP-09 · **Sprint sugerido:** 9 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-064
- **Criterio de aceptación:** Derivación desde pagos y asignaciones, sin mezclar cuenta privada.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-069 — Registrar acuerdos de reembolso

- **Épica:** EP-09 · **Sprint sugerido:** 9 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-068
- **Criterio de aceptación:** Participantes y políticas de liquidación válidos.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-070 — Registrar pagos de reembolsos externos

- **Épica:** EP-09 · **Sprint sugerido:** 9 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-069
- **Criterio de aceptación:** Confirma pagos sin nuevo gasto de consumo; mueve Banco contra Por cobrar/Por pagar (ADR-021).
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-071 — Gestionar confirmaciones y discrepancias

- **Épica:** EP-09 · **Sprint sugerido:** 9 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-070
- **Criterio de aceptación:** Transiciones auditadas y límites de pagos acumulados.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-072 — Calcular resumen financiero del hogar

- **Épica:** EP-09 · **Sprint sugerido:** 9 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-064, AMU-068
- **Criterio de aceptación:** Solo información compartida autorizada; sin inferencia privada.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-073 — Permitir salida voluntaria del hogar

- **Épica:** EP-09 · **Sprint sugerido:** 9 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-056
- **Criterio de aceptación:** Usuario puede salir sin aprobación forzada.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-074 — Revocar acceso al abandonar el hogar

- **Épica:** EP-09 · **Sprint sugerido:** 9 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-073
- **Criterio de aceptación:** Sesiones/rutas ya no acceden tras salida.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-075 — Gestionar pendientes e historial tras la salida

- **Épica:** EP-09 · **Sprint sugerido:** 9 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-073, AMU-070
- **Criterio de aceptación:** Conservar hechos compartidos según política, sin filtrar cuentas privadas.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.


## EP-10 · Planes y suscripciones
**Sprint sugerido:** 10 · Capacidades de producto y cobro con Wompi (El Salvador)

### AMU-076 — Implementar catálogo de planes

- **Épica:** EP-10 · **Sprint sugerido:** 10 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-012
- **Criterio de aceptación:** Free/Plus y beneficios versionables, sin checks hardcoded en UI.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-077 — Implementar límites y capacidades por espacio

- **Épica:** EP-10 · **Sprint sugerido:** 10 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-076
- **Criterio de aceptación:** Validación server-side en acciones, downgrade no borra histórico.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-078 — Integrar checkout con Wompi

- **Épica:** EP-10 · **Sprint sugerido:** 10 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-076
- **Criterio de aceptación:** Wompi acepta la entidad legal y la cuenta de liquidación; enlace recurrente mensual y pago anual (enlace único por 12 meses) probados en modo desarrollo; sin datos de tarjeta en nuestros servidores.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-079 — Procesar webhooks de forma idempotente

- **Épica:** EP-10 · **Sprint sugerido:** 10 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-078, AMU-023
- **Criterio de aceptación:** `wompi_hash` (HMAC-SHA256 del body crudo) validado, deduplicación por `IdTransaccion`, confirmación contra la API de Wompi, replay seguro y procesamiento reintentable vía outbox.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-080 — Activar y renovar suscripciones

- **Épica:** EP-10 · **Sprint sugerido:** 10 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-079
- **Criterio de aceptación:** Entitlements derivados del estado confirmado por servidor.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-081 — Gestionar cancelaciones y pagos fallidos

- **Épica:** EP-10 · **Sprint sugerido:** 10 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-080
- **Criterio de aceptación:** Estados y período de gracia conforme a política; los cobros fallidos se detectan por conciliación periódica, porque el webhook de Wompi solo notifica pagos exitosos.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-082 — Implementar downgrade sin borrar datos

- **Épica:** EP-10 · **Sprint sugerido:** 10 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-081, AMU-077
- **Criterio de aceptación:** No se eliminan operaciones ni recursos excedentes históricos.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-083 — Crear pantalla de gestión de suscripción

- **Épica:** EP-10 · **Sprint sugerido:** 10 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-080
- **Criterio de aceptación:** Ver plan, próxima renovación, cancelar y comprobantes según lo que ofrezca Wompi; el plan anual muestra vencimiento y aviso de renovación.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-084 — Resolver titularidad y beneficios del hogar

- **Épica:** EP-10 · **Sprint sugerido:** 10 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-080, AMU-051
- **Criterio de aceptación:** Beneficiario y pagador separados; salida del pagador definida.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.


### AMU-111 — Alta de comercio en Wompi y confirmación de puntos abiertos

- **Épica:** EP-10 · **Sprint sugerido:** 1 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** Ninguna
- **Criterio de aceptación:**
  - Solicitud de cuenta de comercio en Wompi enviada; credenciales de sandbox guardadas fuera del repo.
  - Respuestas documentadas en el doc 10 sobre periodicidad anual, eventos de cobro fallido y cancelación, reembolsos, unicidad de referencias y tarjetas de prueba.
  - Para cada punto sin respuesta o no soportado: impacto en EP-10 y alternativa registrados en el doc 10.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

## EP-11 · Consola, soporte y exportación
**Sprint sugerido:** 11 · Administración Arqora con privacidad por defecto

### AMU-085 — Autenticación administrativa con MFA

- **Épica:** EP-11 · **Sprint sugerido:** 11 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-010, AMU-015
- **Criterio de aceptación:** Acceso console solo usuarios admin con segundo factor.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-086 — Definir roles administrativos

- **Épica:** EP-11 · **Sprint sugerido:** 11 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-085
- **Criterio de aceptación:** Owner/Admin/Support/Billing/Viewer con permisos reales.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-087 — Buscar usuarios y consultar estados

- **Épica:** EP-11 · **Sprint sugerido:** 11 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-086
- **Criterio de aceptación:** Solo metadatos operativos autorizados; acciones auditadas.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-088 — Consultar hogares sin exponer finanzas privadas

- **Épica:** EP-11 · **Sprint sugerido:** 11 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-086, AMU-051
- **Criterio de aceptación:** Lista y metadatos, nunca balances/transacciones.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-089 — Consultar estado de suscripciones

- **Épica:** EP-11 · **Sprint sugerido:** 11 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-086, AMU-080
- **Criterio de aceptación:** Billing y Support ven solo campos permitidos.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-090 — Registrar auditoría administrativa

- **Épica:** EP-11 · **Sprint sugerido:** 11 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-086
- **Criterio de aceptación:** Evento por cambio sensible con actor/fecha/acción.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-091 — Integrar herramienta de soporte

- **Épica:** EP-11 · **Sprint sugerido:** 11 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-087
- **Criterio de aceptación:** Tickets, seguimiento, enlace a identificadores internos seguros.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-092 — Exportar información financiera personal

- **Épica:** EP-11 · **Sprint sugerido:** 11 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-026, AMU-015
- **Criterio de aceptación:** Solo titular puede descargar datos propios con alcance correcto.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-093 — Crear dashboard operativo básico

- **Épica:** EP-11 · **Sprint sugerido:** 11 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-087, AMU-089
- **Criterio de aceptación:** Errores, suscriptores, hogares activos sin PII financiera.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-094 — Proceso de solicitudes de privacidad y eliminación

- **Épica:** EP-11 · **Sprint sugerido:** 6 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-017, AMU-115
- **Criterio de aceptación:** Proceso manual documentado antes de la beta individual: validación del titular, plazos, retención legal y registro auditado de cada solicitud. La exportación automática es AMU-092 y la automatización del borrado se evalúa en EP-11.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.


### AMU-115 — Decidir política de retención y borrado

- **Épica:** EP-11 · **Sprint sugerido:** 5 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-017
- **Criterio de aceptación:** ADR aprobado: qué se borra, anonimiza o conserva al cerrar una cuenta o salir de un hogar, plazos legales aplicables en El Salvador y efecto sobre el historial compartido.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

## EP-12 · Calidad, seguridad y lanzamiento
**Sprint sugerido:** 12 · Candidato a lanzamiento estable

### AMU-095 — Revisar amenazas y controles de seguridad

- **Épica:** EP-12 · **Sprint sugerido:** 12 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-016, AMU-058
- **Criterio de aceptación:** Checklist de amenazas, mitigación de hallazgos críticos.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-096 — Ejecutar pruebas de aislamiento entre espacios

- **Épica:** EP-12 · **Sprint sugerido:** 12 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-058
- **Criterio de aceptación:** Matriz de roles/casos negativos verde.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-097 — Ejecutar pruebas de carga y concurrencia

- **Épica:** EP-12 · **Sprint sugerido:** 12 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-025, AMU-067
- **Criterio de aceptación:** Escenarios reproducibles con resultados y límites documentados.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-098 — Validar respaldos y recuperación

- **Épica:** EP-12 · **Sprint sugerido:** 6 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-008, AMU-004
- **Criterio de aceptación:** Restauración externa comprobada con datos sintéticos.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-099 — Revisar accesibilidad WCAG 2.2 AA

- **Épica:** EP-12 · **Sprint sugerido:** 12 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-050
- **Criterio de aceptación:** Auditoría y remediación de bloqueos principales.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-100 — Completar traducciones español e inglés

- **Épica:** EP-12 · **Sprint sugerido:** 12 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-050
- **Criterio de aceptación:** Revisión final de cobertura ES/EN en UI, errores y correos; las traducciones se entregan en cada historia desde EP-01.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-101 — Preparar textos legales y políticas

- **Épica:** EP-12 · **Sprint sugerido:** 6 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-094
- **Criterio de aceptación:** Términos/privacidad y revisiones jurídicas pendientes cerradas.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-102 — Probar facturación, cancelaciones y correos

- **Épica:** EP-12 · **Sprint sugerido:** 12 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-079, AMU-081
- **Criterio de aceptación:** E2E de checkout, webhook, fail, downgrade, recibos.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-103 — Verificar monitoreo, alertas y respuesta a incidentes

- **Épica:** EP-12 · **Sprint sugerido:** 6 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-009, AMU-098
- **Criterio de aceptación:** Alertas probadas, runbooks y responsables definidos.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.

### AMU-104 — Ejecutar beta cerrada integral y corregir bloqueos

- **Épica:** EP-12 · **Sprint sugerido:** 12 · **Prioridad:** P0 · **Estado inicial:** Backlog
- **Dependencias sugeridas:** AMU-095, AMU-096, AMU-097, AMU-098, AMU-099, AMU-100, AMU-101, AMU-102, AMU-103
- **Criterio de aceptación:** Regresión completa, feedback piloto y cero bloqueos críticos.
- **Verificación / DoD:** pruebas pertinentes ejecutadas, protección de permisos si aplica, documentación actualizada y evidencia en issue/PR.
