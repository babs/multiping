#!/usr/bin/env bash
set -euo pipefail

MODULE="$(awk '/^module / {print $2; exit}' go.mod)"
readonly MODULE
readonly BINBASE="${MODULE##*/}"
VERSION="${VERSION:-${GITHUB_REF_NAME:-v0.0.0}}"
readonly VERSION
COMMIT_HASH="$(git rev-parse --short HEAD 2>/dev/null || echo '00000000')"
readonly COMMIT_HASH
DIRTY=""
if ! git diff --quiet 2>/dev/null; then
  DIRTY="-dirty"
fi
readonly DIRTY
BUILD_TIMESTAMP="$(date -u '+%Y-%m-%dT%H:%M:%SZ')"
readonly BUILD_TIMESTAMP
BUILDER="$(go version)"
readonly BUILDER

checksum_tmp="$(mktemp)"
trap 'rm -f "$checksum_tmp"' EXIT

rm -rf dist
mkdir -p dist

readonly LDFLAGS=(
  "-s"
  "-w"
  "-X 'main.Version=${VERSION}'"
  "-X 'main.CommitHash=${COMMIT_HASH}${DIRTY}'"
  "-X 'main.BuildTimestamp=${BUILD_TIMESTAMP}'"
  "-X 'main.Builder=${BUILDER}'"
)

echo "[*] Build info"
echo "   Version=${VERSION}"
echo "   CommitHash=${COMMIT_HASH}${DIRTY}"
echo "   BuildTimestamp=${BUILD_TIMESTAMP}"
echo "   Builder=${BUILDER}"

echo "[*] go builds:"
for DIST in {linux,openbsd,freebsd}/{amd64,arm,arm64,386} windows/{amd64,arm64,386} darwin/{amd64,arm64}; do
  GOOS="${DIST%/*}"
  GOARCH="${DIST#*/}"
  echo "[+]   ${DIST}:"
  echo "[-]    - build"
  SUFFIX=""
  if [[ "$GOOS" == "windows" ]]; then
    SUFFIX=".exe"
  fi
  TARGET="${BINBASE}-${GOOS}-${GOARCH}"
  env CGO_ENABLED=0 GOOS="$GOOS" GOARCH="$GOARCH" \
    go build -ldflags="${LDFLAGS[*]}" -mod vendor -o "dist/${TARGET}${SUFFIX}" .
  (cd dist && sha256sum "${TARGET}${SUFFIX}") | tee -a "$checksum_tmp"
  if [[ -z "${NOCOMPRESS:-}" ]]; then
    echo "[-]    - compress"
    if [[ "$GOOS" == "windows" ]]; then
      xz --keep "dist/${TARGET}${SUFFIX}"
      (cd dist && zip -qm9 "${TARGET}.zip" "${TARGET}${SUFFIX}")
    else
      xz "dist/${TARGET}"
    fi
  fi
done

echo "[*] sha256sum"
(cd dist && sha256sum -- *) | tee -a "$checksum_tmp"
chmod 0644 "$checksum_tmp"
mv "$checksum_tmp" "dist/${BINBASE}.sha256sum"

echo "[*] done"
