#!/usr/bin/env bash
# Gate rilis: ukur binary kancil yang SUDAH dibangun (scripts/build.sh, UI tertanam) dan gagal bila melewati
# ambang di .github/release-gate.env. Yang diperiksa: ukuran binary, waktu startup, RAM idle.
# (Ukuran UI gzip diperiksa langkah lain di workflow lewat ui/scripts/check-size.mjs.)
#
# Pemakaian:
#   DATABASE_URL=postgres://… .github/scripts/release-gate.sh <path-binary>
#
# DATABASE_URL harus menunjuk Postgres yang boleh dipakai bebas oleh gate (di CI: service container baru).
# Start pertama dianggap "dingin" hanya bila database memang kosong; lokal, pakai database kosong untuk
# angka yang sebanding. Hasil ditulis ke stdout dan $GITHUB_STEP_SUMMARY.
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
# shellcheck source=../release-gate.env
. "$here/../release-gate.env"

bin="${1:?pemakaian: release-gate.sh <path-binary>}"
: "${DATABASE_URL:?DATABASE_URL wajib diisi (Postgres khusus gate)}"
port="${GATE_PORT:-18090}"
[ -x "$bin" ] || { echo "binary $bin tidak ada atau tidak bisa dijalankan" >&2; exit 2; }
bin="$(cd "$(dirname "$bin")" && pwd)/$(basename "$bin")" # absolut: serve dijalankan dari folder kerja sementara

work="$(mktemp -d)"
pid=""
cleanup() {
  [ -n "$pid" ] && kill "$pid" 2>/dev/null && wait "$pid" 2>/dev/null || true
  rm -rf "$work"
}
trap cleanup EXIT

now_ms() { echo $(( $(date +%s%N) / 1000000 )); }
rss_kb() { awk '/^VmRSS:/ {print $2}' "/proc/$1/status"; }

# start_server <label>: menjalankan serve dan mengembalikan (lewat START_MS) waktu sampai /api/health 200.
start_server() {
  local label="$1" t0 t
  : > "$work/$label.log"
  t0="$(now_ms)"
  (cd "$work" && KANCIL_ENV=production KANCIL_PUBLIC_URL="http://127.0.0.1:$port" \
    exec "$bin" serve --http "127.0.0.1:$port" >> "$work/$label.log" 2>&1) &
  pid=$!
  for _ in $(seq 1 6000); do # sampai ±30 detik
    if curl -fsS -o /dev/null --max-time 1 "http://127.0.0.1:$port/api/health" 2>/dev/null; then
      START_MS=$(( $(now_ms) - t0 ))
      return 0
    fi
    if ! kill -0 "$pid" 2>/dev/null; then
      echo "server berhenti sebelum siap ($label):" >&2; cat "$work/$label.log" >&2; pid=""; return 1
    fi
    sleep 0.005
  done
  echo "server tidak siap dalam 30 detik ($label):" >&2; cat "$work/$label.log" >&2
  return 1
}

stop_server() {
  [ -n "$pid" ] || return 0
  kill -TERM "$pid" 2>/dev/null || true
  for _ in $(seq 1 600); do kill -0 "$pid" 2>/dev/null || break; sleep 0.05; done
  kill -KILL "$pid" 2>/dev/null || true
  wait "$pid" 2>/dev/null || true
  pid=""
}

export DATABASE_URL
fail=0

# 1. Ukuran binary
size="$(stat -c %s "$bin")"
size_ok=1; [ "$size" -lt "$MAX_BINARY_BYTES" ] || { size_ok=0; fail=1; }

# 2. Startup: satu start dingin + STARTUP_RUNS start warm.
start_server cold; cold_ms="$START_MS"; stop_server
warm=()
for i in $(seq 1 "$STARTUP_RUNS"); do
  start_server "warm$i"; warm+=("$START_MS"); stop_server
done
median_ms="$(printf '%s\n' "${warm[@]}" | sort -n | awk '{a[NR]=$1} END {print a[int((NR+1)/2)]}')"
max_warm_ms="$(printf '%s\n' "${warm[@]}" | sort -n | tail -1)"
startup_ok=1
{ [ "$cold_ms" -lt "$MAX_STARTUP_MS" ] && [ "$median_ms" -lt "$MAX_STARTUP_MS" ]; } || { startup_ok=0; fail=1; }

# 3. RAM idle: tanpa trafik apa pun selain polling health saat start.
start_server idle
sleep "$IDLE_SECONDS"
rss="$(rss_kb "$pid")"; hwm="$(awk '/^VmHWM:/ {print $2}' "/proc/$pid/status")"
stop_server
rss_bytes=$(( rss * 1024 )); max_rss_bytes=$(( MAX_IDLE_RSS_MB * 1000000 ))
idle_ok=1; [ "$rss_bytes" -lt "$max_rss_bytes" ] || { idle_ok=0; fail=1; }

mark() { [ "$1" = 1 ] && echo "✅ lulus" || echo "❌ GAGAL"; }
mb() { awk -v b="$1" 'BEGIN { printf "%.2f", b / 1000000 }'; }
out="## Gate rilis

| Metrik | Hasil | Ambang | Status |
| --- | ---: | ---: | --- |
| Ukuran binary | $(mb "$size") MB ($size byte) | < $(mb "$MAX_BINARY_BYTES") MB | $(mark "$size_ok") |
| Startup dingin (database kosong) | ${cold_ms} ms | < ${MAX_STARTUP_MS} ms | $(mark "$([ "$cold_ms" -lt "$MAX_STARTUP_MS" ] && echo 1 || echo 0)") |
| Startup warm (median ${STARTUP_RUNS} start, maks ${max_warm_ms} ms) | ${median_ms} ms | < ${MAX_STARTUP_MS} ms | $(mark "$([ "$median_ms" -lt "$MAX_STARTUP_MS" ] && echo 1 || echo 0)") |
| RAM idle (RSS ${IDLE_SECONDS} detik setelah start; puncak $(mb $(( hwm * 1024 ))) MB) | $(mb "$rss_bytes") MB | < ${MAX_IDLE_RSS_MB} MB | $(mark "$idle_ok") |

Catatan: gate memakai jeda idle ${IDLE_SECONDS} detik dan database hampir kosong supaya cepat. Angka resmi (idle 5 menit, 1.000 record, latency, throughput) ada di \`bench/RESULTS.md\` dan dijalankan lewat \`make -C bench all\` atau workflow Benchmark. Ambang diatur di \`.github/release-gate.env\`.
"
printf '%s\n' "$out"
if [ -n "${GITHUB_STEP_SUMMARY:-}" ]; then printf '%s\n' "$out" >> "$GITHUB_STEP_SUMMARY"; fi
if [ "$fail" -ne 0 ]; then echo "Gate rilis GAGAL: lihat tabel di atas." >&2; fi
exit "$fail"
