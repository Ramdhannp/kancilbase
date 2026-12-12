#!/usr/bin/env bash
# Uji `docker compose up` (P3-G2, jalur quickstart A): membangun dan menjalankan docker-compose.yml,
# menunggu /api/health, membuat superuser lewat CLI di dalam container, membuat collection + field +
# record lewat API, lalu `docker compose down -v`.
#
# Pemakaian (dari akar repo, butuh docker compose, curl, jq):
#   scripts/compose-smoke.sh
#
# Variabel (opsional):
#   KANCIL_SMOKE_PORT   port host untuk 8090 (bawaan 8090; compose memetakan port tetap 8090)
#   SKIP_BUILD=1        jangan pakai --build (image kancilbase:local sudah ada)
#   KEEP=1              jangan `down -v` di akhir (untuk debugging)
#   TIMEOUT_SECONDS     batas tunggu health (bawaan 180)
#
# Log container dicetak bila ada langkah gagal. Hasil ringkas ditulis ke $GITHUB_STEP_SUMMARY.
set -euo pipefail

cd "$(dirname "$0")/.."

base="http://localhost:${KANCIL_SMOKE_PORT:-8090}"
timeout_s="${TIMEOUT_SECONDS:-180}"
email="admin@contoh.id"
password="rahasia-compose-123"
compose=(docker compose)

for tool in docker curl jq; do
  command -v "$tool" >/dev/null || { echo "$tool tidak ditemukan" >&2; exit 2; }
done

# Folder yang di-mount ke container (mode dev menulis file migrasi ke migrations/). Container berjalan sebagai
# uid 1000 secara bawaan; pada mesin dengan uid lain (runner CI = 1001) compose memakai KANCIL_UID/KANCIL_GID.
export KANCIL_UID="${KANCIL_UID:-$(id -u)}"
export KANCIL_GID="${KANCIL_GID:-$(id -g)}"

rows=()
step() { rows+=("| $1 | $2 |"); echo "✓ $1: $2"; }
fail() {
  echo "::error::$*" >&2
  echo "--- docker compose ps -a" >&2
  "${compose[@]}" ps -a >&2 || true
  echo "--- docker compose logs" >&2
  "${compose[@]}" logs --no-color --tail=200 >&2 || true
  exit 1
}

down_done=""
cleanup() {
  code=$?
  if [ "${KEEP:-}" != "1" ] && [ -z "$down_done" ]; then
    "${compose[@]}" down -v --remove-orphans >/dev/null 2>&1 || true
  fi
  # Migrasi yang ditulis mode dev ke ./migrations adalah artefak uji, bukan bagian repo.
  [ "${KEEP:-}" = "1" ] || git clean -fdq -- migrations kb_hooks 2>/dev/null || true
  rm -f "$tmp_body"
  if [ -n "${GITHUB_STEP_SUMMARY:-}" ] && [ "${#rows[@]}" -gt 0 ]; then
    {
      echo "### docker compose smoke"
      echo
      echo "| Langkah | Hasil |"
      echo "| --- | --- |"
      printf '%s\n' "${rows[@]}"
      [ "$code" -eq 0 ] || echo "| **GAGAL** | lihat log job |"
    } >> "$GITHUB_STEP_SUMMARY"
  fi
  exit "$code"
}
tmp_body="$(mktemp)"
trap cleanup EXIT

# jreq <metode> <path> [json] [token]: mencetak badan respons; gagal bila status bukan 2xx.
jreq() {
  local method="$1" path="$2" data="${3:-}" token="${4:-}" args=(-sS -o "$tmp_body" -w '%{http_code}' -X "$1")
  [ -n "$data" ] && args+=(-H 'Content-Type: application/json' -d "$data")
  [ -n "$token" ] && args+=(-H "Authorization: Bearer $token")
  local code; code="$(curl "${args[@]}" "$base$path")" || fail "curl $method $path gagal"
  cat "$tmp_body"
  case "$code" in 2??) return 0 ;; *) echo "HTTP $code dari $method $path: $(cat "$tmp_body")" >&2; return 1 ;; esac
}
# 1. Bangun dan jalankan (db + migrate sekali jalan + kancil).
if [ "${SKIP_BUILD:-}" = "1" ]; then
  "${compose[@]}" up -d || fail "docker compose up gagal"
else
  "${compose[@]}" up -d --build || fail "docker compose up --build gagal"
fi
step "docker compose up -d --build" "db, migrate, kancil berjalan"

# 2. Tunggu /api/health, lalu status healthy dari healthcheck compose.
deadline=$(( $(date +%s) + timeout_s ))
until curl -fsS -o /dev/null --max-time 2 "$base/api/health" 2>/dev/null; do
  [ "$(date +%s)" -lt "$deadline" ] || fail "/api/health tidak OK dalam ${timeout_s} detik"
  sleep 1
done
step "GET /api/health" "200 OK"
until [ "$("${compose[@]}" ps kancil --format '{{.Health}}')" = "healthy" ]; do
  [ "$(date +%s)" -lt "$deadline" ] || fail "service kancil tidak healthy dalam ${timeout_s} detik"
  sleep 1
done
ready="$(curl -fsS "$base/api/health?ready=1")" || fail "/api/health?ready=1 tidak OK"
step "healthcheck compose" "db dan kancil healthy; readiness $(echo "$ready" | jq -c .)"

# 3. Superuser lewat CLI di container (password lewat stdin).
printf '%s\n' "$password" | "${compose[@]}" exec -T kancil kancil superuser create --email "$email" --password-stdin \
  || fail "kancil superuser create gagal"
step "kancil superuser create (di container)" "$email"

# 4. Login, lalu collection + field + rule + record lewat API.
token="$(jreq POST /api/collections/_superusers/auth-with-password \
  "$(jq -nc --arg e "$email" --arg p "$password" '{identity:$e,password:$p}')" | jq -r .token)" || fail "login superuser gagal"
[ -n "$token" ] && [ "$token" != "null" ] || fail "login superuser tidak mengembalikan token"
jreq POST /api/admin/collections '{"name":"posts"}' "$token" >/dev/null || fail "buat collection gagal"
jreq POST /api/admin/collections/posts/fields '{"name":"title","type":"text","required":true}' "$token" >/dev/null || fail "buat field gagal"
jreq PATCH /api/admin/collections/posts/rules '{"rules":{"list":"@public","view":"@public"}}' "$token" >/dev/null || fail "atur rule gagal"
step "buat collection posts + field + rule" "lewat /api/admin/*"

rec="$(jreq POST /api/collections/posts/records '{"title":"Halo dari compose"}' "$token")" || fail "buat record gagal"
id="$(echo "$rec" | jq -r .id)"
[ -n "$id" ] && [ "$id" != "null" ] || fail "record tanpa id: $rec"
list="$(jreq GET /api/collections/posts/records)" || fail "list record anonim gagal"
[ "$(echo "$list" | jq -r '.items[0].title')" = "Halo dari compose" ] || fail "record tidak terbaca: $list"
step "buat dan baca record" "id $id; list anonim → \"Halo dari compose\""

# 5. Mode dev menulis migrasi ke ./migrations (bind mount) — bukti volume bisa ditulis container.
n="$(find migrations -maxdepth 1 -name '*.sql' | wc -l)"
[ "$n" -ge 1 ] || fail "tidak ada file migrasi di ./migrations (bind mount tidak bisa ditulis container?)"
step "file migrasi di ./migrations" "$n berkas"

# 6. down -v: container, jaringan, dan volume data (pgdata) harus hilang.
"${compose[@]}" down -v --remove-orphans >/dev/null 2>&1 || fail "docker compose down -v gagal"
down_done=1
if docker volume ls -q | grep -q 'pgdata$'; then fail "volume pgdata masih ada setelah down -v"; fi
step "docker compose down -v" "container dan volume dihapus"
echo "Semua langkah lulus."
