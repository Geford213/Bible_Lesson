FROM node:26.15.0-alpine@sha256:86e5f875d14818ce8131f24a3e8936c20694140045b8f03b645e60534852424e AS build

WORKDIR /app
COPY package.json package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY . .
ARG VITE_API_BASE_URL=
ENV VITE_API_BASE_URL=${VITE_API_BASE_URL}
RUN npm run build

FROM ghcr.io/nginx/nginx-unprivileged:1.31.10-alpine3.24@sha256:86628f2c9eaa5e84e3b98d25e26563c4a4f9b0ead9cf5656da4731d86e0621de
ARG VCS_REF=unknown
LABEL org.opencontainers.image.source="https://github.com/Quantum103/Telegramm-Bot" \
      org.opencontainers.image.revision="${VCS_REF}" \
      org.opencontainers.image.title="Bible Learning Platform Web"

# Apply the Alpine security fix for libxml2 without changing the non-root runtime.
USER root
RUN apk add --no-cache --upgrade \
      'busybox=1.37.0-r32' \
      'busybox-binsh=1.37.0-r32' \
      'ssl_client=1.37.0-r32' \
      'libcrypto3=3.5.10-r0' \
      'libssl3=3.5.10-r0' \
      'libxml2=2.13.9-r5'
USER 101

ENV TRUSTED_UPSTREAM_PROXY_CIDR=172.30.250.1/32
ENV NGINX_ENVSUBST_FILTER=^TRUSTED_UPSTREAM_PROXY_CIDR$
RUN rm -f /etc/nginx/conf.d/default.conf
COPY nginx.conf /etc/nginx/templates/default.conf.template
COPY --from=build /app/dist /usr/share/nginx/html
EXPOSE 8080
