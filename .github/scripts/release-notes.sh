#!/usr/bin/env bash
# Mengambil catatan rilis dari CHANGELOG.md untuk `goreleaser release --release-notes`.
#
# Pemakaian: .github/scripts/release-notes.sh <tag-atau-bagian> [CHANGELOG.md]
#   v0.5.0       -> isi bagian "## [0.5.0]" (tanpa judulnya)
#   Unreleased   -> isi bagian "## [Unreleased]" (gagal bila kosong, itu normal setelah rilis)
# Gagal (kode 1) bila bagian tidak ada atau kosong: rilis tanpa catatan tidak boleh terbit.
# Bagian rilis dibuat saat PR rilis (P3-G5), sebelum tag dibuat.
set -euo pipefail

ref="${1:?pemakaian: release-notes.sh <tag, mis. v0.5.0 | Unreleased> [CHANGELOG.md]}"
file="${2:-$(dirname "$0")/../../CHANGELOG.md}"
[ -f "$file" ] || { echo "$file tidak ada" >&2; exit 1; }

want="${ref#v}"
notes="$(awk -v want="$want" '
  /^## \[/ {
    if (on) exit
    name = $0
    sub(/^## \[/, "", name)
    sub(/\].*$/, "", name)
    if (tolower(name) == tolower(want)) { on = 1; next }
  }
  on { print }
' "$file")"

# Buang baris kosong di awal dan akhir.
notes="$(printf '%s\n' "$notes" | sed -e '/./,$!d' | sed -e ':a' -e '/^\n*$/{$d;N;ba' -e '}')"
if [ -z "$(printf '%s' "$notes" | tr -d '[:space:]')" ]; then
  echo "CHANGELOG.md tidak punya bagian [$want] yang berisi. Tambahkan dulu sebelum membuat tag." >&2
  exit 1
fi
printf '%s\n' "$notes"
