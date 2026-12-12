# syntax=docker/dockerfile:1
# Image KancilBase: satu binary statis + folder migrations. Build:
#   docker build -t kancilbase --build-arg VERSION=v0.1.0 .
#
# Dua cara mendapat binary, satu runtime yang sama (stage "runtime"):
#   - bawaan (stage terakhir): dibangun dari source di stage "ui" + "build" di atas.
#   - --target release: dipakai GoReleaser (.goreleaser.yaml). Binary 5 platform dibangun pipeline
#     rilis (scripts/build.sh flag yang sama), lalu hanya disalin ke runtime ini per platform.

# 1) Admin UI (Vite). Hasilnya di-gzip per berkas (scripts/embed.mjs) ke /out/dist, lalu di-embed
#    binary lewat internal/webui/dist.
FROM node:22-alpine AS ui
WORKDIR /src/ui
COPY ui/package.json ui/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY ui/ ./
RUN npm run build && node scripts/embed.mjs /out/dist

# 2) Binary Go statis (tanpa cgo), jadi bisa jalan di image runtime minimal.
FROM golang:1.25-alpine AS build
WORKDIR /src
ENV GOTOOLCHAIN=local
# scripts/build.sh butuh bash (image alpine hanya membawa ash).
RUN apk add --no-cache bash
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ cmd/
COPY internal/ internal/
COPY scripts/ scripts/
COPY --from=ui /out/dist internal/webui/dist
ARG VERSION=dev
ARG COMMIT=
ARG DATE=
# Flag rilis (CGO_ENABLED=0, -trimpath, -s -w, penghemat ukuran) didefinisikan di scripts/build.sh.
# Tambahkan --build-arg MINIMAL=1 untuk build tanpa esbuild (file .ts di kb_hooks/ ditolak).
ARG MINIMAL=
RUN VERSION="${VERSION}" COMMIT="${COMMIT}" DATE="${DATE}" MINIMAL="${MINIMAL}" OUT=/out/kancil scripts/build.sh

# 3) Runtime: alpine kecil + sertifikat CA (OAuth2 ke Google/GitHub) + wget untuk healthcheck.
FROM alpine:3.20 AS runtime
RUN apk add --no-cache ca-certificates tzdata \
 && addgroup -S -g 1000 kancil && adduser -S -D -H -u 1000 -G kancil kancil \
 && mkdir -p /app/migrations /app/kb_hooks && chown -R kancil:kancil /app
WORKDIR /app
# Image proyek menambahkan migrasinya sendiri (lihat site/id/production/docker.md):
#   FROM kancilbase
#   COPY --chown=kancil:kancil migrations/ /app/migrations/
USER kancil
ENV KANCIL_HTTP=:8090 \
    KANCIL_MIGRATIONS_DIR=/app/migrations \
    KANCIL_HOOKS_DIR=/app/kb_hooks
EXPOSE 8090
HEALTHCHECK --interval=10s --timeout=3s --start-period=10s --retries=3 \
  CMD wget -q -O /dev/null http://127.0.0.1:8090/api/health || exit 1
ENTRYPOINT ["kancil"]
CMD ["serve"]

# 4a) Target "release" (GoReleaser): binary sudah dibangun per platform, konteks build-nya berisi
#     <os>/<arch>/kancil. Stage "ui" dan "build" tidak ikut dijalankan untuk target ini.
FROM runtime AS release
ARG TARGETPLATFORM
COPY ${TARGETPLATFORM}/kancil /usr/local/bin/kancil

# 4b) Bawaan (stage terakhir): binary dari stage "build" di atas.
FROM runtime
COPY --from=build /out/kancil /usr/local/bin/kancil
