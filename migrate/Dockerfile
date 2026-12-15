# Rebuild only the PostgreSQL database driver and the built-in file source driver.
FROM --platform=$BUILDPLATFORM golang:1.27.5-alpine@sha256:0b07b382df676c9676f48b3a675e0bf1b7fdd9b99d359351f2358fe9244d6eeb AS build

ARG TARGETOS
ARG TARGETARCH
WORKDIR /src

# The upstream v4.20.1 release tag is verified against its exact signed release commit.
RUN apk add --no-cache git ca-certificates \
    && git init /src \
    && git -C /src remote add origin https://github.com/golang-migrate/migrate.git \
    && git -C /src fetch --depth=1 origin refs/tags/v4.20.1:refs/tags/v4.20.1 \
    && git -C /src checkout --detach refs/tags/v4.20.1 \
    && test "$(git -C /src rev-parse HEAD)" = "504568a3cbd23b8754760f55a3d89aec1b0c4963"

RUN go mod edit \
      -require=github.com/go-jose/go-jose/v4@v4.1.6 \
      -require=github.com/klauspost/compress@v1.18.7 \
      -require=golang.org/x/crypto@v0.59.0 \
      -require=golang.org/x/net@v0.63.0 \
      -require=golang.org/x/text@v0.41.0 \
      -require=google.golang.org/grpc@v1.85.0 \
    && go mod download \
    && go mod verify \
    && test "$(go list -m -f '{{.Version}}' golang.org/x/crypto)" = "v0.59.0" \
    && test "$(go list -m -f '{{.Version}}' golang.org/x/net)" = "v0.63.0"

RUN go test -tags postgres ./cmd/migrate \
    && go vet -tags postgres ./cmd/migrate \
    && mkdir -p /out \
    && CGO_ENABLED=0 GOOS="$TARGETOS" GOARCH="$TARGETARCH" \
       go build -tags postgres -trimpath -buildvcs=false \
         -ldflags="-s -w -X main.Version=4.20.1" \
         -o /out/migrate ./cmd/migrate \
    && /out/migrate -version 2>&1 | grep -F "4.20.1"

FROM scratch
COPY --from=build /out/migrate /usr/local/bin/migrate
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
ENV SSL_CERT_FILE=/etc/ssl/certs/ca-certificates.crt
USER 65532:65532
WORKDIR /tmp
ENTRYPOINT ["/usr/local/bin/migrate"]
CMD ["-version"]
ARG VCS_REF=unknown
LABEL org.opencontainers.image.source="https://github.com/golang-migrate/migrate" \
      org.opencontainers.image.revision="$VCS_REF" \
      org.opencontainers.image.title="golang-migrate v4.20.1 PostgreSQL/file hardened"
