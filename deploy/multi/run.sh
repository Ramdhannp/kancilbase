#!/usr/bin/env bash
# Uji multi-instance end-to-end dengan Docker Compose (P3-D3): Postgres + server S3 + 2 instance + nginx.
#
#   deploy/multi/run.sh            # bangun image, naikkan stack, jalankan semua skenario, turunkan stack
#   KEEP=1 deploy/multi/run.sh     # biarkan stack menyala setelah selesai (debug)
#
# Skenario `migrate up` bersamaan dijalankan di sini; sisanya oleh deploy/multi/e2e. Hasil: $OUT (bawaan bench/out/multi)
# dan $GITHUB_STEP_SUMMARY. Keluar dengan kode ≠ 0 bila ada skenario gagal.
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
root="$(cd "$here/../.." && pwd)"
out="${OUT:-$root/bench/out/multi}"
mkdir -p "$out"
dc() { docker compose -f "$here/docker-compose.yml" "$@"; }
summary() { if [ -n "${GITHUB_STEP_SUMMARY:-}" ]; then cat >> "$GITHUB_STEP_SUMMARY"; else cat > /dev/null; fi; }

cleanup() {
  rc=$?
  dc logs --no-color > "$out/compose.log" 2>&1 || true
  if [ -z "${KEEP:-}" ]; then dc --profile tools down -v --remove-orphans >/dev/null 2>&1 || true; fi
  exit $rc
}
trap cleanup EXIT

dc --profile tools down -v --remove-orphans >/dev/null 2>&1 || true
dc build kancil-a
# Postgres + server S3 dulu; instance dinaikkan SETELAH migrate bersamaan agar skenario itu murni dua proses migrate.
dc up -d --wait postgres
dc up -d s3
for _ in $(seq 1 90); do curl -fsS -o /dev/null http://127.0.0.1:9090/ 2>/dev/null && break; sleep 1; done
curl -fsS -o /dev/null http://127.0.0.1:9090/ || { echo "server S3 tidak siap"; exit 1; }

# 1. migrate up bersamaan dari dua container: keduanya sukses, file proyek dijalankan tepat sekali.
echo "== migrate up bersamaan"
( dc run --rm -T migrate > "$out/migrate-a.log" 2>&1; echo $? > "$out/rc-a" ) &
( dc run --rm -T migrate > "$out/migrate-b.log" 2>&1; echo $? > "$out/rc-b" ) &
wait
[ "$(cat "$out/rc-a")" = 0 ] && [ "$(cat "$out/rc-b")" = 0 ] || { echo "migrate up bersamaan GAGAL"; cat "$out"/migrate-*.log; exit 1; }
n="$(dc exec -T postgres psql -U kancil -d kancil -tA -c "SELECT count(*) FROM _migrations WHERE file LIKE '%multi_probe%'")"
ran="$(cat "$out"/migrate-a.log "$out"/migrate-b.log | grep -c '^✓ 20260101000000_multi_probe.sql' || true)"
msg="migrate up bersamaan: kedua container exit 0; multi_probe tercatat ${n} kali, dijalankan oleh ${ran} proses (ingin 1 dan 1)"
echo "$msg"
[ "$n" = 1 ] && [ "$ran" = 1 ] || { echo "GAGAL"; exit 1; }

echo "== naikkan dua instance + nginx"
dc up -d --wait kancil-a kancil-b nginx

echo "== e2e"
cd "$root"
set +e
go run ./deploy/multi/e2e -a http://127.0.0.1:8091 -b http://127.0.0.1:8092 -lb http://127.0.0.1:8080 \
  -db 'postgres://kancil:kancil-multi@127.0.0.1:55432/kancil?sslmode=disable' \
  -mock-listen 0.0.0.0:9999 -mock-host host.docker.internal -s3 -s3-admin 127.0.0.1:9090 -s3-endpoint http://s3:9090 -out "$out/e2e.md"
rc=$?
set -e
{
  echo "## Uji multi-instance (2 instance + nginx + Postgres + S3)"
  echo
  echo "- $msg"
  echo
  cat "$out/e2e.md" 2>/dev/null || true
} | tee "$out/summary.md" | summary
exit $rc
