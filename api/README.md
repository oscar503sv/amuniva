# API HTTP

`api/openapi.yaml` (OpenAPI 3.1) es el contrato HTTP fuente de verdad (ADR-019,
aprobado 2026-12-18) y describe exactamente los endpoints registrados hoy en el
mux real del backend Go, incluidos los operativos `/health/live`,
`/health/ready` y `GET /api/v1/ping`. Ante cualquier diferencia con
`docs/06-api-y-contratos.md`, mandan el contrato y el código.

## Cliente TypeScript

`packages/api-client/` (`@amuniva/api-client`, privado) forma parte del
workspace pnpm raíz, genera `src/schema.d.ts` con una versión exacta de
`openapi-typescript` y expone un cliente fino con `openapi-fetch`
(`credentials: 'same-origin'`) más el helper `unwrap`/`ApiError` para el sobre
de error `{error:{code,message,requestId,details}}`. El archivo generado se
commitea.

```bash
pnpm install --frozen-lockfile
pnpm --filter @amuniva/api-client generate   # openapi-typescript ../../api/openapi.yaml -o src/schema.d.ts
pnpm --filter @amuniva/api-client check      # falla si src/schema.d.ts difiere o si redocly lint no está limpio
pnpm --filter @amuniva/api-client typecheck
```

## Detección de divergencia en CI

El job `contract` de `.github/workflows/ci.yml` instala el workspace con
`pnpm install --frozen-lockfile` y ejecuta dos comprobaciones:

1. **Rutas registradas vs contrato (Go, sin Node):**
   `TestOpenAPIContractMatchesRegisteredRoutes` en `backend/cmd/api` construye
   el mux real mediante `registerRoutes` (el mismo usado por el servidor), graba
   cada patrón `(método, ruta)` registrado con un `httpx.Router` de prueba que
   delega en un `*http.ServeMux` real y lo compara con los paths/métodos de
   `api/openapi.yaml`. Falla si hay rutas sin documentar o documentadas sin
   existir, además de comprobar `openapi: 3.1.x`, `operationId` único, que cada
   path tenga operaciones y que no aparezcan comodines de cola `{x...}` ni
   `{$}`. Se añadió `gopkg.in/yaml.v3` al módulo `backend` solo para parsear el
   contrato en la prueba; una regla de `depguard` prohíbe importarlo fuera de
   archivos `_test.go` y no cambia el código de negocio.
2. **Regeneración y lint del contrato (Node):**
   `pnpm --filter @amuniva/api-client check` regenera el cliente en un temporal
   y falla si difiere de `src/schema.d.ts` commiteado; después valida y lintea
   `api/openapi.yaml` con Redocly CLI (versión fijada) exigiendo cero errores y
   cero avisos. La única excepción de lint está acotada en
   `packages/api-client/.redocly.lint-ignore.yaml` a las tres sondas
   (`/health/live`, `/health/ready`, `/api/v1/ping`), que no devuelven 4XX.
