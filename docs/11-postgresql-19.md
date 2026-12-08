# PostgreSQL 19: evaluación y aprovechamiento

**Estado:** ADR-027, aprobado 2026-12-07 por instrucción del titular. PostgreSQL 19.0 se publicó el **2026-11-19**; el proyecto pasa de 18 a 19 antes de escribir cualquier migración y antes de tener datos reales, por lo que no hay migración de datos ni `pg_upgrade`.

**Fuentes** (leídas el 2026-12-07): [notas de versión 19](https://www.postgresql.org/docs/19/release-19.html) y [anuncio oficial](https://www.postgresql.org/about/news/postgresql-19-released-3449/). Lo marcado «(18)» son capacidades introducidas en PostgreSQL 18 que se conservan; vienen de conocimiento previo y **no** se verificaron en esta revisión: confirmarlas contra la documentación 19 antes de depender de ellas.

## Riesgo principal: versión mayor recién publicada

- La 19.0 tiene semanas de vida. Las versiones menores corrigen errores relevantes en los primeros meses.
- **Mitigación:** fijar tag patch concreto (`postgres:19.x`, no `postgres:19`) y subirlo de forma deliberada; no ir a producción real con una `.0` sin revisar las notas de versiones menores posteriores y sin haber ejecutado DBT-001..009 y las pruebas concurrentes de DB-05 sobre la 19.
- **Compatibilidad de herramientas por verificar en DB-01/DB-02:** `sqlc` (su parser puede no reconocer sintaxis nueva como `ON CONFLICT DO SELECT`), `pgx`, `goose` y `testcontainers-go` frente a la 19. Si `sqlc` no la acepta, esa consulta se escribe de otra forma (ver más abajo).
- Respaldos: usar `pg_dump`/`pg_basebackup` de la misma versión mayor que el servidor.

## Cambios incompatibles que nos tocan

| Cambio en 19 | Efecto en Amuniva | Acción |
|---|---|---|
| JIT desactivado por defecto | Favorable a OLTP (consultas cortas) | Dejar `jit = off` explícito en `postgresql.conf` para que no dependa del defecto |
| `default_toast_compression` pasa de `pglz` a `lz4` (si se compila con LZ4) | Pocas columnas grandes; efecto menor | Ninguna; verificar que la imagen oficial lo trae |
| `max_locks_per_transaction` de 64 a 128 | Sin impacto previsible | Ninguna |
| `standard_conforming_strings` siempre activo | Dumps antiguos con `off` no cargan | Ninguna (no hay dumps previos) |
| Aviso tras autenticación MD5 (`md5_password_warnings`) | Usar solo SCRAM | `password_encryption = scram-sha-256` explícito; no usar MD5 |
| `log_lock_waits` activo por defecto | Útil junto con `lock_timeout` | Conservar; revisar esos logs en las pruebas de concurrencia |
| Se eliminan `io_workers` y RADIUS | No los usamos | Ninguna |
| Nombres de base, rol y tablespace sin CR/LF | Nuestros nombres son fijos | Ninguna |

## Dónde nos da ventaja

### Alta relevancia

1. **`INSERT … ON CONFLICT DO SELECT … RETURNING`** (con bloqueo opcional `FOR UPDATE`/`SHARE`).
   Es el patrón «crear u obtener» de `idempotency_records` (DB-06, FIN-008/009): intentar insertar la clave de idempotencia y, si ya existe, recuperar el resultado en la misma sentencia, sin el truco de `DO UPDATE SET … = excluded…` ni una segunda consulta.
   *Antes de adoptarla:* confirmar que `sqlc` la analiza; si no, queda el patrón `ON CONFLICT DO NOTHING` + `SELECT` en la misma transacción que ya describe el plan.
2. **Rendimiento de verificación de claves foráneas** (el anuncio habla de inserciones masivas «casi 2× más rápidas» en sus pruebas). Nuestro esquema usa FKs compuestas por espacio en casi todas las tablas, así que es la mejora más pertinente para `journal_postings`.
   *Acción:* medir con datos sintéticos en DB-10 (1M y 10M partidas) y no asumir la cifra del anuncio.
3. **`pg_stat_lock`** (estadísticas por tipo de bloqueo) y **`log_lock_waits`**: diagnóstico directo de la contención sobre `ledger_account_balances`, que es el riesgo central de ADR-024.
4. **`EXPLAIN` con opciones `IO` y `WAL`**: ayudan a las revisiones de `EXPLAIN` de DB-10 y a medir el costo de escritura de `post_journal_entry`.

### Relevancia media

5. **`REPACK` / `REPACK (CONCURRENTLY)`** (reemplaza `VACUUM FULL` y `CLUSTER`): permite compactar `ledger_account_balances` (muchas actualizaciones) sin bloquear lecturas ni escrituras. Es operación de mantenimiento, no de migración. Variable asociada: `max_repack_replication_slots`; vista `pg_stat_progress_repack`.
6. **Autovacuum paralelo y priorización por puntuación** (`autovacuum_max_parallel_workers`, `pg_stat_autovacuum_scores`): ayuda a las tablas calientes. Revisar al medir.
7. **`pg_stat_statements`** con conteo de planes genéricos y personalizados: detectar consultas parametrizadas con plan inestable.
8. **`ALTER TABLE … ALTER CONSTRAINT … [NOT] ENFORCED` para `CHECK`.**
   **Prohibido en tablas contables y de aislamiento por espacio.** Una restricción `NOT ENFORCED` deja de garantizar el invariante. Si se usa, solo en una migración puntual de datos, con `VALIDATE` documentado y nunca en producción sin revisión. Para constraints nuevos sobre tablas con datos sigue valiendo `NOT VALID` + `VALIDATE`.
9. **Backups:** `pg_dump` con estadísticas extendidas restaurables; `pg_verifybackup` y `pg_waldump` leen WAL desde archivos tar (útil para verificar respaldos en las pruebas de restauración de EP-01/ops).

### Baja o futura

10. `WAIT FOR LSN` (lecturas coherentes en réplicas): solo si hay réplica de lectura; no en el MVP.
11. `pg_plan_advice` y `pg_stash_advice` (estabilidad de planes): no activar sin un problema medido.
12. Replicación lógica de secuencias y `retain_dead_tuples`: no hay replicación en el MVP.
13. SNI en el servidor: el TLS termina en el proxy.
14. `error_on_null()`, `oid8`, `IGNORE NULLS` en funciones de ventana: sin uso previsto.

### Capacidades de 18 que se conservan y que el proyecto ya asume (verificar en 19)

- `uuidv7()` nativo (18): base de ADR-015; sigue siendo la fuente de UUIDv7 públicos.
- Lecturas asíncronas (18) y skip scan en índices B-tree (18): pueden reducir la necesidad de algunos índices; medir antes de quitar ninguno.
- Columnas generadas virtuales (18), `OLD`/`NEW` en `RETURNING` (18) y restricciones temporales (18): no se usan en el esquema actual; evaluar solo con necesidad concreta.

## No hacer

- No conceder `pg_read_all_data`/`pg_write_all_data` (ahora alcanzan también objetos grandes): `app_readonly` mantiene grants por tabla y **sin** acceso a las de auth (doc 03).
- No usar `GRANTED BY` para atajar la matriz de privilegios: los grants siguen siendo explícitos por migración.
- No habilitar JIT, `pg_plan_advice` ni replicación «por si acaso».

## Cambios de proceso derivados

- `docker-compose` y CI usan `postgres:19.x` con tag patch fijado (DB-02).
- Las pruebas de ADR-024 (dos conexiones `pgx` concurrentes, `READ COMMITTED`) y la suite DBT-001..009 se ejecutan sobre la 19.
- Registrar en el PR de DB-02 la versión exacta de imagen, `SELECT version()` y los parámetros que se fijan explícitamente (`jit`, `password_encryption`, `log_parameter_max_length = 0`, `log_parameter_max_length_on_error = 0`). La documentación de 19 no menciona `log_parameter_max_length` en las notas de versión; verificar que el parámetro sigue existiendo con ese nombre al configurarlo.
- Al subir de `19.0` a una menor, repetir DBT y las pruebas concurrentes.
