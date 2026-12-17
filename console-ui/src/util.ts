export function age(ts?: string): string {
  if (!ts) return "";
  const s = Math.max(0, (Date.now() - new Date(ts).getTime()) / 1000);
  if (s < 120) return Math.floor(s) + "s";
  if (s < 7200) return Math.floor(s / 60) + "m";
  if (s < 172800) return Math.floor(s / 3600) + "h";
  return Math.floor(s / 86400) + "d";
}

export type Tone = "success" | "warning" | "danger" | "info" | "custom";
export function tone(s: string): Tone {
  if (/^(Running|Ready|Active|Bound|Succeeded|Complete|Completed|Available|True|Normal|AtLatestKnown|Ready|READY|Done)$/.test(s)) return "success";
  if (/^(Pending|Provisioning|Draining|Creating|ContainerCreating|Terminating|Deleting|Progressing|SchedulingDisabled|Warning|Joining|Installing|UpgradePending|InstallPending|Partial|Upgrading)/.test(s)) return "warning";
  if (/^(Failed|Refused|Error|CrashLoopBackOff|NotReady|Lost|ImagePullBackOff|ErrImagePull|OOMKilled|Degraded|Unavailable|CatalogSourceMissing|PackageMissing)/.test(s)) return "danger";
  return "custom";
}

export const podStatus = (p: any): string => {
  if (p.metadata.deletionTimestamp) return "Terminating";
  for (const cs of p.status?.containerStatuses || []) {
    if (cs.state?.waiting?.reason) return cs.state.waiting.reason;
    if (cs.state?.terminated?.reason && p.status.phase !== "Succeeded") return cs.state.terminated.reason;
  }
  return p.status?.phase || "Unknown";
};
export const ready = (p: any) => { const cs = p.status?.containerStatuses || []; return `${cs.filter((c: any) => c.ready).length}/${cs.length}`; };
export const restarts = (p: any): number => (p.status?.containerStatuses || []).reduce((a: number, c: any) => a + (c.restartCount || 0), 0);
export const nodeStatus = (n: any): string => {
  const r = (n.status?.conditions || []).find((c: any) => c.type === "Ready");
  let s = r?.status === "True" ? "Ready" : "NotReady";
  if (n.spec?.unschedulable) s += ", SchedulingDisabled";
  return s;
};
export const nodeRoles = (n: any) =>
  Object.keys(n.metadata.labels || {}).filter((l) => l.startsWith("node-role.kubernetes.io/")).map((l) => l.split("/")[1]).join(", ") || "-";
export const isControlPlane = (n: any): boolean => "node-role.kubernetes.io/control-plane" in (n.metadata?.labels || {});
// Replacing nodes: one NodeReplacement per node, carried out one at a time in
// the order of their names. Workers first (sk8s-autoscaler makes them again
// from the current template), then the control plane, its first node last
// (the agent on the installer host does those). A control plane of fewer than
// three nodes cannot lose one, so it stays out.
export function replacePlan(nodes: any[]): { workers: string[]; controlPlane: string[]; kept: string[] } {
  const names = (l: any[]) => l.map((n) => n.metadata.name as string).sort();
  const cps = names(nodes.filter(isControlPlane));
  const all = names(nodes).filter((n) => !cps.includes(n));
  return cps.length >= 3 || cps.length === 0 ? { workers: all, controlPlane: [...cps.slice(1), ...cps.slice(0, 1)], kept: [] }
    : { workers: all, controlPlane: [], kept: cps };
}
// all: every node of the cluster (to know how large the control plane is);
// picked: the ones to replace.
export function replaceBatch(all: any[], picked: any[], now = new Date()) {
  const want = new Set(picked.map((n) => n.metadata.name as string));
  const plan = replacePlan(all);
  const stamp = now.toISOString().replace(/[-:]/g, "").replace("T", "-").slice(0, 15);
  const order = [...plan.workers, ...plan.controlPlane].filter((n) => want.has(n));
  return {
    workers: plan.workers.filter((n) => want.has(n)), controlPlane: plan.controlPlane.filter((n) => want.has(n)), kept: plan.kept.filter((n) => want.has(n)),
    requests: order.map((node, i) => ({ apiVersion: "sk8s.io/v1alpha1", kind: "NodeReplacement",
      metadata: { name: `r${stamp}-${String(i + 1).padStart(2, "0")}-${node}` }, spec: { nodeName: node } })),
  };
}
// What the agent on the installer host reports (ConfigMap sk8s-installer-agent):
// it builds the node template and replaces control-plane nodes.
export type MachineAgent = { agent: "none" | "stale" | "ok"; heartbeat: string; bundle: string;
  // nodeOS: what the next template is built with; available: what the bundle on the installer host carries.
  nodeOS: string; available: { id: string; name: string }[];
  template: { state: string; message: string; bundle: string; completed: string; os: string } };
export const nodeOSName = (a: MachineAgent, id: string): string => a.available.find((o) => o.id === id)?.name || id;
export function machineAgentView(cm: any, now = Date.now()): MachineAgent {
  const d = cm?.data || {};
  const hb = d.heartbeat ? Date.parse(d.heartbeat) : NaN;
  const available = String(d.nodeOSAvailable || "").split(";").filter((s) => /^[a-z0-9][a-z0-9.-]*=/.test(s))
    .map((s) => ({ id: s.slice(0, s.indexOf("=")), name: s.slice(s.indexOf("=") + 1) }));
  return { agent: isNaN(hb) ? "none" : now - hb > 3 * 60_000 ? "stale" : "ok", heartbeat: d.heartbeat || "", bundle: d.bundle || "",
    nodeOS: d.nodeOS || "", available,
    template: { state: d.templateState || "", message: d.templateMessage || "", bundle: d.templateBundle || "", completed: d.templateCompletionTime || "", os: d.templateNodeOS || "" } };
}
export const subjectList = (b: any): string[] =>
  (b.subjects || []).map((s: any) => `${s.kind}: ${s.namespace ? s.namespace + "/" : ""}${s.name}`);
export const clean = (o: any) => { const c = structuredClone(o); if (c.metadata) delete c.metadata.managedFields; return c; };

export const store = {
  get(k: string, d = ""): string { try { return localStorage.getItem(k) ?? d; } catch { return d; } },
  set(k: string, v: string) { try { localStorage.setItem(k, v); } catch { /* private mode */ } },
};

// What the update agent on the installer host reports (ClusterVersion status).
export type UpdateView = { available: any | null; state: string; target: string; message: string; agent: "none" | "stale" | "ok"; inCluster: boolean };
export function updateView(cv: any, now = Date.now()): UpdateView {
  const st = cv?.status || {}, u = st.update || {};
  const hb = u.heartbeat ? Date.parse(u.heartbeat) : NaN;
  const agent = isNaN(hb) ? "none" : now - hb > 3 * 60_000 ? "stale" : "ok";
  return { available: (st.availableUpdates || [])[0] || null, state: u.state || "", target: u.target || "", message: u.message || "", agent,
    inCluster: u.agent === "sk8s-updater" };
}

// Upload a bundle to sk8s-updater through the console (the user's own token;
// the updater checks it and the bundle's signature). XHR for the progress.
export function uploadBundle(file: File, onProgress: (pct: number) => void): Promise<any> {
  return new Promise((resolve, reject) => {
    const x = new XMLHttpRequest();
    x.open("PUT", "/api/bundle");
    x.setRequestHeader("X-Sk8s-Console", "1");
    x.setRequestHeader("Content-Type", "application/x-tar");
    x.upload.onprogress = (e) => { if (e.lengthComputable) onProgress(Math.round((100 * e.loaded) / e.total)); };
    x.onload = () => {
      let body: any = {};
      try { body = JSON.parse(x.responseText || "{}"); } catch { /* not JSON */ }
      if (x.status >= 200 && x.status < 300) resolve(body);
      else reject(new Error(body.error || body.message || `upload failed (${x.status})`));
    };
    x.onerror = () => reject(new Error("upload failed (network)"));
    x.send(file);
  });
}

// ---- theme -------------------------------------------------------------------
export type Theme = "system" | "light" | "dark";
export const asTheme = (v: string): Theme => (v === "light" || v === "dark" ? v : "system");
// Is the console dark with this setting? "system" follows the operating system.
export const isDark = (t: Theme, systemDark: boolean): boolean => t === "dark" || (t === "system" && systemDark);
// The setting the light/dark button in the masthead switches to: the opposite
// of what is on screen now, whatever setting produced it.
export const toggledTheme = (t: Theme, systemDark: boolean): Theme => (isDark(t, systemDark) ? "light" : "dark");
const systemDark = (): boolean => { try { return matchMedia("(prefers-color-scheme: dark)").matches; } catch { return false; } };
export const systemIsDark = systemDark;
// Put the theme on <html> (PatternFly's dark theme class).
export const applyTheme = (t: Theme): void => {
  document.documentElement.classList.toggle("pf-v6-theme-dark", isDark(t, systemDark()));
};

// What the cluster is busy with right now, for the overview's Activity card:
// an update in progress, node pools still scaling, node replacements under way.
export type Ongoing = { title: string; detail: string; href: string };
export function ongoingActivities(cv: any, pools: any[] = [], replacements: any[] = []): Ongoing[] {
  const out: Ongoing[] = [];
  const progressing = (cv?.status?.conditions || []).some((c: any) => c.type === "Progressing" && c.status === "True");
  if (progressing) out.push({ title: "Cluster update", detail: cv.status?.update?.message || cv.status?.desired?.version || "In progress", href: "#/settings" });
  for (const p of pools) {
    const want = p.spec?.replicas ?? 0, have = p.status?.readyReplicas || 0;
    if (want !== have) out.push({ title: `NodePool ${p.metadata?.name}`, detail: `${have} of ${want} machines ready`, href: "#/r/nodepools" });
  }
  for (const r of replacements) {
    if (!["Completed", "Failed"].includes(r.status?.phase || "")) {
      out.push({ title: `Replacing node ${r.spec?.nodeName || ""}`, detail: r.status?.message || r.status?.phase || "Waiting for its turn", href: "#/r/nodereplacements" });
    }
  }
  return out;
}
