#!/usr/bin/env bash
set -euo pipefail

root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)
if [[ ${1:-} == --help || $# -gt 1 ]]; then
  printf 'Usage: %s [output-directory]\n' "${0##*/}"
  exit "$(( $# > 1 ))"
fi

output=${1:-"$root/bin/banner-face"}
image="$root/docs/assets/tstorm-icon.png"
if ! python3 -c 'import PIL' >/dev/null 2>&1; then
  printf 'Python 3 with Pillow is required to crop the mascot.\n' >&2
  exit 1
fi

mkdir -p "$output"
python3 - "$image" "$output" <<'PY'
import sys
from pathlib import Path

from PIL import Image, ImageEnhance

image = Image.open(sys.argv[1]).convert("RGBA")
width, height = image.size
# Cover the original eyebrows, both eyes, and the mouth.
face = image.crop((round(width * 0.25), round(height * 0.33),
                   round(width * 0.72), round(height * 0.68)))
output = Path(sys.argv[2])
face.save(output / "face.png")

contrast = ImageEnhance.Contrast(face.convert("RGB")).enhance(1.25)
contrast.putalpha(face.getchannel("A"))
contrast.save(output / "face-contrast.png")
PY

BANNER_SIZE=80x40 "$root/scripts/render-banner-examples.sh" "$image" "$output/full-compact"
BANNER_SIZE=100x50 "$root/scripts/render-banner-examples.sh" "$image" "$output/full"
BANNER_SIZE=160x80 "$root/scripts/render-banner-examples.sh" "$image" "$output/full-detail"
BANNER_SIZE=74x30 "$root/scripts/render-banner-examples.sh" "$output/face.png" "$output/face"
BANNER_SIZE=74x30 "$root/scripts/render-banner-examples.sh" "$output/face-contrast.png" "$output/face-contrast"
