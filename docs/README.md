# Amuniva · Documentación de planificación

**Estado:** especificación para comenzar desarrollo; **no** código productivo aprobado.  
**Producto:** Amuniva (Arqora), «Tu dinero, tu camino».  
**Foco inmediato:** Fase 6.2, infraestructura de desarrollo + esquema PostgreSQL 19 + migraciones SQL (goose) + acceso tipado (sqlc + pgx) + garantías y pruebas de integridad.  
**Horizonte de producto:** MVP de finanzas personales y hogares compartidos.  
**Stack:** backend **Go** (API + worker en un solo módulo, `net/http` estándar), frontend React + TypeScript + Vite + TanStack (SPA), PostgreSQL 19, Docker Compose.  
**Infraestructura inicial elegida:** VPS 4 vCPU / 8 GB RAM, Docker Compose, PostgreSQL independiente sin Supabase; respaldos externos obligatorios para uso real.  
**Equipo:** una sola persona desarrolladora. Los sprints y la secuencia deben leerse con esa capacidad (ver `10-pendientes-y-riesgos.md`).  
**Gestión de tareas:** Orbit, proyecto `AMUNI`.

**Dominios (ADR-072, propuesta).** [Publicar la landing independiente](07-docker-despliegue-y-operaciones.md#publicar-solo-la-landing-en-coolify-adr-072-pendiente-de-ejecución) en `amuniva.com`. Web y API en `app.amuniva.com`, consola en `console.amuniva.com` y staging bajo demanda en `staging.amuniva.com`.

## Orden de lectura / ejecución

1. `../AGENTS.md`: instrucciones para agentes de código.
2. `01-producto-y-alcance.md`: producto, límites y reglas aprobadas.
3. `02-arquitectura-y-adrs.md`: stack, límites de módulos y decisiones.
4. `03-modelo-relacional-y-normalizacion.md`: entidades, normalización, estrategia de IDs y defectos a resolver en la referencia.
5. `04-libro-mayor-e-invariantes.md`: semántica contable, idempotencia, saldo y compartidos.
6. `05-seguridad-y-privacidad.md`: aislamiento entre espacios, autenticación propia, consola, autorización.
7. `06-api-y-contratos.md`: API propuesta (no implementada).
8. `07-docker-despliegue-y-operaciones.md`: entorno y VPS.
9. `08-calidad-y-pruebas.md`: validaciones mínimas y puertas de calidad.
10. `09-plan-fase-6-2.md`: ejecución técnica inmediata y entregables.
11. `10-pendientes-y-riesgos.md`: decisiones abiertas y riesgos.
12. `backlog/README.md`, `backlog/BACKLOG_COMPLETO.md`, `backlog/INDICE_EPICAS.md`: plan integral de épicas e historias para Orbit.
13. `11-postgresql-19.md`: evaluación de PostgreSQL 19, riesgos y aprovechamiento (ADR-027).
14. `12-auditoria-esquema-nucleo.md`: auditoría DB-10 del esquema del núcleo (normalización, roles, constraints, EXPLAIN con datos sintéticos).

## Qué es y qué no es esta documentación

- Especificación y tareas para **planificar e implementar**; no afirma que el repositorio esté configurado ni que las pruebas estén ejecutadas.
- `reference/001_initial_schema_REFERENCE_ONLY.sql` y `reference/modelo_relacional_prev_v1.md` son **referencias históricas NO listas para producción**; prohibido aplicarlas sin revisión, pruebas y correcciones. Fueron escritas pensando en Drizzle/Express; el stack vigente es Go.
- El backlog recoge **115 historias** (104 originales + 11 agregadas el 2026-12-02), más tareas técnicas habilitadoras de Fase 6.2 (`DB-01..DB-06`, `DB-10`). Importar las historias una sola vez y evitar duplicar tareas habilitadoras.
- Los sprints de dos semanas son **orientativos**, no fechas prometidas. La capacidad real se recalibra después del primer hito contable.

## Historial de cambios relevantes

- **2026-12-02:** cambio de stack backend de Express 5 + TypeScript + Drizzle a Go (`net/http`, sqlc + pgx, goose, autenticación propia). Se corrigen contradicciones del paquete original (dependencias entre épicas, alcance de Fase 6.2, estado de ADRs) y se reemplaza Linear por Orbit. Se eliminan las copias por épica (`linear/epics/*.md`) porque duplicaban `BACKLOG_COMPLETO.md`. Proveedor de pagos: Wompi El Salvador en lugar de Paddle (restricciones en `10-pendientes-y-riesgos.md`). Frontend: React + Vite + TanStack en lugar de Next.js. Lanzamiento en El Salvador, solo USD.
- **2026-12-02:** ADR-021 aprobado (gasto compartido: parte propia + Por cobrar/Por pagar; el hogar sin libro mayor en el MVP). Bilingüe ES/EN desde el inicio. Respaldos, monitoreo, textos legales y proceso de privacidad pasan a antes de la beta individual (S6). Se agregan 11 historias (AMU-105..AMU-115).
- **2026-12-02:** revisión de base de datos. Integridad declarativa con FKs compuestas y discriminadores (hogar sin ledger, tarjeta → LIABILITY), tablas de auth propias, roles y privilegios explícitos, política de migraciones solo hacia adelante en producción, idempotencia y outbox en la misma transacción, topes de importes, logs de PG sin parámetros y backups cifrados. Nuevos ADR propuestos: 023 (categorías como dimensión), 024 (ruta única de contabilización y saldos materializados) y 025 (sin RLS en el MVP). Nueva suite DBT-001..009 en doc 08. Backlog cargado en Orbit (`backlog/SYNC.md`).
- **2026-12-03:** aprobados ADR-023 (categorías como dimensión), ADR-024 (ruta única de contabilización y saldos materializados) y ADR-025 (sin RLS en el MVP). DB-04 queda desbloqueada.
- **2026-12-07:** el proyecto pasa de PostgreSQL 18 a **19** (ADR-027, lanzada 2026-11-19), antes de escribir migraciones. Evaluación y riesgos en `11-postgresql-19.md`. Las referencias históricas en `reference/` conservan la versión original.
- **2026-12-17:** AMU-110 parte local: proxy Caddy con SPA y API en el mismo origen, cabeceras de seguridad, límites, healthcheck e IP de cliente confiada solo desde la /32 del proxy; ADR-033 (local aprobado; despliegue VPS pendiente).
- **2026-12-18:** AMU-110: aprobado staging ligero bajo demanda en `staging.amuniva.com` y adopción de Coolify/Traefik en producción (Caddy sin ACME, HTTP interno tras Traefik, cadena de confianza Caddy+Traefik); pendiente validar Coolify real, DNS, TLS y `testssl.sh` (ADR-033).

## Orden de trabajo sugerido

1. Inspeccionar el repositorio actual y conservar su contenido.
2. Cerrar las decisiones bloqueantes de `10-pendientes-y-riesgos.md` que afecten al esquema del núcleo.
3. Crear épicas e historias en Orbit desde `backlog/README.md`.
4. Ejecutar Fase 6.2 (`09-plan-fase-6-2.md`) sin adelantar funciones de producto.
5. Validar SQL con PostgreSQL 19 real, pruebas de concurrencia e integridad.
6. Continuar con el resto de EP-01 y el motor financiero.

## Regla para el agente

No declarar una tarea `Done` por haber escrito código. Exigir criterios de aceptación, pruebas y documentación. Si una decisión pendiente bloquea un cambio irreversible, registrar un ADR y detener **esa parte** sin impedir otros trabajos independientes.
