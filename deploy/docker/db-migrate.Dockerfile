# syntax=docker/dockerfile:1.7

# Build from the repository root:
# docker build -f deploy/docker/db-migrate.Dockerfile -t tele-arch-db-migrate .
FROM --platform=$BUILDPLATFORM golang:1.27-bookworm AS builder

ARG TARGETOS=linux
ARG TARGETARCH=amd64

ENV CGO_ENABLED=0
ENV GOWORK=off

WORKDIR /src/db/migrate

COPY db/migrate/go.mod db/migrate/go.sum ./
RUN go mod download

COPY db/migrate/ ./

# Catch package and unit-test regressions before producing the runtime image.
RUN go test ./...

RUN mkdir -p /out && \
    GOOS="${TARGETOS}" GOARCH="${TARGETARCH}" \
    go build \
      -trimpath \
      -buildvcs=false \
      -ldflags="-s -w -buildid=" \
      -o /out/migrate \
      ./cmd/migrate

# Distroless static contains CA roots required for verified PostgreSQL TLS.
# The runtime has no shell, package manager, Go toolchain, or writable app state.
FROM gcr.io/distroless/static-debian12:nonroot AS runtime

COPY --from=builder --chown=65532:65532 /out/migrate /usr/local/bin/migrate
COPY --chown=65532:65532 db/migrations/ /migrations/

USER 65532:65532
WORKDIR /
STOPSIGNAL SIGTERM
ENTRYPOINT ["/usr/local/bin/migrate", "--migrations-dir", "/migrations"]
