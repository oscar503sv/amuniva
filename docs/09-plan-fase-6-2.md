# Fase 6.2 — Ejecución inmediata: PostgreSQL 19 + goose + sqlc + Docker

**Objetivo:** convertir la referencia relacional del **núcleo** (identidad, espacios, libro mayor, movimientos) en migraciones incrementales verificadas, con entorno reproducible y pruebas de integridad. **No** crear UI ni lógica de suscripciones en esta fase.

**Relación con Sprint 1:** Fase 6.2 es la parte de base de datos de EP-01/EP-03. Las historias de UI de Sprint 1 (AMU-002, AMU-007) **no** forman parte de esta fase y empiezan después de cerrar el primer incremento (DB-01..DB-05). Con una sola persona desarrolladora no se trabajan en paralelo.

**Alcance acotado:** el esquema de colaboración, planificación y comercial (antes DB-07 y DB-08) **no** se diseña en esta fase: se hace dentro de su épica, cuando estén cerradas las decisiones que lo condicionan (ADR-016, 017, 021, 022). Diseñarlo antes obligaría a rehacerlo.

## Orden exacto de trabajo recomendado

### DB-01 — Inspección y baseline · subtarea de AMU-004
- Inventariar archivos existentes; no sobrescribir repositorio.
- Crear el módulo `backend/` (`go.mod` con versión fijada), `sqlc.yaml` (esquema leído de `db/migrations`, `sql_package: pgx/v5`, sin `emit_json_tags`), carpetas `db/migrations` y `db/queries`; Taskfile o Makefile con los comandos de DB.
- Registrar ADR técnico del plan de migraciones: goose con numeración secuencial, solo hacia adelante en producción, sin migraciones en el arranque; roles `amuniva_owner`/`app_migrator`/`app_runtime`/`app_readonly` y schema `amuniva` (doc 03, «Roles y privilegios» y «Política de migraciones»).
- **DoD:** árbol y comandos documentados; `go build ./...`, `go vet ./...` y `golangci-lint run` ejecutan en limpio.

### DB-02 — PostgreSQL 19 en Docker Compose · subtarea de AMU-004
- Imagen oficial con versión fijada, volumen de datos, red interna, healthcheck, env de ejemplo.
- Script de inicialización que crea los roles y el schema con contraseñas desde variables de entorno (nunca en Git); `REVOKE` sobre `public` y la base; timeouts y `search_path` por rol.
- Parámetros de PG que no escriben valores de parámetros en logs (doc 07).
- Comandos `db:start`, `db:stop`, `db:logs`, `db:reset-test` (solo entorno test, destructivo advertido).
- **DoD:** contenedor healthy, conexión desde `pgx` como `app_runtime` y desde `goose` como `app_migrator`, ninguna exposición pública de PG.

### DB-03 — Esquema de identidad y espacios · subtarea de AMU-004
- `currencies` (seed solo USD), `users`, `user_credentials`, `user_sessions`, `user_tokens`, `mfa_totp_factors` (+ códigos de recuperación), `auth_events`; `spaces`, `households`, `space_memberships`, `space_membership_events`, `household_invitations` (catálogo del doc 03).
- Como la autenticación es propia (ADR-008), estas tablas son nuestras desde el inicio; no esperan a un proveedor externo.
- UUIDv7 generado con `uuidv7()` nativo (disponible desde PG18); email normalizado; `time_zone` y `preferred_locale`; FKs compuestas con discriminador (`households` solo sobre espacios HOUSEHOLD, sin trigger); membresías sin estado INVITED y con CHECK de coherencia; invitación PENDING única por hogar y email; columnas clave inmutables (grants por columna + trigger).
- Grants explícitos por tabla para `app_runtime` (append-only en tablas de eventos).
- **DoD:** creación en BD vacía + tests uno-por-usuario / tipo HOUSEHOLD / acceso no inferido / consumo único de token en paralelo (DBT-008); queries sqlc generadas y compilando.

### DB-04 — Ledger y cuentas · subtarea de AMU-018
- Aplica ADR-023 (aprobado 2026-12-03 y enmendado 2026-12-08): categorías como dimensión y tres cuentas de sistema por espacio personal.
- `ledger_accounts` (solo espacios PERSONAL por FK con discriminador, cuentas de sistema con `system_key`), `ledger_account_balances`, `financial_accounts`, `credit_card_details`, `journal_entries`, `journal_postings`.
- BIGINT interno, UUIDv7 público solo cuando corresponda; importes bigint con tope 10¹⁴ y referencias estrictas espacio+moneda; tarjeta de crédito siempre apunta a ledger `LIABILITY` (FK por clase, no trigger).
- Provisión de cuentas de sistema (Patrimonio de apertura, Ingresos, Gastos) al crear el espacio personal.
- **DoD:** DBT-004, DBT-005 y DBT-009 verdes; FKs cruzadas rechazadas; migración aplicable desde cero y `up → down → up` en desarrollo.

### DB-05 — Inmutabilidad + balance DB · subtarea de AMU-022
- Funciones `post_journal_entry` y `reverse_journal_entry` como rutas exclusivas de escritura (ADR-024, doc 04): `SECURITY DEFINER`, `search_path` fijo, `EXECUTE` revocado a `PUBLIC`; valida balance, espacio, moneda y cuentas; actualiza `ledger_account_balances` con bloqueo en orden de `ledger_account_id`.
- `app_runtime` solo `SELECT` en tablas contables; constraint trigger diferido de balance (uno por asiento) y triggers de inmutabilidad como defensa.
- Rol de runtime con privilegios mínimos y SQL versionado para triggers y grants.
- **DoD:** FIN-006, 007, 014, 015, 017, 018, 019 y DBT-002, DBT-003, DBT-006 verdes, incluidas dos conexiones `pgx` concurrentes reales contra PG19 en el servicio `postgres_test` de Docker Compose en `READ COMMITTED`. Estas pruebas validan ADR-024; si fallan, se revisa el ADR antes de continuar.

### DB-06 — Operaciones visibles, categorías, idempotencia y outbox · subtarea de AMU-023
- `transaction_categories` (con `public_id`, único por `lower(name)`), `financial_transactions`; compatibilidad entry/transaction.
- Reglas de tarjetas y cuentas vinculadas; `idempotency_records` (en la misma transacción, sin estados intermedios, solo referencia al resultado) y `outbox_events` (`event_id`, `available_at`, reclamo con `SKIP LOCKED`, payload solo con IDs), porque el ledger depende de ellos (doc 04).
- **DoD:** tests de importes, tipo, espacio, categoría, idempotencia concurrente (FIN-008, FIN-009) y transacciones críticas; outbox reclamado por dos workers sin duplicar.

### DB-10 — Auditoría del esquema del núcleo · subtarea de AMU-025
- Verificar normalización, migraciones desde cero, roles, permisos, constraints/triggers y huella de cambios de DB-03..DB-06.
- Ejecutar la suite DBT-001..009 completa; revisar `EXPLAIN` de las consultas principales (historial paginado, saldo, listado de cuentas) con datos sintéticos.
- No prometer QA de producción sin resultados y revisión.
- **DoD:** reporte con comandos, salida, problemas abiertos y checklist en `08-calidad-y-pruebas.md`.
- **Cierre 2026-12-08:** informe en `12-auditoria-esquema-nucleo.md` (checklist en doc 08). DBT-007 quedó automatizado; herramientas de datos sintéticos y EXPLAIN en `infrastructure/scripts/db-synthetic.*` y `db-explain.*` (tareas `task db:synthetic` / `task db:explain`, solo `postgres_test`).

## Trabajo movido fuera de Fase 6.2

| Antes | Ahora |
|---|---|
| DB-07 colaboración (`shared_expenses`, allocations, payments, settlements) | Se diseña dentro de EP-08/EP-09, tras cerrar ADR-017 (ADR-021 ya aprobado) |
| DB-08 planificación y comercial (`budgets`, obligations, goals, plans, subscriptions) | Se diseña dentro de EP-05, EP-06 y EP-10 |
| DB-09 operación y rendimiento (índices, EXPLAIN, datos sintéticos, backups) | Idempotencia y outbox mínimos pasan a DB-06; rendimiento a AMU-097; backups a AMU-098 |

## Priorización

**Primer incremento demostrable:** DB-01..DB-05.  
**Segundo:** DB-06 y DB-10.

## Comandos esperados

- `task db:migrate` y `task db:verify` usan la base de desarrollo.
- `task db:reset-test --yes`, `task db:test-migrations` y `task test:db` verifican migraciones e integración sobre `postgres_test`.
- `task sqlc:generate` regenera el acceso tipado y `task sqlc:diff` verifica que la generación no deje diferencias.
- CI levanta postgres 19 efímero y migra desde cero; test separado del volumen de desarrollo.
- Pruebas concurrentes con conexiones diferentes; no solo mocks.

## Salida que el agente debe devolver en cada corte

1. Qué se creó/modificó.
2. Migraciones y constraints nuevas.
3. Comandos ejecutados, resultados y fallos conocidos.
4. Próxima tarea desbloqueada y bloqueos.
5. Estado actualizado en Orbit o, si no hay conexión, listado de tareas listo para actualizar.
