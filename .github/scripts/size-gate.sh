#!/usr/bin/env bash
# Gerbang ukuran binary. Membaca berkas ukuran (byte) per platform dan:
#   1. menulis tabel ukuran ke stdout dan $GITHUB_STEP_SUMMARY,
#   2. gagal bila binary linux/amd64 >= LIMIT_BYTES (bawaan 30.000.000 = 30 MB),
#   3. gagal bila ukuran linux/amd64 naik > MAX_GROWTH_PERCENT (bawaan 10) dari BASE_SIZE,
#      bila BASE_SIZE diisi (ukuran branch dasar).
#
# Pemakaian: size-gate.sh <folder-berisi-size-<goos>-<goarch>>
set -euo pipefail

dir="${1:?pemakaian: size-gate.sh <folder ukuran>}"
limit="${LIMIT_BYTES:-30000000}"
max_growth="${MAX_GROWTH_PERCENT:-10}"
base="${BASE_SIZE:-}"
gate_platform="linux-amd64"

mb() { awk -v b="$1" 'BEGIN { printf "%.2f", b / 1000000 }'; }

shopt -s nullglob
files=("$dir"/size-*)
if [ "${#files[@]}" -eq 0 ]; then
  echo "Tidak ada berkas ukuran di $dir" >&2
  exit 2
fi
if [ ! -f "$dir/size-$gate_platform" ]; then
  echo "size-$gate_platform tidak ada di $dir (build linux/amd64 gagal?)" >&2
  exit 2
fi

out=$'## Ukuran binary\n\n| Platform | Ukuran (byte) | Ukuran (MB) |\n| --- | ---: | ---: |\n'
for f in "${files[@]}"; do
  p="$(basename "$f")"; p="${p#size-}"; p="${p/-//}"
  s="$(tr -d '[:space:]' < "$f")"
  out+="| \`$p\` | $s | $(mb "$s") |"$'\n'
done

size="$(tr -d '[:space:]' < "$dir/size-$gate_platform")"
fail=0
out+=$'\n'
if [ "$size" -lt "$limit" ]; then
  out+="✅ linux/amd64 $(mb "$size") MB < batas $(mb "$limit") MB (sisa $(awk -v s="$size" -v l="$limit" 'BEGIN { printf "%.1f", (l - s) * 100 / l }')%)."$'\n'
else
  out+="❌ linux/amd64 $(mb "$size") MB >= batas $(mb "$limit") MB."$'\n'
  fail=1
fi

if [ -n "$base" ]; then
  # growth% = (size - base) * 100 / base, dalam bilangan bulat dikali 100 supaya 10,01% terdeteksi.
  growth_x100=$(( (size - base) * 10000 / base ))
  growth="$(awk -v g="$growth_x100" 'BEGIN { printf "%.2f", g / 100 }')"
  limit_x100=$(( max_growth * 100 ))
  out+=$'\n'"Branch dasar: $(mb "$base") MB → PR: $(mb "$size") MB (${growth}%, batas +${max_growth}%)."$'\n'
  if [ "$growth_x100" -gt "$limit_x100" ]; then
    out+="❌ Ukuran naik ${growth}%, melebihi +${max_growth}%."$'\n'
    fail=1
  else
    out+="✅ Kenaikan dalam batas."$'\n'
  fi
else
  out+=$'\nPerbandingan dengan branch dasar dilewati (tidak ada ukuran dasar).\n'
fi

printf '%s\n' "$out"
if [ -n "${GITHUB_STEP_SUMMARY:-}" ]; then printf '%s\n' "$out" >> "$GITHUB_STEP_SUMMARY"; fi
exit "$fail"
