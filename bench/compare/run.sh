#!/usr/bin/env bash
# Benchmark pembanding KancilBase vs PocketBase vs Supabase (P3-F6). Lihat README.md.
#
#   PG_ADMIN_URL='postgres://postgres@127.0.0.1:5432/postgres?sslmode=disable' bench/compare/run.sh kancilbase pocketbase
#   SUPABASE=1 bench/compare/run.sh supabase        # butuh compose Supabase yang sudah jalan (lihat README)
#
# Argumen: daftar target (bawaan: kancilbase pocketbase). Variabel (semua opsional kecuali yang ditandai):
#   PG_ADMIN_URL   (wajib untuk kancilbase) Postgres tempat skrip boleh DROP/CREATE database cmp_kancil
#   RUNS=3         jumlah run per produk (angka di COMPARE.md = median antar-run)
#   OUT=bench/compare/out   folder hasil
#   KANCIL_BIN     binary kancil (bawaan: dibangun dengan scripts/build.sh dari checkout ini)
#   PB_BIN         binary PocketBase (bawaan: dibangun dari bench/compare/pocketbase dengan Go)
#   SB_DSN         DSN superuser Postgres Supabase (bawaan postgres://postgres:bench-postgres-password@127.0.0.1:54322/postgres)
#   SB_AUTH_URL / SB_REST_URL   (bawaan http://127.0.0.1:9999 dan http://127.0.0.1:3000)
#   EXTRA='-dur 3s -seq 50'    flag tambahan untuk comparebench (percobaan cepat; JANGAN dicatat sebagai hasil resmi)
set -euo pipefail

HERE="$(cd "$(dirname "$0")" && pwd)"
ROOT="$(cd "$HERE/../.." && pwd)"
# shellcheck disable=SC1091
source "$HERE/versions.env"

OUT="${OUT:-$HERE/out}"
RUNS="${RUNS:-3}"
EXTRA="${EXTRA:-}"
TARGETS=("$@")
[ ${#TARGETS[@]} -gt 0 ] || TARGETS=(kancilbase pocketbase)
WORK="$(mktemp -d)"
PIDS=()
cleanup() {
  for p in "${PIDS[@]:-}"; do [ -n "$p" ] && kill "$p" 2>/dev/null || true; done
  wait 2>/dev/null || true
  rm -rf "$WORK"
}
trap cleanup EXIT
mkdir -p "$OUT"

BENCH="$WORK/comparebench"
(cd "$ROOT" && go build -o "$BENCH" ./bench/cmd/comparebench)

wait_health() { # url
  for _ in $(seq 1 120); do curl -fs "$1" >/dev/null 2>&1 && return 0; sleep 0.25; done
  echo "tidak siap: $1" >&2; return 1
}
stop() { kill "$1" 2>/dev/null || true; wait "$1" 2>/dev/null || true; }
dburl() { # nama database → DSN dari PG_ADMIN_URL
  echo "$PG_ADMIN_URL" | sed -E "s#(/)[^/?]+(\?|$)#\1$1\2#"
}
PG_PROC='postgres=^(\S*/)?postgres( |:|$)'

run_kancilbase() { # nomor run
  : "${PG_ADMIN_URL:?PG_ADMIN_URL wajib untuk kancilbase}"
  if [ -z "${KANCIL_BIN:-}" ]; then
    KANCIL_BIN="$WORK/kancil"
    (cd "$ROOT" && OUT="$KANCIL_BIN" scripts/build.sh >&2)
  fi
  psql "$PG_ADMIN_URL" -qc "DROP DATABASE IF EXISTS cmp_kancil WITH (FORCE)" -c "CREATE DATABASE cmp_kancil" >/dev/null
  local dsn base=http://127.0.0.1:18090
  dsn="$(dburl cmp_kancil)"
  rm -rf "$WORK/kb" && mkdir -p "$WORK/kb"
  start() { # env
    (cd "$WORK/kb" && DATABASE_URL="$dsn" KANCIL_ENV="$1" KANCIL_WRITE_MIGRATIONS=false KANCIL_STORAGE_DIR="$WORK/kb/storage" \
      KANCIL_PUBLIC_URL="$base" exec "$KANCIL_BIN" serve --http 127.0.0.1:18090) >"$WORK/kancil-$1.log" 2>&1 &
    KPID=$!; PIDS+=("$KPID"); wait_health "$base/api/health"
  }
  # Skema dibuat di mode dev (production mengunci perubahan skema); pengukuran di mode production.
  start dev
  "$BENCH" -target kancilbase -base "$base" -phase setup $EXTRA
  stop "$KPID"
  start production
  "$BENCH" -target kancilbase -base "$base" -phase measure -label "KancilBase $(git -C "$ROOT" rev-parse --short HEAD 2>/dev/null || echo ?)" \
    -proc "kancil=^${KANCIL_BIN} serve" -proc "$PG_PROC" -out "$OUT/kancilbase-$1.json" $EXTRA
  stop "$KPID"
}

run_pocketbase() {
  if [ -z "${PB_BIN:-}" ]; then
    PB_BIN="$WORK/pocketbase"
    (cd "$HERE/pocketbase" && CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X github.com/pocketbase/pocketbase.Version=v${PB_VERSION}" -o "$PB_BIN" . >&2)
  fi
  rm -rf "$WORK/pb" && mkdir -p "$WORK/pb"
  "$PB_BIN" superuser upsert bench-admin@example.com bench-correct-horse-battery-9 --dir "$WORK/pb" >/dev/null 2>&1
  "$PB_BIN" serve --http 127.0.0.1:18092 --dir "$WORK/pb" >"$WORK/pb.log" 2>&1 &
  local pid=$!; PIDS+=("$pid")
  wait_health http://127.0.0.1:18092/api/health
  "$BENCH" -target pocketbase -base http://127.0.0.1:18092 -label "PocketBase $("$PB_BIN" --version)" \
    -proc "pocketbase=^${PB_BIN} serve" -out "$OUT/pocketbase-$1.json" $EXTRA
  stop "$pid"
}

run_supabase() {
  local auth="${SB_AUTH_URL:-http://127.0.0.1:9999}" rest="${SB_REST_URL:-http://127.0.0.1:3000}"
  local dsn="${SB_DSN:-postgres://postgres:bench-postgres-password@127.0.0.1:54322/postgres?sslmode=disable}"
  wait_health "$auth/health"
  "$BENCH" -target supabase -auth-base "$auth" -rest-base "$rest" -pg-dsn "$dsn" \
    -label "Supabase: ${SUPABASE_AUTH_IMAGE}, ${SUPABASE_REST_IMAGE}, ${SUPABASE_DB_IMAGE}" \
    -proc 'gotrue=^/usr/local/bin/auth( |$)' -proc 'postgrest=^postgrest( |$)' -proc "$PG_PROC" -out "$OUT/supabase-$1.json" $EXTRA
}

for t in "${TARGETS[@]}"; do
  for n in $(seq 1 "$RUNS"); do
    echo "=== $t, run $n/$RUNS ===" >&2
    "run_$t" "$n"
  done
done

"$BENCH" -render "$OUT/*.json" > "$OUT/tables.md"
echo "Tabel: $OUT/tables.md" >&2
