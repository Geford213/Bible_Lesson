FROM node:24.22.3-alpine@sha256:116b800c3754b440ee0aa3ed2f20f5bf3d99a554bfd9adeea09ea8017f6e85f5 AS build

WORKDIR /app
COPY package.json package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY . .
ARG VITE_API_BASE_URL=
ENV VITE_API_BASE_URL=${VITE_API_BASE_URL}
RUN npm run build

FROM ghcr.io/nginx/nginx-unprivileged:1.31.11-alpine3.24@sha256:49e1d0154e09907c0042c8ac6c48b760c3f1a36d0859bbe29be7738134d794b8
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
