FROM golang:1.27.5-alpine@sha256:0b07b382df676c9676f48b3a675e0bf1b7fdd9b99d359351f2358fe9244d6eeb AS build

ARG TARGETOS
ARG TARGETARCH
WORKDIR /src
ENV GOWORK=off

# The output directory must exist before go build writes its binaries.
RUN mkdir -p /out

COPY shared/ ./shared/
COPY notifications_bot/ ./notifications_bot/
COPY deploy/healthcheck/ ./deploy/healthcheck/

RUN cd /src/notifications_bot \
    && go mod download \
    && CGO_ENABLED=0 go test ./... \
    && CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
       go build -trimpath -ldflags="-s -w" -o /out/service ./cmd

RUN cd /src/deploy/healthcheck \
    && CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
       go build -trimpath -ldflags="-s -w" -o /out/healthcheck .

FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
ARG VCS_REF=unknown
LABEL org.opencontainers.image.source="https://github.com/Quantum103/Tele_arch" \
      org.opencontainers.image.revision="${VCS_REF}" \
      org.opencontainers.image.title="Tele_arch Notifications Telegram Bot"

WORKDIR /
COPY --from=build /out/service /service
COPY --from=build /out/healthcheck /healthcheck
USER 65532:65532
EXPOSE 8086
HEALTHCHECK --interval=10s --timeout=3s --start-period=10s --retries=5 CMD ["/healthcheck", "http://127.0.0.1:8086/health/live"]
ENTRYPOINT ["/service"]
