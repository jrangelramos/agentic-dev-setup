#!/usr/bin/env bash
# Build (via build.sh) and push the app image to its registry, then print the
# pinnable digest reference. Requires a prior `podman login quay.io`.
#
#   ./hack/publish.sh                      # quay.io/jrangelramos/cluster-update-dev-setup:latest
#   IMAGE=quay.io/me/app:v1 ./hack/publish.sh

set -euo pipefail

APP_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
REPO_DIR="$(cd "${APP_DIR}/.." && pwd)"
source "${REPO_DIR}/_lib.sh"

IMAGE="${IMAGE:-quay.io/jefframos/cluster-update-dev-setup:latest}"

lib::require_cmd podman

IMAGE="${IMAGE}" "${APP_DIR}/hack/build.sh" >/dev/null

lib::step "Pushing ${IMAGE}..."
digestfile="$(mktemp)"
trap 'rm -f "${digestfile}"' EXIT
podman push --digestfile="${digestfile}" "${IMAGE}" >&2

repo="${IMAGE%%:*}"; repo="${repo%@*}"
pinned="${repo}@$(cat "${digestfile}")"

lib::log_success "Pushed ${IMAGE}"
lib::log_info "Pin this digest in deploy/setup-pre.yaml:"
echo "${pinned}"
