# Production Dockerfile for Enclii Documentation Site (Docusaurus)
# Build context should be the enclii root directory, not apps/docs-site
# Usage: docker build -f apps/docs-site/Dockerfile -t enclii-docs .

FROM docker.io/library/node:22-alpine AS base
RUN apk add --no-cache libc6-compat
WORKDIR /app

# Install dependencies
FROM base AS deps
WORKDIR /app/docs-site
COPY apps/docs-site/package.json apps/docs-site/package-lock.json* ./
RUN npm ci --ignore-scripts --legacy-peer-deps --no-audit --no-fund

# Build the application
FROM base AS builder
WORKDIR /app

# Copy docs-site app
COPY apps/docs-site ./docs-site

# Copy docs content
COPY docs ./docs

# Install dependencies from deps stage
COPY --from=deps /app/docs-site/node_modules ./docs-site/node_modules

# Build the static site
WORKDIR /app/docs-site
ENV DOCKER_BUILD=true
RUN npm run build

# Production image - serve static files with nginx
# Using standard nginx on port 80 (deployed image already uses this)
FROM docker.io/library/nginx:alpine AS runner

# Keep ALL runtime OS packages current when the nginx base tag lags Alpine
# fixes — the trivy gate blocks digest pins on fixable HIGH/CRITICAL CVEs in
# base packages (2026-07-10: CVE-2026-33630 c-ares, CVE-2026-56131/56407/56408
# libexpat; previously libxml2). Same pattern as switchyard-api (PR #311).
#
# APK_SECURITY_REFRESH is echoed into the command so bumping it busts the
# BuildKit layer cache: a cached `apk upgrade` layer keeps shipping the old
# package set after Alpine publishes a fix (see apps/switchyard-api/Dockerfile).
# The `pkg>=…` floors fail the build loudly if the mirror serves an older
# package than the fix the scan gate expects.
# 2026-09-24: CVE-2026-93990 (libexpat 2.8.4-r0, fixed 2.8.5-r0) failed
# `Scan: docs-site` on #625's push run 36056625981.
# 2026-10-02: CVE-2026-103111 (pcre2 10.48-r0, fixed 10.49-r0) failed
# `Scan: docs-site` on main run 36947907115. The libuuid floor (util-linux
# 2.42.3) retires the seven util-linux entries from .trivyignore.
# 2026-10-17: CVE-2026-77214 (libexpat 2.8.5-r0, fixed 2.9.0-r0) failed
# `Scan: docs-site` on main run 39064455550.
# 2026-10-19: CVE-2026-88806 (libx11 1.8.13-r0, fixed 1.8.14-r0)
# failed docs-site on main run 39243201232. Alpine v3.24 main secdb confirms
# the floor, which also covers CVE-2026-94283/94284/94285. Refresh the cached
# upgrade layer; retain the scan/signature gate without a vulnerability waiver.
# 2026-10-26: CVE-2026-92392 affected curl/libcurl 8.22.0-r0 in both
# API/docs images. Alpine v3.24 main publishes the fix at 8.23.0-r0.
# Keep both hard floors and refresh the cached upgrade; no scan waiver.
# https://curl.se/docs/CVE-2026-92392.html
# https://secdb.alpinelinux.org/v3.24/main.json
# 2026-11-03: CVE-2026-117610 and CVE-2026-118370 blocked the docs
# image scan on main run 41579933604. Alpine v3.24 fixes both in
# libexpat 2.10.0-r0; refresh the cached upgrade and require that floor.
# https://pkgs.alpinelinux.org/package/v3.24/main/x86_64/libexpat
# 2026-12-17: CVE-2026-38754 (busybox, busybox-binsh and ssl_client
# 1.37.0-r32, fixed 1.37.0-r33) and CVE-2026-124747 (fixed 1.37.0-r35)
# failed `Scan: docs-site` on main runs 50204501132 (#1107), 50223076587
# (#1108) and 50228223510 (#1109), so the docs image built three times and
# was never pinned. Alpine v3.24 main serves 1.37.0-r35 for x86_64, the architecture
# CI builds; refreshing the cached upgrade picks it up. No hard floor, for
# the reason given in apps/switchyard-api/Dockerfile on the same date: the
# aarch64 index still serves 1.37.0-r32, so a floor would fail every arm64
# build until Alpine publishes the fix there. Add the floor once it does.
# https://secdb.alpinelinux.org/v3.24/main.json
ARG APK_SECURITY_REFRESH=2026-12-17
RUN echo "apk security refresh: ${APK_SECURITY_REFRESH}" && \
    apk upgrade --no-cache && \
    apk add --no-cache 'libexpat>=2.10.0-r0' 'pcre2>=10.49-r0' 'libuuid>=2.42.3-r0' 'libx11>=1.8.14-r0' 'curl>=8.23.0-r0' 'libcurl>=8.23.0-r0'

# Copy custom nginx config (standard port 80)
# Security headers applied at origin (defense-in-depth; Cloudflare may also set some).
# CSP keeps 'unsafe-inline' for Docusaurus runtime; revisit with nonces later.
# connect-src includes analytics.madfam.io for PostHog tracking.
# Operator runbooks and audit records stay reachable by link but carry
# X-Robots-Tag noindex (empty for every other path, so nginx omits it). A map
# keeps the server-level add_header set intact; a nested location's add_header
# would drop the security headers above it.
RUN echo 'map $uri $docs_robots_tag { \
    ~^/(runbooks|audits)(/|$) "noindex, nofollow"; \
    default ""; \
} \
server { \
    listen 80; \
    server_name localhost; \
    root /usr/share/nginx/html; \
    index index.html; \
    gzip on; \
    gzip_types text/plain text/css application/json application/javascript text/xml application/xml application/xml+rss text/javascript; \
    add_header Strict-Transport-Security "max-age=31536000; includeSubDomains; preload" always; \
    add_header Content-Security-Policy "default-src '"'"'self'"'"'; script-src '"'"'self'"'"' '"'"'unsafe-inline'"'"' https://analytics.madfam.io; style-src '"'"'self'"'"' '"'"'unsafe-inline'"'"'; img-src '"'"'self'"'"' data: https:; font-src '"'"'self'"'"' data:; connect-src '"'"'self'"'"' https://analytics.madfam.io; frame-ancestors '"'"'none'"'"'; base-uri '"'"'self'"'"'; form-action '"'"'self'"'"'" always; \
    add_header X-Frame-Options "DENY" always; \
    add_header X-Content-Type-Options "nosniff" always; \
    add_header Referrer-Policy "strict-origin-when-cross-origin" always; \
    add_header Permissions-Policy "camera=(), microphone=(), geolocation=()" always; \
    add_header X-Robots-Tag $docs_robots_tag always; \
    location ~* \.(js|css|png|jpg|jpeg|gif|ico|svg|woff|woff2)$ { \
        expires 1y; \
        add_header Cache-Control "public, immutable" always; \
        add_header Strict-Transport-Security "max-age=31536000; includeSubDomains; preload" always; \
        add_header X-Content-Type-Options "nosniff" always; \
    } \
    location / { \
        try_files $uri $uri/ /index.html; \
    } \
    location /health { \
        access_log off; \
        return 200 "OK"; \
        add_header Content-Type text/plain; \
    } \
}' > /etc/nginx/conf.d/default.conf

# Copy built static files
COPY --from=builder /app/docs-site/build /usr/share/nginx/html

EXPOSE 80

CMD ["nginx", "-g", "daemon off;"]
