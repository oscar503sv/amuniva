# Auditoría del esquema del núcleo (DB-10)

**Fecha:** 2026-12-08 · **Rama:** `chore/db-10-core-schema-audit` (main con DB-03..DB-06, migraciones `00001`..`00004`)
**Alcance:** identidad, espacios, libro mayor, cuentas, movimientos visibles, categorías, idempotencia y outbox — todo lo creado por DB-03..DB-06.

> **Limitaciones explícitas.** Esta auditoría usa **datos sintéticos** sobre el servicio desechable `postgres_test` de Docker Compose. **No es QA de producción**: no hay cargas reales, no se mide RPO/RTO, no se prueban respaldos ni concurrencia multi-instancia. Los tiempos de EXPLAIN son de una máquina de desarrollo con caché caliente y no son contratos de rendimiento. La suite DBT/FIN cubierta aquí es la **capa de base de datos**; FIN-011, FIN-012, FIN-016 y la autorización HTTP (ADR-028) pertenecen a historias de servicio aún no implementadas.

## Entorno

| Elemento | Valor |
|---|---|
| PostgreSQL servidor | 19.0 (Debian 19.0-2.pgdg13+1), x86_64 |
| Imagen | `postgres:19.0@sha256:4ea94de574c17f0372722806c949757050fbb1cd7648410fe45d6bba275cc00e` |
| Base auditada | `amuniva` en `postgres_test` (puerto loopback 5433, volumen `pgdata_test`) |
| Roles conectados | `app_migrator` (asume `amuniva_owner`), `app_runtime`, `app_readonly`, `app_worker` |
| Cliente psql host | 18.7 |
| Datos | sintéticos, generados por `infrastructure/scripts/db-synthetic.sh` (ver §Herramientas) |

## 1. Revisión de normalización (tablas del núcleo)

**Conclusiones:** no se encontraron denormalizaciones accidentales. Las redundancias presentes son las declaradas en doc 03 §Normalización («Redundancia controlada») y ADR-024, todas inmutables vía AM001:

- **Columnas discriminadoras para FKs compuestas** — `spaces(id, kind)`, `spaces(id, kind, currency_code)`, `spaces(id, personal_owner_user_id)`, `ledger_accounts(id, space_id, currency_code[, class])`, `financial_accounts(id, kind)`, `financial_accounts(id, space_id, currency_code)`, `transaction_categories(id, space_id, kind)`, `journal_entries(id, space_id, currency_code, kind, effective_date)`, `space_memberships(id, space_id, user_id)`. Copias: `households.space_kind`, `space_memberships.space_kind`, `ledger_accounts.space_kind`/`counterparty_space_kind`, `financial_accounts.ledger_class`, `credit_card_details.account_kind`, `transaction_categories.space_kind`, `journal_entries.space_kind`, `journal_postings.space_id`/`currency_code`, `financial_transactions` columnas de espacio. Verificación: `TestImmutableColumnTriggersCoverAllColumns` comprueba contra el catálogo que AM001 protege **todas** las columnas de `journal_entries`, `journal_postings`, `financial_transactions` y las de identidad de `transaction_categories`, `idempotency_records` y `outbox_events`.
- **Saldos materializados** — `ledger_account_balances.debit_total_minor`/`credit_total_minor` (ADR-024), inicializados por trigger `ledger_accounts_initialize_balance`, actualizados con bloqueo ordenado en `write_journal_entry`, verificables con `ListLedgerBalanceMismatches` (FIN-015).
- **Importe visible duplicado** — `financial_transactions.amount_minor` repite el importe de la partida primaria de su asiento. Es intencional (doc 04 «Hechos vs vistas»: el movimiento es presentación, el asiento es el hecho). La coherencia la garantiza la fachada `record_financial_transaction`; el runtime no tiene INSERT directo y AM001/AM002 protegen la fila. No existe un CHECK declarativo que ate ambos importes (aceptable: solo el dueño podría divergirlos, y `ListLedgerBalanceMismatches` no detectaría esa divergencia — ver H-07).
- **1FN/2FN/3FN:** sin columnas-lista; `credit_card_details`, `households` y `ledger_account_balances` son extensiones 1:1 correctas (PK = FK al padre); identidad separada de credenciales (`users` vs `user_credentials`), membresías separadas de espacios, categorías separadas del ledger (ADR-023), invitaciones separadas de membresías (sin estado INVITED duplicado, defecto 19 del SQL histórico resuelto).
- **Nulabilidad:** coherente con las reglas — `reversal_of_id`/`other_account_id`/`category_id`/`responded_at`/`consumed_at`/`used_at`/`revoked_at`/`claim_token` nulos gobernados por CHECKs de estado (`journal_entries_reversal_of_id_check`, `household_invitations_responded_at_check`, `outbox_events` CHECKs de arriendo/muerte); FKs NOT NULL donde la relación es estructural. `auth_events.user_id` es NULL legítimo (eventos anónimos de login fallido).
- **Nombres:** tablas plurales `snake_case` en todo el esquema; columnas consistentes (`*_minor`, `*_at`, `*_id`). Desviación de convención solo en los nombres automáticos de constraints de 00004 (H-03).
- **Convención de constraints:** `00001`..`00003` usan nombres explícitos `<tabla>_<columnas>_<tipo>`; `00004` delega en los nombres por defecto de PostgreSQL (H-03).

## 2. Migraciones desde cero (DBT-001)

`task db:reset-test --yes` recrea `pgdata_test` y espera healthcheck; `task db:test-migrations` ejecuta `up → down a 0 → up` y compara dos `pg_dump --schema-only`:

```text
2026/12/08 13:34:53 OK   00001_core_identity_spaces.sql (51.27ms)
... (aplicación 00002, 00003, 00004)
2026/12/08 13:34:53 goose: successfully migrated database to version: 4
2026/12/08 13:34:53 OK   00004_financial_transactions.sql (15.42ms)   -- Down
... (down a 0)
2026/12/08 13:34:54 OK   00001_core_identity_spaces.sql (67.27ms)     -- Up de nuevo
2026/12/08 13:34:54 goose: successfully migrated database to version: 4
DBT-001: esquema idéntico después de up → down a 0 → up.
```

**Verde.** El `Down` de cada migración elimina exactamente sus objetos: `00002` borra solo las monedas que añadió (GTQ, MXN, HNL), `00003` conserva asientos/partidas/saldos y retira funciones y triggers, `00004` restaura los EXECUTE de DB-05 a `app_runtime`.

## 3. Roles y privilegios (DBT-002)

Matriz real extraída del catálogo (comando completo en §Comandos; resumen):

| Rol | Tablas | Columnas | Funciones | Secuencias |
|---|---|---|---|---|
| `amuniva_owner` | Dueño de las 23 tablas de dominio + `goose_db_version` (todos los privilegios, no heredados por nadie) | — | Dueño de las 18 funciones | Dueño |
| `app_migrator` | Ninguna directa (opera como `amuniva_owner` vía `SET ROLE` al conectar) | — | Ninguna directa | Ninguna |
| `app_runtime` | SELECT en 22 de 23 tablas (sin SELECT en `outbox_events`); INSERT en 15 (ninguna contable; en `outbox_events`/`transaction_categories`/`idempotency_records` solo por columnas); UPDATE solo por columnas concedidas; DELETE solo `user_sessions`/`user_tokens`/`mfa_recovery_codes` | 55 grants por columna (44 UPDATE + 11 INSERT, ver `TestSchemaGrants`) | `record_financial_transaction`, `reverse_financial_transaction` | Ninguna |
| `app_readonly` | SELECT solo en `currencies`, `spaces`, `households`, `space_memberships`, `space_membership_events` | — | Ninguna | Ninguna |
| `app_worker` | Ninguna tabla | — | `claim_outbox_events`, `ack_outbox_event`, `retry_outbox_event`, `purge_idempotency_records`, `purge_processed_outbox_events` | Ninguna |
| `PUBLIC` | Sin tablas, sin schema `amuniva`, sin `CONNECT` en `amuniva`/`postgres`, sin EXECUTE en ninguna función | — | — | — |

Funciones `SECURITY DEFINER` (todas con `proowner = amuniva_owner` y `search_path = pg_catalog, pg_temp`): `initialize_ledger_account_balance`, `post_journal_entry`, `reverse_journal_entry`, `record_financial_transaction`, `reverse_financial_transaction`, `claim_outbox_events`, `ack_outbox_event`, `retry_outbox_event`, `purge_idempotency_records`, `purge_processed_outbox_events`. Las 8 restantes son `SECURITY INVOKER` (triggers y ruta interna `write_journal_entry`). Ninguna función es ejecutable por `PUBLIC`; `post_journal_entry`/`reverse_journal_entry`/`write_journal_entry` quedaron en 00004 solo para el dueño (ADR-024 aclarado 2026-12-08).

Base/schema: `REVOKE ALL ON DATABASE amuniva FROM PUBLIC` efectivo (ACL: solo `CONNECT=c` para los 4 roles de app); `REVOKE ALL ON SCHEMA public FROM PUBLIC`; `amuniva` con `USAGE` solo para runtime/readonly/worker; `ALTER DEFAULT PRIVILEGES FOR ROLE amuniva_owner REVOKE EXECUTE ON FUNCTIONS FROM PUBLIC` presente y es la única entrada de `pg_default_acl`.

Límites por rol verificados: `app_runtime`/`app_worker` `statement_timeout=5s`, `lock_timeout=2s`, `idle_in_transaction_session_timeout=15s`, `search_path=amuniva`; `app_readonly` `statement_timeout=30s`; `app_migrator` `lock_timeout=5s` + `SET ROLE amuniva_owner`.

**Coincide con docs/03 («Roles y privilegios») y con las expectativas de `TestSchemaGrants`/`TestSchemaRoutineAndSequenceGrants`. Verde.**

## 4. Inventario de constraints y triggers

**35 FK** (todas `ON DELETE RESTRICT` salvo cascadas efímeras de auth del propio usuario: `user_sessions`, `user_tokens`), **23 tablas de dominio** (+ `goose_db_version`), **32 triggers**, **1 constraint trigger diferido**.

- **AM001 (inmutabilidad de columnas, `prevent_immutable_columns`)**: 16 tablas — `users`, `user_sessions`, `user_tokens`, `spaces`, `households`, `space_memberships`, `household_invitations`, `ledger_accounts`, `financial_accounts`, `credit_card_details`, `journal_entries`, `journal_postings`, `transaction_categories`, `financial_transactions`, `idempotency_records`, `outbox_events`. Cobertura total de columnas verificada por catálogo para las 6 tablas financieras de alto volumen (test dedicado).
- **AM002 (append-only / anti mutación, `prevent_event_mutation`)**: `auth_events`, `space_membership_events` (UPDATE+DELETE), `journal_entries`, `journal_postings`, `financial_transactions` (UPDATE+DELETE+TRUNCATE).
- **AM003 (marcas definitivas)**: `user_sessions.revoked_at`, `user_tokens.consumed_at`, `mfa_recovery_codes.used_at` (WHEN old IS NOT NULL AND distinct), `idempotency_records` (completar la referencia una sola vez, `prevent_idempotency_result_mutation`).
- **Diferido**: `journal_entries_assert_balance` (CONSTRAINT TRIGGER `DEFERRABLE INITIALLY DEFERRED`, ≥ 2 partidas y débitos=créditos al commit). El orden de dos BEFORE UPDATE en `journal_entries`/`journal_postings` está gobernado por el nombre del trigger (AM001 antes de AM002, comentario en 00003:254).
- **Estructurales**: `journal_entries_mark_open` (marca transaccional `amuniva.open_journal_entry`), `journal_postings_prevent_late_insert` (FIN-019), `ledger_accounts_initialize_balance` (saldo cero).
- **CHECK/FK/UNIQUE por tabla**: 71 CHECKs (63 con nombre explícito + 8 automáticos de 00004, H-03), 35 FK, 50 PK/UNIQUE (incl. únicos parciales: invitación PENDING por (hogar, email), una membresía por espacio personal, un factor TOTP activo por usuario, cuenta de sistema por (espacio, clave, contraparte) `NULLS NOT DISTINCT`, una reversión por asiento `journal_entries_reversal_of_id_key`, una reversión visible por movimiento `financial_transactions_reversal_key`); 87 índices en total.
- **Nada documentado falta**; lo único presente-sin-documentar-previo son los `claim_token`/`claimed_until`/`dead_at` del outbox, ya especificados en doc 04 §Outbox.

## 5. DBT-007 — índices de soporte de FKs

Nueva prueba automatizada `TestForeignKeySupportingIndexes` (agregada por esta auditoría): consulta el catálogo, exige para cada FK un índice cuyas columnas líderes coincidan con un prefijo ordenado de las columnas FK y acepta índices parciales solo cuando su predicado es una conjunción de `<columna FK anulable> IS NOT NULL` (las filas excluidas no disparan la FK). La lista de excepciones `fkIndexExceptions` está hoy **vacía** y una entrada huérfana rompe el test (documentación viva).

**Resultado: 35/35 FK con índice de soporte.** Cuatro se apoyan en índices parciales legítimos: `financial_transactions(category_id)`, `financial_transactions(other_account_id)`, `financial_transactions(reversal_of_transaction_id)` y `journal_entries(reversal_of_id)` — todos sobre columnas anulables con predicado `IS NOT NULL`, justo el conjunto de filas donde la FK aplica.

## 6. Suite completa

| Comando | Resultado |
|---|---|
| `task check` (build + vet + golangci-lint + `go test -race`) | Verde; `0 issues.` de lint; sin pruebas unitarias fallidas |
| `task sqlc:diff` | Verde; sin diferencias entre migraciones/consultas y `dbgen` |
| `task db:reset-test --yes` + `task db:test-migrations` | Verde (DBT-001, §2) |
| `task test:db` (×2 corridas, `-race`, PG19 real) | Verde en ambas (ver §Cobertura) |

## 7. Datos sintéticos y EXPLAIN

### Herramientas nuevas (solo `postgres_test`)

- `infrastructure/scripts/db-synthetic.sql` + `db-synthetic.sh` (`task db:synthetic`): genera 1.000 usuarios/espacios personales con 10 movimientos cada uno y dos espacios pesados (50.000 y 100.000 movimientos), más idempotencia y outbox sintéticos. **Cada movimiento pasa por `amuniva.record_financial_transaction`**: la generación no desactiva ni un trigger — la marca de asiento abierto, el trigger diferido de balance y los saldos materializados se ejercitan como en producción. El resto son INSERT masivos del dueño que respetan los CHECK (hashes reales de 32 bytes; payloads con claves `*_id` y valores UUID). Guardas: exige la URL del puerto publicado por `postgres_test` en loopback, se niega con una base no vacía y con cualquier URL que no sea la de pruebas (verificadas: rechaza la URL de desarrollo y puertos ajenos).
- `infrastructure/scripts/db-explain.sql` + `db-explain.sh` (`task db:explain`): `EXPLAIN (ANALYZE, BUFFERS)` de las consultas principales; los INSERT/UPDATE de medición (reserva de idempotencia, reclamo de outbox) van envueltos en `BEGIN … ROLLBACK` para no dejar filas.

Volúmenes generados (resumen impreso por el propio script): 1.000 usuarios, 1.000 espacios, 6.000 cuentas contables, 3.000 cuentas financieras, **160.000 asientos, 320.000 partidas, 160.000 movimientos** (dos espacios pesados: 50.010 y 100.010), 10.000 registros de idempotencia y 55.000 eventos de outbox (50.000 procesados, 4.000 pendientes, 1.000 arrendados). Generación completa en ~3,5 min; ~1,3 ms por llamada a la fachada.

### EXPLAIN (ANALYZE, BUFFERS) — espacio con 100.010 movimientos

| # | Consulta (archivo sqlc) | Plan | Tiempo | Observaciones |
|---|---|---|---|---|
| 1 | Historial paginado por cursor `(effective_date, id) < (fecha, id)` `ORDER BY effective_date DESC, id DESC LIMIT 50` *(patrón del doc 03; consulta aún no está en `db/queries`, H-02)* | Index Scan `financial_transactions_history_idx`, condición de fila `(space_id = … AND ROW(effective_date, id) < ROW(…))`; sin sort | **0,114 ms**, 53 buffers hit | El índice `(space_id, effective_date DESC, id DESC)` resuelve el cursor de forma exacta: 50 filas sin ordenar. Sin seq scan |
| 2 | `GetLedgerAccountBalance` (ledger.sql) | Index Scan `ledger_account_balances_pkey` | **0,020 ms**, 3 buffers | PK por `ledger_account_id`, filtro por `space_id` |
| 3 | `ListLedgerAccountsBySpace` (ledger.sql) | Index Scan `ledger_accounts_space_id_idx` + quicksort de 6 filas (25 kB) | **0,018 ms** | El sort por `id` es trivial (≈6 cuentas/espacio); un índice `(space_id, id)` lo eliminaría si algún día importara |
| 4 | `ListFinancialAccountsBySpace` (ledger.sql) | Index Scan `financial_accounts_space_id_idx` + quicksort de 3 filas | **0,028 ms** | Igual patrón que #3 |
| 5 | `GetFinancialTransactionByPublicID` (transactions.sql) | Index Scan `financial_transactions_public_id_key` (único), filtro `space_id` | **0,023 ms**, 4 buffers | La unicidad de `public_id` garantiza un solo candidato |
| 6 | `ReserveIdempotencyRecord` (idempotency.sql) | Insert con `Conflict Arbiter: idempotency_records_actor_user_id_operation_idempotency_key_key` + verificación FK | **0,345 ms**, 67 buffers | Sonda ejecutada y revertida (`BEGIN … ROLLBACK`) |
| 7 | `ClaimOutboxEvents(100)` (outbox.sql) | Function Scan `claim_outbox_events`; dentro: índice parcial `outbox_events_pending_idx` + `FOR UPDATE SKIP LOCKED` | **7,0 ms**, 1.834 buffers | Con 55.000 filas y 5.000 elegibles el reclamo usa el índice parcial y no barre la tabla. Lotes de worker a esta frecuencia son baratos. Medida en `BEGIN … ROLLBACK` |
| 8 | `ListLedgerBalanceMismatches` (ledger.sql) | Nested Loop: 6 cuentas del espacio → Bitmap Index Scan `journal_postings_ledger_account_id_idx` (200.021 partidas) → **external merge sort en disco (6,6 MB, temp 833/834)** → GroupAggregate | **100,2 ms**, 13.155 buffers | Verificación completa **por diseño** (FIN-015): escanea todas las partidas del espacio. Resultado: 0 discrepancias con 160.000 movimientos sintéticos |

**Observaciones de rendimiento:**

1. **Todas las consultas de producción usan índices**: ningún seq scan ni sort costoso en las rutas calientes (historial, saldo, listados, lectura por `public_id`, reserva de idempotencia, reclamo de outbox).
2. **La paginación por cursor está resuelta por diseño**: el índice `(scope, effective_date DESC, id DESC)` del doc 03 cumple exactamente su función (0,11 ms con 100k movimientos en el espacio); falta solo escribir la consulta sqlc (H-02).
3. **`ListLedgerBalanceMismatches` es el único punto que pesa a escala** (100 ms y 6,6 MB de spill temporal a 100k movimientos por espacio, con `work_mem=8MB`). Es deliberado (comprobación completa FIN-015) y hoy lo llama el test de consistencia por espacio. Recomendación para la historia de rendimiento (AMU-097): ejecutarla desde el worker fuera de hora pico, por espacio; si crece, pre-agregar partidas por `ledger_account_id` (subconsulta `GROUP BY` antes del join, que permite HashAggregate sin spill) en lugar del LEFT JOIN + GROUP BY actual, o subir `work_mem` solo en la sesión del worker. **No es un defecto ni bloquea la beta.**
4. La estimación de filas del planificador en #1 (`rows=8`) es imprecisa pero irrelevante para un `LIMIT` sobre index scan.

### Historial filtrado y riesgo de plan genérico (AMU-029)

`ListFinancialTransactionsBySpace` ya está en `backend/db/queries/transactions.sql` (resuelve H-02) con paginación keyset por `(effective_date, id)` y filtros opcionales mediante `sqlc.narg` e `IS NULL OR`. `infrastructure/scripts/db-explain.sql` §1 ejecuta con `PREPARE/EXECUTE` la consulta real sin filtros y con `type`, `categoryId`, `accountId` y rango `from`/`to`. La migración `00017` añade `financial_transactions_history_kind_idx` y `financial_transactions_history_category_idx` para los filtros selectivos o vacíos; `accountId` y el rango de fechas se apoyan en `financial_transactions_history_idx` y los índices de cuenta existentes.

**Riesgo de plan genérico con pgx:** el pool usa el modo por defecto de pgx (`QueryExecModeCacheStatement`), sin cambios. Tras varias ejecuciones de un statement preparado, PostgreSQL puede elegir un plan genérico. Con parámetros opcionales `($n IS NULL OR ...)`, un plan genérico no conoce qué filtro está ausente y puede ignorar `financial_transactions_history_kind_idx` o `financial_transactions_history_category_idx`, cayendo al índice de historial o a un filtro menos selectivo. Los EXPLAIN con `EXECUTE` (plan personalizado en las primeras ejecuciones) muestran los índices esperados; el riesgo aplica a conexiones reutilizadas con muchas ejecuciones del mismo statement.

**Mitigación prevista si `pg_stat_statements` muestra degradación:** no se cambia el modo de pgx ahora; si las métricas de planes genéricos o tiempos del historial filtrado empeoran, usar `QueryExecModeExec` (plan personalizado por ejecución) para esta consulta o separar variantes SQL por combinación de filtros. Los EXPLAIN del historial filtrado en `db-explain.sql` son la referencia para vigilar el plan.

## 8. Hallazgos

| ID | Severidad | Hallazgo | Evidencia | Recomendación |
|---|---|---|---|---|
| H-01 | Media | `GetFinancialTransactionByPublicID` usa `SELECT *`, contra la convención «columnas explícitas, no `SELECT *`»; proyecta el `id` BIGINT interno y cambia silenciosamente al añadir columnas | `backend/db/queries/transactions.sql:15-16` frente a doc 03 §«Acceso desde Go» | Reescribir con columnas explícitas en la historia de servicios que toque el archivo (sin cambio de esquema) |
| H-02 | Media | No existe aún la consulta de historial paginado por cursor `(effective_date, id)` en `db/queries`, pese a que el doc 03 la exige y los índices ya existen | `financial_transactions_history_idx` (00004:59), `journal_entries_space_id_effective_date_idx` (00002:132); ausencia en `db/queries/*.sql` | Añadirla (`ListFinancialTransactionsBySpace`) en la historia de movimientos; el EXPLAIN §7 muestra que el índice resuelve el patrón de cursor |
| H-03 | Baja | `00004` delega los nombres de constraints en PostgreSQL: CHECKs multi-columna quedan `financial_transactions_check`, `_check1..3`, `outbox_events_check..2`, `idempotency_records_check`, y las FK inline se truncan a 63 caracteres (`financial_transactions_journal_entry_id_space_id_currency__fkey`) | catálogo del §4; doc 03 §«Convenciones» exige nombre explícito `<tabla>_<columnas>_<tipo>` | En una migración futura, `ALTER TABLE … RENAME CONSTRAINT` para los CHECKs multi-columna. No editar `00004` (ya aplicada). Hoy el impacto es bajo: el código mapea SQLSTATE + ERRCODEs AM1xx, no nombres |
| H-04 | Baja | `space_memberships.joined_at` no está en la lista AM001 de la tabla; un bug a nivel dueño puede reescribir la fecha de alta (el runtime no tiene grant de UPDATE sobre ella) | 00001:294-295 protege solo `id, space_id, space_kind, user_id`; grant 00001:328 | Añadirla a AM001 en una migración futura (columna de auditoría) |
| H-05 | Baja | `user_credentials`, `mfa_totp_factors` y `mfa_recovery_codes` carecen de AM001: a nivel dueño se pueden reescribir `secret_ciphertext`, `key_id`, `code_hash`, `created_at` o el `user_id` de credenciales | dump de triggers §4: ninguna entrada AM001 para esas tablas | Migración futura con AM001 para sus columnas clave. El riesgo de aplicación es bajo: los grants por columna del runtime no las tocan (00001:319-324) |
| H-06 | Baja | Sin índices de retención para purgas del worker: `auth_events.occurred_at`, `user_sessions`/`user_tokens` por expiración harían seq scan al purgar | doc 05 («el worker purga por lotes las sesiones y tokens vencidos»); índices existentes: `user_sessions_user_id_idx`, `auth_events_user_id_idx` | Añadir índices de expiración junto con la historia de purgas del worker; no urgente a escala MVP |
| H-07 | Info | No hay vínculo declarativo entre `financial_transactions.amount_minor` y el importe de las partidas de su asiento (coherencia garantizada solo por la fachada); `ListLedgerBalanceMismatches` no detectaría una divergencia a nivel dueño | 00004:36 vs doc 04 §«Hechos vs vistas» | Aceptable por diseño (el runtime no puede escribir la tabla). Registrar como limitación conocida de la verificación FIN-015 |
| H-08 | Info | `currencies` «filas usadas no se modifican» es política, no constraint: el dueño puede hacer UPDATE de `minor_units` | doc 03 catálogo; grants §3 (solo SELECT para roles de app) | Añadir trigger AM001 en una migración futura si se quiere defensa en profundidad |
| H-09 | Info | `credit_card_details` no tiene `created_at`/`updated_at` (auditoría de cambios de límite/corte imposible) | 00002:91-103 | Valorar marcas de tiempo en una migración futura |
| H-10 | Info | El CHECK del payload del outbox exige que **todas** las claves terminen en `_id` con valor UUID: cualquier evento futuro con un campo no-ID obliga a cambiar la constraint | 00004:92-99 frente a doc 04 §Outbox («payload solo con IDs») | Intencional y válido para el MVP; documentado aquí para que las historias de integración lo sepan (es un contrato a nivel DB) |
| H-11 | Info | `GetActiveSessionByTokenHash` no comprueba `users.status = 'ACTIVE'` ni existe la revocación masiva al suspender/cerrar cuenta | doc 05 §«Requisitos de la historia de autenticación» ya la declara pendiente de la historia de auth | Obligación abierta de la historia de servicios de auth, no un defecto del esquema |

**Sin hallazgos críticos ni altos.** Las garantías estructurales del núcleo (aislamiento por FKs compuestas, inmutabilidad, ruta única de contabilización, privilegios mínimos) se sostienen en catálogo, en grants y en las pruebas.

## 9. Cobertura DBT/FIN (capa de base de datos)

| Código | Caso | Estado | Evidencia |
|---|---|---|---|
| DBT-001 | up → down a 0 → up idéntico | 🟢 | `task db:test-migrations` (§2), diff de `pg_dump --schema-only` vacío |
| DBT-002 | Matriz de privilegios real vs esperada | 🟢 | `TestSchemaGrants`, `TestSchemaRoutineAndSequenceGrants` (privileges_integration_test.go) + dump §3 |
| DBT-003 | Runtime sin DML directo en contables | 🟢 | `TestRuntimeCannotWriteJournalOrBalances` (privileges_integration_test.go:180) |
| DBT-004 | Ledger en espacio de hogar rechazado | 🟢 | `TestLedgerAccountDiscriminatorsAndBalance` (ledger_integration_test.go:107) |
| DBT-005 | Tarjeta→ASSET y `households` sobre PERSONAL rechazados | 🟢 | `TestFinancialAccountAndCardDiscriminators` (ledger:158) + `TestHouseholdAndMembershipDiscriminators` (identity:180) |
| DBT-006 | Contabilización concurrente sin descuadre ni deadlock | 🟢 | `TestConcurrentJournalPosting` (post_journal_integration_test.go:301): 8 conexiones pgx reales, READ COMMITTED |
| DBT-007 | Cada FK con índice de soporte | 🟢 | **Nueva** `TestForeignKeySupportingIndexes` (fk_indexes_integration_test.go), 35/35, excepciones vacías |
| DBT-008 | Consumo único de token en paralelo | 🟢 | `TestConsumeUserTokenOnce` (identity:235) + `TestOnePersonalSpacePerUser` |
| DBT-009 | Importes fuera de tope rechazados | 🟢 | `TestJournalPostingIntegrity` (ledger:249-253) + `TestFinancialTransactionValidation` + límites de tarjeta y fachada (AM102) |
| FIN-001..005 | Partidas canónicas ingreso/gasto/transferencia/TC/pago TC | 🟢 | `TestFinancialTransactionPostingTemplates` (transactions_integration_test.go:78-147) con verificación de partidas y saldos |
| FIN-006 | Partidas desbalanceadas → commit rechazado | 🟢 | `TestPostJournalEntryValidation` «FIN-006» (AM103) + `TestJournalOwnerDefenses` (commit diferido) |
| FIN-007 | Fallo a mitad de asiento → rollback completo | 🟢 | aserciones de conteo 0/0 tras cada rechazo de `TestPostJournalEntryValidation` + `TestJournalBalanceOverflowRollsBack` |
| FIN-008 | Dos POST simultáneos, misma idempotencia → un asiento | 🟢 | `TestIdempotentFinancialTransaction` «FIN-008» (conexiones pgx concurrentes) |
| FIN-009 | Misma clave + payload distinto → conflicto | 🟢 | ídem «FIN-009» (`errIdempotencyConflict`; el 409 lo fija el servicio) |
| FIN-010 | Reversión exacta, historial preservado | 🟢 | `TestReverseFinancialTransaction` + `TestJournalReversalAndScopedReads` |
| FIN-011 | Allocation compartida | ⚪ fuera de alcance | tablas de EP-08 inexistentes por diseño |
| FIN-012 | Reembolso | ⚪ fuera de alcance | ídem EP-08/09 |
| FIN-013 | IDOR no filtra datos privados | 🟢 (DB) | `TestListSpacesDoesNotInferPersonalAccessFromSharedHousehold` + lecturas cruzadas vacías de asientos, saldos, cuentas y movimientos. El HTTP/404-403 es obligación de la capa de servicios (ADR-028), pendiente |
| FIN-014 | Operaciones concurrentes, invariantes sostenidas | 🟢 | `TestConcurrentJournalPosting` (bloqueo ordenado, 8 workers) + `TestPostingPinsAccountStatusUntilCommit` |
| FIN-015 | Rebuild de saldo == ledger | 🟢 | `ListLedgerBalanceMismatches` en `assertJournalConsistency` (todas las pruebas contables) y detección de saldo manipulado en `TestJournalBalanceOverflowRollsBack` |
| FIN-016 | Corrección tras liquidación | ⚪ fuera de alcance | ADR-017 abierto (EP-08/09) |
| FIN-017 | Cross-space posting rechazado | 🟢 | `TestPostJournalEntryValidation` «FIN-017» (AM104) + FKs compuestas de `TestJournalPostingIntegrity` |
| FIN-018 | Cross-currency posting rechazado | 🟢 | «FIN-018» (AM105) + partidas GTQ/USD rechazadas por FK |
| FIN-019 | Insert posterior al posteo rechazado | 🟢 | `TestJournalOwnerDefenses` (AM002 «El asiento ya está cerrado» + savepoints) + runtime sin INSERT (42501) |
| FIN-020 | Miembro LEFT/REMOVED sin acceso | 🟢 (DB) | `TestListSpacesDoesNotInferPersonalAccessFromSharedHousehold` (estado LEFT/REMOVED y reingreso). La revocación de tokens HTTP es de la capa de servicios |

## 10. Problemas abiertos

1. **H-01/H-02** (consultas): `SELECT *` en `GetFinancialTransactionByPublicID` y ausencia del historial paginado — resolver en la primera historia de servicios de movimientos.
2. **H-03..H-06** (esquema): nombres automáticos de 00004, AM001 incompleto en `joined_at`/MFA/credenciales, índices de purga — agrupables en una sola migración futura de endurecimiento; nada es urgente ni bloquea la beta individual.
3. **Obligaciones documentadas pendientes** (no son defectos de DB-10): sesión que compruebe `users.status` + revocación masiva (doc 05, historia de auth); autorización tipada `AuthorizedSpace` (ADR-028, historia de servicios); reevaluación de RLS antes de beta pública (ADR-028 §7); respaldos/PITR y pruebas de carga (AMU-097/098).
4. **ListLedgerBalanceMismatches** es un escaneo completo por diseño (FIN-015): ver costo medido en §7 y recomendación de frecuencia de ejecución desde el worker.

## 11. Comandos ejecutados (resumen)

| Comando | Resultado |
|---|---|
| `task db:reset-test --yes` | contenedor `postgres_test` recreado, healthy |
| `task db:test-migrations` | DBT-001 verde (§2) |
| dump de catálogo (roles/tablas/columnas/funciones/secuencias/default ACL) vía `docker compose exec` con secretos solo dentro del contenedor | §3 |
| dump de constraints/índices/triggers | §4 |
| `task check` | build + vet + lint (`0 issues.`) + `go test -race` verde |
| `task sqlc:diff` | sin diferencias |
| `task test:db` (×2) | suite de integración completa verde en ambas corridas |
| `task db:synthetic` | volúmenes del §7 |
| `task db:explain` | planes del §7 |
| `task db:reset-test --yes` + migración (cierre) | `postgres_test` queda vacía y migrada, sin datos sintéticos |

## 12. Estado final de la base de pruebas

Al cerrar, `postgres_test` queda **recreada y migrada** (`00001`..`00004`), **sin datos sintéticos ni de prueba**, lista para `task test:db`.
