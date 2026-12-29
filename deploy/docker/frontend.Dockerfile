FROM node:24.22.3-alpine@sha256:116b800c3754b440ee0aa3ed2f20f5bf3d99a554bfd9adeea09ea8017f6e85f5 AS build

WORKDIR /app
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
ARG VITE_API_BASE_URL=
ENV VITE_API_BASE_URL=${VITE_API_BASE_URL}
RUN npm run build

FROM ghcr.io/nginx/nginx-unprivileged:1.31.10-alpine3.24@sha256:86628f2c9eaa5e84e3b98d25e26563c4a4f9b0ead9cf5656da4731d86e0621de
ARG VCS_REF=unknown
LABEL org.opencontainers.image.source="https://github.com/Quantum103/Tele_arch" \
      org.opencontainers.image.revision="${VCS_REF}" \
      org.opencontainers.image.title="Tele_arch Web Frontend"

USER root
# Upgrade the selected runtime packages to the versions currently published
# for this pinned Alpine base. Exact APK revisions become stale as the Alpine
# security repository is updated (and can conflict with package dependencies).
RUN apk add --no-cache --upgrade \
      busybox \
      busybox-binsh \
      ssl_client \
      libcrypto3 \
      libssl3 \
      libxml2
USER 101:101
ENV TRUSTED_UPSTREAM_PROXY_CIDR=172.30.250.1/32
ENV NGINX_ENVSUBST_FILTER=^TRUSTED_UPSTREAM_PROXY_CIDR$
RUN rm -f /etc/nginx/conf.d/default.conf
COPY nginx/default.conf.template /etc/nginx/templates/default.conf.template
COPY --from=build /app/dist /usr/share/nginx/html

USER 101:101
EXPOSE 8080
HEALTHCHECK --interval=15s --timeout=5s --start-period=15s --retries=5 CMD ["wget", "-q", "-O", "/dev/null", "http://127.0.0.1:8080/health/live"]
