const $ = (id) => document.getElementById(id);

/** fetch wrapper: when the login session expired, the proxy answers 403 with its login page, so reload to log in again. */
async function api(url, opts) {
  const res = await fetch(url, opts);
  if (res.status === 403 && (res.headers.get("content-type") || "").startsWith("text/html")) {
    alert("Your login session expired. The page will reload so you can log in again.");
    location.reload();
    throw new Error("session expired");
  }
  return res;
}

async function refreshStatus() {
  const s = await (await api("api/status")).json();
  const chip = (ok, label, meta = "") =>
    `<li class="${ok ? "ok" : ""}"><span class="dot"></span>${label}${meta && ` <span class="meta">${meta}</span>`}</li>`;
  $("status").innerHTML = `
    <li>Cluster <span class="meta">${s.clusterVersion || "?"}</span></li>
    ${chip(s.operator, "Operator")}
    ${chip(s.llmProviders.length, "LLM", s.llmProviders.join(", "))}
    ${chip(s.mockGraph, "Mock graph")}`;
}

function showTab(name) {
  document.querySelectorAll("nav button").forEach((b) => b.classList.toggle("active", b.dataset.tab === name));
  document.querySelectorAll(".tab").forEach((s) => s.classList.toggle("active", s.id === name));
}

function setBusy(busy) {
  document.querySelectorAll("button.primary, button.secondary").forEach((b) => (b.disabled = busy));
  if (!busy) updateSelectedCount();
}

/** Streams the current run's log into the log panel until it finishes. */
function followLog(name) {
  $("log-panel").hidden = false;
  $("log-title").textContent = `⏳ ${name}…`;
  $("log").textContent = "";
  setBusy(true);
  const es = new EventSource("api/run/logs");
  es.onmessage = (e) => {
    $("log").textContent += e.data + "\n";
    $("log").scrollTop = $("log").scrollHeight;
  };
  es.addEventListener("done", (e) => {
    es.close();
    const info = JSON.parse(e.data);
    $("log-title").textContent = info.ok ? `✅ ${info.name}: done` : `❌ ${info.name}: failed (${info.error})`;
    setBusy(false);
    refreshStatus();
  });
}

/** Starts a step via POST and follows its log. */
async function startStep(url, name, body) {
  const res = await api(url, { method: "POST", body });
  if (!res.ok) {
    alert(await res.text());
    return;
  }
  followLog(name);
}

async function loadGuide() {
  const res = await api("api/guide");
  $("guide-content").innerHTML = res.ok ? await res.text() : `Could not load the guide: ${await res.text()}`;
}

async function resumeRun() {
  const run = await (await api("api/run")).json();
  if (run && !run.done) followLog(run.name);
}

/** Shows only the fields of the selected provider; hidden fields are disabled so they are not sent or validated. */
function showProviderFields() {
  const provider = $("provider").value;
  document.querySelectorAll("#llm-form fieldset").forEach((fs) => {
    const active = fs.dataset.provider === provider;
    fs.hidden = !active;
    fs.disabled = !active;
  });
}

let graphCluster = null;
let graphVersions = [];

async function loadGraphCurrent() {
  const res = await api("api/graph/current");
  if (!res.ok) {
    $("graph-current").textContent = `unknown (${await res.text()})`;
    return;
  }
  graphCluster = await res.json();
  $("graph-current").textContent = graphCluster.version;
  // Seed the prefix with the cluster's major.minor only if the user hasn't
  // typed anything yet; never overwrite what they entered.
  if (!$("prefix").value) {
    $("prefix").value = graphCluster.version.split(".").slice(0, 2).join(".");
  }
  updateCIWarning();
}

const graphSource = () => document.querySelector("input[name=source]:checked").value;

function updateCIWarning() {
  $("ci-warning").hidden = !(graphSource() === "ci" && graphCluster && !graphCluster.ciAuth);
}

async function searchVersions() {
  $("versions").textContent = "Searching…";
  const q = new URLSearchParams({ source: graphSource(), prefix: $("prefix").value.trim() });
  const res = await api(`api/graph/versions?${q}`);
  if (!res.ok) {
    $("versions").textContent = `Search failed: ${await res.text()}`;
    return;
  }
  graphVersions = await res.json();
  $("versions").innerHTML = graphVersions.length
    ? graphVersions.map((r, i) => `<label class="version"><input type="checkbox" value="${i}"> ${r.version}</label>`).join("")
    : "No versions found. Try a shorter prefix.";
  updateSelectedCount();
}

function selectedTargets() {
  return [...document.querySelectorAll("#versions input:checked")].map((cb) => graphVersions[cb.value]);
}

function updateSelectedCount() {
  const n = selectedTargets().length;
  $("selected-count").textContent = `${n} selected (choose 1 to 8)`;
  $("deploy-graph").disabled = n < 1 || n > 8;
  $("preview").disabled = n < 1 || n > 8;
}

async function previewGraph() {
  $("graph-preview").hidden = false;
  $("graph-preview").textContent = "Resolving image digests…";
  const res = await api("api/graph/preview", { method: "POST", body: JSON.stringify(selectedTargets()) });
  $("graph-preview").textContent = await res.text();
}

document.querySelectorAll("input[name=source]").forEach((r) => (r.onchange = () => { updateCIWarning(); searchVersions(); }));
$("search").onclick = searchVersions;
$("prefix").onkeydown = (e) => { if (e.key === "Enter") searchVersions(); };
$("versions").onchange = updateSelectedCount;
$("preview").onclick = previewGraph;
$("deploy-graph").onclick = () =>
  startStep("api/graph/deploy", "Deploy mock graph", JSON.stringify(selectedTargets()));
$("remove-graph").onclick = async () => {
  if (!confirm("Remove the mock graph and restore the cluster's update settings?")) return;
  const res = await api("api/graph", { method: "DELETE" });
  res.ok ? followLog("Remove mock graph") : alert(await res.text());
};

let cvoReport = null;

/** A component can be skipped only if the current release already has its image. */
function updateBuildRows() {
  const has = { skills: cvoReport?.skillsImage, plugin: cvoReport?.consolePluginImage };
  for (const key of ["skills", "plugin"]) {
    const cb = document.querySelector(`#build-rows tr[data-key=${key}] input[type=checkbox]`);
    cb.disabled = !has[key];
    if (!has[key]) {
      cb.checked = true;
      cb.title = "Not in the current release, so it must be built";
    }
  }
}

/** Reads the form; returns null (after alerting) when a selected PR number is invalid. */
function buildRequest() {
  const req = {};
  for (const row of document.querySelectorAll("#build-rows tr[data-key]")) {
    const enabled = row.querySelector("input[type=checkbox]").checked;
    const usePR = row.querySelector("input[type=radio]:checked").value === "pr";
    const pr = usePR ? row.querySelector("input.pr").value.trim() : "";
    if (enabled && usePR && !/^[0-9]+$/.test(pr)) {
      alert(`Enter a PR number for ${row.children[1].textContent}`);
      return null;
    }
    req[row.dataset.key] = { enabled, pr };
  }
  return req;
}

function startBuild() {
  const req = buildRequest();
  if (!req) return;
  if (!confirm("DEV ONLY: this replaces the cluster's CVO with a build from source. " +
    "Never do this on a production or customer-facing demo cluster. Continue?")) return;
  startStep("api/steps/build", "Build & install", JSON.stringify(req));
}

const short = (img) => (img ? `<code>${img.length > 70 ? img.slice(0, 70) + "…" : img}</code>` : "");

/** Renders the CVO requirement checks with advice for anything missing. */
async function loadCVOCheck() {
  $("cvo-checks").innerHTML = "<tr><td>Checking… (reads the release image, may take a few seconds)</td></tr>";
  $("cvo-advice").innerHTML = "";
  const res = await api("api/cvo");
  if (!res.ok) {
    $("cvo-checks").innerHTML = `<tr><td>❌ Check failed: ${await res.text()}</td></tr>`;
    return;
  }
  const r = await res.json();
  cvoReport = r;
  updateBuildRows();
  const v5 = parseInt(r.version, 10) >= 5;
  const rows = [
    ["Cluster version 5.x or later", v5, r.version],
    ["CVO release image", !!r.releaseImage, short(r.releaseImage)],
    ["agentic-skills image in the release", !!r.skillsImage, r.imagesError || short(r.skillsImage) || "missing"],
    ["cluster-update-console-plugin image in the release", !!r.consolePluginImage, r.imagesError || short(r.consolePluginImage) || "missing"],
    ["Agentic operator installed (AgenticRun CRD)", r.agenticRunCRD, r.agenticRunCRD ? "" : "run step 2. Operator"],
    ["Console capability enabled", r.consoleCapability, ""],
    ["Cluster Update console plugin running", r.pluginDeployed, ""],
  ];
  $("cvo-checks").innerHTML = rows
    .map(([name, ok, detail]) =>
      `<tr><td><span class="check ${ok ? "ok" : "fail"}">${ok ? "✓" : "✕"}</span></td><td>${name}</td><td class="hint">${detail}</td></tr>`)
    .join("");

  const advice = [];
  const missing = [!r.skillsImage && "agentic-skills", !r.consolePluginImage && "cluster-update-console-plugin"].filter(Boolean);
  if (!r.imagesError && missing.length) {
    advice.push(`The release is missing <b>${missing.join("</b> and <b>")}</b>, so the CVO won't deploy
      the Cluster Update console page (nor create agentic runs).
      <br>➜ Create a cluster with a newer release that includes both images,
      or ask a maintainer to run <code>./install-cvo.sh</code> to build a dev CVO with the images added.`);
  }
  if (r.skillsImage && r.consolePluginImage && r.agenticRunCRD && r.consoleCapability && v5 && !r.pluginDeployed) {
    advice.push("All requirements are met but the console plugin isn't running yet. Wait a minute, or click <b>Restart CVO</b>.");
  }
  $("cvo-advice").innerHTML = advice.map((a) => `<p class="warning">⚠ ${a}</p>`).join("");
}

$("cvo-recheck").onclick = loadCVOCheck;
$("build-install").onclick = startBuild;
document.querySelectorAll("#build-rows input.pr").forEach((input) =>
  (input.onfocus = () => (input.closest("td").querySelector("input[value=pr]").checked = true)));
$("cvo-restart").onclick = () => {
  if (confirm("Restart the Cluster Version Operator now? It will be down for about a minute.")) {
    startStep("api/cvo/restart", "Restart CVO");
  }
};

document.querySelectorAll("nav button").forEach((b) => (b.onclick = () => showTab(b.dataset.tab)));
$("install-operator").onclick = () => startStep("api/steps/operator", "Install operator");
$("provider").onchange = showProviderFields;
$("llm-form").onsubmit = (e) => {
  e.preventDefault();
  startStep("api/steps/llm", "Configure LLM", new FormData(e.target));
};
showProviderFields();

refreshStatus();
loadGuide();
loadGraphCurrent();
loadCVOCheck();
resumeRun();
