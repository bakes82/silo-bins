#!/usr/bin/env bash
set -euo pipefail
ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
FRAME_DIR="${ROOT_DIR}/dist/showcase-checks"
SOUNDTRACK="${1:?Pass the path to the existing promo soundtrack.wav}"
for i in 0 1 2 3 4; do
  # Hold the original frame still: scaling UI screenshots makes small text shimmer.
  ffmpeg -hide_banner -loglevel error -y -loop 1 -framerate 24 -i "${FRAME_DIR}/scene-${i}.png" -t 6 \
    -vf "format=yuv420p,fade=t=in:st=0:d=0.3,fade=t=out:st=5.65:d=0.35" \
    -c:v libx264 -preset medium -crf 20 -an "${FRAME_DIR}/segment-${i}.mp4"
done
for i in 0 1 2 3 4; do printf "file 'segment-%s.mp4'\n" "$i"; done > "${FRAME_DIR}/segments.txt"
ffmpeg -hide_banner -loglevel error -y -f concat -safe 0 -i "${FRAME_DIR}/segments.txt" \
  -i "${SOUNDTRACK}" -map 0:v:0 -map 1:a:0 -t 30 -c:v copy \
  -af "afade=t=in:st=0:d=1.5,afade=t=out:st=27:d=3" -c:a aac -b:a 160k \
  -movflags +faststart "${ROOT_DIR}/docs/assets/silo-bins-showcase.mp4"
printf 'Rendered docs/assets/silo-bins-showcase.mp4 (30 seconds, 1280×720, 24 fps).\n'
