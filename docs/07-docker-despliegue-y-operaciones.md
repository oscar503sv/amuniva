# Docker, PostgreSQL 19 y operación inicial en VPS

**Infraestructura definida:** VPS 4 vCPU / 8 GB RAM, almacenamiento SSD/NVMe 80–160 GB por cotizar, Docker Compose, un único servidor inicial (SPOF aceptado explícitamente para beta). **No se presupone que esta configuración garantice carga o alta disponibilidad.**

## Entorno de desarrollo

- Compose con `api`, `postgres`, worker opcional para Fase 6.2. `web`/`console` se compilan con Vite a archivos estáticos servidos por el proxy (sin runtime Node en producción); en desarrollo, `vite dev` con proxy de `/api` hacia la API Go para conservar cookies de mismo sitio.
- `postgres:19` **fijar digest o tag patch verificado** antes de producción. Desde PG18 el layout oficial del volumen de datos difiere del uso anterior; verificar `PGDATA` y ruta de volumen frente a documentación de la imagen.
- PG solo en red interna; no mapear 5432 a `0.0.0.0`. Para admin local usar `docker compose exec` o binding `127.0.0.1` explícito y temporal.
- `healthcheck`, `depends_on` con `service_healthy`; api valida DB readiness y admite arranque/reintentos.
- Imágenes Go multi-stage: compilar con `CGO_ENABLED=0` y ejecutar sobre imagen mínima (distroless/static o scratch con certificados) como usuario no root. `.dockerignore`.
- Secrets fuera del Git: `.env.example` sin credenciales, `.env` ignorado, valores válidos generados localmente.
- Migraciones como job explícito (`goose up` con el rol `app_migrator`), no durante el arranque de la API.

## Producción

- Proxy HTTPS, certificados, red privada, política de firewall, límites de recursos, logs rotados, healthchecks, watchdog y alertas.
- Roles de DB: `app_runtime` mínimo, `app_migrator` separado, `backup_reader` según estrategia; no superusuario para API.
- Backups **externos** con política de retención, restauraciones ensayadas; WAL/PITR si se pretende RPO <=15min. Snapshot de volumen **no** es respaldo completo.
- Backups **cifrados antes de salir del VPS** (por ejemplo con `age` o el cifrado del propio gestor de WAL), con la clave guardada fuera del VPS. El destino externo solo recibe datos cifrados. Disco del VPS cifrado si el proveedor lo permite.
- Configuración de PostgreSQL que evita filtrar datos financieros a los logs: `log_parameter_max_length = 0` y `log_parameter_max_length_on_error = 0` (por defecto PG escribe los valores de los parámetros en logs de consultas lentas y errores), `log_statement = 'ddl'`, `log_min_duration_statement` solo con esos límites activos. `pg_stat_statements` sí puede usarse: guarda consultas normalizadas sin valores.
- Conexiones: `max_connections` bajo (≈50); `pgxpool` de la API y del worker dimensionados en función de los vCPU (empezar con 10 y 4) y medidos. Timeouts por rol definidos en doc 03.
- Memoria en un VPS de 8 GB compartido con API y worker: punto de partida `shared_buffers` ≈ 1,5–2 GB, `effective_cache_size` ≈ 4 GB, `work_mem` moderado; ajustar con métricas, no a ciegas.
- Tablas de alta rotación (`outbox_events`, `user_sessions`, `idempotency_records`): purga por lotes desde el worker y autovacuum vigilado.
- RTO objetivo 4 h; establecer solo tras ensayo. Pruebas periódicas de restore; restaurar en entorno aislado.
- Control de capacidad: memoria PG, memoria de los procesos Go (`GOMEMLIMIT`), disco/WAL, índices, conexiones (tamaño del pool `pgxpool`), colas.
- No implementar Redis por defecto. Outbox PG + worker Go; Redis solo bajo necesidad medida. El rate limiting en memoria es válido mientras haya una sola instancia de API.

## Entregables de Fase 6.2

```text
compose.yaml
.env.example
infrastructure/docker/api.Dockerfile
infrastructure/docker/worker.Dockerfile (si se implementa)
infrastructure/docker/postgres/init/ (roles, schema y REVOKE iniciales; contraseñas por entorno)
infrastructure/docker/postgres/postgresql.conf (logs sin parámetros, memoria, conexiones)
backend/go.mod
backend/sqlc.yaml
backend/db/migrations/
backend/db/queries/
Taskfile.yml o Makefile (db:start, db:stop, db:migrate, db:verify, db:reset-test, test:db)
infrastructure/runbooks/backup-restore.md
```

Los scripts deben ser seguros por defecto; no incluir `docker compose down -v` en scripts de CI contra datos persistentes y no ejecutar destrucción de BD sin confirmación explícita.

## Métricas mínimas

- Errores HTTP 5xx/4xx, latencias API p95, CPU/RAM, espacio de disco, lag de outbox, conexiones PG, crecimiento WAL, duración/fallo backups, últimas restauraciones.
- Nunca registrar payloads de movimientos ni `DATABASE_URL` con contraseña.
