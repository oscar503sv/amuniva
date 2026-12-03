# Índice de épicas

Las secciones de cada épica están en [`BACKLOG_COMPLETO.md`](BACKLOG_COMPLETO.md). Las dependencias siguen el grafo de [`README.md`](README.md#dependencias-por-fases); las dependencias exactas por historia están en el backlog.

| Épica | Sprint | Historias | Depende de |
|---|---:|---:|---|
| EP-01 — Fundación técnica | 1 | 12 | — |
| EP-02 — Identidad y espacios | 2 | 9 | EP-01 |
| EP-03 — Libro mayor y cuentas | 3 | 9 | EP-01 |
| EP-04 — Movimientos y tarjetas | 4 | 11 | EP-03 (y EP-02 para autorización) |
| EP-05 — Presupuestos y obligaciones | 5 | 8 | EP-04 |
| EP-06 — Metas y dashboard | 6 | 9 | EP-05 |
| EP-07 — Hogares y privacidad | 7 | 8 | EP-02 + EP-04 |
| EP-08 — Gastos compartidos | 8 | 10 | EP-07; ADR-017 (AMU-114) |
| EP-09 — Reembolsos y ciclo del hogar | 9 | 8 | EP-08 |
| EP-10 — Planes y suscripciones | 10 | 10 | EP-02; confirmaciones con Wompi (doc 10) |
| EP-11 — Consola, soporte y exportación | 11 | 11 | EP-10 |
| EP-12 — Calidad, seguridad y lanzamiento | 12 | 10 | EP-06 + EP-09 + EP-10 + EP-11 |

**Historias fuera del sprint de su épica** (por dependencia o por la beta individual): AMU-111 (S1, trámite Wompi), AMU-002, AMU-007 y AMU-107 (S3, después de DB-05), AMU-112 y AMU-113 (S3, decisiones antes de EP-04), AMU-115 (S5), AMU-094, AMU-098, AMU-101 y AMU-103 (S6, requisitos de la beta individual), AMU-114 (S7, decisión antes de EP-08).
