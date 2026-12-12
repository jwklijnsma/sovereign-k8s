/* sovereign-k8s console — plain JavaScript, no build step, no CDN.
 * Every Kubernetes call goes through /api/kubernetes/ with the user's own
 * token, so the UI shows and changes only what Kubernetes RBAC allows. */
(() => {
  "use strict";

  // ---------- helpers ----------
  const $ = (sel, root = document) => root.querySelector(sel);
  const esc = (s) => String(s ?? "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));
  const store = {
    get(k, d) { try { return localStorage.getItem(k) ?? d; } catch { return d; } },
    set(k, v) { try { localStorage.setItem(k, v); } catch { /* private mode */ } },
  };

  class ApiError extends Error { constructor(status, msg) { super(msg); this.status = status; } }

  async function api(path, { method = "GET", body, raw = false, contentType = "application/json" } = {}) {
    const headers = { "X-Sk8s-Console": "1", Accept: "application/json" };
    if (body !== undefined) headers["Content-Type"] = contentType;
    const res = await fetch(path, { method, headers, credentials: "same-origin",
      body: body === undefined ? undefined : (typeof body === "string" ? body : JSON.stringify(body)) });
    if (res.status === 401 && !path.startsWith("/auth/")) {
      if (location.hash !== "#/login") { state.returnTo = location.hash; location.hash = "#/login"; }
      throw new ApiError(401, "Not logged in");
    }
    const text = await res.text();
    if (!res.ok) {
      let msg = text;
      try { msg = JSON.parse(text).message || text; } catch { /* plain text */ }
      throw new ApiError(res.status, msg || res.statusText);
    }
    if (raw) return text;
    return text ? JSON.parse(text) : null;
  }
  const k8s = (p, opts) => api("/api/kubernetes" + p, opts);

  function toast(msg, error = false) {
    const el = document.createElement("div");
    el.className = "toast" + (error ? " error" : "");
    el.textContent = msg;
    $("#toasts").appendChild(el);
    setTimeout(() => el.remove(), error ? 8000 : 4000);
  }

  function age(ts) {
    if (!ts) return "";
    const s = Math.max(0, (Date.now() - new Date(ts).getTime()) / 1000);
    if (s < 120) return Math.floor(s) + "s";
    if (s < 7200) return Math.floor(s / 60) + "m";
    if (s < 172800) return Math.floor(s / 3600) + "h";
    return Math.floor(s / 86400) + "d";
  }
  const statusClass = (s) => /^(Running|Ready|Active|Bound|Succeeded|Complete|Available|True)$/.test(s) ? "status-ok"
    : /^(Pending|Provisioning|ContainerCreating|Terminating|Deleting|Progressing|SchedulingDisabled)/.test(s) ? "status-warn"
    : /^(Failed|Error|CrashLoopBackOff|NotReady|Lost|ImagePullBackOff|ErrImagePull|OOMKilled)/.test(s) ? "status-bad" : "status-idle";
  const badge = (s) => `<span class="${statusClass(s)}">${esc(s)}</span>`;
  const chips = (obj) => `<span class="chips">${Object.entries(obj || {}).map(([k, v]) => `<span>${esc(v ? k + "=" + v : k)}</span>`).join("")}</span>`;

  // ---------- resources ----------
  const podStatus = (p) => {
    if (p.metadata.deletionTimestamp) return "Terminating";
    for (const cs of p.status?.containerStatuses || []) {
      if (cs.state?.waiting?.reason) return cs.state.waiting.reason;
      if (cs.state?.terminated?.reason && p.status.phase !== "Succeeded") return cs.state.terminated.reason;
    }
    return p.status?.phase || "Unknown";
  };
  const ready = (p) => { const cs = p.status?.containerStatuses || []; return `${cs.filter((c) => c.ready).length}/${cs.length}`; };
  const restarts = (p) => (p.status?.containerStatuses || []).reduce((a, c) => a + (c.restartCount || 0), 0);
  const nodeStatus = (n) => {
    const r = (n.status?.conditions || []).find((c) => c.type === "Ready");
    let s = r?.status === "True" ? "Ready" : "NotReady";
    if (n.spec?.unschedulable) s += ", SchedulingDisabled";
    return s;
  };
  const roles = (n) => Object.keys(n.metadata.labels || {}).filter((l) => l.startsWith("node-role.kubernetes.io/")).map((l) => l.split("/")[1]).join(", ") || "-";
  const subjects = (b) => (b.subjects || []).map((s) => `${s.kind}: ${s.namespace ? s.namespace + "/" : ""}${s.name}`).join("<br>");

  const R = {
    pods: { title: "Pods", kind: "Pod", v: "v1", plural: "pods", ns: true, cols: [
      ["Status", (o) => badge(podStatus(o))], ["Ready", ready], ["Restarts", restarts], ["Node", (o) => esc(o.spec.nodeName || "-")]] },
    deployments: { title: "Deployments", kind: "Deployment", g: "apps", v: "v1", plural: "deployments", ns: true, scale: true, cols: [
      ["Status", (o) => badge((o.status?.availableReplicas || 0) >= o.spec.replicas ? "Available" : "Progressing")],
      ["Pods", (o) => `${o.status?.readyReplicas || 0} of ${o.spec.replicas}`]] },
    statefulsets: { title: "StatefulSets", kind: "StatefulSet", g: "apps", v: "v1", plural: "statefulsets", ns: true, scale: true, cols: [
      ["Pods", (o) => `${o.status?.readyReplicas || 0} of ${o.spec.replicas}`]] },
    daemonsets: { title: "DaemonSets", kind: "DaemonSet", g: "apps", v: "v1", plural: "daemonsets", ns: true, cols: [
      ["Pods", (o) => `${o.status?.numberReady || 0} of ${o.status?.desiredNumberScheduled || 0}`]] },
    jobs: { title: "Jobs", kind: "Job", g: "batch", v: "v1", plural: "jobs", ns: true, cols: [
      ["Completions", (o) => `${o.status?.succeeded || 0} of ${o.spec.completions ?? 1}`]] },
    cronjobs: { title: "CronJobs", kind: "CronJob", g: "batch", v: "v1", plural: "cronjobs", ns: true, cols: [
      ["Schedule", (o) => `<span class="mono">${esc(o.spec.schedule)}</span>`], ["Suspended", (o) => (o.spec.suspend ? "Yes" : "No")]] },
    services: { title: "Services", kind: "Service", v: "v1", plural: "services", ns: true, cols: [
      ["Type", (o) => esc(o.spec.type)], ["Cluster IP", (o) => esc(o.spec.clusterIP)],
      ["External IP", (o) => esc((o.status?.loadBalancer?.ingress || []).map((i) => i.ip || i.hostname).join(", ") || "-")],
      ["Ports", (o) => esc((o.spec.ports || []).map((p) => `${p.port}/${p.protocol}`).join(", "))]] },
    ingresses: { title: "Routes (Ingresses)", kind: "Ingress", g: "networking.k8s.io", v: "v1", plural: "ingresses", ns: true, cols: [
      ["Location", (o) => (o.spec.rules || []).map((r) => { const u = `${o.spec.tls?.length ? "https" : "http"}://${r.host}`; return `<a href="${esc(u)}" target="_blank" rel="noopener">${esc(u)}</a>`; }).join("<br>")]] },
    networkpolicies: { title: "NetworkPolicies", kind: "NetworkPolicy", g: "networking.k8s.io", v: "v1", plural: "networkpolicies", ns: true, cols: [
      ["Pod selector", (o) => chips(o.spec.podSelector?.matchLabels) || "all pods"]] },
    pvcs: { title: "PersistentVolumeClaims", kind: "PersistentVolumeClaim", v: "v1", plural: "persistentvolumeclaims", ns: true, cols: [
      ["Status", (o) => badge(o.status?.phase)], ["Capacity", (o) => esc(o.status?.capacity?.storage || o.spec.resources?.requests?.storage)],
      ["StorageClass", (o) => esc(o.spec.storageClassName || "-")]] },
    pvs: { title: "PersistentVolumes", kind: "PersistentVolume", v: "v1", plural: "persistentvolumes", cols: [
      ["Status", (o) => badge(o.status?.phase)], ["Capacity", (o) => esc(o.spec.capacity?.storage)],
      ["Claim", (o) => esc(o.spec.claimRef ? o.spec.claimRef.namespace + "/" + o.spec.claimRef.name : "-")]] },
    storageclasses: { title: "StorageClasses", kind: "StorageClass", g: "storage.k8s.io", v: "v1", plural: "storageclasses", cols: [
      ["Provisioner", (o) => esc(o.provisioner)],
      ["Default", (o) => (o.metadata.annotations?.["storageclass.kubernetes.io/is-default-class"] === "true" ? "Yes" : "")]] },
    configmaps: { title: "ConfigMaps", kind: "ConfigMap", v: "v1", plural: "configmaps", ns: true, cols: [["Keys", (o) => Object.keys(o.data || {}).length]] },
    secrets: { title: "Secrets", kind: "Secret", v: "v1", plural: "secrets", ns: true, cols: [["Type", (o) => esc(o.type)]] },
    nodes: { title: "Nodes", kind: "Node", v: "v1", plural: "nodes", cols: [
      ["Status", (o) => badge(nodeStatus(o))], ["Roles", roles], ["Pool", (o) => esc(o.metadata.labels?.["sk8s.io/nodepool"] || "-")],
      ["Address", (o) => esc((o.status?.addresses || []).find((a) => a.type === "InternalIP")?.address)],
      ["Version", (o) => esc(o.status?.nodeInfo?.kubeletVersion)]] },
    nodepools: { title: "NodePools", kind: "NodePool", g: "sk8s.io", v: "v1alpha1", plural: "nodepools", cols: [
      ["Machines", (o) => `${o.status?.readyReplicas || 0} of ${o.spec.replicas}`],
      ["Autoscaling", (o) => (o.spec.autoscaling?.enabled ? `${o.spec.autoscaling.minReplicas}–${o.spec.autoscaling.maxReplicas}` : "Off")],
      ["Size", (o) => `${o.spec.template.cores} CPU, ${Math.round(o.spec.template.memoryMiB / 1024)} GiB`]] },
    rolebindings: { title: "RoleBindings", kind: "RoleBinding", g: "rbac.authorization.k8s.io", v: "v1", plural: "rolebindings", ns: true, cols: [
      ["Role", (o) => esc(`${o.roleRef.kind}/${o.roleRef.name}`)], ["Subjects", subjects]] },
    clusterrolebindings: { title: "ClusterRoleBindings", kind: "ClusterRoleBinding", g: "rbac.authorization.k8s.io", v: "v1", plural: "clusterrolebindings", cols: [
      ["Role", (o) => esc(`${o.roleRef.kind}/${o.roleRef.name}`)], ["Subjects", subjects]] },
    roles: { title: "Roles", kind: "Role", g: "rbac.authorization.k8s.io", v: "v1", plural: "roles", ns: true, cols: [["Rules", (o) => (o.rules || []).length]] },
    clusterroles: { title: "ClusterRoles", kind: "ClusterRole", g: "rbac.authorization.k8s.io", v: "v1", plural: "clusterroles", cols: [["Rules", (o) => (o.rules || []).length]] },
    serviceaccounts: { title: "ServiceAccounts", kind: "ServiceAccount", v: "v1", plural: "serviceaccounts", ns: true, cols: [] },
    resourcequotas: { title: "ResourceQuotas", kind: "ResourceQuota", v: "v1", plural: "resourcequotas", ns: true, cols: [
      ["Used / hard", (o) => esc(Object.entries(o.status?.hard || {}).map(([k, v]) => `${k}: ${o.status.used?.[k] ?? 0}/${v}`).join(", "))]] },
    limitranges: { title: "LimitRanges", kind: "LimitRange", v: "v1", plural: "limitranges", ns: true, cols: [] },
    crds: { title: "CustomResourceDefinitions", kind: "CustomResourceDefinition", g: "apiextensions.k8s.io", v: "v1", plural: "customresourcedefinitions", cols: [
      ["Group", (o) => esc(o.spec.group)], ["Scope", (o) => esc(o.spec.scope)]] },
    // Calico (crd.projectcalico.org/v1, as stored by Calico without its API server)
    ippools: { title: "IP pools", kind: "IPPool", g: "crd.projectcalico.org", v: "v1", plural: "ippools", calico: true, cols: [
      ["CIDR", (o) => `<span class="mono">${esc(o.spec.cidr)}</span>`],
      ["Encapsulation", (o) => esc(o.spec.vxlanMode && o.spec.vxlanMode !== "Never" ? `VXLAN ${o.spec.vxlanMode}` : o.spec.ipipMode && o.spec.ipipMode !== "Never" ? `IPIP ${o.spec.ipipMode}` : "None")],
      ["NAT out", (o) => (o.spec.natOutgoing ? "Yes" : "No")], ["Use", (o) => esc((o.spec.allowedUses || ["Workload", "Tunnel"]).join(", "))],
      ["Disabled", (o) => (o.spec.disabled ? "Yes" : "")]] },
    globalnetworkpolicies: { title: "Global network policies", kind: "GlobalNetworkPolicy", g: "crd.projectcalico.org", v: "v1", plural: "globalnetworkpolicies", calico: true, cols: [
      ["Tier", (o) => esc(o.spec.tier || "default")], ["Order", (o) => esc(o.spec.order ?? "")], ["Selector", (o) => `<span class="mono">${esc(o.spec.selector || "all()")}</span>`],
      ["Types", (o) => esc((o.spec.types || []).join(", "))]] },
    calicopolicies: { title: "Calico network policies", kind: "NetworkPolicy", g: "crd.projectcalico.org", v: "v1", plural: "networkpolicies", ns: true, calico: true, cols: [
      ["Order", (o) => esc(o.spec.order ?? "")], ["Selector", (o) => `<span class="mono">${esc(o.spec.selector || "all()")}</span>`]] },
    globalnetworksets: { title: "Global network sets", kind: "GlobalNetworkSet", g: "crd.projectcalico.org", v: "v1", plural: "globalnetworksets", calico: true, cols: [
      ["Nets", (o) => esc((o.spec.nets || []).length)]] },
    hostendpoints: { title: "Host endpoints", kind: "HostEndpoint", g: "crd.projectcalico.org", v: "v1", plural: "hostendpoints", calico: true, cols: [
      ["Node", (o) => esc(o.spec.node)], ["Interface", (o) => esc(o.spec.interfaceName)]] },
    bgppeers: { title: "BGP peers", kind: "BGPPeer", g: "crd.projectcalico.org", v: "v1", plural: "bgppeers", calico: true, cols: [
      ["Peer", (o) => `<span class="mono">${esc(o.spec.peerIP || o.spec.peerSelector || "")}</span>`], ["AS", (o) => esc(o.spec.asNumber)],
      ["Nodes", (o) => esc(o.spec.nodeSelector || o.spec.node || "all()")]] },
    bgpconfigurations: { title: "BGP configuration", kind: "BGPConfiguration", g: "crd.projectcalico.org", v: "v1", plural: "bgpconfigurations", calico: true, cols: [
      ["AS", (o) => esc(o.spec.asNumber)], ["Node mesh", (o) => (o.spec.nodeToNodeMeshEnabled === false ? "Off" : "On")],
      ["Announced", (o) => esc([...(o.spec.serviceClusterIPs || []), ...(o.spec.serviceExternalIPs || []), ...(o.spec.serviceLoadBalancerIPs || [])].map((c) => c.cidr).join(", ") || "-")]] },
    felixconfigurations: { title: "Felix configuration", kind: "FelixConfiguration", g: "crd.projectcalico.org", v: "v1", plural: "felixconfigurations", calico: true, cols: [
      ["Dataplane", (o) => esc(o.spec.bpfEnabled ? "eBPF" : o.spec.nftablesMode === "Enabled" ? "nftables" : "iptables")],
      ["WireGuard", (o) => (o.spec.wireguardEnabled ? "On" : "Off")], ["Log", (o) => esc(o.spec.logSeverityScreen || "")]] },
    events: { title: "Events", kind: "Event", v: "v1", plural: "events", ns: true, cols: [
      ["Type", (o) => badge(o.type === "Warning" ? "Warning" : "Normal")], ["Reason", (o) => esc(o.reason)],
      ["Object", (o) => esc(`${o.involvedObject.kind}/${o.involvedObject.name}`)], ["Message", (o) => esc(o.message)]] },
  };
  const base = (r) => (r.g ? `/apis/${r.g}/${r.v}` : `/api/${r.v}`);
  const listPath = (r, ns) => base(r) + (r.ns && ns ? `/namespaces/${encodeURIComponent(ns)}` : "") + "/" + r.plural;
  const objPath = (r, ns, name) => base(r) + (r.ns ? `/namespaces/${encodeURIComponent(ns)}` : "") + `/${r.plural}/${encodeURIComponent(name)}`;
  const findByKind = (apiVersion, kind) => Object.entries(R).find(([, r]) => r.kind === kind && (r.g ? `${r.g}/${r.v}` : r.v) === apiVersion);

  // ---------- state & navigation ----------
  const state = { me: null, config: null, projects: [], ns: store.get("sk8s.ns", ""), perspective: store.get("sk8s.perspective", "admin"), returnTo: "", timer: null };

  const NAV = {
    admin: [
      ["Home", [["Overview", "#/overview"], ["Projects", "#/projects"], ["Events", "#/r/events"]]],
      ["Workloads", [["Pods", "#/r/pods"], ["Deployments", "#/r/deployments"], ["StatefulSets", "#/r/statefulsets"], ["DaemonSets", "#/r/daemonsets"],
        ["Jobs", "#/r/jobs"], ["CronJobs", "#/r/cronjobs"], ["ConfigMaps", "#/r/configmaps"], ["Secrets", "#/r/secrets"]]],
      ["Networking", [["Services", "#/r/services"], ["Routes", "#/r/ingresses"], ["NetworkPolicies", "#/r/networkpolicies"]]],
      ["Calico", [["IP pools", "#/r/ippools"], ["Global network policies", "#/r/globalnetworkpolicies"], ["Calico network policies", "#/r/calicopolicies"],
        ["Global network sets", "#/r/globalnetworksets"], ["Host endpoints", "#/r/hostendpoints"], ["BGP peers", "#/r/bgppeers"],
        ["BGP configuration", "#/r/bgpconfigurations"], ["Felix configuration", "#/r/felixconfigurations"]]],
      ["Storage", [["PersistentVolumeClaims", "#/r/pvcs"], ["PersistentVolumes", "#/r/pvs"], ["StorageClasses", "#/r/storageclasses"]]],
      ["Compute", [["Nodes", "#/r/nodes"], ["NodePools", "#/r/nodepools"]]],
      ["User Management", [["Users & Groups", "#/access"], ["RoleBindings", "#/r/rolebindings"], ["ClusterRoleBindings", "#/r/clusterrolebindings"],
        ["Roles", "#/r/roles"], ["ClusterRoles", "#/r/clusterroles"], ["ServiceAccounts", "#/r/serviceaccounts"]]],
      ["Administration", [["Cluster settings", "#/settings"], ["ResourceQuotas", "#/r/resourcequotas"], ["LimitRanges", "#/r/limitranges"],
        ["CustomResourceDefinitions", "#/r/crds"]]],
    ],
    dev: [
      ["", [["+Add", "#/add"], ["Topology", "#/topology"], ["Project", "#/projects"], ["Project access", "#/project-access"]]],
      ["Workloads", [["Deployments", "#/r/deployments"], ["Pods", "#/r/pods"], ["Services", "#/r/services"], ["Routes", "#/r/ingresses"],
        ["ConfigMaps", "#/r/configmaps"], ["Secrets", "#/r/secrets"], ["PVCs", "#/r/pvcs"], ["Events", "#/r/events"]]],
    ],
  };

  function renderNav() {
    const cur = location.hash.split("?")[0];
    $("#nav").innerHTML = NAV[state.perspective].map(([title, items]) => `
      <section class="pf-v6-c-nav__section">
        ${title ? `<h2 class="pf-v6-c-nav__section-title">${esc(title)}</h2>` : ""}
        <ul class="pf-v6-c-nav__list">${items.map(([t, h]) => `
          <li class="pf-v6-c-nav__item"><a class="pf-v6-c-nav__link${cur === h ? " active" : ""}" href="${h}">${esc(t)}</a></li>`).join("")}</ul>
      </section>`).join("");
  }

  function nsSelector() {
    const opts = state.projects.map((p) => `<option value="${esc(p.name)}"${p.name === state.ns ? " selected" : ""}>${esc(p.displayName ? `${p.displayName} (${p.name})` : p.name)}</option>`).join("");
    return `<label>Project</label>
      <select class="pf-v6-c-form-control" data-action="set-ns" style="max-width:20rem">
        ${state.me?.isClusterAdmin || state.projects.length > 1 ? `<option value=""${state.ns ? "" : " selected"}>All projects</option>` : ""}${opts}
      </select>`;
  }

  const view = (html) => { $("#view").innerHTML = html; };
  const header = (title, sub = "", extra = "") => `<div class="toolbar"><div class="grow"><h1 class="title">${esc(title)}</h1>${sub ? `<div class="subtitle">${sub}</div>` : ""}</div>${extra}</div>`;

  // ---------- pages ----------
  async function pageLogin() {
    $("#masthead").hidden = true; $("#sidebar").hidden = true;
    const c = state.config || {};
    view(`<div class="login">
      <h1>Log in to ${esc(c.clusterName || "sovereign-k8s")}</h1>
      <p class="subtitle"><span class="eu-badge">EU-built images only</span></p>
      ${c.sso ? `<p><a class="pf-v6-c-button pf-m-primary pf-m-block" href="/auth/login?then=${encodeURIComponent("/" + (state.returnTo || "#/overview"))}">Log in with single sign-on</a></p>` : ""}
      ${c.tokenLogin ? `<form data-form="token-login">
        <div class="form-row"><label for="tok">${c.sso ? "Or use a token" : "API token"}</label>
          <textarea id="tok" class="pf-v6-c-form-control mono" rows="4" placeholder="Bearer token (kubectl create token …)" required></textarea>
          <span class="help">A service-account token or an ID token. It stays in an encrypted, HTTP-only cookie.</span></div>
        <button class="pf-v6-c-button pf-m-secondary" type="submit">Log in with token</button></form>` : ""}
    </div>`);
  }

  async function pageOverview() {
    const [nodes, pools, version, pods] = await Promise.all([
      k8s("/api/v1/nodes").catch(() => null), k8s("/apis/sk8s.io/v1alpha1/nodepools").catch(() => null),
      k8s("/version").catch(() => null), k8s(state.ns ? `/api/v1/namespaces/${state.ns}/pods` : "/api/v1/pods").catch(() => null)]);
    const card = (big, label, href) => `<a class="card" href="${href}" style="color:inherit;text-decoration:none"><div class="big">${big}</div><div class="label">${esc(label)}</div></a>`;
    const readyNodes = nodes ? nodes.items.filter((n) => nodeStatus(n).startsWith("Ready")).length : null;
    const running = pods ? pods.items.filter((p) => podStatus(p) === "Running").length : null;
    view(header("Overview", `Kubernetes ${esc(version?.gitVersion || "")} · ${esc(state.config.clusterName)} <span class="eu-badge">EU-built images only</span>`) +
      `<div class="cards">
        ${nodes ? card(`${readyNodes}/${nodes.items.length}`, "Nodes ready", "#/r/nodes") : ""}
        ${pools ? card(pools.items.reduce((a, p) => a + (p.status?.readyReplicas || 0), 0), `Autoscaled workers in ${pools.items.length} pool(s)`, "#/r/nodepools") : ""}
        ${pods ? card(`${running}/${pods.items.length}`, `Pods running${state.ns ? " in " + state.ns : ""}`, "#/r/pods") : ""}
        ${card(state.projects.length, "Projects you can see", "#/projects")}
      </div>
      <h2 class="title" style="font-size:1.2rem">Recent warnings</h2><div id="warn">Loading…</div>`);
    const ev = await k8s(state.ns ? `/api/v1/namespaces/${state.ns}/events` : "/api/v1/events").catch(() => ({ items: [] }));
    const warn = ev.items.filter((e) => e.type === "Warning").sort((a, b) => new Date(b.lastTimestamp || b.eventTime || 0) - new Date(a.lastTimestamp || a.eventTime || 0)).slice(0, 10);
    $("#warn").innerHTML = warn.length ? table(["Object", "Reason", "Message", "Age"], warn.map((e) => [
      esc(`${e.involvedObject.namespace ? e.involvedObject.namespace + "/" : ""}${e.involvedObject.kind}/${e.involvedObject.name}`), esc(e.reason), esc(e.message), age(e.lastTimestamp || e.eventTime)])) : `<div class="empty">No warnings.</div>`;
  }

  function table(head, rows) {
    return `<table class="pf-v6-c-table pf-m-compact pf-m-grid-md" role="grid"><thead class="pf-v6-c-table__thead"><tr class="pf-v6-c-table__tr">${head.map((h) => `<th class="pf-v6-c-table__th">${esc(h)}</th>`).join("")}</tr></thead>
      <tbody class="pf-v6-c-table__tbody">${rows.map((r) => `<tr class="pf-v6-c-table__tr">${r.map((c) => `<td class="pf-v6-c-table__td">${c}</td>`).join("")}</tr>`).join("")}</tbody></table>`;
  }

  async function pageProjects() {
    await loadProjects();
    const canDelete = true;
    view(header("Projects", "A project is a namespace with its own access, quota and network isolation.",
      `<button class="pf-v6-c-button pf-m-primary" data-action="new-project">Create Project</button>`) +
      (state.projects.length ? table(["Name", "Display name", "Status", "Requester", "Created", ""], state.projects.map((p) => [
        `<a href="#/project/${esc(p.name)}">${esc(p.name)}</a>${p.isProject ? "" : ' <span class="chips"><span>namespace</span></span>'}`,
        esc(p.displayName), badge(p.status), esc(p.requester), age(p.created),
        canDelete ? `<button class="pf-v6-c-button pf-m-link pf-m-danger" data-action="delete-project" data-name="${esc(p.name)}">Delete</button>` : ""]))
        : `<div class="empty">You have no projects yet. Create one to start.</div>`));
  }

  async function pageProject(name) {
    state.ns = name; store.set("sk8s.ns", name);
    const [ns, quotas, rbs, pods] = await Promise.all([
      k8s(`/api/v1/namespaces/${name}`).catch(() => null), k8s(`/api/v1/namespaces/${name}/resourcequotas`).catch(() => ({ items: [] })),
      k8s(`/apis/rbac.authorization.k8s.io/v1/namespaces/${name}/rolebindings`).catch(() => ({ items: [] })),
      k8s(`/api/v1/namespaces/${name}/pods`).catch(() => ({ items: [] }))]);
    const a = ns?.metadata?.annotations || {};
    view(header(a["sk8s.io/display-name"] || name, esc(a["sk8s.io/description"] || ""),
      `<a class="pf-v6-c-button pf-m-secondary" href="#/project-access">Project access</a>`) +
      `<dl class="details"><dt>Name</dt><dd>${esc(name)}</dd><dt>Requester</dt><dd>${esc(a["sk8s.io/requester"] || "-")}</dd>
        <dt>Status</dt><dd>${badge(ns?.status?.phase || "?")}</dd><dt>Pods</dt><dd><a href="#/r/pods">${pods.items.length}</a></dd>
        <dt>Labels</dt><dd>${chips(ns?.metadata?.labels)}</dd></dl>
       <h2 class="title" style="font-size:1.2rem">Resource quota</h2>${quotas.items.length ? table(["Resource", "Used", "Limit"], quotas.items.flatMap((q) =>
        Object.entries(q.status?.hard || {}).map(([k, v]) => [esc(k), esc(q.status.used?.[k] ?? "0"), esc(v)]))) : '<div class="empty">No quota.</div>'}
       <h2 class="title" style="font-size:1.2rem">Access</h2>${table(["Binding", "Role", "Subjects"], rbs.items.map((b) => [esc(b.metadata.name), esc(b.roleRef.name), subjects(b)]))}`);
  }

  async function pageList(key) {
    const r = R[key];
    if (!r) return view(`<div class="empty">Unknown resource ${esc(key)}</div>`);
    const q = new URLSearchParams(location.hash.split("?")[1] || "");
    const filter = q.get("q") || "";
    let data;
    try { data = await k8s(listPath(r, state.ns)); } catch (e) {
      const why = e.status === 404 && r.calico ? "Calico is not the network plugin of this cluster (cni.plugin: kube-router)."
        : e.status === 403 ? "You don't have access to " + r.title + (r.ns && state.ns ? " in " + state.ns : "") + "." : e.message;
      view(header(r.title) + `<div class="empty">${esc(why)}</div>`);
      return;
    }
    let items = data.items || [];
    if (filter) items = items.filter((o) => o.metadata.name.includes(filter));
    items.sort((a, b) => (a.metadata.namespace || "").localeCompare(b.metadata.namespace || "") || a.metadata.name.localeCompare(b.metadata.name));
    const cols = ["Name", ...(r.ns && !state.ns ? ["Project"] : []), ...r.cols.map((c) => c[0]), "Age"];
    const rows = items.map((o) => [
      `<a href="#/r/${key}/${esc(o.metadata.namespace || "_")}/${esc(o.metadata.name)}">${esc(o.metadata.name)}</a>`,
      ...(r.ns && !state.ns ? [esc(o.metadata.namespace)] : []), ...r.cols.map((c) => c[1](o)), age(o.metadata.creationTimestamp)]);
    view(header(r.title, "", `${r.ns ? nsSelector() : ""}
        <input type="search" class="pf-v6-c-form-control" placeholder="Filter by name" value="${esc(filter)}" data-action="filter" data-key="${key}">
        ${key === "rolebindings" ? `<button class="pf-v6-c-button pf-m-primary" data-action="new-binding">Grant access</button>` : ""}
        ${key === "nodepools" ? `<button class="pf-v6-c-button pf-m-primary" data-action="new-nodepool">Create NodePool</button>` : ""}
        <a class="pf-v6-c-button pf-m-secondary" href="#/import">Create ${esc(r.kind)}</a>`) +
      (items.length ? table(cols, rows) : `<div class="empty">No ${esc(r.title)} found${r.ns && state.ns ? " in " + esc(state.ns) : ""}.</div>`));
    autoRefresh(() => pageList(key), 10000);
  }

  async function pageDetail(key, ns, name, tab) {
    const r = R[key];
    ns = ns === "_" ? "" : ns;
    let o;
    try { o = await k8s(objPath(r, ns, name)); } catch (e) { return view(`<div class="empty">${esc(e.message)}</div>`); }
    tab = tab || "details";
    const tabs = ["details", "yaml", ...(key === "pods" ? ["logs"] : []), "events"];
    const link = (t) => `#/r/${key}/${ns || "_"}/${name}/${t}`;
    const actions = [
      r.scale || key === "nodepools" ? "" : "",
      key === "nodes" ? `<button class="pf-v6-c-button pf-m-secondary" data-action="cordon" data-name="${esc(name)}" data-on="${o.spec.unschedulable ? "0" : "1"}">${o.spec.unschedulable ? "Mark as schedulable" : "Mark as unschedulable"}</button>` : "",
      `<button class="pf-v6-c-button pf-m-danger" data-action="delete" data-key="${key}" data-ns="${esc(ns)}" data-name="${esc(name)}">Delete</button>`].join(" ");
    let body = "";
    if (tab === "details") body = details(key, o);
    if (tab === "yaml") body = `<textarea class="yaml pf-v6-c-form-control" id="yaml" spellcheck="false">${esc(jsyaml.dump(clean(o), { noRefs: true, lineWidth: 140 }))}</textarea>
      <div class="actions"><button class="pf-v6-c-button pf-m-primary" data-action="save-yaml" data-key="${key}" data-ns="${esc(ns)}" data-name="${esc(name)}">Save</button></div>`;
    if (tab === "logs") body = logsView(o);
    if (tab === "events") body = `<div id="obj-events">Loading…</div>`;
    view(header(`${r.kind} ${name}`, ns ? `Project ${esc(ns)}` : "", actions) +
      `<nav class="tabs">${tabs.map((t) => `<a href="${link(t)}" class="${t === tab ? "active" : ""}">${t === "yaml" ? "YAML" : t[0].toUpperCase() + t.slice(1)}</a>`).join("")}</nav>${body}`);
    if (tab === "events") {
      const fs = encodeURIComponent(`involvedObject.name=${name}`);
      const ev = await k8s((ns ? `/api/v1/namespaces/${ns}/events` : "/api/v1/events") + `?fieldSelector=${fs}`).catch(() => ({ items: [] }));
      $("#obj-events").innerHTML = ev.items.length ? table(["Type", "Reason", "Message", "Age"], ev.items.map((e) => [badge(e.type), esc(e.reason), esc(e.message), age(e.lastTimestamp || e.eventTime)])) : '<div class="empty">No events.</div>';
    }
    if (tab === "logs") loadLogs(ns, name);
    if (key === "nodepools" && tab === "details") autoRefresh(() => pageDetail(key, ns, name, tab), 10000);
  }

  function clean(o) {
    const c = structuredClone(o);
    if (c.metadata) delete c.metadata.managedFields;
    return c;
  }

  function details(key, o) {
    const m = o.metadata;
    let extra = "";
    const r = R[key];
    if (r.scale) {
      extra += `<dt>Replicas</dt><dd><span class="scale"><button class="pf-v6-c-button pf-m-plain" data-action="scale" data-key="${key}" data-ns="${esc(m.namespace)}" data-name="${esc(m.name)}" data-to="${Math.max(0, o.spec.replicas - 1)}">−</button>
        <span class="count">${o.spec.replicas}</span><button class="pf-v6-c-button pf-m-plain" data-action="scale" data-key="${key}" data-ns="${esc(m.namespace)}" data-name="${esc(m.name)}" data-to="${o.spec.replicas + 1}">+</button></span></dd>
        <dt>Images</dt><dd class="mono">${(o.spec.template.spec.containers || []).map((c) => esc(c.image)).join("<br>")}</dd>`;
    }
    if (key === "pods") {
      extra += `<dt>Status</dt><dd>${badge(podStatus(o))}</dd><dt>Node</dt><dd>${esc(o.spec.nodeName || "-")}</dd><dt>Pod IP</dt><dd>${esc(o.status?.podIP || "-")}</dd>
        <dt>Containers</dt><dd class="mono">${(o.spec.containers || []).map((c) => esc(c.name + ": " + c.image)).join("<br>")}</dd>`;
    }
    if (key === "nodes") {
      const ni = o.status?.nodeInfo || {};
      extra += `<dt>Status</dt><dd>${badge(nodeStatus(o))}</dd><dt>Roles</dt><dd>${esc(roles(o))}</dd>
        <dt>OS</dt><dd>${esc(ni.osImage)} · ${esc(ni.kernelVersion)} · ${esc(ni.containerRuntimeVersion)}</dd>
        <dt>Capacity</dt><dd>${esc(o.status?.capacity?.cpu)} CPU · ${esc(o.status?.capacity?.memory)}</dd>
        <dt>Allocatable</dt><dd>${esc(o.status?.allocatable?.cpu)} CPU · ${esc(o.status?.allocatable?.memory)}</dd>
        <dt>Taints</dt><dd>${(o.spec.taints || []).map((t) => esc(`${t.key}=${t.value || ""}:${t.effect}`)).join("<br>") || "-"}</dd>`;
    }
    if (key === "nodepools") {
      const as = o.spec.autoscaling || {};
      const t = o.spec.template;
      extra += `<dt>Desired machines</dt><dd><span class="scale"><button class="pf-v6-c-button pf-m-plain" data-action="scale-pool" data-name="${esc(m.name)}" data-to="${Math.max(0, o.spec.replicas - 1)}">−</button>
          <span class="count">${o.spec.replicas}</span><button class="pf-v6-c-button pf-m-plain" data-action="scale-pool" data-name="${esc(m.name)}" data-to="${o.spec.replicas + 1}">+</button></span></dd>
        <dt>Ready</dt><dd>${o.status?.readyReplicas || 0}</dd>
        <dt>Autoscaling</dt><dd>${as.enabled ? `On, ${as.minReplicas}–${as.maxReplicas} machines` : "Off"}
          <button class="pf-v6-c-button pf-m-link" data-action="edit-autoscaling" data-name="${esc(m.name)}" data-enabled="${as.enabled ? 1 : 0}" data-min="${as.minReplicas ?? 0}" data-max="${as.maxReplicas ?? 3}">Edit</button></dd>
        <dt>Machine size</dt><dd>${t.cores} CPU, ${t.memoryMiB} MiB, disk ${esc(t.diskSize || "template")}</dd>
        <dt>Proxmox</dt><dd>template ${t.templateVMID} on ${esc(t.templateNode)}${t.placement?.length ? ", placed on " + esc(t.placement.join(", ")) : ""}</dd>
        <dt>Addresses</dt><dd class="mono">${esc(t.network.rangeStart)} – ${esc(t.network.rangeEnd)}</dd>
        <dt>Last event</dt><dd>${esc(o.status?.message || "-")}</dd></dl>
        <h2 class="title" style="font-size:1.2rem">Machines</h2>
        ${(o.status?.machines || []).length ? table(["Name", "Phase", "VMID", "Proxmox node", "IP", "Message"], o.status.machines.map((mc) => [
          `<a href="#/r/nodes/_/${esc(mc.name)}">${esc(mc.name)}</a>`, badge(mc.phase), mc.vmid, esc(mc.pveNode), `<span class="mono">${esc(mc.ip)}</span>`, esc(mc.message || "")])) : '<div class="empty">No machines.</div>'}<dl class="details">`;
    }
    return `<dl class="details"><dt>Name</dt><dd>${esc(m.name)}</dd>${m.namespace ? `<dt>Project</dt><dd><a href="#/project/${esc(m.namespace)}">${esc(m.namespace)}</a></dd>` : ""}
      ${extra}<dt>Labels</dt><dd>${chips(m.labels) || "-"}</dd><dt>Created</dt><dd>${esc(m.creationTimestamp)} (${age(m.creationTimestamp)} ago)</dd>
      <dt>Owner</dt><dd>${(m.ownerReferences || []).map((x) => esc(x.kind + "/" + x.name)).join(", ") || "-"}</dd></dl>`;
  }

  function logsView(pod) {
    const cs = pod.spec.containers.map((c) => c.name);
    return `<div class="toolbar"><select class="pf-v6-c-form-control" id="log-container" style="max-width:16rem">${cs.map((c) => `<option>${esc(c)}</option>`).join("")}</select>
      <label><input type="checkbox" id="log-previous"> Previous run</label>
      <button class="pf-v6-c-button pf-m-secondary" data-action="reload-logs" data-ns="${esc(pod.metadata.namespace)}" data-name="${esc(pod.metadata.name)}">Reload</button></div>
      <pre class="logs" id="logs">Loading…</pre>`;
  }
  async function loadLogs(ns, name) {
    const c = $("#log-container")?.value || "";
    const prev = $("#log-previous")?.checked ? "&previous=true" : "";
    try {
      const t = await k8s(`/api/v1/namespaces/${ns}/pods/${name}/log?tailLines=1000&container=${encodeURIComponent(c)}${prev}`, { raw: true });
      const el = $("#logs"); el.textContent = t || "(no output)"; el.scrollTop = el.scrollHeight;
    } catch (e) { $("#logs").textContent = e.message; }
  }

  async function pageImport() {
    view(header("Import YAML", "Paste one or more objects (separated by ---). Images must come from the cluster registry.") +
      `<textarea class="yaml pf-v6-c-form-control" id="yaml" spellcheck="false" placeholder="apiVersion: apps/v1\nkind: Deployment\n…"></textarea>
       <div class="actions"><button class="pf-v6-c-button pf-m-primary" data-action="import">Create</button></div>`);
  }

  async function pageAdd() {
    view(header("Deploy an image", `Into project <b>${esc(state.ns || "(choose one)")}</b>. ` + nsSelector()) +
      `<form data-form="deploy" style="max-width:40rem">
        <div class="form-row"><label>Image</label><input class="pf-v6-c-form-control mono" name="image" required placeholder="${esc(state.config.registry || "registry.example:5000")}/library/app:1.0">
          <span class="help">Only images in the cluster registry run here: they are built in Europe, signed, and checked on import.</span></div>
        <div class="form-row"><label>Name</label><input class="pf-v6-c-form-control" name="name" required pattern="[a-z0-9]([-a-z0-9]*[a-z0-9])?"></div>
        <div class="form-row"><label>Container port</label><input class="pf-v6-c-form-control" name="port" type="number" value="8080" min="1" max="65535"></div>
        <div class="form-row"><label>Replicas</label><input class="pf-v6-c-form-control" name="replicas" type="number" value="1" min="0" max="50"></div>
        <div class="form-row"><label><input type="checkbox" name="route" checked> Create a route (Ingress) at <span class="mono">&lt;name&gt;-&lt;project&gt;.${esc(state.config.appsDomain || "apps")}</span></label></div>
        <div class="actions"><button class="pf-v6-c-button pf-m-primary" type="submit">Create</button></div></form>`);
  }

  async function pageTopology() {
    if (!state.ns) return view(header("Topology") + nsSelector() + '<div class="empty">Choose a project.</div>');
    const [deps, svcs, ings] = await Promise.all(["/apis/apps/v1", "/api/v1", "/apis/networking.k8s.io/v1"].map((b, i) =>
      k8s(`${b}/namespaces/${state.ns}/${["deployments", "services", "ingresses"][i]}`).catch(() => ({ items: [] }))));
    view(header("Topology", "", nsSelector()) + (deps.items.length ? `<div class="cards">${deps.items.map((d) => {
      const sel = d.spec.selector.matchLabels || {};
      const s = svcs.items.filter((x) => x.spec.selector && Object.entries(x.spec.selector).every(([k, v]) => sel[k] === v));
      const routes = ings.items.filter((i) => (i.spec.rules || []).some((r) => (r.http?.paths || []).some((p) => s.some((x) => x.metadata.name === p.backend?.service?.name))));
      const ok = (d.status?.readyReplicas || 0) >= d.spec.replicas;
      return `<div class="card"><div><a href="#/r/deployments/${esc(state.ns)}/${esc(d.metadata.name)}"><b>${esc(d.metadata.name)}</b></a></div>
        <div>${badge(ok ? "Available" : "Progressing")} ${d.status?.readyReplicas || 0}/${d.spec.replicas} pods</div>
        <div class="mono" style="font-size:.8rem">${esc(d.spec.template.spec.containers[0].image)}</div>
        ${routes.map((i) => (i.spec.rules || []).map((r) => `<div><a href="${esc((i.spec.tls?.length ? "https://" : "http://") + r.host)}" target="_blank" rel="noopener">↗ ${esc(r.host)}</a></div>`).join("")).join("")}</div>`;
    }).join("")}</div>` : '<div class="empty">Nothing deployed yet. Use +Add.</div>'));
  }

  async function pageAccess(projectOnly) {
    const ns = state.ns;
    const [rbs, crbs] = await Promise.all([
      k8s(ns ? `/apis/rbac.authorization.k8s.io/v1/namespaces/${ns}/rolebindings` : "/apis/rbac.authorization.k8s.io/v1/rolebindings").catch(() => ({ items: [] })),
      projectOnly ? { items: [] } : k8s("/apis/rbac.authorization.k8s.io/v1/clusterrolebindings").catch(() => ({ items: [] }))]);
    const who = {};
    const add = (b, scope) => (b.subjects || []).filter((s) => s.kind !== "ServiceAccount" && !s.name.startsWith("system:")).forEach((s) => {
      const k = s.kind + ":" + s.name; (who[k] ||= { kind: s.kind, name: s.name, roles: [] }).roles.push(`${b.roleRef.name} (${scope})`);
    });
    rbs.items.forEach((b) => add(b, b.metadata.namespace));
    crbs.items.forEach((b) => add(b, "cluster"));
    const rows = Object.values(who).sort((a, b) => a.kind.localeCompare(b.kind) || a.name.localeCompare(b.name));
    view(header(projectOnly ? "Project access" : "Users & Groups",
      "Users and groups come from the identity provider (Dex: local users, LDAP or your Keycloak). Access is plain Kubernetes RBAC.",
      `${nsSelector()}<button class="pf-v6-c-button pf-m-primary" data-action="new-binding">Grant access</button>`) +
      (rows.length ? table(["Kind", "Name", "Roles"], rows.map((r) => [esc(r.kind), esc(r.name), esc(r.roles.join(", "))])) : '<div class="empty">No user or group bindings here.</div>') +
      `<h2 class="title" style="font-size:1.2rem;margin-top:2rem">Bindings</h2>` +
      table(["Name", "Project", "Role", "Subjects", ""], rbs.items.map((b) => [esc(b.metadata.name), esc(b.metadata.namespace), esc(b.roleRef.name), subjects(b),
        `<button class="pf-v6-c-button pf-m-link pf-m-danger" data-action="delete" data-key="rolebindings" data-ns="${esc(b.metadata.namespace)}" data-name="${esc(b.metadata.name)}">Remove</button>`])));
  }

  async function pageSettings() {
    const [version, crd] = await Promise.all([k8s("/version").catch(() => ({})), k8s("/apis/admissionregistration.k8s.io/v1/validatingadmissionpolicies").catch(() => ({ items: [] }))]);
    view(header("Cluster settings") + `<dl class="details">
      <dt>Cluster</dt><dd>${esc(state.config.clusterName)}</dd><dt>Kubernetes</dt><dd>${esc(version.gitVersion)} (${esc(version.platform)})</dd>
      <dt>Console</dt><dd>${esc(state.config.version)}</dd><dt>API for kubectl</dt><dd class="mono">${esc(state.config.apiURL || "-")}</dd>
      <dt>Image policy</dt><dd>${crd.items.filter((p) => p.metadata.name.startsWith("sk8s-")).map((p) => esc(p.metadata.name)).join("<br>") || "not visible to you"}</dd></dl>`);
  }

  // ---------- modals ----------
  function modal(title, inner, onSubmit) {
    const root = $("#modal-root");
    root.innerHTML = `<div class="modal-backdrop"><div class="modal" role="dialog" aria-modal="true"><h2>${esc(title)}</h2><form>${inner}
      <div class="actions"><button type="button" class="pf-v6-c-button pf-m-link" data-close>Cancel</button><button type="submit" class="pf-v6-c-button pf-m-primary">OK</button></div></form></div></div>`;
    const close = () => { root.innerHTML = ""; };
    root.querySelector("[data-close]").onclick = close;
    root.querySelector("form").onsubmit = async (e) => {
      e.preventDefault();
      try { await onSubmit(new FormData(e.target)); close(); } catch (err) { toast(err.message, true); }
    };
    root.querySelector("input,select,textarea")?.focus();
  }

  function newProject() {
    modal("Create Project", `
      <div class="form-row"><label>Name</label><input class="pf-v6-c-form-control" name="name" required pattern="[a-z0-9]([-a-z0-9]*[a-z0-9])?" maxlength="63"><span class="help">Lower-case letters, digits and '-'.</span></div>
      <div class="form-row"><label>Display name</label><input class="pf-v6-c-form-control" name="displayName"></div>
      <div class="form-row"><label>Description</label><textarea class="pf-v6-c-form-control" name="description" rows="3"></textarea></div>`, async (f) => {
      const p = await api("/api/projects", { method: "POST", body: Object.fromEntries(f) });
      toast(`Project ${p.name} created`);
      state.ns = p.name; store.set("sk8s.ns", p.name);
      await loadProjects();
      location.hash = `#/project/${p.name}`;
    });
  }

  function newBinding() {
    if (!state.ns) return toast("Choose a project first", true);
    modal(`Grant access to ${state.ns}`, `
      <div class="form-row"><label>Subject</label><select class="pf-v6-c-form-control" name="kind"><option>User</option><option>Group</option><option>ServiceAccount</option></select></div>
      <div class="form-row"><label>Name</label><input class="pf-v6-c-form-control" name="name" required placeholder="alice@example.eu, developers, or a service account"></div>
      <div class="form-row"><label>Role</label><select class="pf-v6-c-form-control" name="role">
        <option value="admin">admin — everything in the project, including access</option><option value="edit">edit — change workloads</option><option value="view" selected>view — read only</option></select></div>`, async (f) => {
      const kind = f.get("kind"), name = f.get("name").trim(), role = f.get("role");
      const subj = kind === "ServiceAccount" ? { kind, name, namespace: state.ns } : { kind, name, apiGroup: "rbac.authorization.k8s.io" };
      await k8s(`/apis/rbac.authorization.k8s.io/v1/namespaces/${state.ns}/rolebindings`, { method: "POST", body: {
        apiVersion: "rbac.authorization.k8s.io/v1", kind: "RoleBinding",
        metadata: { generateName: `${role}-`, namespace: state.ns },
        roleRef: { apiGroup: "rbac.authorization.k8s.io", kind: "ClusterRole", name: role }, subjects: [subj] } });
      toast(`${kind} ${name} is now ${role} in ${state.ns}`);
      route();
    });
  }

  function editAutoscaling(d) {
    modal(`Autoscaling for ${d.name}`, `
      <div class="form-row"><label><input type="checkbox" name="enabled" ${d.enabled === "1" ? "checked" : ""}> Scale machines automatically</label>
        <span class="help">Adds workers when pods can't be scheduled; removes idle workers after 10 minutes.</span></div>
      <div class="form-row"><label>Minimum machines</label><input class="pf-v6-c-form-control" type="number" name="min" min="0" value="${esc(d.min)}"></div>
      <div class="form-row"><label>Maximum machines</label><input class="pf-v6-c-form-control" type="number" name="max" min="0" value="${esc(d.max)}"></div>`, async (f) => {
      const min = +f.get("min"), max = +f.get("max");
      if (max < min) throw new Error("Maximum must be at least the minimum");
      await k8s(`/apis/sk8s.io/v1alpha1/nodepools/${d.name}`, { method: "PATCH", contentType: "application/merge-patch+json",
        body: { spec: { autoscaling: { enabled: f.get("enabled") === "on", minReplicas: min, maxReplicas: max } } } });
      toast("Autoscaling saved");
      route();
    });
  }

  function newNodePool() {
    const tpl = { apiVersion: "sk8s.io/v1alpha1", kind: "NodePool", metadata: { name: "workers-large" },
      spec: { replicas: 0, autoscaling: { enabled: true, minReplicas: 0, maxReplicas: 3 },
        template: { templateVMID: 9000, templateNode: "pve1", cores: 8, memoryMiB: 16384, diskSize: "60G",
          network: { cidr: "192.168.1.0/24", gateway: "192.168.1.1", rangeStart: "192.168.1.200", rangeEnd: "192.168.1.219", nameservers: ["192.168.1.1"] },
          labels: { "node.sk8s.io/size": "large" } } } };
    location.hash = "#/import";
    setTimeout(() => { const y = $("#yaml"); if (y) y.value = jsyaml.dump(tpl); }, 50);
  }

  // ---------- actions ----------
  async function act(el) {
    const d = el.dataset;
    switch (d.action) {
      case "new-project": return newProject();
      case "new-binding": return newBinding();
      case "new-nodepool": return newNodePool();
      case "edit-autoscaling": return editAutoscaling(d);
      case "delete-project":
        if (!confirm(`Delete project ${d.name} and everything in it?`)) return;
        await api(`/api/projects/${encodeURIComponent(d.name)}`, { method: "DELETE" });
        toast(`Project ${d.name} is being deleted`);
        if (state.ns === d.name) { state.ns = ""; store.set("sk8s.ns", ""); }
        return pageProjects();
      case "delete": {
        const r = R[d.key];
        if (!confirm(`Delete ${r.kind} ${d.name}?`)) return;
        await k8s(objPath(r, d.ns, d.name), { method: "DELETE" });
        toast(`${r.kind} ${d.name} deleted`);
        if (location.hash.includes(`/${d.name}`)) location.hash = `#/r/${d.key}`; else route();
        return;
      }
      case "scale":
        await k8s(objPath(R[d.key], d.ns, d.name) + "/scale", { method: "PATCH", contentType: "application/merge-patch+json", body: { spec: { replicas: +d.to } } });
        return route();
      case "scale-pool":
        await k8s(`/apis/sk8s.io/v1alpha1/nodepools/${d.name}/scale`, { method: "PATCH", contentType: "application/merge-patch+json", body: { spec: { replicas: +d.to } } });
        toast(`NodePool ${d.name}: ${d.to} machine(s) requested`);
        return route();
      case "cordon":
        await k8s(`/api/v1/nodes/${d.name}`, { method: "PATCH", contentType: "application/merge-patch+json", body: { spec: { unschedulable: d.on === "1" } } });
        return route();
      case "reload-logs": return loadLogs(d.ns, d.name);
      case "save-yaml": {
        const obj = jsyaml.load($("#yaml").value);
        await k8s(objPath(R[d.key], d.ns, d.name), { method: "PUT", body: obj });
        toast("Saved");
        return route();
      }
      case "import": {
        const docs = jsyaml.loadAll($("#yaml").value).filter(Boolean);
        for (const o of docs) {
          const hit = findByKind(o.apiVersion, o.kind);
          if (!hit) throw new Error(`Unsupported kind ${o.apiVersion}/${o.kind}`);
          const [key, r] = hit;
          const ns = r.ns ? (o.metadata.namespace || state.ns) : "";
          if (r.ns && !ns) throw new Error(`${o.kind} ${o.metadata.name}: choose a project or set metadata.namespace`);
          await k8s(listPath(r, ns), { method: "POST", body: o });
          toast(`${o.kind} ${o.metadata.name} created`);
          if (docs.length === 1) location.hash = `#/r/${key}/${ns || "_"}/${o.metadata.name}`;
        }
        return;
      }
    }
  }

  async function deployImage(f) {
    if (!state.ns) throw new Error("Choose a project first");
    const name = f.get("name"), image = f.get("image"), port = +f.get("port"), replicas = +f.get("replicas"), ns = state.ns;
    const labels = { app: name };
    const sec = { allowPrivilegeEscalation: false, capabilities: { drop: ["ALL"] }, runAsNonRoot: true, seccompProfile: { type: "RuntimeDefault" } };
    await k8s(`/apis/apps/v1/namespaces/${ns}/deployments`, { method: "POST", body: { apiVersion: "apps/v1", kind: "Deployment",
      metadata: { name, labels }, spec: { replicas, selector: { matchLabels: labels }, template: { metadata: { labels },
        spec: { containers: [{ name, image, ports: [{ containerPort: port }], securityContext: sec,
          resources: { requests: { cpu: "100m", memory: "128Mi" }, limits: { memory: "512Mi" } } }] } } } } });
    await k8s(`/api/v1/namespaces/${ns}/services`, { method: "POST", body: { apiVersion: "v1", kind: "Service",
      metadata: { name, labels }, spec: { selector: labels, ports: [{ name: "http", port, targetPort: port }] } } });
    if (f.get("route") === "on") {
      const host = `${name}-${ns}.${state.config.appsDomain || "apps.local"}`;
      await k8s(`/apis/networking.k8s.io/v1/namespaces/${ns}/ingresses`, { method: "POST", body: { apiVersion: "networking.k8s.io/v1", kind: "Ingress",
        metadata: { name, labels }, spec: { rules: [{ host, http: { paths: [{ path: "/", pathType: "Prefix", backend: { service: { name, port: { number: port } } } }] } }], tls: [{ hosts: [host] }] } } });
    }
    toast(`${name} deployed`);
    location.hash = "#/topology";
  }

  // ---------- router ----------
  function autoRefresh(fn, ms) {
    clearTimeout(state.timer);
    const hash = location.hash;
    state.timer = setTimeout(() => { if (location.hash === hash && !document.hidden && !$("#modal-root").innerHTML && document.activeElement?.tagName !== "INPUT") fn().catch(() => {}); }, ms);
  }

  async function loadProjects() {
    try { state.projects = await api("/api/projects"); } catch { state.projects = []; }
    if (state.ns && !state.projects.some((p) => p.name === state.ns)) { state.ns = ""; store.set("sk8s.ns", ""); }
    if (!state.ns && !state.me?.isClusterAdmin && state.projects.length) { state.ns = state.projects[0].name; store.set("sk8s.ns", state.ns); }
  }

  async function route() {
    clearTimeout(state.timer);
    const [path] = location.hash.replace(/^#/, "").split("?");
    const parts = path.split("/").filter(Boolean).map(decodeURIComponent);
    if (parts[0] === "login") return pageLogin();
    if (!state.me) {
      try { state.me = await api("/api/me"); } catch { return; }
      await loadProjects();
      $("#user-button").textContent = state.me.username + " ▾";
    }
    $("#masthead").hidden = false; $("#sidebar").hidden = false;
    renderNav();
    try {
      switch (parts[0]) {
        case undefined: case "overview": return await pageOverview();
        case "projects": return await pageProjects();
        case "project": return await pageProject(parts[1]);
        case "r": return parts[2] ? await pageDetail(parts[1], parts[2], parts[3], parts[4]) : await pageList(parts[1]);
        case "import": return await pageImport();
        case "add": return await pageAdd();
        case "topology": return await pageTopology();
        case "access": return await pageAccess(false);
        case "project-access": return await pageAccess(true);
        case "settings": return await pageSettings();
        default: view('<div class="empty">Page not found.</div>');
      }
    } catch (e) {
      if (e.status !== 401) view(`<div class="empty">${esc(e.message)}</div>`);
    }
  }

  // ---------- wiring ----------
  document.addEventListener("click", async (e) => {
    const el = e.target.closest("[data-action]");
    if (el && el.tagName !== "SELECT" && el.tagName !== "INPUT") {
      e.preventDefault();
      try { await act(el); } catch (err) { toast(err.message, true); }
    }
    if (!e.target.closest(".usermenu")) $("#user-menu").hidden = true;
  });
  document.addEventListener("change", (e) => {
    if (e.target.dataset.action === "set-ns") { state.ns = e.target.value; store.set("sk8s.ns", state.ns); route(); }
  });
  document.addEventListener("keydown", (e) => {
    if (e.target.dataset?.action === "filter" && e.key === "Enter") {
      location.hash = `#/r/${e.target.dataset.key}?q=${encodeURIComponent(e.target.value)}`;
    }
  });
  document.addEventListener("submit", async (e) => {
    const form = e.target.dataset.form;
    if (!form) return;
    e.preventDefault();
    try {
      if (form === "token-login") {
        await api("/auth/token", { method: "POST", body: { token: $("#tok").value } });
        state.me = null;
        location.hash = state.returnTo && state.returnTo !== "#/login" ? state.returnTo : "#/overview";
      }
      if (form === "deploy") await deployImage(new FormData(e.target));
    } catch (err) { toast(err.message, true); }
  });
  $("#perspective").addEventListener("change", (e) => {
    state.perspective = e.target.value; store.set("sk8s.perspective", state.perspective);
    location.hash = state.perspective === "dev" ? "#/topology" : "#/overview";
  });
  $("#nav-toggle").onclick = () => $("#sidebar").classList.toggle("collapsed");
  $("#user-button").onclick = () => { $("#user-menu").hidden = !$("#user-menu").hidden; };
  $("#logout").onclick = async () => { await api("/auth/logout", { method: "POST" }).catch(() => {}); state.me = null; location.hash = "#/login"; };
  $("#copy-login").onclick = async () => {
    const t = await api("/api/token");
    const cmd = `kubectl config set-credentials ${state.me.username} --token=${t.token}` +
      (t.server ? ` && kubectl config set-cluster ${state.config.clusterName} --server=${t.server}` : "");
    modal("Login command", `<p>Valid until ${esc(new Date(t.expiry).toLocaleString())}.</p><textarea class="pf-v6-c-form-control mono" rows="6" readonly>${esc(cmd)}</textarea>`, async () => {});
  };
  window.addEventListener("hashchange", route);

  (async () => {
    state.config = await api("/api/config").catch(() => ({ clusterName: "sovereign-k8s" }));
    $("#cluster-name").textContent = state.config.clusterName || "";
    document.title = `${state.config.clusterName} · sovereign-k8s`;
    $("#perspective").value = state.perspective;
    if (!location.hash) location.hash = "#/overview";
    route();
  })();
})();
