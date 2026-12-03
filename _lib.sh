#!/usr/bin/env bash
# Shared helpers for agentic dev setup scripts.
# Source this file; do not execute directly.

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
PARENT_DIR="$(cd "${SCRIPT_DIR}/.." && pwd)"

AGENTIC_NAMESPACE="${AGENTIC_NAMESPACE:-openshift-lightspeed}"
SANDBOX_MODE="${SANDBOX_MODE:-bare-pod}"

# Resolved once by lib::setup_registry; empty until then.
_REGISTRY=""
_INTERNAL_REGISTRY=""

# ---------------------------------------------------------------------------
# Logging
# ---------------------------------------------------------------------------
_RED='\033[0;31m'
_GREEN='\033[0;32m'
_YELLOW='\033[1;33m'
_CYAN='\033[0;36m'
_MAGENTA='\033[0;35m'
_BOLD='\033[1m'
_RESET='\033[0m'

lib::parse_args() {
    case "${1:-}" in
        -h|--help) usage; exit 0 ;;
    esac
}

lib::dev_disclaimer() {
    echo "" >&2
    echo -e " ${_BOLD}${_YELLOW}⚠  ${_RESET}${_BOLD}DEV-ONLY tooling. DO NOT use on production clusters. ${_YELLOW}⚠${_RESET}" >&2
}

_LIB_STEP=0
lib::heading()     { _LIB_STEP=0; echo -e "\n${_BOLD}${_YELLOW}── $* ──${_RESET}" >&2; }
lib::subheading()  { _LIB_STEP=0; echo -e "\n ${_BOLD}${_MAGENTA}▸ $*${_RESET}" >&2; }
lib::step()        { _LIB_STEP=$((_LIB_STEP + 1)); echo -e "\n${_BOLD}${_CYAN} => ${_LIB_STEP}. $*${_RESET}" >&2; }
lib::log_info()    { echo -e "  ${_CYAN}ℹ${_RESET} $*" >&2; }
lib::log_success() { echo -e "  ${_GREEN}✓${_RESET} $*" >&2; }
lib::log_warning() { echo -e "  ${_YELLOW}⚠${_RESET} $*" >&2; }
lib::log_error()   { echo -e "  ${_RED}✗${_RESET} $*" >&2; }

# ---------------------------------------------------------------------------
# Validation
# ---------------------------------------------------------------------------
lib::require_cmd() {
    if ! command -v "$1" >/dev/null 2>&1; then
        lib::log_error "Required command not found: $1"
        exit 1
    fi
}

lib::require_var() {
    local var_name="$1"
    if [[ -z "${!var_name:-}" ]]; then
        lib::log_error "Required env var not set: ${var_name}"
        exit 1
    fi
}

lib::require_oc_login() {
    lib::require_cmd oc
    if ! oc whoami >/dev/null 2>&1; then
        lib::log_error "Not logged into a cluster. Run: oc login ..."
        exit 1
    fi
    if ! oc whoami -t >/dev/null 2>&1; then
        local server
        server=$(oc whoami --show-server 2>/dev/null || echo "<api-server-url>")
        lib::log_error "No OAuth token for the current session."
        lib::log_error "A token-based login is required for registry operations."
        echo "" >&2
        lib::log_info "Option A: Log in with kubeadmin (prompts for password):"
        echo "    oc login -u kubeadmin ${server}" >&2
        echo "" >&2
        lib::log_info "Option B: Copy the login command from the OCP web console:"
        echo "    1. Open the OpenShift web console" >&2
        echo "    2. Click your username (top right) → 'Copy login command'" >&2
        echo "    3. Click 'Display Token' and run the oc login command shown" >&2
        exit 1
    fi
    if ! oc auth can-i create clusterrolebindings >/dev/null 2>&1; then
        lib::log_error "Current user lacks cluster-admin privileges."
        exit 1
    fi
    lib::log_success "Logged in as $(oc whoami) (cluster-admin)"
}

# ---------------------------------------------------------------------------
# Sibling repo resolution
# ---------------------------------------------------------------------------
lib::resolve_sibling() {
    local var_name="$1" default_dir="$2"
    local dir="${!var_name:-${PARENT_DIR}/${default_dir}}"
    if [[ ! -d "$dir" ]]; then
        return 1
    fi
    printf '%s' "$(cd "$dir" && pwd)"
}

# ---------------------------------------------------------------------------
# Registry
# ---------------------------------------------------------------------------
lib::get_registry_hostname() {
    local reg=""
    reg=$(oc registry info --public 2>/dev/null) || true
    if [[ -z "$reg" ]]; then
        reg=$(oc get routes.route.openshift.io -n openshift-image-registry \
            -o jsonpath='{range .items[*]}{.spec.host}{"\n"}{end}' 2>/dev/null | head -1) || true
    fi
    if [[ -z "$reg" ]]; then
        reg=$(oc get configs.imageregistry.operator.openshift.io cluster \
            -o jsonpath='{.status.routes[0].hostname}' 2>/dev/null) || true
    fi
    printf '%s' "$reg"
}

lib::ensure_registry_route() {
    lib::log_info "Patching imageregistry to expose default route..."
    oc patch configs.imageregistry.operator.openshift.io/cluster \
        --type=merge -p '{"spec":{"defaultRoute":true}}' >&2 || {
        lib::log_error "Failed to patch imageregistry (need cluster-admin)"
        exit 1
    }
    local wait=0
    while [[ $wait -lt 60 ]]; do
        _REGISTRY=$(lib::get_registry_hostname)
        [[ -n "$_REGISTRY" ]] && return 0
        [[ $wait -eq 0 ]] && lib::log_info "Waiting for registry hostname (up to ~120s)..."
        sleep 2
        wait=$((wait + 1))
    done
    lib::log_error "Registry hostname not available after waiting"
    exit 1
}

lib::setup_registry() {
    local ns="${1:-${AGENTIC_NAMESPACE}}"
    _INTERNAL_REGISTRY="image-registry.openshift-image-registry.svc:5000"
    if [[ -n "${BUILD_IN_CLUSTER:-}" ]]; then
        lib::ensure_namespace "${ns}"
        lib::log_info "BUILD_IN_CLUSTER set — images are built by OpenShift builds (no podman)"
        return 0
    fi
    lib::require_cmd podman

    _REGISTRY=$(lib::get_registry_hostname)
    if [[ -z "$_REGISTRY" ]]; then
        lib::ensure_registry_route
    fi
    _INTERNAL_REGISTRY="image-registry.openshift-image-registry.svc:5000"

    lib::log_info "Registry: ${_REGISTRY}"

    lib::ensure_namespace "${ns}"
    lib::log_info "Waiting for builder SA in ${ns}..."
    local retries=0
    while ! oc get sa builder -n "${ns}" >/dev/null 2>&1; do
        retries=$((retries + 1))
        if (( retries > 30 )); then
            lib::log_error "Timed out waiting for builder SA in ${ns}"
            exit 1
        fi
        sleep 1
    done
    local token
    token=$(oc create token builder -n "${ns}")
    if ! podman login -u unused --password "${token}" --tls-verify=false "${_REGISTRY}" >&2; then
        lib::log_error "podman login to ${_REGISTRY} failed"
        exit 1
    fi
    lib::log_success "Logged into registry (builder SA in ${ns})"
}

lib::ensure_namespace() {
    local ns="${1:-${AGENTIC_NAMESPACE}}"
    oc create namespace "${ns}" >/dev/null 2>&1 || true
    lib::log_success "Namespace ${ns} ready"
}

# ---------------------------------------------------------------------------
# Build (local only)
# ---------------------------------------------------------------------------
lib::build_local() {
    local name="$1" source_dir="$2" containerfile="${3:-}"

    if [[ -z "$containerfile" ]]; then
        if [[ -f "${source_dir}/Dockerfile" ]]; then
            containerfile="Dockerfile"
        elif [[ -f "${source_dir}/Containerfile" ]]; then
            containerfile="Containerfile"
        else
            lib::log_error "No Dockerfile or Containerfile found in ${source_dir}"
            exit 1
        fi
    fi

    local local_img="localhost/${name}:dev"

    lib::log_info "Building ${name} from ${source_dir}/${containerfile}..."
    podman build -t "${local_img}" -f "${source_dir}/${containerfile}" "${source_dir}" >&2

    lib::log_success "${name} → ${local_img}"
    printf '%s' "${local_img}"
}

# ---------------------------------------------------------------------------
# Build + push
# ---------------------------------------------------------------------------
lib::build_and_push() {
    local name="$1" source_dir="$2" containerfile="${3:-}" ns="${4:-${AGENTIC_NAMESPACE}}"

    if [[ -z "$containerfile" ]]; then
        if [[ -f "${source_dir}/Dockerfile" ]]; then
            containerfile="Dockerfile"
        elif [[ -f "${source_dir}/Containerfile" ]]; then
            containerfile="Containerfile"
        else
            lib::log_error "No Dockerfile or Containerfile found in ${source_dir}"
            exit 1
        fi
    fi

    if [[ -n "${BUILD_IN_CLUSTER:-}" ]]; then
        lib::build_in_cluster "${name}" "${source_dir}" "${containerfile}" "${ns}"
        return 0
    fi

    local push_img="${_REGISTRY}/${ns}/${name}:dev"
    local internal_img="${_INTERNAL_REGISTRY}/${ns}/${name}:dev"

    lib::log_info "Building ${name} from ${source_dir}/${containerfile}..."
    podman build -t "${push_img}" -f "${source_dir}/${containerfile}" "${source_dir}" >&2

    # Ensure imagestream exists so the push target is valid.
    oc create imagestream "${name}" -n "${ns}" >/dev/null 2>&1 || true

    lib::log_info "Pushing ${push_img}..."
    podman push --tls-verify=false "${push_img}" >&2

    lib::log_success "${name} → ${internal_img}"

    # Return the in-cluster image reference.
    printf '%s' "${internal_img}"
}

# ---------------------------------------------------------------------------
# Build in the cluster (OpenShift binary build, no podman)
# ---------------------------------------------------------------------------
# Uploads source_dir to an OpenShift Docker-strategy build that pushes
# <ns>/<name>:<tag> to the internal registry. Prints the in-cluster image.
# Builds run in BUILD_NAMESPACE (default cvo-dev): target namespaces may deny
# all egress (e.g. the console plugin namespace), which would hang the build.
lib::build_in_cluster() {
    local name="$1" source_dir="$2" containerfile="$3" ns="$4" tag="${5:-dev}"
    local build_ns="${BUILD_NAMESPACE:-cvo-dev}"
    lib::ensure_namespace "${ns}"
    lib::ensure_namespace "${build_ns}"
    oc create imagestream "${name}" -n "${ns}" >/dev/null 2>&1 || true
    if [[ "${ns}" != "${build_ns}" ]]; then
        oc policy add-role-to-user system:image-builder \
            "system:serviceaccount:${build_ns}:builder" -n "${ns}" >/dev/null
    fi
    oc apply -f - >&2 <<YAML
apiVersion: build.openshift.io/v1
kind: BuildConfig
metadata:
  name: ${name}
  namespace: ${build_ns}
spec:
  source:
    type: Binary
  strategy:
    type: Docker
    dockerStrategy:
      dockerfilePath: ${containerfile}
  output:
    to:
      kind: ImageStreamTag
      namespace: ${ns}
      name: ${name}:${tag}
YAML
    lib::log_info "Building ${name} in ${build_ns} from ${source_dir}/${containerfile}..."
    oc start-build "${name}" -n "${build_ns}" --from-dir="${source_dir}" --follow --wait >&2
    lib::log_success "${name} → ${ns}/${name}:${tag}"
    printf '%s' "image-registry.openshift-image-registry.svc:5000/${ns}/${name}:${tag}"
}

# ---------------------------------------------------------------------------
# Image detection
# ---------------------------------------------------------------------------
lib::detect_registry_image() {
    local name="$1" ns="${2:-${AGENTIC_NAMESPACE}}"
    local ref=""
    for tag in dev latest; do
        ref=$(oc get imagestream -n "${ns}" "${name}" \
            -o jsonpath="{.status.tags[?(@.tag==\"${tag}\")].items[0].dockerImageReference}" 2>/dev/null || echo "")
        if [[ -n "${ref}" ]]; then
            printf '%s' "${ref}"
            return 0
        fi
    done
    return 1
}

# ---------------------------------------------------------------------------
# Wait helpers
# ---------------------------------------------------------------------------
lib::wait_for_deployment() {
    local name="$1" ns="${2:-${AGENTIC_NAMESPACE}}" timeout="${3:-300s}"
    lib::log_info "Waiting for deployment/${name} (timeout ${timeout})..."
    if oc rollout status "deployment/${name}" -n "${ns}" --timeout="${timeout}" >/dev/null 2>&1; then
        lib::log_success "deployment/${name} is ready"
    else
        lib::log_error "deployment/${name} did not become ready within ${timeout}"
        oc get pods -n "${ns}" -l app="${name}" -o wide 2>/dev/null || true
        return 1
    fi
}

lib::ensure_pull_secret() {
    local ns="${1:-${AGENTIC_NAMESPACE}}" sa="${2:-default}"
    local token
    token=$(oc create token builder -n "${ns}")
    oc -n "${ns}" create secret docker-registry internal-registry-pull \
        --docker-server="${_INTERNAL_REGISTRY}" \
        --docker-username="builder" \
        --docker-password="${token}" \
        --dry-run=client -o yaml | oc apply -f - >&2
    oc -n "${ns}" secrets link "serviceaccount/${sa}" internal-registry-pull --for=pull 2>/dev/null || true
}
