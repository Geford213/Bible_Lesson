FROM alpine:3.22
ARG VCS_REF=unknown
LABEL org.opencontainers.image.source="https://github.com/Quantum103/Tele_arch" \
      org.opencontainers.image.revision="${VCS_REF}" \
      org.opencontainers.image.title="Tele_arch PostgreSQL Secret Initializer"
RUN apk add --no-cache openssl
COPY deploy/db-secrets/init-secrets.sh /usr/local/bin/init-secrets
# A Windows checkout may convert the POSIX script to CRLF. Normalize it
# inside the image so the kernel can resolve the /bin/sh shebang.
RUN sed -i 's/\r$//' /usr/local/bin/init-secrets \
    && chmod 0555 /usr/local/bin/init-secrets \
    && /bin/sh -n /usr/local/bin/init-secrets
USER 0:65532
ENTRYPOINT ["/usr/local/bin/init-secrets"]
