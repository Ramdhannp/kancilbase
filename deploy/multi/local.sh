#!/usr/bin/env bash
# Uji multi-instance TANPA Docker: dua proses `kancil serve` (A, B) berbagi satu Postgres kosong dan folder proyek yang sama
# (deploy/multi/project). Tanpa nginx dan server S3, jadi skenario LB dan S3 dilewati; sisanya identik dengan CI (run.sh).
#
#   MULTI_DATABASE_URL='postgres://user:pass@localhost:5432/kbmulti?sslmode=disable' deploy/multi/local.sh ./kancil
#
# MULTI_DATABASE_URL harus Postgres KOSONG khusus uji ini (schema public dihapus saat mulai).
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
root="$(cd "$here/../.." && pwd)"
bin="$(cd "$(dirname "${1:?pemakaian: local.sh <binary kancil>}")" && pwd)/$(basename "$1")"
: "${MULTI_DATABASE_URL:?isi MULTI_DATABASE_URL dengan Postgres KOSONG khusus uji}"
out="${OUT:-$root/bench/out/multi}"
mkdir -p "$out"
work="$(mktemp -d)"
pids=()
cleanup() { for p in "${pids[@]}"; do kill "$p" 2>/dev/null || true; done; wait 2>/dev/null || true; rm -rf "$work"; }
trap cleanup EXIT

PGOPTIONS='-c client_min_messages=warning' psql "$MULTI_DATABASE_URL" -v ON_ERROR_STOP=1 -q -c 'DROP SCHEMA public CASCADE; CREATE SCHEMA public' >/dev/null
export DATABASE_URL="$MULTI_DATABASE_URL" KANCIL_ENV=production
export KANCIL_MIGRATIONS_DIR="$here/project/migrations" KANCIL_HOOKS_DIR="$here/project/kb_hooks"

# 1. migrate up bersamaan dari dua proses: keduanya sukses, file dijalankan tepat sekali.
( cd "$work" && "$bin" migrate up --yes >"$out/migrate-a.log" 2>&1; echo $? >"$work/rc-a" ) &
( cd "$work" && "$bin" migrate up --yes >"$out/migrate-b.log" 2>&1; echo $? >"$work/rc-b" ) &
wait
[ "$(cat "$work/rc-a")" = 0 ] && [ "$(cat "$work/rc-b")" = 0 ] || { echo "migrate up bersamaan GAGAL"; cat "$out"/migrate-*.log; exit 1; }
n="$(psql "$MULTI_DATABASE_URL" -tA -c "SELECT count(*) FROM _migrations WHERE file LIKE '%multi_probe%'")"
ran="$(cat "$out"/migrate-a.log "$out"/migrate-b.log | grep -c '^✓ 20260101000000_multi_probe.sql' || true)"
echo "migrate up bersamaan: kedua proses exit 0; _migrations memuat multi_probe ${n} kali, dijalankan oleh ${ran} proses (ingin 1 dan 1)"
[ "$n" = 1 ] && [ "$ran" = 1 ] || { echo "GAGAL"; exit 1; }

start() { # nama port
  local d="$work/$1"; mkdir -p "$d"
  ( cd "$d" && KANCIL_PUBLIC_URL="http://127.0.0.1:$2" KANCIL_STORAGE_DIR="$d/storage" exec "$bin" serve --http "127.0.0.1:$2" >"$out/instance-$1.log" 2>&1 ) &
  pids+=("$!")
}
start a "${PORT_A:-18091}"; start b "${PORT_B:-18092}"
for p in "${PORT_A:-18091}" "${PORT_B:-18092}"; do
  for _ in $(seq 1 100); do curl -fsS -o /dev/null "http://127.0.0.1:$p/api/health" 2>/dev/null && break; sleep 0.2; done
done

cd "$root"
go run ./deploy/multi/e2e -a "http://127.0.0.1:${PORT_A:-18091}" -b "http://127.0.0.1:${PORT_B:-18092}" \
  -db "$MULTI_DATABASE_URL" -mock-listen 127.0.0.1:0 -mock-host 127.0.0.1 -skip lb "${@:2}" -out "$out/e2e.md"
