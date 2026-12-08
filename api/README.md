# API HTTP

`api/openapi.yaml` será el contrato HTTP fuente de verdad (ADR-019, estado propuesto). Aún no existe y no hay endpoints definidos; no se deben documentar ni inventar contratos aquí.

Cuando se cree, los clientes TypeScript se generarán desde ese archivo y el backend mantendrá handlers `net/http` alineados con él. Hasta entonces, este directorio solo reserva la ubicación acordada en `docs/02-arquitectura-y-adrs.md`.
