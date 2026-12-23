# Build stage
FROM public.ecr.aws/docker/library/golang:1.26.12-alpine AS builder

WORKDIR /app

# Install git for go mod download
RUN apk add --no-cache git

# Build cosign from source with the pinned CI Go toolchain (1.26.12).
# The official release binaries are compiled with an older Go stdlib that
# carries HIGH CVEs, so building here keeps the runtime image free of known
# HIGH/CRITICAL findings while pinning the cosign version.
ENV COSIGN_VERSION=v3.1.3
# Built from a clone, not `go install`, because upstream cosign v3.1.3 still
# pins three dependencies below their fixed versions — golang.org/x/text
# v0.38.0 (CVE-2026-56852, fixed 0.39.0), google.golang.org/grpc v1.82.0
# (CVE-2026-84304, fixed 1.83.1), and golang.org/x/mod v0.37.0
# (CVE-2026-56864 + CVE-2026-56865, fixed 0.40.0 — the 2026-08-21 findings
# that failed `Scan: switchyard-api` and blocked digest pinning).
# 2026-09-04: the grpc floor was raised v1.82.1 -> v1.83.1. v1.82.1 cleared
# the older GHSA-hrxh-6v49-42gf but is itself vulnerable to CVE-2026-84304
# (unbounded recvBuffer growth from fragmented HTTP/2 DATA frames, fixed in
# 1.83.1), which failed `Scan: switchyard-api` from run 33843611930 onward.
# 2026-09-12: raised again v1.83.1 -> v1.83.2 for CVE-2026-84445 /
# GHSA-2v4p-qf9q-27wj (HIGH — a gRPC-Go xDS server crashes on a request that
# carries neither `:authority` nor `Host`; vulnerable >= 1.83.0 < 1.83.2).
# #555 bumped the four workspace modules that pin grpc, but the cosign floor
# here is a SECOND, independent pin: the published image carries two Go
# binaries (/app/switchyard-api and /usr/local/bin/cosign) and Trivy reads the
# build info of both, so the module bump alone left `Scan: switchyard-api` red
# on the cosign binary.
# Keep the pinned cosign release and its independently tested dependency floors;
# upgrading the release itself is a separate compatibility change.
# `go install pkg@version` builds in module-authoritative mode and offers no
# way to raise them, so the scan fails on a binary we compile ourselves. A
# clone lets us `go get` exactly those three and nothing else. The x/text
# floor is v0.41.0 (not the 0.39.0 fix minimum) because x/mod v0.40.0's
# graph requires x/text >= v0.41.0 — `go get` rejects the pair otherwise.
# Drop this back to `go install` the moment a cosign release carries all
# three fixes.
# 2026-09-13: grpc floor raised v1.83.1 -> v1.83.2. v1.83.1 is vulnerable to
# CVE-2026-84445 (fixed 1.82.2 / 1.83.2), which failed `Scan: switchyard-api`
# on run 34736136791 at /usr/local/bin/cosign right after #555 raised the
# repo's own modules to 1.83.2 — the bundled cosign carries its own copy.
# cosign v3.1.3 (2026-08-06) pins grpc v1.82.0, so the clone-and-`go get`
# pattern supplies the fixed floor independently of the release version.
# 2026-10-11: x/net floor added at v0.60.0 for CVE-2026-78669 (HIGH: HTTP/2
# SETTINGS-frame flood DoS; cosign v3.1.3 pins golang.org/x/net v0.58.0). It
# failed `Scan: switchyard-api` on /usr/local/bin/cosign in run 38126861915,
# so the switchyard-api digests carrying enclii#720/#721 were never pinned.
# x/net v0.60.0 requires x/text >= v0.42.0, which in turn requires x/mod >=
# v0.41.0, so those floors move 0.41 -> 0.42 and 0.40 -> 0.41. Verified
# locally: go get + go mod tidy + go build of cosign v3.1.3 succeed, and
# `go version -m` shows x/net v0.60.0, x/text v0.42.0, x/mod v0.41.0, grpc v1.83.2.
# 2026-10-22: klauspost/compress floor added at v1.18.7 for CVE-2026-63209
# (HIGH; cosign v3.1.3 pins v1.18.6). It failed `Scan: switchyard-api` on
# /usr/local/bin/cosign in run 39722393318, so the digests carrying enclii#833
# and #836 were not pinned. Verified locally: go get + go mod tidy + go build of
# cosign v3.1.3 succeed, and `go version -m` shows compress v1.18.7 with the
# other floors unchanged.
# 2026-10-28: go-jose/v4 floor added at v4.1.6 for CVE-2026-116587 /
# GHSA-mgcc-cww5-fp2q (HIGH: unbounded RSA JWK validation CPU use). The
# switchyard-api scan in run 40664640944 found v4.1.4 in BOTH runtime binaries;
# the API module and this independent cosign build must both carry the fix.
# 2026-11-09: x/net floor raised v0.60.0 -> v0.62.0 for CVE-2026-78661 (HIGH:
# golang.org/x/net/html DoS via crafted HTML). The switchyard-api scan of
# enclii#949's push build found x/net v0.60.0 in BOTH runtime binaries, so the
# digest carrying #949 was never pinned. x/net v0.62.0 requires x/text >=
# v0.43.0 (and x/crypto v0.58.0, x/sys v0.49.0, x/term v0.47.0, which `go get`
# raises on its own), so the x/text floor moves 0.42 -> 0.43; x/text v0.43.0
# still requires x/mod v0.41.0, so that floor is unchanged. Verified locally:
# go get + go mod tidy + go build of cosign v3.1.3 succeed, and `go version -m`
# shows x/net v0.62.0, x/text v0.43.0, x/mod v0.41.0, grpc v1.83.2,
# compress v1.18.7, go-jose/v4 v4.1.6.
# 2026-11-09: klauspost/compress floor raised v1.18.7 -> v1.20.2 for
# GO-2026-6865 (fixed 1.20.2). enclii#942 raised the API module to 1.20.2,
# but this independent cosign build still carried v1.18.7. compress v1.20.2
# needs Go >= 1.25 and raises no other floor. apps/roundhouse/Dockerfile
# carries the same floor set; tests/scripts/test_bundled_cosign_floors.py
# fails CI when the two drift or a floor drops below its fixed version.
# 2026-12-10: x/net floor raised v0.62.0 -> v0.64.0 for GO-2026-7052 /
# CVE-2026-97047 and GO-2026-7051 (HTTP/2 server; both fixed in x/net v0.64.0
# and in Go 1.26.12, which is why the builder image moved 1.26.11 -> 1.26.12
# in the same change). x/net v0.64.0 requires x/text >= v0.44.0, and both
# require x/mod >= v0.42.0 (`go get` rejects v0.41.0 by name), so those floors
# move 0.43 -> 0.44 and 0.41 -> 0.42. apps/roundhouse/Dockerfile
# carries the same floor set.
# 2026-12-12: go-openapi/swag/yamlutils floor added at v0.27.1 for
# CVE-2026-85280 (HIGH; cosign v3.1.3 carries v0.26.1). It failed
# `Scan: switchyard-api` on /usr/local/bin/cosign on main after enclii#1077 and
# #1078, so their digests were never pinned. apps/roundhouse/Dockerfile
# carries the same floor set.
RUN git clone --depth 1 -b "${COSIGN_VERSION}" https://github.com/sigstore/cosign /tmp/cosign-src && \
    cd /tmp/cosign-src && \
    go get golang.org/x/text@v0.44.0 google.golang.org/grpc@v1.83.2 golang.org/x/mod@v0.42.0 golang.org/x/net@v0.64.0 github.com/klauspost/compress@v1.20.2 github.com/go-jose/go-jose/v4@v4.1.6 github.com/go-openapi/swag/yamlutils@v0.27.1 && \
    go mod tidy && \
    CGO_ENABLED=0 go build -o /usr/local/bin/cosign ./cmd/cosign && \
    rm -rf /tmp/cosign-src

# Copy go.work and all module files first
COPY go.work ./
COPY apps/switchyard-api/go.mod apps/switchyard-api/go.sum ./apps/switchyard-api/
COPY packages/sdk-go/go.mod ./packages/sdk-go/
COPY packages/otel-go/go.mod packages/otel-go/go.sum ./packages/otel-go/

# Create stub directories for other modules referenced in go.work
RUN mkdir -p apps/reconcilers apps/roundhouse apps/waybill packages/cli && \
    echo 'module github.com/madfam/enclii/apps/reconcilers' > apps/reconcilers/go.mod && \
    echo 'go 1.24' >> apps/reconcilers/go.mod && \
    echo 'module github.com/madfam/enclii/apps/roundhouse' > apps/roundhouse/go.mod && \
    echo 'go 1.24' >> apps/roundhouse/go.mod && \
    echo 'module github.com/madfam/enclii/apps/waybill' > apps/waybill/go.mod && \
    echo 'go 1.24' >> apps/waybill/go.mod && \
    echo 'module github.com/madfam/enclii/packages/cli' > packages/cli/go.mod && \
    echo 'go 1.24' >> packages/cli/go.mod

# Download dependencies
WORKDIR /app/apps/switchyard-api
RUN go mod download

# Copy source code
WORKDIR /app
COPY apps/switchyard-api/ ./apps/switchyard-api/
COPY packages/sdk-go/ ./packages/sdk-go/
COPY packages/otel-go/ ./packages/otel-go/

# Build the application
WORKDIR /app/apps/switchyard-api
# The commit this image is built from, reported by /health/public. CI passes it to
# every image build under this name (ci.yml, "Prepare build args"); empty in a
# local build, where the field is left out.
ARG NEXT_PUBLIC_COMMIT_SHA=""
RUN CGO_ENABLED=0 GOOS=linux go build \
    -ldflags "-X github.com/madfam-org/enclii/apps/switchyard-api/internal/buildinfo.Commit=${NEXT_PUBLIC_COMMIT_SHA}" \
    -o /app/switchyard-api ./cmd/api

# Runtime base — everything the API needs in production. Production build
# execution is delegated to Roundhouse (ENCLII_BUILD_MODE=roundhouse in
# infra/k8s/components/environment/common.env and the production patch), so
# the published image does NOT carry the docker CLI or pack: those static
# binaries embed dependency trees (docker/docker, Go stdlib) whose
# HIGH/CRITICAL CVEs routinely have no released upstream fix (2026-07-11:
# CVE-2026-39822, Go stdlib 1.26.4/1.25.11) and kept tripping the RFC 0017
# digest-pin scan gate. The in-process build fallback (internal/builder,
# BUILD_MODE != roundhouse) needs a Docker socket that production never
# mounts — for local in-process builds use the `dev` target below.
FROM public.ecr.aws/docker/library/alpine:3.24 AS runtime-base

# Install required packages:
# - ca-certificates: for HTTPS connections
# - tzdata: for timezone support
# - wget: for health checks
# - git: for cloning repositories
# - curl: for release-download tooling (dev stage) and debugging
# apk upgrade first: pull the base image's pending 3.24.x security patches —
# the trivy gate blocks digest pins on fixable HIGH/CRITICAL CVEs in base
# packages (2026-07-10: CVE-2026-33630, c-ares via curl, fixed in 1.34.8-r0).
#
# APK_SECURITY_REFRESH busts the layer cache for this RUN. BuildKit keys the
# `apk upgrade` layer on the command string, so once it is cached a rebuild
# reuses it and keeps shipping the OLD package set even after the mirror
# publishes a fix — the scan then fails on a CVE the base already patched.
# Bump this date to force the upgrade to re-run against the current repo.
# 2026-08-29: CVE-2026-14456 (libssl3/libcrypto3 3.5.7-r0, fixed 3.5.8-r0).
# 2026-09-04: CVE-2026-66046 + CVE-2026-76641 (libexpat 2.8.3-r0, fixed
# 2.8.4-r0). libexpat is pulled in transitively by `git`.
# 2026-09-24: CVE-2026-93990 (libexpat 2.8.4-r0, fixed 2.8.5-r0; XML injection
# via malformed UTF-16). It failed `Scan: switchyard-api` on #625's push run
# 36056625981, so #625 never pinned.
# 2026-10-17: CVE-2026-77214 (libexpat 2.8.5-r0, fixed 2.9.0-r0; heap
# over-read in XML_ParseBuffer). It failed `Scan: switchyard-api` on #767's
# push run 39064455550, so #767 never pinned.
#
# 2026-09-04: the ARG was declared but NEVER expanded in the RUN below, so it
# busted nothing — BuildKit keys the layer on the literal command string, and
# a bare `ARG` that the command does not reference leaves that string
# unchanged. Every bump since the mechanism was introduced was a no-op, which
# is how 2.8.3-r0 kept shipping after v3.24 published 2.8.4-r0 and failed
# `Scan: switchyard-api` from run 33843611930 onward. The value is now echoed
# into the command so it genuinely participates in the cache key.
#
# The `libexpat>=2.10.0-r0` constraint is a belt-and-braces assertion: if the
# mirror ever serves a package set older than the fix, the build fails loudly
# here instead of silently producing an image the scan gate later rejects.
# 2026-10-26: CVE-2026-92392 affected curl/libcurl 8.22.0-r0 in both
# API/docs images. Alpine v3.24 main publishes the fix at 8.23.0-r0.
# Keep both hard floors and refresh the cached upgrade; no scan waiver.
# https://curl.se/docs/CVE-2026-92392.html
# https://secdb.alpinelinux.org/v3.24/main.json
# 2026-11-03: CVE-2026-117610 and CVE-2026-118370 blocked the #902 API
# image pin. Alpine v3.24 publishes libexpat 2.10.0-r0 for both runtime
# architectures; refresh the cached upgrade and require that fixed floor.
# https://pkgs.alpinelinux.org/package/v3.24/main/x86_64/libexpat
# 2026-11-12: CVE-2026-105437, CVE-2026-111760 and CVE-2026-114466 (git and
# git-init-template 2.54.0-r0, fixed 2.54.1-r0) fail `Scan: switchyard-api`
# on main from 2026-11-11, so no API image has pinned since (#963's run
# 43328543245 included). Alpine v3.24 main publishes 2.54.1-r0; refresh the
# cached upgrade and require that floor.
# https://pkgs.alpinelinux.org/packages?name=git-init-template&branch=v3.24
# 2026-12-17: CVE-2026-38754 (busybox, busybox-binsh and ssl_client
# 1.37.0-r32, fixed 1.37.0-r33; heap overflow in ash's ifsbreakup()) failed
# `Scan: switchyard-api` on #1104's push run 50165622711, so #1104 built and
# never pinned. Alpine v3.24 main serves 1.37.0-r35 for x86_64, the
# architecture CI builds; refreshing the cached upgrade picks it up.
# No hard floor this time: on the same day the aarch64 index still served
# 1.37.0-r32, so a `busybox>=1.37.0-r33` constraint would fail every arm64
# build until Alpine publishes it there. Add the floor once it does.
# https://secdb.alpinelinux.org/v3.24/main.json
ARG APK_SECURITY_REFRESH=2026-12-17
RUN echo "apk security refresh: ${APK_SECURITY_REFRESH}" && \
    apk --no-cache upgrade && \
    apk --no-cache add ca-certificates tzdata wget 'git>=2.54.1-r0' 'git-init-template>=2.54.1-r0' 'curl>=8.23.0-r0' 'libcurl>=8.23.0-r0' bash 'libexpat>=2.10.0-r0'

# Copy cosign (built from source in the builder stage) so the API can verify
# signed image digests before committing production GitOps pins from platform
# build callbacks.
COPY --from=builder /usr/local/bin/cosign /usr/local/bin/cosign

# Create non-root user for running the application
RUN addgroup -g 65532 nonroot && \
    adduser -u 65532 -G nonroot -s /bin/sh -D nonroot

WORKDIR /app

# Create build directories with proper permissions
RUN mkdir -p /tmp/enclii-builds /var/cache/enclii-buildpacks && \
    chown -R nonroot:nonroot /tmp/enclii-builds /var/cache/enclii-buildpacks

# Copy the binary from builder stage and set permissions
COPY --from=builder /app/switchyard-api .
RUN chmod +x /app/switchyard-api && chown nonroot:nonroot /app/switchyard-api

USER nonroot

EXPOSE 4200

# Port 4200 per PORT_ALLOCATION.md in solarpunk-foundry (Enclii block: 4200-4299)
HEALTHCHECK --interval=30s --timeout=10s --start-period=10s --retries=3 \
  CMD wget -q --spider http://localhost:4200/health || exit 1

CMD ["./switchyard-api"]

# Dev stage — adds the docker CLI + pack for in-process builds against a
# mounted Docker socket (docker-compose's `api` service targets this stage).
# Never published to GHCR and never scanned by CI.
FROM runtime-base AS dev

USER root

# Install Docker CLI from official releases (Alpine's docker-cli is too old)
# Required for building and pushing images via Docker socket mount
ENV DOCKER_VERSION=29.6.1
RUN curl -fsSL "https://download.docker.com/linux/static/stable/x86_64/docker-${DOCKER_VERSION}.tgz" | tar -xz -C /tmp \
    && mv /tmp/docker/docker /usr/local/bin/ \
    && rm -rf /tmp/docker

# Install Cloud Native Buildpacks pack CLI
ENV PACK_VERSION=0.40.7
RUN curl -sSL "https://github.com/buildpacks/pack/releases/download/v${PACK_VERSION}/pack-v${PACK_VERSION}-linux.tgz" | tar -xz -C /usr/local/bin

USER nonroot

# Final stage — the published image. Kept LAST (and empty) so both a bare
# `docker build` and CI's target-less build of this Dockerfile produce the
# slim production runtime without the docker/pack build tooling.
FROM runtime-base
