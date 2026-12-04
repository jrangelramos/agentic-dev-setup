#!/usr/bin/env bash
# Cross-compile the installer CLIs for linux and mac into ./dist:
#   dev-setup       installs setup.yaml      (builds in the cluster)
#   dev-setup-pre   installs setup-pre.yaml  (pre-built image, no build)
#
#   ./hack/build-cli.sh

set -euo pipefail

APP_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
REPO_DIR="$(cd "${APP_DIR}/.." && pwd)"
source "${REPO_DIR}/_lib.sh"

lib::require_cmd go

DIST="${APP_DIR}/dist"
RAW="https://raw.githubusercontent.com/jrangelramos/agentic-dev-setup/main/cluster-update-dev-setup/deploy"
mkdir -p "${DIST}"

# build <name> <os> <arch> [extra-ldflags]
build() {
  local name="$1" os="$2" arch="$3" extra="${4:-}" out="${DIST}/$1-$2-$3"
  lib::log_info "building ${out}"
  ( cd "${APP_DIR}" && CGO_ENABLED=0 GOOS="${os}" GOARCH="${arch}" \
      go build -trimpath -ldflags="-s -w ${extra}" -o "${out}" ./installer )
}

PRE_FLAGS="-X main.prebuilt=1 -X main.manifestURL=${RAW}/setup-pre.yaml"

lib::step "Cross-compiling dev-setup and dev-setup-pre..."
for platform in "linux amd64" "linux arm64" "darwin amd64" "darwin arm64"; do
  read -r os arch <<<"${platform}"
  build dev-setup     "${os}" "${arch}"
  build dev-setup-pre "${os}" "${arch}" "${PRE_FLAGS}"
done

lib::log_success "Binaries in ${DIST}:"
ls -1 "${DIST}" >&2
