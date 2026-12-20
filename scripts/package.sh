#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
NODE_IMAGE="${NODE_IMAGE:-docker.io/library/node:24-slim}"
GO_IMAGE="${GO_IMAGE:-docker.io/library/golang:1.26-trixie}"
ALLOW_PREBUILT_UI="${ALLOW_PREBUILT_UI:-0}"
FORCE_NPM_CI="${FORCE_NPM_CI:-0}"
GOOS="${GOOS:-linux}"
GOARCH="${GOARCH:-amd64}"

UI_DIST_DIR="${ROOT_DIR}/internal/ui/dist"
UI_DIGEST_FILE="${UI_DIST_DIR}/.source-digest"
DIST_DIR="${ROOT_DIR}/dist"

MODE="package"
while [[ $# -gt 0 ]]; do
  case "$1" in
    --print-ui-digest)
      MODE="print-ui-digest"
      shift
      ;;
    --build-ui-only)
      MODE="build-ui-only"
      shift
      ;;
    -h|--help)
      cat <<'EOF'
Usage: scripts/package.sh [--build-ui-only | --print-ui-digest]

Environment variables:
  VERSION            Override release version (defaults to version in manifest.json).
  GOOS / GOARCH      Target Go OS/arch (default: linux / amd64).
  ALLOW_PREBUILT_UI  Set to 1 to reuse internal/ui/dist ONLY after verifying
                     internal/ui/dist/.source-digest matches current web/ sources.
  FORCE_NPM_CI       Set to 1 to force npm ci even when web/node_modules exists.
  NODE_IMAGE         Podman fallback image when host npm is absent
                     (default: docker.io/library/node:24-slim).
  GO_IMAGE           Podman fallback image when host go is absent
                     (default: docker.io/library/golang:1.26-trixie).
EOF
      exit 0
      ;;
    *)
      echo "ERROR: Unknown argument: $1" >&2
      echo "Run '$0 --help' for usage." >&2
      exit 1
      ;;
  esac
done

if [[ "${ALLOW_PREBUILT_UI}" != "0" && "${ALLOW_PREBUILT_UI}" != "1" ]]; then
  echo "ERROR: ALLOW_PREBUILT_UI must be 0 or 1 (got '${ALLOW_PREBUILT_UI}')." >&2
  exit 1
fi

if [[ "${MODE}" == "build-ui-only" && "${ALLOW_PREBUILT_UI}" == "1" ]]; then
  echo "ERROR: --build-ui-only cannot be combined with ALLOW_PREBUILT_UI=1." >&2
  exit 1
fi

hash_file() {
  local target="$1"
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum -- "${target}" | awk '{print $1}'
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 -- "${target}" | awk '{print $1}'
  else
    echo "ERROR: neither sha256sum nor shasum is installed." >&2
    return 1
  fi
}

compute_ui_source_digest() {
  if [[ ! -f "${ROOT_DIR}/web/package.json" ]]; then
    echo "ERROR: ${ROOT_DIR}/web/package.json not found." >&2
    return 1
  fi

  (
    cd "${ROOT_DIR}"
    local -a files=()
    while IFS= read -r relpath; do
      [[ -n "${relpath}" ]] && files+=("${relpath}")
    done < <(
      {
        for f in web/package.json web/package-lock.json web/index.html; do
          [[ -f "${f}" ]] && printf '%s\n' "${f}"
        done
        shopt -s nullglob
        for f in web/tsconfig*.json web/vite.config.*; do
          [[ -f "${f}" ]] && printf '%s\n' "${f}"
        done
        if [[ -d web/src ]]; then
          find web/src -type f
        fi
        if [[ -d web/public ]]; then
          find web/public -type f
        fi
      } | LC_ALL=C sort -u
    )

    if [[ ${#files[@]} -eq 0 ]]; then
      echo "ERROR: no frontend source inputs found under ${ROOT_DIR}/web." >&2
      return 1
    fi

    if command -v sha256sum >/dev/null 2>&1; then
      sha256sum -- "${files[@]}" | sha256sum | awk '{print $1}'
    elif command -v shasum >/dev/null 2>&1; then
      shasum -a 256 -- "${files[@]}" | shasum -a 256 | awk '{print $1}'
    else
      echo "ERROR: neither sha256sum nor shasum is installed." >&2
      return 1
    fi
  )
}

verify_ui_outputs_present() {
  if [[ ! -s "${UI_DIST_DIR}/index.html" ]]; then
    echo "ERROR: Built UI is missing ${UI_DIST_DIR}/index.html." >&2
    return 1
  fi
  if [[ ! -d "${UI_DIST_DIR}/assets" ]]; then
    echo "ERROR: Built UI is missing ${UI_DIST_DIR}/assets directory." >&2
    return 1
  fi
  local first_asset=""
  first_asset="$(find "${UI_DIST_DIR}/assets" -type f -print -quit)"
  if [[ -z "${first_asset}" ]]; then
    echo "ERROR: Built UI directory ${UI_DIST_DIR}/assets contains no files." >&2
    return 1
  fi
}

build_ui() {
  local digest_before
  digest_before="$(compute_ui_source_digest)"

  if command -v npm >/dev/null 2>&1; then
    echo "Building web UI into internal/ui/dist..."
    (
      cd "${ROOT_DIR}/web"
      export NPM_CONFIG_UPDATE_NOTIFIER=false
      if [[ ! -d node_modules || "${FORCE_NPM_CI}" == "1" ]]; then
        if [[ -f package-lock.json ]]; then
          npm ci
        else
          npm install
        fi
      fi
      if command -v npx >/dev/null 2>&1; then
        npx tsc --noEmit
      else
        npm run typecheck
      fi
      npm run build
    )
  elif command -v podman >/dev/null 2>&1 && podman image exists "${NODE_IMAGE}" >/dev/null 2>&1; then
    echo "Host npm not found; building web UI via podman (${NODE_IMAGE})..."
    podman run --rm \
      -e NPM_CONFIG_UPDATE_NOTIFIER=false \
      -e "FORCE_NPM_CI=${FORCE_NPM_CI}" \
      -v "${ROOT_DIR}:/src" \
      -w /src/web \
      "${NODE_IMAGE}" \
      bash -euo pipefail -c '
        if [[ ! -d node_modules || "${FORCE_NPM_CI:-0}" == "1" ]]; then
          if [[ -f package-lock.json ]]; then
            npm ci
          else
            npm install
          fi
        fi
        npx tsc --noEmit
        npm run build
      '
  else
    echo "ERROR: Cannot build frontend UI: 'npm' is not installed and podman image '${NODE_IMAGE}' is unavailable." >&2
    echo "       Install Node.js/npm, make '${NODE_IMAGE}' available in podman, or build the UI first" >&2
    echo "       ('./scripts/package.sh --build-ui-only') and re-run with ALLOW_PREBUILT_UI=1." >&2
    exit 1
  fi

  verify_ui_outputs_present

  local digest_after
  digest_after="$(compute_ui_source_digest)"
  if [[ "${digest_after}" != "${digest_before}" ]]; then
    echo "ERROR: Frontend source files changed during build (${digest_before} -> ${digest_after}). Re-run packaging." >&2
    exit 1
  fi

  local tmp_digest="${UI_DIGEST_FILE}.tmp.$$"
  printf '%s\n' "${digest_after}" > "${tmp_digest}"
  mv -f "${tmp_digest}" "${UI_DIGEST_FILE}"
  echo "Built web UI into internal/ui/dist (digest: ${digest_after})."
}

verify_prebuilt_ui() {
  local current_digest
  current_digest="$(compute_ui_source_digest)"

  verify_ui_outputs_present

  if [[ ! -f "${UI_DIGEST_FILE}" ]]; then
    echo "ERROR: ALLOW_PREBUILT_UI=1 requires ${UI_DIGEST_FILE}, which is missing." >&2
    echo "       Cannot verify that internal/ui/dist matches current web/ sources." >&2
    echo "       Rebuild the frontend with './scripts/package.sh --build-ui-only' or './scripts/package.sh'." >&2
    exit 1
  fi

  local recorded_digest
  recorded_digest="$(tr -d '[:space:]' < "${UI_DIGEST_FILE}")"
  if [[ -z "${recorded_digest}" || "${recorded_digest}" != "${current_digest}" ]]; then
    echo "ERROR: Prebuilt UI assets in internal/ui/dist are stale!" >&2
    echo "       Recorded digest (${UI_DIGEST_FILE}): ${recorded_digest:-<empty>}" >&2
    echo "       Current frontend source digest:      ${current_digest}" >&2
    echo "       Frontend sources changed since the last build. Rebuild before packaging." >&2
    exit 1
  fi

  echo "Verified prebuilt UI assets (digest: ${current_digest})."
}

read_manifest_version() {
  local manifest_path="$1"
  if command -v python3 >/dev/null 2>&1; then
    python3 - "${manifest_path}" <<'PY'
import json, sys
with open(sys.argv[1], "r", encoding="utf-8") as f:
    data = json.load(f)
version = data.get("version")
if not isinstance(version, str) or not version.strip():
    raise SystemExit("manifest.json is missing a non-empty string 'version'")
print(version.strip())
PY
  elif command -v node >/dev/null 2>&1; then
    node -e '
      const fs = require("node:fs");
      const data = JSON.parse(fs.readFileSync(process.argv[1], "utf8"));
      if (typeof data.version !== "string" || !data.version.trim()) {
        console.error("manifest.json is missing a non-empty string version");
        process.exit(1);
      }
      console.log(data.version.trim());
    ' "${manifest_path}"
  elif command -v jq >/dev/null 2>&1; then
    jq -er '.version | select(type == "string" and length > 0)' "${manifest_path}"
  else
    echo "ERROR: python3, node, or jq is required to read version from manifest.json." >&2
    exit 1
  fi
}

rewrite_manifest_json() {
  local src_manifest="$1"
  local dst_manifest="$2"
  local version="$3"
  local checksum="$4"

  if command -v python3 >/dev/null 2>&1; then
    python3 - "${src_manifest}" "${dst_manifest}" "${version}" "${checksum}" <<'PY'
import json, sys
src, dst, version, checksum = sys.argv[1:5]
with open(src, "r", encoding="utf-8") as f:
    data = json.load(f)
if not isinstance(data, dict):
    raise SystemExit("manifest.json must be a JSON object")
data["version"] = version
data["checksum"] = checksum
rendered = json.dumps(data, indent=2) + "\n"
if "__CHECKSUM__" in rendered:
    raise SystemExit("placeholder __CHECKSUM__ remained in staged manifest.json")
with open(dst, "w", encoding="utf-8") as f:
    f.write(rendered)
PY
  elif command -v node >/dev/null 2>&1; then
    node -e '
      const fs = require("node:fs");
      const [src, dst, version, checksum] = process.argv.slice(1);
      const data = JSON.parse(fs.readFileSync(src, "utf8"));
      if (!data || typeof data !== "object" || Array.isArray(data)) {
        console.error("manifest.json must be a JSON object");
        process.exit(1);
      }
      data.version = version;
      data.checksum = checksum;
      const rendered = JSON.stringify(data, null, 2) + "\n";
      if (rendered.includes("__CHECKSUM__")) {
        console.error("placeholder __CHECKSUM__ remained in staged manifest.json");
        process.exit(1);
      }
      fs.writeFileSync(dst, rendered, "utf8");
    ' "${src_manifest}" "${dst_manifest}" "${version}" "${checksum}"
  elif command -v jq >/dev/null 2>&1; then
    jq --arg version "${version}" --arg checksum "${checksum}" \
      '.version = $version | .checksum = $checksum' "${src_manifest}" > "${dst_manifest}"
    if grep -q "__CHECKSUM__" "${dst_manifest}"; then
      echo "ERROR: placeholder __CHECKSUM__ remained in staged manifest.json" >&2
      exit 1
    fi
  else
    echo "ERROR: python3, node, or jq is required to rewrite staged manifest.json safely." >&2
    exit 1
  fi
}

build_go_binary() {
  local version="$1"
  local out_bin="$2"
  local ldflags="-s -w -X main.buildVersion=${version}"

  if command -v go >/dev/null 2>&1; then
    (
      cd "${ROOT_DIR}"
      CGO_ENABLED=0 GOOS="${GOOS}" GOARCH="${GOARCH}" \
        go build -trimpath -ldflags="${ldflags}" -o "${out_bin}" .
    )
  elif command -v podman >/dev/null 2>&1 && podman image exists "${GO_IMAGE}" >/dev/null 2>&1; then
    echo "Host go not found; building Go binary via podman (${GO_IMAGE})..."
    local -a podman_args=(run --rm)
    if podman volume exists silo-gomodcache >/dev/null 2>&1; then
      podman_args+=(-v silo-gomodcache:/go/pkg/mod)
    fi
    if podman volume exists silo-gobuildcache >/dev/null 2>&1; then
      podman_args+=(-v silo-gobuildcache:/root/.cache/go-build)
    fi
    local stage_dir
    stage_dir="$(dirname "${out_bin}")"
    local bin_name
    bin_name="$(basename "${out_bin}")"
    podman_args+=(
      -e CGO_ENABLED=0
      -e "GOOS=${GOOS}"
      -e "GOARCH=${GOARCH}"
      -v "${ROOT_DIR}:/src"
      -v "${stage_dir}:/stage"
      -w /src
      "${GO_IMAGE}"
      go build -trimpath "-ldflags=${ldflags}" -o "/stage/${bin_name}" .
    )
    podman "${podman_args[@]}"
  else
    echo "ERROR: Cannot build Go binary: 'go' is not installed and podman image '${GO_IMAGE}' is unavailable." >&2
    exit 1
  fi
}

if [[ "${MODE}" == "print-ui-digest" ]]; then
  compute_ui_source_digest
  exit 0
fi

if [[ "${MODE}" == "build-ui-only" ]]; then
  build_ui
  exit 0
fi

if [[ -z "${VERSION:-}" ]]; then
  VERSION="$(read_manifest_version "${ROOT_DIR}/manifest.json")"
fi

if [[ -z "${VERSION}" || "${VERSION}" =~ [[:space:]] ]]; then
  echo "ERROR: VERSION must be non-empty and contain no whitespace (got '${VERSION}')." >&2
  exit 1
fi

STAGE_DIR="$(mktemp -d)"
trap 'rm -rf "${STAGE_DIR}"' EXIT

mkdir -p "${DIST_DIR}"

if [[ "${ALLOW_PREBUILT_UI}" == "1" ]]; then
  verify_prebuilt_ui
else
  build_ui
fi

echo "Building silo-bins ${VERSION} (${GOOS}/${GOARCH})..."
build_go_binary "${VERSION}" "${STAGE_DIR}/plugin"
chmod +x "${STAGE_DIR}/plugin"

CHECKSUM="$(hash_file "${STAGE_DIR}/plugin")"
echo "Binary SHA-256: ${CHECKSUM}"

rewrite_manifest_json "${ROOT_DIR}/manifest.json" "${STAGE_DIR}/manifest.json" "${VERSION}" "${CHECKSUM}"

ARCHIVE="${DIST_DIR}/silo-bins-${VERSION}-${GOOS}-${GOARCH}.zip"
TMP_ARCHIVE="${STAGE_DIR}/silo-bins-${VERSION}-${GOOS}-${GOARCH}.zip"

if command -v zip >/dev/null 2>&1; then
  (cd "${STAGE_DIR}" && zip -q "${TMP_ARCHIVE}" manifest.json plugin)
elif command -v python3 >/dev/null 2>&1; then
  python3 - "${STAGE_DIR}" "${TMP_ARCHIVE}" <<'PY'
import os, sys, zipfile
stage, out = sys.argv[1], sys.argv[2]
with zipfile.ZipFile(out, "w", compression=zipfile.ZIP_DEFLATED) as zf:
    for name in ("manifest.json", "plugin"):
        full = os.path.join(stage, name)
        info = zipfile.ZipInfo(name)
        info.external_attr = (os.stat(full).st_mode & 0xFFFF) << 16
        with open(full, "rb") as f:
            zf.writestr(info, f.read())
PY
else
  echo "ERROR: Neither zip nor python3 found to build archive." >&2
  exit 1
fi

mv -f "${TMP_ARCHIVE}" "${ARCHIVE}"
echo "Packaged: ${ARCHIVE}"
ls -lh "${ARCHIVE}"
