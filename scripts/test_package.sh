#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
TMP_ROOT="$(mktemp -d)"
trap 'rm -rf "${TMP_ROOT}"' EXIT

WORK_REPO="${TMP_ROOT}/repo"
mkdir -p "${WORK_REPO}"

echo "==> Checking scripts/package.sh syntax..."
bash -n "${ROOT_DIR}/scripts/package.sh"

echo "==> Copying repository into isolated workspace ${WORK_REPO}..."
cp -a \
  "${ROOT_DIR}/go.mod" \
  "${ROOT_DIR}/go.sum" \
  "${ROOT_DIR}/main.go" \
  "${ROOT_DIR}/manifest.json" \
  "${ROOT_DIR}/internal" \
  "${ROOT_DIR}/scripts" \
  "${ROOT_DIR}/web" \
  "${WORK_REPO}/"

# Ensure no pre-existing dist/ artifacts pollute the isolated workspace.
rm -rf "${WORK_REPO}/dist"

pass() {
  echo "  PASS: $1"
}

fail() {
  echo "  FAIL: $1" >&2
  exit 1
}

# Build a minimal PATH directory that contains basic utilities + python3,
# intentionally excluding npm, npx, node, podman, and docker.
NO_NPM_BIN="${TMP_ROOT}/no-npm-bin"
mkdir -p "${NO_NPM_BIN}"
for tool in bash sh env awk sed tr grep find sort head tail cat cp mv rm mkdir mktemp chmod ls dirname basename wc sha256sum shasum python3; do
  if resolved="$(command -v "${tool}" 2>/dev/null)"; then
    ln -sf "${resolved}" "${NO_NPM_BIN}/${tool}"
  fi
done

echo "==> Test 1 (F28): Missing npm/podman fails loudly without ALLOW_PREBUILT_UI=1"
set +e
OUT_T1="$(PATH="${NO_NPM_BIN}" "${WORK_REPO}/scripts/package.sh" 2>&1)"
RC_T1=$?
set -e
if [[ ${RC_T1} -eq 0 ]]; then
  fail "expected packaging without npm/podman to fail, but it succeeded:\n${OUT_T1}"
fi
if ! grep -qi "cannot build frontend" <<<"${OUT_T1}"; then
  fail "expected clear missing-tooling error message, got:\n${OUT_T1}"
fi
if [[ -d "${WORK_REPO}/dist" ]] && [[ -n "$(find "${WORK_REPO}/dist" -name '*.zip' -print -quit)" ]]; then
  fail "expected no archive to be produced on missing-tooling failure"
fi
pass "missing npm/podman fails loudly with exit code ${RC_T1}"

echo "==> Test 2 (F28): ALLOW_PREBUILT_UI=1 fails when .source-digest is missing"
rm -f "${WORK_REPO}/internal/ui/dist/.source-digest"
set +e
OUT_T2="$(ALLOW_PREBUILT_UI=1 "${WORK_REPO}/scripts/package.sh" 2>&1)"
RC_T2=$?
set -e
if [[ ${RC_T2} -eq 0 ]]; then
  fail "expected ALLOW_PREBUILT_UI=1 without .source-digest to fail, but it succeeded:\n${OUT_T2}"
fi
if ! grep -qi "\.source-digest" <<<"${OUT_T2}"; then
  fail "expected missing .source-digest error message, got:\n${OUT_T2}"
fi
pass "ALLOW_PREBUILT_UI=1 rejects missing .source-digest (exit code ${RC_T2})"

echo "==> Test 3 (F28): Editing a visible frontend string without rebuilding fails ALLOW_PREBUILT_UI=1"
"${WORK_REPO}/scripts/package.sh" --build-ui-only >/dev/null
DIGEST_FRESH="$("${WORK_REPO}/scripts/package.sh" --print-ui-digest)"
DIGEST_FILE="$(tr -d '[:space:]' < "${WORK_REPO}/internal/ui/dist/.source-digest")"
if [[ "${DIGEST_FRESH}" != "${DIGEST_FILE}" ]]; then
  fail "freshly built .source-digest (${DIGEST_FILE}) != --print-ui-digest (${DIGEST_FRESH})"
fi

SENTINEL="F28_SENTINEL_VISIBLE_STRING_9911"
python3 - "${WORK_REPO}/web/src/App.tsx" "${SENTINEL}" <<'PY'
import sys
path, sentinel = sys.argv[1], sys.argv[2]
with open(path, "r", encoding="utf-8") as f:
    src = f.read()
target = "Failed to initialize Silo Bins."
if target not in src:
    raise SystemExit(f"expected target string {target!r} in {path}")
src = src.replace(target, sentinel, 1)
with open(path, "w", encoding="utf-8") as f:
    f.write(src)
PY

set +e
OUT_T3="$(ALLOW_PREBUILT_UI=1 "${WORK_REPO}/scripts/package.sh" 2>&1)"
RC_T3=$?
set -e
if [[ ${RC_T3} -eq 0 ]]; then
  fail "expected ALLOW_PREBUILT_UI=1 to fail on stale frontend assets, but it succeeded:\n${OUT_T3}"
fi
if ! grep -qi "stale" <<<"${OUT_T3}"; then
  fail "expected stale-digest error message, got:\n${OUT_T3}"
fi
pass "editing web/src/App.tsx without rebuilding fails ALLOW_PREBUILT_UI=1 with stale-digest error"

echo "==> Test 4 (F28): TypeScript error fails packaging immediately"
cp -a "${WORK_REPO}/web/src/App.tsx" "${TMP_ROOT}/App.tsx.valid"
printf '\nconst __f28BrokenTypecheck: number = "not-a-number";\n' >> "${WORK_REPO}/web/src/App.tsx"

set +e
OUT_T4="$("${WORK_REPO}/scripts/package.sh" 2>&1)"
RC_T4=$?
set -e
if [[ ${RC_T4} -eq 0 ]]; then
  fail "expected TypeScript error to fail packaging, but it succeeded:\n${OUT_T4}"
fi
if ! grep -qi "TS2322\|type 'string' is not assignable to type 'number'" <<<"${OUT_T4}"; then
  fail "expected TypeScript compiler diagnostic in output, got:\n${OUT_T4}"
fi
if [[ -d "${WORK_REPO}/dist" ]] && [[ -n "$(find "${WORK_REPO}/dist" -name '*.zip' -print -quit)" ]]; then
  fail "expected no archive to be produced when TypeScript check fails"
fi

# Verify ALLOW_PREBUILT_UI=1 STILL fails after a failed TypeScript build.
set +e
ALLOW_PREBUILT_UI=1 "${WORK_REPO}/scripts/package.sh" >/dev/null 2>&1
RC_T4_PREBUILT=$?
set -e
if [[ ${RC_T4_PREBUILT} -eq 0 ]]; then
  fail "expected ALLOW_PREBUILT_UI=1 to remain rejected after failed TypeScript build"
fi

mv -f "${TMP_ROOT}/App.tsx.valid" "${WORK_REPO}/web/src/App.tsx"
pass "TypeScript error fails packaging immediately without updating .source-digest"

echo "==> Test 5 (F28 + F29): Clean rebuild with VERSION=9.9.9 embeds new UI string and aligns all version metadata"
VERSION=9.9.9 "${WORK_REPO}/scripts/package.sh"

ARCHIVE_999="${WORK_REPO}/dist/silo-bins-9.9.9-linux-amd64.zip"
if [[ ! -f "${ARCHIVE_999}" ]]; then
  fail "expected archive ${ARCHIVE_999} to exist"
fi

if ! grep -rq "${SENTINEL}" "${WORK_REPO}/internal/ui/dist/assets"; then
  fail "expected newly built UI assets to contain edited visible string '${SENTINEL}'"
fi

UNPACK_999="${TMP_ROOT}/unpack-999"
mkdir -p "${UNPACK_999}"
python3 - "${ARCHIVE_999}" "${UNPACK_999}" <<'PY'
import os, sys, zipfile
arc, dst = sys.argv[1], sys.argv[2]
with zipfile.ZipFile(arc, "r") as zf:
    for info in zf.infolist():
        out = os.path.join(dst, info.filename)
        with open(out, "wb") as f:
            f.write(zf.read(info.filename))
        mode = (info.external_attr >> 16) & 0o777
        if mode:
            os.chmod(out, mode)
PY

if [[ ! -x "${UNPACK_999}/plugin" ]]; then
  fail "unpacked plugin binary is not executable"
fi

if ! grep -a -q "${SENTINEL}" "${UNPACK_999}/plugin"; then
  fail "compiled plugin binary does not embed the rebuilt UI string '${SENTINEL}'"
fi

RUNTIME_MANIFEST_999="$("${UNPACK_999}/plugin" manifest)"

python3 - "${UNPACK_999}/manifest.json" "${UNPACK_999}/plugin" "${WORK_REPO}/manifest.json" "${RUNTIME_MANIFEST_999}" "9.9.9" <<'PY'
import hashlib, json, sys

staged_manifest_path, plugin_path, source_manifest_path, runtime_raw, want_version = sys.argv[1:6]

with open(plugin_path, "rb") as f:
    want_checksum = hashlib.sha256(f.read()).hexdigest()

with open(staged_manifest_path, "r", encoding="utf-8") as f:
    staged_text = f.read()
if "__CHECKSUM__" in staged_text:
    raise SystemExit("packaged manifest.json still contains __CHECKSUM__")
staged = json.loads(staged_text)
if staged.get("version") != want_version:
    raise SystemExit(f"packaged manifest.json version = {staged.get('version')!r}, want {want_version!r}")
if staged.get("checksum") != want_checksum:
    raise SystemExit(f"packaged manifest.json checksum = {staged.get('checksum')!r}, want {want_checksum!r}")

runtime = json.loads(runtime_raw)
if runtime.get("version") != want_version:
    raise SystemExit(f"runtime plugin manifest version = {runtime.get('version')!r}, want {want_version!r}")
if runtime.get("checksum") != want_checksum:
    raise SystemExit(f"runtime plugin manifest checksum = {runtime.get('checksum')!r}, want {want_checksum!r}")
plugin_id = runtime.get("pluginId") or runtime.get("plugin_id")
if plugin_id != "silo-bins":
    raise SystemExit(f"runtime plugin manifest plugin_id = {plugin_id!r}, want 'silo-bins'")

with open(source_manifest_path, "r", encoding="utf-8") as f:
    source = json.load(f)
if source.get("version") != "0.1.0" or source.get("checksum") != "__CHECKSUM__":
    raise SystemExit("source manifest.json in repo was unexpectedly modified")
PY
pass "VERSION=9.9.9 archive, packaged manifest.json, embedded UI string, and runtime plugin manifest all match"

echo "==> Test 6 (F28 + F29): Verified ALLOW_PREBUILT_UI=1 succeeds when .source-digest is fresh"
ALLOW_PREBUILT_UI=1 VERSION=8.8.8 "${WORK_REPO}/scripts/package.sh"

ARCHIVE_888="${WORK_REPO}/dist/silo-bins-8.8.8-linux-amd64.zip"
if [[ ! -f "${ARCHIVE_888}" ]]; then
  fail "expected archive ${ARCHIVE_888} to exist"
fi

UNPACK_888="${TMP_ROOT}/unpack-888"
mkdir -p "${UNPACK_888}"
python3 - "${ARCHIVE_888}" "${UNPACK_888}" <<'PY'
import os, sys, zipfile
arc, dst = sys.argv[1], sys.argv[2]
with zipfile.ZipFile(arc, "r") as zf:
    for info in zf.infolist():
        out = os.path.join(dst, info.filename)
        with open(out, "wb") as f:
            f.write(zf.read(info.filename))
        mode = (info.external_attr >> 16) & 0o777
        if mode:
            os.chmod(out, mode)
PY

RUNTIME_MANIFEST_888="$("${UNPACK_888}/plugin" manifest)"
python3 - "${UNPACK_888}/manifest.json" "${RUNTIME_MANIFEST_888}" "8.8.8" <<'PY'
import json, sys
staged = json.load(open(sys.argv[1], "r", encoding="utf-8"))
runtime = json.loads(sys.argv[2])
want = sys.argv[3]
if staged.get("version") != want:
    raise SystemExit(f"staged version = {staged.get('version')!r}, want {want!r}")
if runtime.get("version") != want:
    raise SystemExit(f"runtime version = {runtime.get('version')!r}, want {want!r}")
PY
pass "ALLOW_PREBUILT_UI=1 succeeds with verified fresh digest and VERSION=8.8.8"

echo ""
echo "All F28 & F29 packaging regression tests PASSED."
