# Rebuild BuildKit v0.35.1 and all bundled Go executables with a patched Go standard library.
FROM --platform=$BUILDPLATFORM golang:1.27.4-alpine@sha256:0a5f7fe796599ff487605987432e7619ae45beeb2fba4c2ce0b907879932aebf AS build

RUN apk add --no-cache git bash file clang lld gcc musl-dev pkgconfig make libseccomp-dev libseccomp-static
WORKDIR /src

# BuildKit v0.35.1 release source is pinned by tag and verified by commit SHA.
RUN git init /src/buildkit \
    && git -C /src/buildkit remote add origin https://github.com/moby/buildkit.git \
    && git -C /src/buildkit fetch --depth=1 origin refs/tags/v0.35.1:refs/tags/v0.35.1 \
    && git -C /src/buildkit checkout --detach refs/tags/v0.35.1 \
    && test "$(git -C /src/buildkit rev-parse HEAD)" = "412cc86ad3c4252b82e929f9b1b1ad167376ded8"

WORKDIR /src/buildkit
ENV GOFLAGS=-mod=mod
RUN go mod edit \
      -require=github.com/moby/go-archive@v0.3.3 \
      -require=golang.org/x/net@v0.63.0 \
    && go mod download \
    && go mod verify \
    && test "$(go list -m -f '{{.Version}}' golang.org/x/net)" = "v0.63.0"

RUN CGO_ENABLED=0 go build -trimpath -buildvcs=false -tags grpcnotrace \
      -ldflags="-s -w -X github.com/moby/buildkit/version.Version=v0.35.1 -X github.com/moby/buildkit/version.Revision=412cc86ad3c4252b82e929f9b1b1ad167376ded8 -X github.com/moby/buildkit/version.Package=github.com/moby/buildkit" \
      -o /out/buildctl ./cmd/buildctl \
    && CGO_ENABLED=0 go build -trimpath -buildvcs=false \
      -tags "osusergo netgo static_build seccomp grpcnotrace" \
      -ldflags="-s -w -extldflags '-static' -X github.com/moby/buildkit/version.Version=v0.35.1 -X github.com/moby/buildkit/version.Revision=412cc86ad3c4252b82e929f9b1b1ad167376ded8 -X github.com/moby/buildkit/version.Package=github.com/moby/buildkit" \
      -o /out/buildkitd ./cmd/buildkitd

# runc v1.6.0 carries patched x/net, x/sys and moby/sys/user.
WORKDIR /src/runc
RUN git init /src/runc \
    && git -C /src/runc remote add origin https://github.com/opencontainers/runc.git \
    && git -C /src/runc fetch --depth=1 origin refs/tags/v1.6.0:refs/tags/v1.6.0 \
    && git -C /src/runc checkout --detach refs/tags/v1.6.0 \
    && test "$(git -C /src/runc rev-parse HEAD)" = "8445dfbfd07c1253fbe1264277655037e62bb1d6"
RUN go mod edit \
      -require=golang.org/x/net@v0.63.0 \
      -require=golang.org/x/sys@v0.50.0 \
    && go mod download \
    && go mod verify \
    && go mod vendor \
    && CGO_ENABLED=1 GOFLAGS=-mod=vendor go build -trimpath -buildvcs=false \
      -ldflags="-s -w -extldflags '-static'" \
      -tags "apparmor seccomp netgo cgo static_build osusergo" \
      -o /out/buildkit-runc .

# CNI plugins v1.10.0 are rebuilt with the same patched Go standard library.
WORKDIR /src/cni
RUN git init /src/cni \
    && git -C /src/cni remote add origin https://github.com/containernetworking/plugins.git \
    && git -C /src/cni fetch --depth=1 origin refs/tags/v1.10.0:refs/tags/v1.10.0 \
    && git -C /src/cni checkout --detach refs/tags/v1.10.0 \
    && test "$(git -C /src/cni rev-parse HEAD)" = "4c10b2c33ccb476edab5dcc4bf58c090177d6ca3"
RUN go mod edit \
      -require=golang.org/x/net@v0.63.0 \
      -require=golang.org/x/sys@v0.50.0 \
    && go mod download \
    && go mod verify \
    && test "$(go list -m -f '{{.Version}}' golang.org/x/net)" = "v0.63.0" \
    && test "$(go list -m -f '{{.Version}}' golang.org/x/sys)" = "v0.50.0" \
    && CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags="-s -w" -o /out/buildkit-cni-bridge ./plugins/main/bridge \
    && CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags="-s -w" -o /out/buildkit-cni-firewall ./plugins/meta/firewall \
    && CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags="-s -w" -o /out/buildkit-cni-host-local ./plugins/ipam/host-local \
    && CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags="-s -w" -o /out/buildkit-cni-loopback ./plugins/main/loopback

FROM moby/buildkit:v0.35.1@sha256:baf6138eb8c37644800c7c913fba051e840ebb9ba13eaf92d92ef9a1712d0b4c
USER root
RUN apk add --no-cache --upgrade \
      'busybox=1.37.0-r32' \
      'busybox-binsh=1.37.0-r32' \
      'libcrypto3=3.5.10-r0' \
      'libssl3=3.5.10-r0' \
      'openssl=3.5.10-r0' \
      'ssl_client=1.37.0-r32'
COPY --from=build --chmod=0755 /out/buildctl /usr/bin/buildctl
COPY --from=build --chmod=0755 /out/buildkitd /usr/bin/buildkitd
COPY --from=build --chmod=0755 /out/buildkit-runc /usr/bin/buildkit-runc
COPY --from=build --chmod=0755 /out/buildkit-cni-bridge /usr/bin/buildkit-cni-bridge
COPY --from=build --chmod=0755 /out/buildkit-cni-firewall /usr/bin/buildkit-cni-firewall
COPY --from=build --chmod=0755 /out/buildkit-cni-host-local /usr/bin/buildkit-cni-host-local
COPY --from=build --chmod=0755 /out/buildkit-cni-loopback /usr/bin/buildkit-cni-loopback
RUN buildctl --version && buildkitd --version && buildkit-runc --version
ARG VCS_REF=unknown
LABEL org.opencontainers.image.source="https://github.com/moby/buildkit" \
      org.opencontainers.image.revision="$VCS_REF" \
      org.opencontainers.image.title="BuildKit v0.35.1 rebuilt with patched Go toolchain"
