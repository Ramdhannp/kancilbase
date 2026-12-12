#!/usr/bin/env bash
# Memeriksa hasil `goreleaser release --snapshot` (folder dist/) untuk job snapshot di release.yml:
#   1. `kancil version` dari ARSIP linux/amd64 menampilkan versi, commit, dan tanggal yang benar
#      (sama dengan dist/metadata.json: versi, hash commit, waktu build).
#   2. checksums.txt cocok dengan semua arsip.
#   3. Binary linux/amd64 dari GoReleaser SAMA PERSIS (sha256) dengan hasil scripts/build.sh untuk
#      versi/commit/tanggal yang sama. Flag build di .goreleaser.yaml adalah salinan dari scripts/build.sh;
#      pemeriksaan ini menangkap kalau keduanya tidak lagi sama (yang diukur gerbang ukuran = yang dirilis).
#   4. SBOM ada untuk tiap arsip (dilewati dengan CHECK_SBOM=0).
#
# Pemakaian (dari akar repo, setelah snapshot): .github/scripts/check-release-parity.sh [folder-dist]
# Hasil juga ditulis ke $GITHUB_STEP_SUMMARY.
set -euo pipefail

dist="${1:-dist}"
root="$(cd "$(dirname "$0")/../.." && pwd)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

fail() { echo "::error::$*" >&2; exit 1; }
for f in metadata.json artifacts.json checksums.txt; do
  [ -f "$dist/$f" ] || fail "$dist/$f tidak ada (snapshot belum jalan?)"
done

version="$(jq -r .version "$dist/metadata.json")"
commit="$(jq -r .commit "$dist/metadata.json")"
mdate="$(jq -r .date "$dist/metadata.json")"
[ -n "$version" ] && [ -n "$commit" ] || fail "metadata.json tanpa version/commit"

# 1. Arsip linux/amd64 -> binary -> `kancil version`.
archive="$(jq -r '[.[] | select(.type=="Archive" and .goos=="linux" and .goarch=="amd64")][0].path' "$dist/artifacts.json")"
[ -f "$archive" ] || archive="$dist/$(basename "$archive")"
[ -f "$archive" ] || fail "arsip linux/amd64 tidak ditemukan di artifacts.json"
mkdir "$work/ex" && tar -xzf "$archive" -C "$work/ex"
bin="$work/ex/kancil"
[ -x "$bin" ] || fail "arsip $archive tidak berisi kancil"

got="$("$bin" version)"
echo "kancil version (dari $(basename "$archive")): $got"
re='^kancil (v[^ ]+) \(commit ([0-9a-f]{12}), dibangun ([0-9T:Z-]+)\)$'
[[ "$got" =~ $re ]] || fail "format 'kancil version' tidak dikenal: $got"
gv="${BASH_REMATCH[1]}"; gc="${BASH_REMATCH[2]}"; gd="${BASH_REMATCH[3]}"
[ "$gv" = "v$version" ] || fail "versi $gv != v$version (metadata.json)"
[ "$gc" = "${commit:0:12}" ] || fail "commit $gc != ${commit:0:12} (metadata.json)"
case "$mdate" in "${gd%Z}"*) ;; *) fail "tanggal build $gd tidak cocok dengan metadata.json ($mdate)" ;; esac
if [ "${CHECK_HEAD:-1}" = "1" ] && [ -d "$root/.git" ]; then
  head="$(git -C "$root" rev-parse HEAD)"
  [ "$commit" = "$head" ] || fail "commit di metadata ($commit) != HEAD ($head)"
fi

# 2. Checksum arsip.
(cd "$dist" && sha256sum --check --strict checksums.txt) || fail "checksums.txt tidak cocok dengan arsip"

# 3. Paritas dengan scripts/build.sh.
ref="$work/kancil-build.sh"
(cd "$root" && GOOS=linux GOARCH=amd64 VERSION="$gv" COMMIT="$commit" DATE="$gd" OUT="$ref" scripts/build.sh)
a="$(sha256sum "$bin" | cut -d' ' -f1)"; b="$(sha256sum "$ref" | cut -d' ' -f1)"
size="$(stat -c %s "$bin")"
[ "$a" = "$b" ] || fail "binary GoReleaser (sha256 $a) berbeda dari scripts/build.sh ($b): samakan flag di .goreleaser.yaml dengan scripts/build.sh"

# 4. SBOM.
sboms=0
if [ "${CHECK_SBOM:-1}" = "1" ]; then
  sboms="$(jq '[.[] | select(.type=="SBOM")] | length' "$dist/artifacts.json")"
  archives="$(jq '[.[] | select(.type=="Archive")] | length' "$dist/artifacts.json")"
  [ "$sboms" -ge "$archives" ] && [ "$archives" -gt 0 ] || fail "SBOM ($sboms) kurang dari arsip ($archives)"
fi

summary="### Snapshot rilis

| Pemeriksaan | Hasil |
| --- | --- |
| \`kancil version\` (arsip linux/amd64) | \`$got\` |
| Versi / commit / tanggal | cocok dengan \`dist/metadata.json\` |
| \`checksums.txt\` | cocok untuk semua arsip |
| Binary = \`scripts/build.sh\` | sha256 identik (\`${a:0:16}…\`, $size byte) |
| SBOM | $sboms berkas |"
echo "$summary"
[ -n "${GITHUB_STEP_SUMMARY:-}" ] && echo "$summary" >> "$GITHUB_STEP_SUMMARY" || true
