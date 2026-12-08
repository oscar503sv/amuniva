# Amuniva

Amuniva es una aplicación de finanzas personales para uso individual y hogares compartidos. La privacidad es una propiedad del dominio: pertenecer a un hogar no da acceso a las cuentas personales de sus miembros. Este repositorio es un monorepositorio con backend Go y, más adelante, frontend React.

La especificación completa, las decisiones y el backlog están en [docs/README.md](docs/README.md).

## Requisitos

- **Go 1.27.4** (`go version`), la misma versión fijada en `backend/go.mod`.
- **Docker** y **Docker Compose** para la API y PostgreSQL 19.
- **Task 3.55.0** (`task --version`). Instalación:
  ```bash
  go install github.com/go-task/task/v3/cmd/task@v3.55.0
  export PATH="$HOME/go/bin:$PATH"
  ```
  También puede instalarse con el gestor de paquetes del sistema; debe ser una versión compatible con `Taskfile.yml`.
- **jq**, necesario para resolver el volumen de pruebas en `task db:reset-test`.
- **openssl**, necesario para que `task env:init` genere contraseñas locales.

`goose`, `sqlc`, `golangci-lint` y `govulncheck` no se instalan aparte: están fijados en `backend/tools/go.mod` y se ejecutan con `go tool -modfile=tools/go.mod` desde el Taskfile.

## Primeros pasos desde un clon limpio

```bash
task env:init
task app:up
task app:migrate
curl -i http://127.0.0.1:8080/api/v1/ping
```

La API devuelve 204. `task app:down` detiene el entorno y conserva los datos.
Para ejecutar la API y las herramientas de base de datos en el host, usa
`task db:start` (publica PostgreSQL en loopback), `task db:migrate`,
`task db:verify` y `task run:api`. Consulta la [guía de operación](docs/07-docker-despliegue-y-operaciones.md).

Para compilar y validar sin levantar la base de datos: `task build`, `task vet` y `task lint`.

Base de pruebas desechable (`postgres_test`, puerto 5433):

```bash
task db:reset-test        # borra y recrea solo la base de pruebas; pide confirmación
task db:test-migrations   # up → down a 0 → up sobre postgres_test
task test:db              # pruebas de integración con detector de carreras
```

## Árbol del repositorio

```text
backend/                 módulo Go único (hoy: API, infraestructura DB, migraciones goose y consultas sqlc; worker pendiente)
api/                     contrato HTTP; api/openapi.yaml aún no existe (ADR-019 propuesto)
infrastructure/          Docker de PostgreSQL y scripts de entorno y migraciones
docs/                    especificación, ADRs, backlog y operación
apps/web/                pendiente (AMU-002): SPA React + Vite + TanStack
apps/console/            pendiente (AMU-002): consola administrativa
packages/api-client/     pendiente (AMU-002): cliente TypeScript generado desde api/openapi.yaml
packages/ui/             pendiente (AMU-002): sistema visual
packages/design-tokens/  pendiente (AMU-002): tokens visuales
pnpm-workspace.yaml      pendiente (AMU-002): workspace pnpm del frontend
Taskfile.yml             comandos del proyecto (task --list)
Dockerfile               imágenes de API y migraciones
compose.yaml             API, PostgreSQL 19 y perfiles de migración y pruebas
compose.dev.yaml         publicación opcional de PostgreSQL en loopback
.github/workflows/ci.yml CI: backend (gofmt, check, sqlc, govulncheck) y base de datos (DBT-001, integración)
```

El frontend (`apps/web`, `apps/console`) y el workspace pnpm se crean con AMU-002. `api/openapi.yaml` también está pendiente; ninguna de esas rutas forma parte todavía del árbol.

## Flujo de trabajo

- `main` está protegida: todo cambio entra por pull request desde ramas `feat/...`, `fix/...` o `docs/...`.
- La CI ([`.github/workflows/ci.yml`](.github/workflows/ci.yml)) exige `gofmt`, `task check`, `sqlc` sin diferencias, `govulncheck` y las pruebas de integración contra `postgres_test`; ver [calidad y pruebas](docs/08-calidad-y-pruebas.md).
- Commits convencionales (`feat:`, `fix:`, `docs:`, `test:`, `chore:`…).
- Las migraciones goose son versionadas y solo hacia adelante en entornos compartidos; no se edita una migración ya aplicada.
- `.env` nunca se sube a Git. `.env.example` no contiene credenciales reales.
- Antes de abrir un PR: `task check`. Si hay cambios de esquema: `task test:db` y `task db:test-migrations`.

## Documentación clave

- [Arquitectura y ADRs](docs/02-arquitectura-y-adrs.md)
- [Modelo relacional y normalización](docs/03-modelo-relacional-y-normalizacion.md)
- [Docker, despliegue y operaciones](docs/07-docker-despliegue-y-operaciones.md)
- [Calidad y pruebas](docs/08-calidad-y-pruebas.md)
- [Plan de Fase 6.2](docs/09-plan-fase-6-2.md)
- [Instrucciones para agentes de código](AGENTS.md)
