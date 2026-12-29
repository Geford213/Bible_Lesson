FROM alpine:3.22
ARG VCS_REF=unknown
LABEL org.opencontainers.image.source="https://github.com/Quantum103/Tele_arch" \
      org.opencontainers.image.revision="${VCS_REF}" \
      org.opencontainers.image.title="Tele_arch PostgreSQL Secret Initializer"
RUN apk add --no-cache openssl
COPY deploy/db-secrets/init-secrets.sh /usr/local/bin/init-secrets
RUN chmod 0555 /usr/local/bin/init-secrets
USER 0:65532
ENTRYPOINT ["/usr/local/bin/init-secrets"]
