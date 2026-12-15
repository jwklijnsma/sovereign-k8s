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
// Replacing nodes: workers go through a NodeReplacement (sk8s-autoscaler makes
// them again from the current template, one at a time, in name order);
// control-plane nodes are replaced from the installer host.
export function replacePlan(nodes: any[]): { workers: string[]; controlPlane: string[] } {
  const names = (l: any[]) => l.map((n) => n.metadata.name as string).sort();
  return { workers: names(nodes.filter((n) => !isControlPlane(n))), controlPlane: names(nodes.filter(isControlPlane)) };
}
export function replaceRequest(node: string, now = new Date()) {
  const stamp = now.toISOString().replace(/[-:]/g, "").replace("T", "-").slice(0, 15);
  return { apiVersion: "sk8s.io/v1alpha1", kind: "NodeReplacement", metadata: { name: `${node}-${stamp}` }, spec: { nodeName: node } };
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
