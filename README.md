# Amuniva

Amuniva es una aplicación de finanzas personales para uso individual y hogares compartidos. La privacidad es una propiedad del dominio: pertenecer a un hogar no da acceso a las cuentas personales de sus miembros. Este repositorio es un monorepositorio con backend Go y frontend React.

La especificación completa, las decisiones y el backlog están en [docs/README.md](docs/README.md).

## Requisitos

- **Go 1.27.5** (`go version`), la misma versión fijada en `backend/go.mod`.
- **Node.js 26.14.0** (fijado en `.nvmrc`) y **pnpm 12.26.0** (fijado en `package.json`).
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

## Desarrollo web

```bash
task web:install
task web:dev       # http://localhost:5173
task web:check     # typecheck, lint y pruebas
task web:build     # genera apps/web/dist/
```

Con la API de desarrollo escuchando en el puerto 8080, Vite reenvía
`/api` a `http://127.0.0.1:8080` bajo el mismo origen. Abre
`http://localhost:5173`, el origen de desarrollo esperado por la API.
La SPA usa la cookie de sesión HttpOnly emitida por Go. Al cambiar de sesión,
se cancelan las consultas en curso y se vacía toda la caché de TanStack Query
para que no quede ningún dato del usuario anterior. Consulta los
[tokens Soft Organic](packages/design-tokens/README.md) para la paleta y el movimiento.

Las rutas de verificación y recuperación usan los enlaces con fragmento que
emite la API. El servicio de correo y su worker deben estar operativos para
recibirlos. Para verlos en local sin exponer tokens en logs:
`task dev:mail:up` y en `.env` descomenta `APP_ENV=development` y
`SMTP_ADDR=mailpit:1025`, y cambia `EMAIL_DRIVER=log` por `EMAIL_DRIVER=smtp`;
la UI de Mailpit escucha en `http://127.0.0.1:8025`. Consulta la
[guía de operación](docs/07-docker-despliegue-y-operaciones.md). Servir la SPA
y sus rutas directas bajo el origen de producción queda pendiente de AMU-110.

## Árbol del repositorio

```text
backend/                 módulo Go con API, worker, infraestructura DB, migraciones goose y consultas sqlc
api/                     contrato HTTP; api/openapi.yaml aún no existe (ADR-019 propuesto)
infrastructure/          Docker de PostgreSQL y scripts de entorno y migraciones
docs/                    especificación, ADRs, backlog y operación
apps/landing/            sitio estático bilingüe y textos legales generados en build
apps/web/                SPA React + Vite + TanStack (AMU-002)
apps/console/            consola administrativa pendiente
packages/api-client/     pendiente (AMU-107): cliente TypeScript generado desde api/openapi.yaml
packages/ui/             componentes accesibles del sistema visual
packages/design-tokens/  tokens visuales en CSS y TypeScript
pnpm-workspace.yaml      workspace pnpm para apps/* y packages/*
Taskfile.yml             comandos del proyecto (task --list)
Dockerfile               imágenes de API y migraciones
compose.yaml             API, PostgreSQL 19 y perfiles de migración y pruebas
compose.landing.yaml     recurso independiente de la landing en Coolify
compose.dev.yaml         publicación opcional de PostgreSQL en loopback
.github/workflows/ci.yml CI: backend, base de datos y frontend
```

El workspace pnpm incluye `apps/*` y `packages/*`. AMU-107 incorpora `api/openapi.yaml` y su cliente generado.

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

## Licencia

Copyright © 2026 Oscar Aragón. Todos los derechos reservados. El código es visible, pero no es de código abierto: no se permite usarlo, copiarlo, modificarlo, distribuirlo ni desplegarlo sin autorización escrita. Los componentes de terceros conservan sus propias licencias. Consulta [LICENSE](LICENSE).
