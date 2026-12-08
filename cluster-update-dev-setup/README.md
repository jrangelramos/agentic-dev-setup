# cluster-update-dev-setup

A small web app that runs **inside the OpenShift cluster** and guides you, step by step, to:

1. Read the setup guide
2. Install the Lightspeed Agentic Operator
3. Configure the LLM (Anthropic, Anthropic on Vertex AI, OpenAI)
4. Deploy (or remove) a mock Cincinnati graph with fake upgrade targets

You only need a web browser and a cluster-admin login to the OpenShift console. No terminal, no tools to install.

> ⚠ **DEV-ONLY.** The app runs with cluster-admin rights. Never use it on production clusters.

## For users

### Option A — one command with the installer

Download the binary for your OS and run it from a terminal:

- **`dev-setup-pre`** (recommended) — installs a pre-built image, ready in **~1 minute**.
- **`dev-setup`** — builds the app in the cluster from `main` (**3–5 minutes**).

```bash
chmod +x dev-setup-pre-*     # macOS: if blocked, run: xattr -d com.apple.quarantine dev-setup-pre-*
./dev-setup-pre-<os>-<arch>
```

It asks for your cluster login command (OpenShift console → top-right user menu →
**Copy login command** → **Display Token**), applies the manifest, waits for the app,
and opens it in your browser. No `oc` needed on your machine.

### Option B — paste YAML in the console

#### 1. Install the app (once per cluster)

1. Log in to the OpenShift web console as a cluster admin (for example `kubeadmin`).
2. Click the **+** icon at the top right, then **Import YAML**.
3. Copy everything in one of these files, paste it into the editor and click **Create**:
   - **Pre-built (recommended):** [`deploy/setup-pre.yaml`](deploy/setup-pre.yaml) — uses a
     pre-built image from quay.io. The app starts in **~1 minute** (no in-cluster build).
   - **Build from source:** [`deploy/setup.yaml`](deploy/setup.yaml) — the cluster builds
     the app from GitHub. Takes **3–5 minutes**; use it to run unreleased changes on `main`.
4. Wait for the app to start. With the build option you can watch it under
   **Builds → Builds** (project **cvo-dev**) until it says *Complete*.
5. Go to **Networking → Routes**, pick the project **cvo-dev**,
   and click the **Location** link of `cluster-update-dev-setup`.
   If it says "Application is not available", the build is still running. Wait a minute and reload.
6. Click **Log in with OpenShift**, use the same login as the console, and click **Allow selected permissions** if asked.

### Use the app

Go through the tabs from left to right. The top bar shows ✅ for what's done.
Each step shows its progress live. If one fails, read the last lines of the log and try again. Every step can be run again safely.

### Remove the app (optional)

In the console, project **cvo-dev**:
- **Workloads → Deployments →** `cluster-update-dev-setup` **→ Actions → Delete**
- **Networking → Routes** and **Networking → Services** → delete `cluster-update-dev-setup`
- **Workloads → Secrets** → delete `cluster-update-dev-setup-cookie`
- **Builds → BuildConfigs** and **Builds → ImageStreams** → delete `cluster-update-dev-setup`
- **User Management → RoleBindings** (all projects) → delete the cluster role binding `cluster-update-dev-setup`

## For maintainers

### Layout

| Path | What |
|---|---|
| `main.go`, `kube.go` | HTTP server, routes, cluster client (in-cluster, or local kubeconfig for dev) |
| `runner.go`, `logs.go` | One-step-at-a-time runner, log streaming via Server-Sent Events |
| `steps.go` | Operator and LLM steps: run `install-agentic-operator.sh` (then restart the CVO) / `configure-llm.sh` |
| `status.go` | Installed-state checks shown in the top bar |
| `guide.go`, `docs/` | Guide page: `docs/GUIDE.md` (+ `docs/assets/`) rendered to HTML |
| `graph.go`, `mockgraph/` | Native reimplementation of `deploy-mock-graph.sh` (the script is interactive) |
| `cvo.go`, `cvocheck/` | CVO check tab: skills / console-plugin images in the CVO release payload, CVO restart |
| `registry/` | Reads images with the cluster pull-secret (+ app token for the internal registry) |
| `build.go` | Build & install tab: clones repos (default branch or PR), runs install-skills.sh, install-cluster-update-console.sh, install-cvo.sh with `BUILD_IN_CLUSTER=1` |
| `web/` | Vanilla HTML/CSS/JS UI, embedded in the binary |
| `deploy/` | The YAML users paste into the console (`setup.yaml` = build in cluster, `setup-pre.yaml` = pre-built image) |
| `installer/` | One-shot installer CLI. Built twice: `dev-setup` (→ `setup.yaml`) and `dev-setup-pre` (→ `setup-pre.yaml`, via `-ldflags`) |
| `hack/` | `dev-deploy.sh` (build in cluster), `build.sh` / `publish.sh` (image), `build-cli.sh` (cross-compile both CLIs) |
| `Containerfile` | Image with the app, `oc`, the repo scripts and the agentic operator quickstart |

### Editing the guide

Edit `docs/GUIDE.md` and put images in `docs/assets/`, then rebuild the image.
Alternatively, set `GUIDE_URL` on the `app` container to a raw markdown URL, which updates the guide without a rebuild. Use absolute image URLs in that case.

### Dev loop

```bash
oc login ...                # cluster-admin
make test
make dev-deploy             # builds IN the cluster from your working tree (no podman), deploys
```

Run locally against your current kubeconfig (scripts run from the repo root):

```bash
go run . --addr 127.0.0.1:8080
```

### Releasing a new version

**Pre-built image (`deploy/setup-pre.yaml`):** build and push, then roll it out.

```bash
podman login quay.io
make publish                # builds and pushes :latest, prints the @sha256:... digest
```

- new installs get it automatically (the YAML pulls `:latest`)
- existing installs: **Workloads → Deployments → cluster-update-dev-setup →
  Actions → Restart rollout** (re-pulls `:latest`)
- to pin a version, paste the printed `@sha256:...` digest into `deploy/setup-pre.yaml`

**Build from source (`deploy/setup.yaml`):** every cluster builds the app from `main` of
`https://github.com/jrangelramos/agentic-dev-setup` (see the BuildConfig). Merge to `main`:
- new installs get it automatically
- existing installs: **Builds → BuildConfigs → cluster-update-dev-setup → Actions → Start build**

The repository must stay **public**, so clusters can clone it for the build-from-source path.
