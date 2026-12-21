# Instrucciones para agentes de código — Amuniva

Lee primero `docs/README.md`, `docs/02-arquitectura-y-adrs.md`, `docs/04-libro-mayor-e-invariantes.md` y `docs/09-plan-fase-6-2.md`.

## Contexto innegociable

- Producto B2C para finanzas personales y hogares compartidos; privacidad como propiedad del dominio.
- Backend **Go**: API y worker en un solo módulo (`backend/`), router `net/http` de la librería estándar, PostgreSQL **19** con `pgx` + `sqlc`, migraciones SQL versionadas con `goose`, logs con `log/slog`. Frontend React + TypeScript + Vite con TanStack Router y TanStack Query (SPA, sin SSR) para web y consola. Docker y Compose; monolito modular.
- Autenticación **propia en Go** (Argon2id, sesiones opacas en PostgreSQL, cookies HttpOnly/Secure, TOTP para la consola). Todo cambio en auth requiere revisión de seguridad.
- VPS inicial 4 vCPU, 8 GB RAM. No integrar Supabase, microservicios, Redis, ORMs, servicios bancarios, apps nativas ni IA en MVP salvo aprobación posterior.
- ID híbrido: UUIDv7 en recursos públicos; BIGINT IDENTITY en entidades de alto volumen; `public_id` UUIDv7 adicional donde amerite exposición externa.
- Dinero: `BIGINT` en unidades menores en PostgreSQL, `int64` en Go con detección de desbordamiento; el contrato JSON representa importes como strings; nunca `float64` (Go) ni `number` (TS) para cálculos monetarios.
- Libro mayor equilibrado e inmutable tras contabilización; movimientos visibles distintos de partidas; reversiones auditables; operaciones idempotentes.
- Espacio personal permanente y privado; pertenecer al hogar NO da acceso a la cuenta personal. El hogar no es una réplica de saldos bancarios privados.

## Procedimiento en cada tarea

1. Comprueba el estado real del repo y ejecuta comandos de verificación antes de modificarlo; no asumas que está vacío.
2. Lee la historia de Orbit o markdown y dependencias; evita implementar fuera de alcance.
3. Cuando toques esquema, crea migración goose versionada, documenta la estrategia de reversión segura, regenera `sqlc` y **prueba sobre PostgreSQL 19 real**.
4. Todo acceso de dominio debe validar identidad, espacio, recurso y operación; pruebas negativas de acceso cruzado obligatorias.
5. En operaciones monetarias, crea pruebas de invariantes y concurrencia; escribe primero un caso de fallo reproducible cuando sea posible.
6. No escribas logs con credenciales, tokens, saldos, descripciones financieras ni payloads privados.
7. Mantén `docs/` y ADRs alineados con el código. Registra decisiones nuevas con estado propuesto/aprobado.
8. Antes de cerrar una tarea: `go vet`, `golangci-lint`, `go test -race` de los paquetes pertinentes, `sqlc` sin diferencias, prueba de migración desde base vacía, revisión de seguridad. En el frontend: typecheck, lint y tests.
9. En el comentario de cierre documenta archivos cambiados, comandos ejecutados, resultados y riesgos abiertos. No marques éxito de tests que no corriste.

## Prohibiciones

- No ejecutar `docs/reference/001_initial_schema_REFERENCE_ONLY.sql` sin corregirlo; contiene brechas conocidas.
- No permitir SQL arbitrario ni asientos construidos desde la API pública.
- No editar ni borrar asientos confirmados para «corregir»; reversión y reemplazo.
- No mezclar pagos de tarjetas, transferencias o reembolsos con nuevos gastos de consumo.
- No asumir que UUID evita IDOR; autorización en servidor siempre.
- No habilitar acceso directo público a PostgreSQL.
- No modificar migraciones ya aplicadas en un entorno compartido; crear una nueva. No aplicar cambios de esquema fuera de goose.
- No concatenar SQL con datos de entrada; solo queries parametrizadas (sqlc/pgx).
- No introducir cuentas personales de otros usuarios en exportaciones, métricas o soporte del hogar.

## Prioridad inmediata

Ejecutar `docs/09-plan-fase-6-2.md` de forma incremental. La carga de tareas en Orbit sigue `docs/backlog/README.md`. Las 115 historias completas están en `docs/backlog/BACKLOG_COMPLETO.md`.

## Reglas obligatorias del frontend

- Usa `useWriteMutation` para bloquear envíos duplicados. Las escrituras de `apiClient` van en `lib/commands`. Para operaciones con clave, usa `personalWrite` o `idempotentWrite` con el payload canónico y conserva la clave ante fallos transitorios.
- Clasifica errores en `lib/errors.ts`, muestra `RequestError` y respeta `Retry-After` con `useRetryWait` y `RetryWait`.
- Convierte importes con `lib/money.ts` (`MoneyString`, `MinorUnits` bigint). Usa `useMoneyFormat` para respetar la privacidad visual y accesible.
- Red y storage solo en `lib`. Define claves en `lib/queries`. Importa otras features desde su índice público, sin efectos secundarios.
- Usa `useI18n` y catálogos ES/EN, clases CSS compatibles con CSP, skeletons de `LoadingState` o `QueryState` y `PageHeader back` o `BackLink` con destino explícito.
- Espera peticiones, cambios de estado o contenido observable en pruebas. Evita pausas y ampliaciones de timeout.
- Consulta `eslint.config.mjs`, `tools/eslint-plugin-amuniva` y la sección de CI de `docs/08-calidad-y-pruebas.md`. Ejecuta `pnpm lint`, `pnpm test:lint`, `pnpm typecheck`, `pnpm test` y `pnpm build && pnpm size`.
