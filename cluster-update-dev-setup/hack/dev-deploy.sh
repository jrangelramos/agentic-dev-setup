#!/usr/bin/env bash
# Dev loop: apply the same YAML users paste, then build IN the cluster from the
# local working tree (instead of GitHub main). No podman or registry login needed;
# the Deployment's image trigger rolls out the new image.

set -euo pipefail

APP_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
REPO_DIR="$(cd "${APP_DIR}/.." && pwd)"
source "${REPO_DIR}/_lib.sh"

NS=cvo-dev
NAME=cluster-update-dev-setup

lib::require_oc_login

lib::step "Applying deploy/${NAME}.yaml..."
oc apply -f "${APP_DIR}/deploy/${NAME}.yaml" >&2

lib::step "Building in the cluster from ${REPO_DIR}..."
oc start-build "${NAME}" -n "${NS}" --from-dir="${REPO_DIR}" --follow --wait >&2

lib::step "Waiting for the new image to roll out..."
sleep 5
lib::wait_for_deployment "${NAME}" "${NS}" 180s

lib::log_success "Open: https://$(oc get route "${NAME}" -n "${NS}" -o jsonpath='{.spec.host}')"
