FROM golang:1.27.5-bookworm@sha256:d4287285014a0f2664e06158c254c19ac707abbdc2120e66cf6a5b6b6d29ed8f AS build
WORKDIR /src
ENV CGO_ENABLED=0 GOTOOLCHAIN=local
COPY backend/go.mod backend/go.sum ./
COPY backend/cmd/ ./cmd/
COPY backend/internal/ ./internal/

FROM build AS build-simulator
RUN go build -mod=readonly -trimpath -o /out/simulator ./cmd/wompi-simulator

FROM build AS build-api
RUN go build -mod=readonly -trimpath -o /out/api ./cmd/api

FROM build AS build-worker
RUN go build -mod=readonly -trimpath -o /out/worker ./cmd/worker

FROM build AS build-migrate
COPY backend/tools/go.mod backend/tools/go.sum ./tools/
RUN go build -mod=readonly -trimpath -o /out/migrate ./cmd/migrate \
    && go build -mod=readonly -modfile=tools/go.mod -trimpath \
       -tags=no_clickhouse,no_libsql,no_mssql,no_mysql,no_sqlite3,no_vertica,no_ydb \
       -o /out/goose github.com/pressly/goose/v3/cmd/goose

FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5 AS runtime
USER 65532:65532

FROM runtime AS migrate
COPY --from=build-migrate /out/migrate /out/goose /
COPY backend/db/migrations/ /migrations/
ENTRYPOINT ["/migrate"]

FROM runtime AS wompi-simulator
COPY --from=build-simulator /out/simulator /
ENTRYPOINT ["/simulator"]

FROM runtime AS api
ARG SENTRY_RELEASE=local
ENV SENTRY_RELEASE=$SENTRY_RELEASE
COPY --from=build-api /out/api /api
ENTRYPOINT ["/api"]

FROM runtime AS worker
ARG SENTRY_RELEASE=local
ENV SENTRY_RELEASE=$SENTRY_RELEASE
COPY --from=build-worker /out/worker /worker
ENTRYPOINT ["/worker"]

# AMU-110: SPA estática servida por Caddy. El build usa el lockfile del workspace.
FROM node:26.14.0-alpine@sha256:454d0b047f8c94058fee4e5c4c05c6ff84eb61989321c334cbb6f343f295a9eb AS web-build
WORKDIR /src
RUN npm install --global pnpm@12.26.0
COPY package.json pnpm-lock.yaml pnpm-workspace.yaml .npmrc ./
COPY apps/web ./apps/web
COPY apps/console ./apps/console
COPY packages ./packages
RUN pnpm install --frozen-lockfile && pnpm build

FROM caddy:2.11.9-alpine@sha256:003a97808e781aa9f7e75cc2f43d34d461099031faf5e20faefb9f61126836f0 AS proxy
ARG SENTRY_RELEASE=local
ENV SENTRY_RELEASE=$SENTRY_RELEASE
COPY infrastructure/docker/proxy/Caddyfile /etc/caddy/Caddyfile
COPY infrastructure/docker/proxy/Caddyfile.prod /etc/caddy/Caddyfile.prod
COPY infrastructure/docker/proxy/console.caddy /etc/caddy/console.caddy
COPY infrastructure/docker/proxy/monitoring.caddy /etc/caddy/monitoring.caddy
COPY infrastructure/docker/proxy/entrypoint.sh /usr/local/bin/proxy-entrypoint
COPY --from=web-build /src/apps/web/dist /srv
COPY --from=web-build /src/apps/console/dist /srv-console
RUN mkdir -p /config /data && chown -R 1000:1000 /config /data /srv
USER 1000:1000
ENV HOME=/tmp
EXPOSE 8080 8081
ENTRYPOINT ["/bin/sh", "/usr/local/bin/proxy-entrypoint"]
CMD ["run", "--config", "/etc/caddy/Caddyfile", "--adapter", "caddyfile"]

# AMUNI-148: Coolify no necesita conservar el checkout para iniciar PostgreSQL.
FROM postgres:19.0@sha256:4ea94de574c17f0372722806c949757050fbb1cd7648410fe45d6bba275cc00e AS postgres
COPY infrastructure/docker/postgres/postgresql.conf /etc/postgresql/postgresql.conf
COPY infrastructure/docker/postgres/init/ /docker-entrypoint-initdb.d/
