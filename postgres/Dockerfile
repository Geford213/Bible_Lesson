# Rebuild the entrypoint privilege-drop utility from pinned source with a patched Go toolchain.
FROM --platform=$BUILDPLATFORM golang:1.27.4-alpine@sha256:0a5f7fe796599ff487605987432e7619ae45beeb2fba4c2ce0b907879932aebf AS gosu-build

ARG TARGETOS
ARG TARGETARCH

WORKDIR /src

# The upstream gosu 1.20 source is pinned to its release commit, not a mutable tag.
RUN apk add --no-cache git
RUN git init /src \
    && git -C /src remote add origin https://github.com/tianon/gosu.git \
    && git -C /src fetch --depth=1 origin 29b939aa5bd4dc588af765b8248f6e39150d2565 \
    && git -C /src checkout --detach FETCH_HEAD \
    && test "$(git -C /src rev-parse HEAD)" = "29b939aa5bd4dc588af765b8248f6e39150d2565"

# gosu 1.20 fixes moby/sys/user; keep x/sys on the patched version it requires.
# x/net is not used by gosu and is intentionally not pinned here: go mod tidy removes it.
RUN go mod edit -require=golang.org/x/sys@v0.50.0 \
    && go mod tidy \
    && go mod verify \
    && test "$(go list -m -f '{{.Version}}' github.com/moby/sys/user)" = "v0.4.1" \
    && test "$(go list -m -f '{{.Version}}' golang.org/x/sys)" = "v0.50.0"

RUN go test ./... \
    && go vet ./... \
    && mkdir -p /out \
    && CGO_ENABLED=0 GOOS="${TARGETOS}" GOARCH="${TARGETARCH}" \
       go build -trimpath -buildvcs=false -ldflags="-s -w" -o /out/gosu .

# Keep PostgreSQL's official entrypoint and data layout, but replace vulnerable
# Alpine packages and the upstream gosu binary built with an older Go runtime.
FROM postgres:18.7-alpine@sha256:b6972e1115a4ff8eba5d7f7d19184926d1e16d7d1136ae1e1a7ebf286da0f015

USER root
COPY --from=gosu-build --chmod=0755 /out/gosu /usr/local/bin/gosu
COPY --from=gosu-build --chmod=0644 /src/LICENSE /usr/share/licenses/gosu/LICENSE

RUN apk add --no-cache --upgrade \
      'busybox=1.37.0-r32' \
      'busybox-binsh=1.37.0-r32' \
      'ssl_client=1.37.0-r32' \
      'libxml2=2.13.9-r5' \
      'libcrypto3=3.5.10-r0' \
      'libssl3=3.5.10-r0' \
    && gosu --version | grep -F '1.20 (go1.27.4 ' \
    && gosu nobody true

ARG VCS_REF=unknown
LABEL org.opencontainers.image.source="https://github.com/Quantum103/Telegramm-Bot" \
      org.opencontainers.image.revision="${VCS_REF}" \
      org.opencontainers.image.title="Bible Learning Platform PostgreSQL 18.7 hardened"
