FROM golang:1.27.4-bookworm@sha256:ce59b41415e2524ae99926fe1f37ce48ba8c194dcbd2a56a65436cdcefa2bd34 AS build
WORKDIR /src
ENV CGO_ENABLED=0 GOTOOLCHAIN=local
COPY backend/go.mod backend/go.sum ./
COPY backend/cmd/ ./cmd/
COPY backend/internal/ ./internal/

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

FROM runtime AS api
COPY --from=build-api /out/api /api
ENTRYPOINT ["/api"]

FROM runtime AS worker
COPY --from=build-worker /out/worker /worker
ENTRYPOINT ["/worker"]
