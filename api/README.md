# API HTTP

`api/openapi.yaml` (OpenAPI 3.1) es el contrato HTTP fuente de verdad (ADR-019,
aprobado 2026-12-18) y describe exactamente los endpoints registrados hoy en el
mux real del backend Go, incluidos los operativos `/health/live`,
`/health/ready` y `GET /api/v1/ping`.

## Cliente TypeScript

`packages/api-client/` (`@amuniva/api-client`, privado) genera
`src/schema.d.ts` con una versión exacta de `openapi-typescript` y expone un
cliente fino con `openapi-fetch` (`credentials: 'same-origin'`) más el helper
`unwrap`/`ApiError` para el sobre de error `{error:{code,message,requestId,details}}`.
El archivo generado se commitea.

```bash
cd packages/api-client
pnpm install --ignore-workspace
pnpm generate      # openapi-typescript ../../api/openapi.yaml -o src/schema.d.ts
pnpm check         # falla si src/schema.d.ts difiere o si redocly lint no está limpio
pnpm typecheck
```

Mientras no exista el workspace raíz de pnpm (AMU-002), el paquete se instala
de forma aislada con `--ignore-workspace` y tiene su propio `pnpm-lock.yaml`.
Tras el merge del workspace raíz, el job `contract` de CI puede pasar a instalar
en la raíz y ejecutar `pnpm --filter @amuniva/api-client check`; el cambio de
detección de divergencia no varía.

## Detección de divergencia en CI

El job `contract` de `.github/workflows/ci.yml` ejecuta dos comprobaciones:

1. **Rutas registradas vs contrato (Go, sin Node):**
   `TestOpenAPIContractMatchesRegisteredRoutes` en `backend/cmd/api` construye
   el mux real mediante `registerRoutes` (el mismo usado por el servidor), graba
   cada patrón `(método, ruta)` registrado con un `httpx.Router` de prueba que
   delega en un `*http.ServeMux` real y lo compara con los paths/métodos de
   `api/openapi.yaml`. Falla si hay rutas sin documentar o documentadas sin
   existir, además de comprobar `openapi: 3.1.x`, `operationId` único y que cada
   path tenga operaciones. Se añadió `gopkg.in/yaml.v3` al módulo `backend`
   solo para parsear el contrato en la prueba; no cambia el código de negocio.
2. **Regeneración y lint del contrato (Node):**
   `pnpm check` en `packages/api-client` regenera el cliente en un temporal y
   falla si difiere de `src/schema.d.ts` commiteado; después valida y lintea
   `api/openapi.yaml` con Redocly CLI (versión fijada) exigiendo cero errores y
   cero avisos.

## Discrepancias detectadas entre `docs/06-api-y-contratos.md` y el código

Manda el código; el contrato documenta solo lo implementado:

- La tabla «Rutas MVP» de docs/06 lista rutas propuestas que aún no existen:
  `POST /spaces/{spaceId}/transactions/income`, `/expense`, `/transfer`,
  `/card-payment`, `GET /spaces/{spaceId}/dashboard`,
  `POST /households/{householdId}/shared-expenses`,
  `GET /households/{householdId}/shared-expenses` y
  `POST /households/{householdId}/settlements`. El alta real es un único
  `POST /api/v1/spaces/{spaceId}/transactions` con `type`.
- docs/06 dice que «las tres rutas de cuentas descritas abajo están
  implementadas», pero existen seis: listar, crear, consultar, editar (`PATCH`)
  y las acciones `archive`/`reactivate`.
- docs/06 no incluye en su tabla principal `GET /api/v1/spaces/{spaceId}/categories`
  ni `GET /api/v1/spaces/{spaceId}/transactions/{transactionId}` (ambas sí
  aparecen o se describen en secciones posteriores), ni los endpoints
  operativos `/api/v1/ping`, `/health/live` y `/health/ready`.
- `POST /api/v1/auth/email-verification/resend` exige cuerpo JSON `{}` con
  `Content-Type: application/json` (no cuerpo vacío), como exige `readJSONBody`.
- El catálogo de errores incluye `METHOD_NOT_ALLOWED` (405) e `INVALID_REQUEST`
  (400) generados por el middleware/mux; no son respuestas normales de un
  handler de negocio, pero están en el esquema común de error.
