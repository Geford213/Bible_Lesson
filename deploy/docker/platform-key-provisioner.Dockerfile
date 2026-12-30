FROM golang:1.27-bookworm AS build
ARG VCS_REF=unknown
LABEL org.opencontainers.image.source="https://github.com/Quantum103/Tele_arch" \
      org.opencontainers.image.revision="${VCS_REF}" \
      org.opencontainers.image.title="Tele_arch Platform Context Key Provisioner"

WORKDIR /src
RUN mkdir -p /out
COPY deploy/postgres/provisioner/go.mod ./
RUN go mod download
COPY deploy/postgres/provisioner/ ./
# The provisioner module currently has no checked-in go.sum. Resolve the
# imported package graph after source is present so go build has all checksums.
RUN go mod tidy && \
    CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/platform-key-provisioner .

FROM gcr.io/distroless/static-debian13:nonroot
COPY --from=build /out/platform-key-provisioner /platform-key-provisioner
USER 65532:65532
ENTRYPOINT ["/platform-key-provisioner"]
