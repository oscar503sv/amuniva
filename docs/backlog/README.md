# Cargar el plan de Amuniva en Orbit

## Objetivo

Crear de forma idempotente el roadmap del MVP en el proyecto Orbit **Amuniva (`AMUNI`)**, que ya existe: **12 épicas y 115 historias**, respetando prioridades, dependencias y aceptación. **Cargado el 2026-12-02**; el mapeo está en [`SYNC.md`](SYNC.md).

**Fuentes:** `BACKLOG_COMPLETO.md` es el listado canónico; `INDICE_EPICAS.md` aporta navegación y dependencias entre épicas.

## Estructura (aprobada 2026-12-02)

| Concepto del plan | En Orbit |
|---|---|
| Proyecto | `AMUNI` (no crear uno nuevo) |
| Épica `EP-01..EP-12` | Tarea padre, con `EP-xx` en el título |
| Historia `AMU-001..AMU-115` | Subtarea de su épica, con `AMU-xxx` en el título |
| Tareas técnicas `DB-01..DB-06`, `DB-10` | Subtarea de la historia indicada en `../09-plan-fase-6-2.md` |
| Milestones A–D | Milestones de Orbit |
| Sprints 1–12 | Cycles de Orbit (fechas orientativas) |
| Áreas (`backend`, `frontend`, `infra`, `database`, `security`, `billing`, `ux`, `qa`) | Etiquetas del proyecto |
| Dependencias | Relaciones «bloqueada por» de Orbit (cargadas el 2026-12-03) y texto `Bloqueada por: AMU-xxx` en la descripción |

## Pasos del agente

1. Revisar tareas existentes en `AMUNI` para evitar colisiones, sin borrar ni renombrar trabajo previo.
2. Crear o reutilizar milestones, cycles y etiquetas.
3. Crear las 12 épicas como tareas padre.
4. Crear o reutilizar **115 historias**, una por `AMU-001..115`, buscando antes por `AMU-xxx`. No intentar fijar el número interno de Orbit.
5. Copiar objetivo, criterio de aceptación, prioridad, sprint (cycle) y dependencias. No inventar estimaciones ni responsables (equipo de una persona).
6. Crear `DB-01..DB-06` y `DB-10` como subtareas de sus historias. **No** tratarlas como funcionalidades nuevas del MVP.
7. Guardar el mapeo `AMU-xxx -> <ID de Orbit>` en `docs/backlog/SYNC.md` para la siguiente ejecución. No inventar IDs si la API falla.
8. Reportar conteos creados/reutilizados, dependencias registradas y problemas pendientes; nunca afirmar carga completada sin el resultado de la integración.

## Dependencias por fases

- EP-01 -> EP-02 y EP-03.
- EP-03 -> EP-04 -> EP-05 -> EP-06.
- EP-02 + EP-04 -> EP-07 -> EP-08 -> EP-09.
- EP-02 -> EP-10 -> EP-11.
- EP-06 + EP-09 + EP-10 + EP-11 -> EP-12.

Este grafo es la referencia; las dependencias exactas por historia están en `BACKLOG_COMPLETO.md`. Con una sola persona desarrolladora, el paralelismo del grafo indica orden posible, no trabajo simultáneo.

## Metadatos sugeridos

- **Prioridad:** P0 = High, P1 = Medium, P2 = Low; reservar Urgent para bloqueos de seguridad/dinero.
- **Estado inicial:** Backlog.
- **Estimación:** sin estimar hasta refinamiento.
- **Milestones:** A finanzas personales básicas (S1–S4), B beta individual (S5–S6), C beta hogares (S7–S9), D candidato a lanzamiento (S10–S12). Cada historia va al milestone de su sprint sugerido.
- **Cycles:** crear solo los cycles 1 a 3 al inicio; los siguientes se crean al recalibrar con la velocidad real. Las historias sin cycle quedan en Backlog.
- **Estados:** las tareas del cycle en curso pasan a Todo; el resto queda en Backlog.
- **Fechas:** cada tarea con cycle lleva como rango el primer y el último día de su cycle; no se asignan fechas más finas sin estimación ni fechas a tareas sin cycle.
- **Refinamiento:** antes de iniciar cada cycle, reescribir los criterios de aceptación de sus historias como lista verificable (hecho para el cycle 1 el 2026-12-03).

## Próxima ejecución

Primero `../09-plan-fase-6-2.md` (DB-01..DB-05). No trabajar el backlog entero en una sola rama ni en un solo PR.
