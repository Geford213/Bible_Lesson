FROM redis:8.12.0-alpine@sha256:ff55e25203f915f2fe9cc1428e6da969fec257dd6e6feb71a34fd0cf3a86b289

USER root
RUN apk add --no-cache --upgrade \
      'busybox=1.37.0-r31' \
      'busybox-binsh=1.37.0-r31' \
      'ssl_client=1.37.0-r31' \
      'libcrypto3=3.5.10-r0' \
      'libssl3=3.5.10-r0'

USER redis
ARG VCS_REF=unknown
LABEL org.opencontainers.image.source="https://github.com/redis/redis" \
      org.opencontainers.image.revision="${VCS_REF}" \
      org.opencontainers.image.title="Redis 8.12.0 hardened Alpine runtime"
