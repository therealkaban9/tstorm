#!/usr/bin/env bash
set -euo pipefail

root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)
if [[ ${1:-} == --help || $# -gt 2 ]]; then
  printf 'Usage: %s [image] [output-directory]\n' "${0##*/}"
  exit "$(( $# > 2 ))"
fi

image=${1:-"$root/docs/assets/tstorm-icon.png"}
output=${2:-"$root/bin/banner-examples"}
size=${BANNER_SIZE:-74x37}
if [[ ! $size =~ ^[1-9][0-9]*x[1-9][0-9]*$ ]]; then
  printf 'BANNER_SIZE must be WIDTHxHEIGHT in character cells.\n' >&2
  exit 2
fi
dimensions=${size/x/,}
vendor="$root/opensouces-repos"
converter=${ASCII_IMAGE_CONVERTER_BIN:-}
chafa=${CHAFA_BIN:-}

if [[ ! -f $image ]]; then
  printf 'Image not found: %s\n' "$image" >&2
  exit 1
fi

if [[ -z $chafa && -x "$vendor/chafa/tools/chafa/chafa" ]]; then
  chafa="$vendor/chafa/tools/chafa/chafa"
fi
if [[ -z $chafa ]]; then
  chafa=$(command -v chafa || true)
fi
if [[ -z $chafa ]]; then
  printf 'Chafa is required. Install it with brew install chafa, build the local checkout, or set CHAFA_BIN.\n' >&2
  exit 1
fi

if [[ -z $converter ]]; then
  if [[ ! -f "$vendor/ascii-image-converter/go.mod" ]]; then
    printf 'Clone ascii-image-converter into %s or set ASCII_IMAGE_CONVERTER_BIN.\n' "$vendor" >&2
    exit 1
  fi
  mkdir -p "$root/bin"
  converter="$root/bin/ascii-image-converter"
  (cd "$vendor/ascii-image-converter" && go build -o "$converter" .)
fi

mkdir -p "$output"
"$converter" --dimensions "$dimensions" "$image" > "$output/converter-ascii.txt"
"$converter" --dimensions "$dimensions" --complex "$image" > "$output/converter-detailed.txt"
"$converter" --dimensions "$dimensions" --braille --dither "$image" > "$output/converter-braille.txt"
"$chafa" --format symbols --symbols ascii --colors none --dither none --size "$size" -- "$image" > "$output/chafa-ascii.txt"
"$chafa" --format symbols --symbols block --colors 256 --size "$size" -- "$image" > "$output/chafa-color.ans"
printf 'Banner examples: %s\n' "$output"
