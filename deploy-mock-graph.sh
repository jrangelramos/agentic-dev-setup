#!/usr/bin/env bash
# Deploy a mock Cincinnati graph for CVO upgrade testing.
#
# Creates a minimal Cincinnati-compatible graph with the cluster's current
# version as source and 1-4 real release images as upgrade targets. Deploys
# nginx on the cluster to serve the graph, and patches clusterversion to use it.
#
# Usage: ./deploy-mock-graph.sh [flags]
#
# Flags:
#   --from-ci       Fetch targets from CI graph (amd64.ocp.releases.ci.openshift.org)
#   --from-stable   Fetch targets from stable mirror (GA/EUS on quay.io)
#   --from-mirror   Fetch targets from dev-preview mirror (ec builds on quay.io)
#   --hint <prefix> Filter versions by prefix (e.g. "5.1", "4.17")
#   --delete        Tear down mock graph + restore clusterversion upstream
#   --dry-run       Stage files locally but don't deploy
#   -h, --help      Show this help
#
# Examples:
#   ./deploy-mock-graph.sh --from-stable --hint 4.17
#   ./deploy-mock-graph.sh --from-ci --hint 5.1
#   ./deploy-mock-graph.sh --from-ci --hint 5.1 --dry-run
#   ./deploy-mock-graph.sh --delete
#   ./deploy-mock-graph.sh                            # fully interactive

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=./_lib.sh
source "${SCRIPT_DIR}/_lib.sh"

# -- Constants ----------------------------------------------------------------

MOCK_NS="mock-graph"
STAGING_DIR="${SCRIPT_DIR}/.mock-graph"
CI_GRAPH_URL="https://amd64.ocp.releases.ci.openshift.org/graph"
MIRROR_STABLE="https://mirror.openshift.com/pub/openshift-v4/clients/ocp"
MIRROR_DEVPREVIEW="https://mirror.openshift.com/pub/openshift-v4/clients/ocp-dev-preview"
QUAY_RELEASE="quay.io/openshift-release-dev/ocp-release"
NGINX_IMAGE="docker.io/nginxinc/nginx-unprivileged:1.27-alpine"

# -- Usage --------------------------------------------------------------------

usage() {
    cat <<EOF
Deploy a mock Cincinnati graph for CVO upgrade testing.

Usage:
  ./deploy-mock-graph.sh [flags]

Flags:
  --from-ci       Fetch targets from CI graph (pre-release, nightly)
  --from-stable   Fetch targets from stable mirror (GA/EUS releases)
  --from-mirror   Fetch targets from dev-preview mirror (ec builds)
  --hint <prefix> Filter versions by prefix (e.g. "5.1", "4.17")
  --delete        Tear down mock graph and restore clusterversion
  --dry-run       Stage files locally but don't deploy
  -h, --help      Show this help

Examples:
  ./deploy-mock-graph.sh --from-stable --hint 4.17
  ./deploy-mock-graph.sh --from-ci --hint 5.1
  ./deploy-mock-graph.sh --from-ci --dry-run
  ./deploy-mock-graph.sh --delete
  ./deploy-mock-graph.sh                  # fully interactive
EOF
}

# -- Parse flags --------------------------------------------------------------

HINT=""
SOURCE=""
FLAG_DELETE=false
FLAG_DRY_RUN=false

while [[ $# -gt 0 ]]; do
    case "$1" in
        -h|--help)     usage; exit 0 ;;
        --from-ci)     SOURCE="ci" ;;
        --from-stable) SOURCE="stable" ;;
        --from-mirror) SOURCE="mirror" ;;
        --hint)        HINT="${2:?--hint requires a value}"; shift ;;
        --delete)      FLAG_DELETE=true ;;
        --dry-run)     FLAG_DRY_RUN=true ;;
        -*)            lib::log_error "Unknown flag: $1"; usage >&2; exit 1 ;;
        *)             HINT="$1" ;;
    esac
    shift
done

# -- Delete mode --------------------------------------------------------------

if [[ "$FLAG_DELETE" == true ]]; then
    lib::require_cmd oc
    lib::require_oc_login

    lib::subheading "Removing mock Cincinnati graph"

    lib::step "Clearing clusterversion upstream..."
    oc patch clusterversion version --type merge \
        -p '{"spec":{"upstream":"","channel":""}}' 2>&1 | grep -v "^Warning:" >&2 || true
    lib::log_success "Cleared spec.upstream and spec.channel"

    lib::step "Deleting namespace ${MOCK_NS}..."
    oc delete namespace "${MOCK_NS}" --ignore-not-found >&2
    lib::log_success "Namespace deleted"

    if [[ -d "${STAGING_DIR}" ]]; then
        rm -rf "${STAGING_DIR}"
        lib::log_success "Removed staging directory"
    fi

    lib::log_success "Mock graph removed."
    exit 0
fi

# -- Prerequisites ------------------------------------------------------------

lib::dev_disclaimer
lib::subheading "Mock Cincinnati Graph"

lib::step "Checking prerequisites..."
for cmd in oc jq curl; do
    lib::require_cmd "$cmd"
done
lib::require_oc_login

# -- Detect cluster state -----------------------------------------------------

lib::step "Detecting cluster version..."

CURRENT_VERSION=$(oc get clusterversion version -o jsonpath='{.status.desired.version}')
CURRENT_IMAGE=$(oc get clusterversion version -o jsonpath='{.status.desired.image}')

if [[ -z "$CURRENT_VERSION" || -z "$CURRENT_IMAGE" ]]; then
    lib::log_error "Could not determine cluster version or release image."
    exit 1
fi

lib::log_success "Current version: ${CURRENT_VERSION}"
lib::log_success "Release image:   ${CURRENT_IMAGE}"

# -- Source selection ----------------------------------------------------------

if [[ -z "$SOURCE" ]]; then
    echo "" >&2
    echo "  Sources:" >&2
    echo "    1) Stable mirror  — GA & EUS releases (quay.io, standard pull-secret)" >&2
    echo "    2) Dev-preview    — ec builds (quay.io, standard pull-secret)" >&2
    echo "    3) CI graph       — pre-release, nightly (CI auth required)" >&2
    echo "" >&2
    read -rp "  Choose source [1/2/3]: " src_choice
    case "$src_choice" in
        1) SOURCE="stable" ;;
        2) SOURCE="mirror" ;;
        3) SOURCE="ci" ;;
        *) lib::log_error "Invalid choice. Enter 1, 2, or 3."; exit 1 ;;
    esac
fi

# -- Version filter prompt -----------------------------------------------------

if [[ -z "$HINT" ]]; then
    DEFAULT_HINT=$(echo "$CURRENT_VERSION" | grep -oP '^\d+\.\d+')
    echo "" >&2
    read -rp "  Filter versions by prefix (e.g. \"${DEFAULT_HINT}\", \"5.1\") [${DEFAULT_HINT}]: " HINT
    HINT="${HINT:-$DEFAULT_HINT}"
fi

# -- Fetch available versions -------------------------------------------------

lib::step "Fetching available versions matching '${HINT}' (source: ${SOURCE})..."

VERSIONS=()
PAYLOADS=()

if [[ "$SOURCE" == "ci" ]]; then
    CI_JSON=$(curl -s "$CI_GRAPH_URL") || { lib::log_error "Failed to fetch CI graph"; exit 1; }

    while IFS=$'\t' read -r ver payload; do
        [[ -n "$ver" ]] || continue
        VERSIONS+=("$ver")
        PAYLOADS+=("$payload")
    done < <(
        if [[ -n "$HINT" ]]; then
            echo "$CI_JSON" | jq -r --arg h "$HINT" \
                '.nodes[] | select(.version | startswith($h)) | [.version, .payload] | @tsv' | sort -V
        else
            echo "$CI_JSON" | jq -r '.nodes[] | [.version, .payload] | @tsv' | sort -V | tail -20
        fi
    )
else
    if [[ "$SOURCE" == "stable" ]]; then
        BASE_URL="$MIRROR_STABLE"
    else
        BASE_URL="$MIRROR_DEVPREVIEW"
    fi

    ALL_MIRROR=$(curl -s "${BASE_URL}/" \
        | grep -oP 'href="\K[^"]+(?=/")' \
        | grep -v '^\.\.' \
        | grep -E '^[0-9]+\.' \
        | sort -V)

    if [[ -n "$HINT" ]]; then
        ALL_MIRROR=$(echo "$ALL_MIRROR" | grep -E "^${HINT//./\\.}" || true)
    else
        ALL_MIRROR=$(echo "$ALL_MIRROR" | tail -20)
    fi

    while IFS= read -r ver; do
        [[ -n "$ver" ]] || continue
        VERSIONS+=("$ver")
        PAYLOADS+=("${QUAY_RELEASE}:${ver}-x86_64")
    done <<< "$ALL_MIRROR"
fi

if [[ ${#VERSIONS[@]} -eq 0 ]]; then
    lib::log_error "No versions found${HINT:+ matching '${HINT}'}."
    [[ -z "$HINT" ]] || lib::log_info "Try a broader hint or omit --hint."
    exit 1
fi

lib::log_success "Found ${#VERSIONS[@]} versions"

# -- Pick targets --------------------------------------------------------------

lib::step "Select upgrade targets..."

echo "" >&2
for i in "${!VERSIONS[@]}"; do
    printf "  %3d) %s\n" "$((i + 1))" "${VERSIONS[$i]}" >&2
done
echo "" >&2
read -rp "  Select targets (comma-separated, e.g. 1,3,4) [max 8]: " choices

IFS=',' read -ra picks <<< "$choices"
PICKED_VERSIONS=()
PICKED_PAYLOADS=()

for pick in "${picks[@]}"; do
    pick=$(echo "$pick" | tr -d ' ')
    if [[ ! "$pick" =~ ^[0-9]+$ ]] || (( pick < 1 || pick > ${#VERSIONS[@]} )); then
        lib::log_error "Invalid selection: ${pick}"
        exit 1
    fi
    idx=$((pick - 1))
    PICKED_VERSIONS+=("${VERSIONS[$idx]}")
    PICKED_PAYLOADS+=("${PAYLOADS[$idx]}")
done

if [[ ${#PICKED_VERSIONS[@]} -eq 0 ]]; then
    lib::log_error "No targets selected."
    exit 1
fi
if [[ ${#PICKED_VERSIONS[@]} -gt 8 ]]; then
    lib::log_error "Too many targets (max 8)."
    exit 1
fi

lib::log_success "Selected: ${PICKED_VERSIONS[*]}"

# -- CI pull-secret check -----------------------------------------------------

if [[ "$SOURCE" == "ci" ]]; then
    lib::step "Checking CI registry credentials in cluster pull-secret..."

    HAS_CI_AUTH=false
    if oc get secret pull-secret -n openshift-config -o jsonpath='{.data.\.dockerconfigjson}' 2>/dev/null \
        | base64 -d 2>/dev/null \
        | jq -e '.auths["registry.ci.openshift.org"]' &>/dev/null; then
        HAS_CI_AUTH=true
    fi

    if [[ "$HAS_CI_AUTH" == true ]]; then
        lib::log_success "CI registry credentials found in cluster pull-secret"
    else
        lib::log_warning "CI registry credentials NOT found in cluster pull-secret."
        echo "" >&2
        echo "  The mock graph will deploy, but CVO won't be able to pull" >&2
        echo "  target release images without CI auth in the pull-secret." >&2
        echo "" >&2
        echo "  To add CI credentials to the cluster pull-secret:" >&2
        echo "" >&2
        echo "    1. Get your CI token:" >&2
        echo "       Open  https://console-openshift-console.apps.ci.l2s4.p1.openshiftapps.com/" >&2
        echo "       Log in → click your username (top right) → 'Copy login command'" >&2
        echo "       → 'Display Token' → copy the token (starts with sha256~)" >&2
        echo "" >&2
        echo "    2. Extract, merge, and update the cluster pull-secret:" >&2
        echo "" >&2
        echo "       # Extract current pull-secret" >&2
        echo "       oc get secret pull-secret -n openshift-config \\" >&2
        echo "         -o jsonpath='{.data.\\.dockerconfigjson}' | base64 -d > /tmp/pull-secret.json" >&2
        echo "" >&2
        echo "       # Add CI registry auth (paste your token when prompted)" >&2
        echo "       podman login --authfile /tmp/pull-secret.json registry.ci.openshift.org" >&2
        echo "" >&2
        echo "       # Update the cluster pull-secret" >&2
        echo "       oc set data secret/pull-secret -n openshift-config \\" >&2
        echo "         --from-file=.dockerconfigjson=/tmp/pull-secret.json" >&2
        echo "" >&2
        echo "       rm /tmp/pull-secret.json" >&2
        echo "" >&2
        echo "  Or use --from-stable / --from-mirror instead" >&2
        echo "  (standard Red Hat pull-secret is sufficient)." >&2
        echo "" >&2
        read -rp "  Continue anyway? [y/N]: " reply
        if [[ ! "$reply" =~ ^[Yy] ]]; then
            exit 0
        fi
    fi
fi

# -- Resolve payloads to digests ----------------------------------------------
# CVO signature verification requires release images pinned by digest
# (@sha256:...), not a mutable tag. Resolve any tag-based payload now.

lib::step "Resolving target images to digests..."

for i in "${!PICKED_PAYLOADS[@]}"; do
    ref="${PICKED_PAYLOADS[$i]}"
    if [[ "$ref" == *"@sha256:"* ]]; then
        continue
    fi
    digest=$(oc image info "$ref" -o json 2>/dev/null | jq -r '.digest // empty')
    if [[ -z "$digest" ]]; then
        lib::log_error "Could not resolve digest for ${ref}"
        lib::log_error "The image may not be accessible. Check your pull credentials."
        exit 1
    fi
    PICKED_PAYLOADS[$i]="${ref%:*}@${digest}"
    lib::log_success "${PICKED_VERSIONS[$i]} → @${digest:0:19}..."
done

# -- Build graph JSON ----------------------------------------------------------

lib::step "Building Cincinnati graph..."

TARGETS_JSON='[]'
for i in "${!PICKED_VERSIONS[@]}"; do
    TARGETS_JSON=$(echo "$TARGETS_JSON" | jq \
        --arg v "${PICKED_VERSIONS[$i]}" \
        --arg p "${PICKED_PAYLOADS[$i]}" \
        '. += [{"version": $v, "payload": $p}]')
done

GRAPH_JSON=$(jq -n \
    --arg cv "$CURRENT_VERSION" \
    --arg ci "$CURRENT_IMAGE" \
    --argjson targets "$TARGETS_JSON" \
    '{
        nodes: ([{"version": $cv, "payload": $ci}] + $targets),
        edges: [$targets | to_entries[] | [0, .key + 1]]
    }')

lib::log_success "Graph: ${CURRENT_VERSION} → ${PICKED_VERSIONS[*]}"

# -- Stage manifests -----------------------------------------------------------

lib::step "Staging deployment files..."

rm -rf "${STAGING_DIR}"
mkdir -p "${STAGING_DIR}"

# graph.json
echo "$GRAPH_JSON" > "${STAGING_DIR}/graph.json"

# nginx.conf
cat > "${STAGING_DIR}/nginx.conf" <<'NGINX'
server {
    listen 8080;
    server_name _;
    location / {
        default_type application/json;
        root /data;
        try_files /graph.json =404;
    }
}
NGINX

# 01-configmap.yaml
oc create configmap mock-graph-config \
    --from-file=graph.json="${STAGING_DIR}/graph.json" \
    --from-file=nginx.conf="${STAGING_DIR}/nginx.conf" \
    -n "${MOCK_NS}" \
    --dry-run=client -o yaml > "${STAGING_DIR}/01-configmap.yaml"

CONFIG_HASH=$(sha256sum "${STAGING_DIR}/graph.json" | cut -c1-8)

# 02-deployment.yaml
cat > "${STAGING_DIR}/02-deployment.yaml" <<EOF
apiVersion: apps/v1
kind: Deployment
metadata:
  name: mock-graph
  namespace: ${MOCK_NS}
  labels:
    app: mock-graph
spec:
  replicas: 1
  selector:
    matchLabels:
      app: mock-graph
  template:
    metadata:
      labels:
        app: mock-graph
      annotations:
        mock-graph/config-hash: "${CONFIG_HASH}"
    spec:
      containers:
      - name: nginx
        image: ${NGINX_IMAGE}
        ports:
        - containerPort: 8080
        volumeMounts:
        - name: config
          mountPath: /etc/nginx/conf.d
          readOnly: true
        - name: data
          mountPath: /data
          readOnly: true
        resources:
          limits:
            cpu: 100m
            memory: 64Mi
          requests:
            cpu: 10m
            memory: 16Mi
      volumes:
      - name: config
        configMap:
          name: mock-graph-config
          items:
          - key: nginx.conf
            path: default.conf
      - name: data
        configMap:
          name: mock-graph-config
          items:
          - key: graph.json
            path: graph.json
EOF

# 03-service.yaml
cat > "${STAGING_DIR}/03-service.yaml" <<EOF
apiVersion: v1
kind: Service
metadata:
  name: mock-graph
  namespace: ${MOCK_NS}
  labels:
    app: mock-graph
spec:
  selector:
    app: mock-graph
  ports:
  - port: 8080
    targetPort: 8080
    protocol: TCP
EOF

# 04-route.yaml
cat > "${STAGING_DIR}/04-route.yaml" <<EOF
apiVersion: route.openshift.io/v1
kind: Route
metadata:
  name: mock-graph
  namespace: ${MOCK_NS}
  labels:
    app: mock-graph
spec:
  to:
    kind: Service
    name: mock-graph
  port:
    targetPort: 8080
  tls:
    termination: edge
    insecureEdgeTerminationPolicy: Allow
EOF

echo "" >&2
lib::log_success "Files staged at: ${STAGING_DIR}/"
echo "" >&2
echo "  graph.json           — Cincinnati graph (${CURRENT_VERSION} → ${#PICKED_VERSIONS[@]} targets)" >&2
echo "  nginx.conf           — nginx configuration" >&2
echo "  01-configmap.yaml    — ConfigMap (embeds graph + nginx config)" >&2
echo "  02-deployment.yaml   — nginx deployment (1 replica)" >&2
echo "  03-service.yaml      — ClusterIP service (port 8080)" >&2
echo "  04-route.yaml        — Edge-TLS route" >&2
echo "" >&2

# -- Dry-run exits here -------------------------------------------------------

if [[ "$FLAG_DRY_RUN" == true ]]; then
    echo "  Graph JSON:" >&2
    jq . "${STAGING_DIR}/graph.json" >&2
    echo "" >&2
    lib::log_info "Dry run — files staged but not deployed."
    exit 0
fi

# -- Confirm and deploy --------------------------------------------------------

read -rp "  Deploy to cluster? [Y/n]: " reply
if [[ "$reply" =~ ^[Nn] ]]; then
    lib::log_info "Aborted. Files remain at ${STAGING_DIR}/"
    exit 0
fi

lib::step "Deploying to cluster..."

lib::ensure_namespace "${MOCK_NS}"
for f in "${STAGING_DIR}/"*.yaml; do
    oc apply -f "$f" >&2
done
lib::wait_for_deployment "mock-graph" "${MOCK_NS}" "120s"

# Wait for route to become responsive
ROUTE_HOST=$(oc get route mock-graph -n "${MOCK_NS}" -o jsonpath='{.spec.host}')
lib::log_info "Waiting for route to become responsive..."
for i in $(seq 1 30); do
    if curl -s -o /dev/null -w '' --max-time 3 "http://${ROUTE_HOST}" 2>/dev/null; then
        break
    fi
    sleep 2
done
lib::log_success "Route is live: http://${ROUTE_HOST}"

# -- Patch clusterversion ------------------------------------------------------

lib::step "Patching clusterversion upstream..."

UPSTREAM_URL="http://${ROUTE_HOST}"

# CVO needs a moment to settle before accepting the new graph.
sleep 5

oc patch clusterversion version --type merge \
    -p "{\"spec\":{\"upstream\":\"${UPSTREAM_URL}\",\"channel\":\"mock-upgrade\"}}" \
    2>&1 | grep -v "^Warning:" >&2
lib::log_success "Set upstream → ${UPSTREAM_URL}"
lib::log_success "Set channel  → mock-upgrade"

# -- Summary -------------------------------------------------------------------

printf '%b' "$(cat <<DONE

════════════════════════════════════════════════════════════════
  Mock Cincinnati graph deployed!

  Current:   ${CURRENT_VERSION}
  Targets:   ${PICKED_VERSIONS[*]}
  Upstream:  ${UPSTREAM_URL}
  Route:     http://${ROUTE_HOST}
════════════════════════════════════════════════════════════════

── Next steps ──────────────────────────────────────────────────

  1. Check for available upgrades:

     oc adm upgrade

  2. Watch CVO logs:

     oc logs -n openshift-cluster-version \\
       -l k8s-app=cluster-version-operator -f

  3. Check agenticruns:

     oc get agenticruns -n ${AGENTIC_NAMESPACE}

  4. Inspect the graph externally:

     curl -s http://${ROUTE_HOST} | jq .

  5. Tear down when done:

     ./deploy-mock-graph.sh --delete

────────────────────────────────────────────────────────────────
DONE
)" >&2
