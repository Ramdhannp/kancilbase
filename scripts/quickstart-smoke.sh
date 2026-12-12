#!/usr/bin/env bash
# Uji asap quickstart di lingkungan bersih (P3-G4, PRD V01-20: quickstart < 5 menit).
#
# Mengikuti site/guide/quickstart.md (Jalur B, `kancil dev`) dari binary sampai record pertama:
#   1. Siapkan binary: artefak rilis bila URL/versi diberikan, selain itu build lokal (bawaan:
#      UI tertanam lewat `npm run build:embed` + scripts/build.sh).
#   2. Jalankan `kancil dev` (Postgres tertanam) di folder proyek KOSONG dengan HOME bersih, lalu
#      tunggu sampai /api/health?ready=1 menjawab.
#   3. Jalankan langkah 1–4 quickstart lewat Playwright di admin UI tertanam
#      (ui/e2e-quickstart/quickstart.spec.ts): setup superuser → collection → rule → record.
#   4. Catat waktu tiap langkah. Unduhan Postgres pertama dicatat terpisah dan TIDAK dihitung ke
#      anggaran waktu.
#
# Total yang dibandingkan dengan anggaran = persiapan binary + `kancil dev` siap (tanpa unduhan
# Postgres) + empat langkah admin UI. Overhead alat uji (npm ci untuk Playwright pada mode rilis,
# peluncuran Chromium) dilaporkan terpisah dan tidak dihitung: pengguna nyata sudah punya browser.
#
# Prasyarat: bash, curl, node 22+ (Playwright), Chromium untuk Playwright
# (`cd ui && npx playwright install --with-deps chromium`), dan, untuk build lokal, Go sesuai go.mod.
# Harus dijalankan sebagai user biasa: Postgres menolak berjalan sebagai root.
#
# Variabel (semua opsional):
#   QUICKSTART_BIN                 path binary kancil yang sudah ada (tanpa build/unduh)
#   QUICKSTART_BINARY_URL          URL artefak rilis: .tar.gz, .zip, atau binary mentah
#   QUICKSTART_VERSION             versi rilis (mis. v0.5.0); URL dibentuk dari QUICKSTART_RELEASE_URL_TEMPLATE
#   QUICKSTART_RELEASE_URL_TEMPLATE  pola URL; {version}, {tag}, {os}, {arch} diganti. Bawaan memakai
#                                  nama arsip bawaan GoReleaser (belum diverifikasi sampai #190 rilis)
#   QUICKSTART_SHA256              sha256 artefak (diperiksa bila diisi)
#   QUICKSTART_BUDGET_SECONDS      anggaran total (bawaan 300)
#   QUICKSTART_PORT                port server (bawaan: bawaan kancil dev, 8090 seperti di panduan)
#   QUICKSTART_HOME                HOME untuk proses kancil dev (bawaan: folder bersih → Postgres
#                                  diunduh ulang dan dicatat terpisah; isi untuk memakai cache)
#   QUICKSTART_REPORT              path berkas laporan markdown (selain stdout dan $GITHUB_STEP_SUMMARY)
#   QUICKSTART_KEEP=1              jangan hapus folder kerja (untuk debugging)
#   E2E_CHROMIUM                   path Chromium bila bukan bawaan Playwright
set -euo pipefail

root="$(cd "$(dirname "$0")/.." && pwd)"
budget_s="${QUICKSTART_BUDGET_SECONDS:-300}"

die() { echo "quickstart-smoke: $*" >&2; exit 2; }
now_ms() { echo $(( $(date +%s%N) / 1000000 )); }
fmt_s() { awk -v ms="$1" 'BEGIN { printf "%.1f", ms / 1000 }'; }

[ "$(id -u)" -ne 0 ] || die "jangan jalankan sebagai root: Postgres tertanam menolak berjalan sebagai root. Pakai user biasa."
for tool in curl node npm; do
  command -v "$tool" >/dev/null || die "$tool tidak ditemukan"
done

work="$(mktemp -d)"
pid=""
cleanup() {
  local rc=$?
  if [ -n "$pid" ] && kill -0 "$pid" 2>/dev/null; then
    kill -TERM "$pid" 2>/dev/null || true
    # kancil dev menghentikan Postgres tertanam saat menerima SIGTERM; beri waktu.
    for _ in $(seq 1 300); do kill -0 "$pid" 2>/dev/null || break; sleep 0.1; done
    kill -KILL "$pid" 2>/dev/null || true
    wait "$pid" 2>/dev/null || true
  fi
  # Sisa Postgres yatim (bila kancil mati paksa): hentikan hanya yang memakai folder data kita.
  if [ -f "$work/project/kb_data/postgres/postmaster.pid" ]; then
    pgpid="$(head -1 "$work/project/kb_data/postgres/postmaster.pid" 2>/dev/null || true)"
    [ -z "$pgpid" ] || kill -TERM "$pgpid" 2>/dev/null || true
  fi
  if [ "${QUICKSTART_KEEP:-}" = "1" ]; then
    echo "quickstart-smoke: folder kerja dipertahankan: $work" >&2
  else
    rm -rf "$work"
  fi
  exit "$rc"
}
trap cleanup EXIT

mkdir -p "$work/project" "$work/out" "$work/bin"
log="$work/dev.log"
timings_json="$work/out/ui-timings.json"
: > "$log"

# rows: "nama<TAB>milidetik<TAB>hitung" (hitung = 1 masuk anggaran, 0 tidak)
rows=()
add_row() { rows+=("$1"$'\t'"$2"$'\t'"$3"); }

# --- 1. Binary --------------------------------------------------------------------------------
mode="build"
url="${QUICKSTART_BINARY_URL:-}"
if [ -z "$url" ] && [ -n "${QUICKSTART_VERSION:-}" ]; then
  tag="${QUICKSTART_VERSION}"
  case "$(uname -s)" in Linux) os=linux ;; Darwin) os=darwin ;; *) die "OS $(uname -s) belum didukung skrip ini" ;; esac
  case "$(uname -m)" in x86_64 | amd64) arch=amd64 ;; aarch64 | arm64) arch=arm64 ;; *) die "arsitektur $(uname -m) belum didukung skrip ini" ;; esac
  default_tmpl='https://github.com/Ramdhannp/kancilbase/releases/download/{tag}/kancil_{version}_{os}_{arch}.tar.gz'
  tmpl="${QUICKSTART_RELEASE_URL_TEMPLATE:-$default_tmpl}"
  url="${tmpl//\{tag\}/$tag}"; url="${url//\{version\}/${tag#v}}"; url="${url//\{os\}/$os}"; url="${url//\{arch\}/$arch}"
fi

t0="$(now_ms)"
if [ -n "${QUICKSTART_BIN:-}" ]; then
  mode="binary yang diberikan"
  [ -x "$QUICKSTART_BIN" ] || die "QUICKSTART_BIN=$QUICKSTART_BIN tidak ada atau tidak bisa dijalankan"
  bin="$(cd "$(dirname "$QUICKSTART_BIN")" && pwd)/$(basename "$QUICKSTART_BIN")"
  add_row "Binary: dipakai apa adanya" 0 1
elif [ -n "$url" ]; then
  mode="artefak rilis"
  echo "==> Mengunduh artefak rilis: $url"
  curl -fsSL --retry 3 --retry-delay 2 -o "$work/artefak" "$url" || die "gagal mengunduh $url"
  if [ -n "${QUICKSTART_SHA256:-}" ]; then
    echo "${QUICKSTART_SHA256}  $work/artefak" | sha256sum -c - >/dev/null || die "sha256 artefak tidak cocok"
  fi
  case "$url" in
    *.tar.gz | *.tgz) tar -xzf "$work/artefak" -C "$work/bin" ;;
    *.zip) command -v unzip >/dev/null || die "unzip tidak ditemukan"; unzip -q "$work/artefak" -d "$work/bin" ;;
    *) install -m 0755 "$work/artefak" "$work/bin/kancil" ;;
  esac
  bin="$(find "$work/bin" -type f -name kancil | head -1)"
  [ -n "$bin" ] || die "binary 'kancil' tidak ada di dalam artefak"
  chmod +x "$bin"
  add_row "Unduh artefak rilis" $(( $(now_ms) - t0 )) 1
else
  echo "==> Build lokal (seperti Jalur B di panduan): UI tertanam + scripts/build.sh"
  (cd "$root/ui" && npm ci --no-audit --no-fund >/dev/null && npm run build:embed >/dev/null)
  OUT="$work/bin/kancil" "$root/scripts/build.sh" >/dev/null
  bin="$work/bin/kancil"
  add_row "Build lokal (npm ci + build:embed + go build)" $(( $(now_ms) - t0 )) 1
fi
echo "==> Binary ($mode): $("$bin" version 2>&1 | head -1)"

# Playwright butuh dependensi ui/ walau binary tidak dibangun dari sumber.
if [ ! -d "$root/ui/node_modules/@playwright" ]; then
  t1="$(now_ms)"
  (cd "$root/ui" && npm ci --no-audit --no-fund >/dev/null)
  add_row "Alat uji: npm ci untuk Playwright (tidak dihitung)" $(( $(now_ms) - t1 )) 0
fi

# --- 2. kancil dev ----------------------------------------------------------------------------
# HOME bersih: cache Postgres kosong, jadi unduhan pertama memang terjadi dan terukur.
srv_home="${QUICKSTART_HOME:-$work/home}"
mkdir -p "$srv_home"
dev_args=(dev)
base="http://127.0.0.1:8090"
if [ -n "${QUICKSTART_PORT:-}" ]; then
  dev_args+=(--http "127.0.0.1:${QUICKSTART_PORT}")
  base="http://127.0.0.1:${QUICKSTART_PORT}"
fi

echo "==> kancil dev (folder proyek kosong, HOME bersih)"
t_dev="$(now_ms)"
# Lingkungan bersih: DATABASE_URL dan KANCIL_* dari shell pemanggil dibuang supaya kancil dev benar-benar
# memakai Postgres tertanam dan pengaturan bawaan.
unset_args=(-u DATABASE_URL)
while IFS= read -r v; do unset_args+=(-u "$v"); done < <(env | sed -n 's/^\(KANCIL_[A-Za-z0-9_]*\)=.*/\1/p')
(cd "$work/project" && exec env "${unset_args[@]}" HOME="$srv_home" "$bin" "${dev_args[@]}" >> "$log" 2>&1) &
pid=$!

t_pg=""; downloaded=0
for _ in $(seq 1 3000); do # sampai ±5 menit
  [ -z "$t_pg" ] && grep -q "Postgres lokal siap" "$log" && t_pg="$(now_ms)"
  if curl -fsS -o /dev/null --max-time 1 "$base/api/health?ready=1" 2>/dev/null; then
    t_ready="$(now_ms)"; break
  fi
  if ! kill -0 "$pid" 2>/dev/null; then
    echo "quickstart-smoke: kancil dev berhenti sebelum siap:" >&2; cat "$log" >&2; pid=""; exit 1
  fi
  sleep 0.1
done
[ -n "${t_ready:-}" ] || { echo "quickstart-smoke: kancil dev tidak siap dalam 5 menit:" >&2; cat "$log" >&2; exit 1; }
[ -n "$t_pg" ] || t_pg="$t_ready"
grep -q "Mengunduh Postgres" "$log" && downloaded=1

if [ "$downloaded" = 1 ]; then
  add_row "kancil dev: unduh Postgres 16 + initdb (pemakaian pertama, dicatat terpisah)" $(( t_pg - t_dev )) 0
else
  add_row "kancil dev: Postgres siap (cache dipakai)" $(( t_pg - t_dev )) 1
fi
add_row "kancil dev: migrasi + server siap (/api/health?ready=1)" $(( t_ready - t_pg )) 1

# Banner harus menjanjikan hal yang sama dengan panduan.
grep -q "Admin UI   http://localhost:8090/_/" "$log" || [ -n "${QUICKSTART_PORT:-}" ] || { echo "quickstart-smoke: banner tidak memuat alamat Admin UI" >&2; cat "$log" >&2; exit 1; }
grep -q "Belum ada superuser" "$log" || { echo "quickstart-smoke: banner tidak menyebut 'Belum ada superuser'" >&2; cat "$log" >&2; exit 1; }

# --- 3. Langkah quickstart di admin UI --------------------------------------------------------
echo "==> Playwright: setup → collection → rule → record"
t_ui="$(now_ms)"
if ! (cd "$root/ui" && QUICKSTART_URL="$base" QUICKSTART_TIMINGS="$timings_json" npm run --silent e2e:quickstart); then
  echo "quickstart-smoke: langkah UI gagal. Log kancil dev:" >&2; tail -n 60 "$log" >&2; exit 1
fi
t_ui_end="$(now_ms)"

steps_ms=0
while IFS=$'\t' read -r name ms; do
  add_row "UI $name" "$ms" 1
  steps_ms=$(( steps_ms + ms ))
done < <(node -e '
  const t = JSON.parse(require("fs").readFileSync(process.argv[1], "utf8"));
  for (const s of t) console.log(s.step + "\t" + s.ms);
' "$timings_json")
add_row "Alat uji: peluncuran Chromium + overhead Playwright (tidak dihitung)" $(( t_ui_end - t_ui - steps_ms )) 0

# Migrasi proyek ikut tertulis (panduan menyebut file di ./migrations).
nmig="$(find "$work/project/migrations" -maxdepth 1 -name '*.sql' 2>/dev/null | wc -l | tr -d ' ')"
[ "$nmig" -ge 3 ] || { echo "quickstart-smoke: diharapkan ≥ 3 file migrasi di ./migrations (collection, field, rule), ada $nmig" >&2; exit 1; }

# --- 4. Laporan -------------------------------------------------------------------------------
total_ms=0; excluded_ms=0
for r in "${rows[@]}"; do
  IFS=$'\t' read -r _ ms count <<< "$r"
  if [ "$count" = 1 ]; then total_ms=$(( total_ms + ms )); else excluded_ms=$(( excluded_ms + ms )); fi
done
budget_ms=$(( budget_s * 1000 ))
verdict="LULUS"; [ "$total_ms" -lt "$budget_ms" ] || verdict="GAGAL"

report="$work/out/report.md"
{
  echo "### Uji quickstart (mode: $mode)"
  echo
  echo "| Langkah | Waktu (dtk) | Dihitung |"
  echo "| --- | ---: | :---: |"
  for r in "${rows[@]}"; do
    IFS=$'\t' read -r name ms count <<< "$r"
    mark="ya"; [ "$count" = 1 ] || mark="tidak"
    echo "| $name | $(fmt_s "$ms") | $mark |"
  done
  echo "| **Total quickstart** | **$(fmt_s "$total_ms")** | anggaran < ${budget_s} dtk: **$verdict** |"
  echo
  echo "Di luar total: $(fmt_s "$excluded_ms") dtk (unduhan Postgres pertama dan overhead alat uji)."
  echo "Migrasi tertulis: $nmig file."
} > "$report"

cat "$report"
[ -z "${GITHUB_STEP_SUMMARY:-}" ] || cat "$report" >> "$GITHUB_STEP_SUMMARY"
[ -z "${QUICKSTART_REPORT:-}" ] || cp "$report" "$QUICKSTART_REPORT"

if [ "$verdict" != "LULUS" ]; then
  echo "quickstart-smoke: total $(fmt_s "$total_ms") dtk melewati anggaran ${budget_s} dtk" >&2
  exit 1
fi
