#!/usr/bin/env bash
set -euo pipefail
ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
# Build frames first with web/tests/render-tour-frames.mjs.
exec python3 "${ROOT_DIR}/scripts/showcase/render-tour.py"
