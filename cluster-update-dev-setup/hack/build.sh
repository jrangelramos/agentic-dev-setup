#!/usr/bin/env bash
# Build the app image locally with podman (no cluster needed).
# The Containerfile's build context is the REPO ROOT (it copies _lib.sh and the
# install-*.sh scripts), so we build from there.
#
#   ./hack/build.sh                      # quay.io/jrangelramos/cluster-update-dev-setup:latest
#   IMAGE=quay.io/me/app:v1 ./hack/build.sh

set -euo pipefail

APP_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
REPO_DIR="$(cd "${APP_DIR}/.." && pwd)"
source "${REPO_DIR}/_lib.sh"

IMAGE="${IMAGE:-quay.io/jefframos/cluster-update-dev-setup:latest}"

lib::require_cmd podman

lib::step "Building ${IMAGE}..."
podman build -f "${APP_DIR}/Containerfile" -t "${IMAGE}" "${REPO_DIR}" >&2

lib::log_success "Built ${IMAGE}"
echo "${IMAGE}"
