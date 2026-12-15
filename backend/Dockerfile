FROM golang:1.27.4-alpine@sha256:0a5f7fe796599ff487605987432e7619ae45beeb2fba4c2ce0b907879932aebf AS build

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN go test ./...
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/api ./cmd/api
RUN mkdir -p /out/bootstrap-admin && chown 65532:65532 /out/bootstrap-admin && chmod 0700 /out/bootstrap-admin

FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
WORKDIR /
ARG VCS_REF=unknown
LABEL org.opencontainers.image.source="https://github.com/Quantum103/Telegramm-Bot" \
      org.opencontainers.image.revision="${VCS_REF}" \
      org.opencontainers.image.title="Bible Learning Platform API"
COPY --from=build /out/api /api
COPY --from=build --chown=65532:65532 /out/bootstrap-admin /run/bootstrap-admin
EXPOSE 8080
HEALTHCHECK --interval=10s --timeout=3s --start-period=20s --retries=5 CMD ["/api", "healthcheck"]
ENTRYPOINT ["/api"]
