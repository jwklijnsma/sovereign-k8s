import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  age, applyTheme, asTheme, clean, isControlPlane, isDark, machineAgentView, nodeOSName, nodeRoles, ongoingActivities, replaceBatch, replacePlan, nodeStatus, podStatus, ready, restarts, store, subjectList, toggledTheme, tone, updateView,
} from "./util";

describe("age", () => {
  beforeEach(() => { vi.useFakeTimers(); vi.setSystemTime(new Date("2026-01-10T12:00:00Z")); });
  afterEach(() => vi.useRealTimers());

  it.each([
    [undefined, ""],
    ["2026-01-10T11:59:30Z", "30s"],
    ["2026-01-10T11:58:01Z", "119s"],
    ["2026-01-10T11:58:00Z", "2m"],
    ["2026-01-10T10:00:01Z", "119m"],
    ["2026-01-10T10:00:00Z", "2h"],
    ["2026-01-08T12:00:01Z", "47h"],
    ["2026-01-08T12:00:00Z", "2d"],
    ["2026-01-11T00:00:00Z", "0s"], // clock skew: never negative
  ])("age(%s) = %s", (ts, want) => expect(age(ts)).toBe(want));
});

describe("tone", () => {
  it.each(["Running", "Ready", "Bound", "Succeeded", "True"])("%s is success", (s) => expect(tone(s)).toBe("success"));
  it.each(["Pending", "ContainerCreating", "Terminating", "SchedulingDisabled", "Joining"])("%s is warning", (s) =>
    expect(tone(s)).toBe("warning"));
  it.each(["Failed", "CrashLoopBackOff", "NotReady", "NotReady, SchedulingDisabled", "ImagePullBackOff", "OOMKilled"])("%s is danger", (s) =>
    expect(tone(s)).toBe("danger"));
  it("anything else is custom", () => {
    expect(tone("Unknown")).toBe("custom");
    expect(tone("running")).toBe("custom");
    expect(tone("Ready, SchedulingDisabled")).toBe("custom");
  });
});

describe("pods", () => {
  const pod = (status: any, metadata: any = {}) => ({ metadata, status });

  it("podStatus prefers Terminating, then a waiting reason, then a terminated reason", () => {
    expect(podStatus(pod({ phase: "Running" }, { deletionTimestamp: "x" }))).toBe("Terminating");
    expect(podStatus(pod({ phase: "Pending", containerStatuses: [{ state: { waiting: { reason: "ImagePullBackOff" } } }] }))).toBe("ImagePullBackOff");
    expect(podStatus(pod({ phase: "Running", containerStatuses: [{ state: { terminated: { reason: "OOMKilled" } } }] }))).toBe("OOMKilled");
    expect(podStatus(pod({ phase: "Succeeded", containerStatuses: [{ state: { terminated: { reason: "Completed" } } }] }))).toBe("Succeeded");
    expect(podStatus(pod({ phase: "Running", containerStatuses: [{ state: { running: {} } }] }))).toBe("Running");
    expect(podStatus(pod(undefined))).toBe("Unknown");
  });

  it("ready and restarts count containers", () => {
    const p = pod({ containerStatuses: [{ ready: true, restartCount: 2 }, { ready: false, restartCount: 3 }, { ready: true }] });
    expect(ready(p)).toBe("2/3");
    expect(restarts(p)).toBe(5);
    expect(ready(pod({}))).toBe("0/0");
    expect(restarts(pod({}))).toBe(0);
  });
});

describe("nodes", () => {
  it("nodeStatus reads the Ready condition and cordoning", () => {
    expect(nodeStatus({ status: { conditions: [{ type: "Ready", status: "True" }] } })).toBe("Ready");
    expect(nodeStatus({ status: { conditions: [{ type: "Ready", status: "Unknown" }] } })).toBe("NotReady");
    expect(nodeStatus({ spec: { unschedulable: true }, status: { conditions: [{ type: "Ready", status: "True" }] } })).toBe("Ready, SchedulingDisabled");
    expect(nodeStatus({})).toBe("NotReady");
  });

  it("nodeRoles lists node-role labels", () => {
    expect(nodeRoles({ metadata: { labels: { "node-role.kubernetes.io/control-plane": "", "node-role.kubernetes.io/worker": "", "kubernetes.io/os": "linux" } } }))
      .toBe("control-plane, worker");
    expect(nodeRoles({ metadata: {} })).toBe("-");
  });
});

it("subjectList formats RBAC subjects", () => {
  expect(subjectList({ subjects: [{ kind: "User", name: "jan" }, { kind: "ServiceAccount", namespace: "ci", name: "builder" }] }))
    .toEqual(["User: jan", "ServiceAccount: ci/builder"]);
  expect(subjectList({})).toEqual([]);
});

it("clean drops managedFields without touching the original", () => {
  const o = { metadata: { name: "a", managedFields: [{ manager: "kubectl" }] }, spec: { x: 1 } };
  const c = clean(o);
  expect(c.metadata.managedFields).toBeUndefined();
  expect(c.spec).toEqual({ x: 1 });
  expect(o.metadata.managedFields).toHaveLength(1);
  expect(clean({ kind: "List" })).toEqual({ kind: "List" });
});

describe("store", () => {
  afterEach(() => { vi.restoreAllMocks(); localStorage.clear(); });

  it("round-trips through localStorage with a default", () => {
    expect(store.get("sk8s.ns", "default")).toBe("default");
    store.set("sk8s.ns", "team-a");
    expect(store.get("sk8s.ns")).toBe("team-a");
  });

  it("falls back to the default when storage throws (private mode)", () => {
    vi.spyOn(Storage.prototype, "getItem").mockImplementation(() => { throw new Error("denied"); });
    vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => { throw new Error("denied"); });
    expect(() => store.set("k", "v")).not.toThrow();
    expect(store.get("k", "d")).toBe("d");
  });
});

describe("updateView", () => {
  const now = Date.parse("2026-12-13T12:00:00Z");
  it("has no agent without a heartbeat", () => {
    expect(updateView({ status: {} }, now)).toMatchObject({ available: null, agent: "none", state: "" });
  });
  it("offers the imported bundle and sees a live agent", () => {
    const cv = { status: { availableUpdates: [{ version: "2026.12.20" }], update: { state: "Idle", heartbeat: "2026-12-13T11:59:30Z" } } };
    expect(updateView(cv, now)).toMatchObject({ available: { version: "2026.12.20" }, agent: "ok", state: "Idle" });
  });
  it("knows the in-cluster updater", () => {
    expect(updateView({ status: { update: { agent: "sk8s-updater", heartbeat: "2026-12-13T11:59:30Z" } } }, now).inCluster).toBe(true);
    expect(updateView({ status: { update: { heartbeat: "2026-12-13T11:59:30Z" } } }, now).inCluster).toBe(false);
  });
  it("calls an agent stale after three minutes", () => {
    expect(updateView({ status: { update: { heartbeat: "2026-12-13T11:50:00Z" } } }, now).agent).toBe("stale");
  });
});

describe("theme", () => {
  it("reads a stored setting, falling back to the system", () => {
    expect(asTheme("dark")).toBe("dark");
    expect(asTheme("light")).toBe("light");
    expect(asTheme("system")).toBe("system");
    expect(asTheme("")).toBe("system");
    expect(asTheme("solarized")).toBe("system");
  });

  it("follows the operating system only on the system setting", () => {
    expect(isDark("dark", false)).toBe(true);
    expect(isDark("light", true)).toBe(false);
    expect(isDark("system", true)).toBe(true);
    expect(isDark("system", false)).toBe(false);
  });

  it("toggles to the opposite of what is on screen", () => {
    expect(toggledTheme("light", false)).toBe("dark");
    expect(toggledTheme("dark", false)).toBe("light");
    expect(toggledTheme("system", true)).toBe("light");
    expect(toggledTheme("system", false)).toBe("dark");
    // Twice brings the same look back.
    expect(isDark(toggledTheme(toggledTheme("system", true), true), true)).toBe(true);
  });

  it("puts PatternFly's dark class on the page", () => {
    applyTheme("dark");
    expect(document.documentElement.classList.contains("pf-v6-theme-dark")).toBe(true);
    applyTheme("light");
    expect(document.documentElement.classList.contains("pf-v6-theme-dark")).toBe(false);
    // jsdom has no matchMedia, or reports light: "system" is then light.
    applyTheme("system");
    expect(document.documentElement.classList.contains("pf-v6-theme-dark")).toBe(false);
  });
});

describe("replacing nodes", () => {
  const node = (name: string, cp = false) => ({ metadata: { name, labels: cp ? { "node-role.kubernetes.io/control-plane": "" } : { "node-role.kubernetes.io/worker": "" } } });
  const lab = [node("lab-worker-2"), node("lab-cp-2", true), node("lab-worker-1"), node("lab-cp-1", true), node("lab-cp-3", true)];
  it("tells control-plane nodes from workers", () => {
    expect(isControlPlane(node("lab-cp-1", true))).toBe(true);
    expect(isControlPlane(node("lab-worker-1"))).toBe(false);
    expect(isControlPlane({ metadata: { name: "bare" } })).toBe(false);
  });
  it("plans workers first, then the control plane with its first node last", () => {
    const plan = replacePlan(lab);
    expect(plan.workers).toEqual(["lab-worker-1", "lab-worker-2"]);
    expect(plan.controlPlane).toEqual(["lab-cp-2", "lab-cp-3", "lab-cp-1"]);
    expect(plan.kept).toEqual([]);
    expect(replacePlan([])).toEqual({ workers: [], controlPlane: [], kept: [] });
  });
  it("keeps a control plane of fewer than three nodes", () => {
    const plan = replacePlan([node("solo-cp-1", true), node("solo-worker-1")]);
    expect(plan).toEqual({ workers: ["solo-worker-1"], controlPlane: [], kept: ["solo-cp-1"] });
    expect(replacePlan([node("a", true), node("b", true)]).kept).toEqual(["a", "b"]);
    // asking for the one control-plane node gives no request at all
    const b = replaceBatch([node("solo-cp-1", true), node("solo-worker-1")], [node("solo-cp-1", true)]);
    expect(b.requests).toEqual([]);
    expect(b.kept).toEqual(["solo-cp-1"]);
  });
  it("names the requests so that their name order is the order to run them in", () => {
    const b = replaceBatch(lab, lab, new Date("2026-12-01T10:02:03.456Z"));
    const names = b.requests.map((r) => r.metadata.name);
    expect(names).toEqual(["r20261201-100203-01-lab-worker-1", "r20261201-100203-02-lab-worker-2", "r20261201-100203-03-lab-cp-2",
      "r20261201-100203-04-lab-cp-3", "r20261201-100203-05-lab-cp-1"]);
    expect([...names].sort()).toEqual(names);
    for (const n of names) expect(n).toMatch(/^[a-z0-9]([-a-z0-9]*[a-z0-9])?$/);
    expect(b.requests[0]).toEqual({ apiVersion: "sk8s.io/v1alpha1", kind: "NodeReplacement", metadata: { name: names[0] }, spec: { nodeName: "lab-worker-1" } });
    // a later batch sorts after an earlier one
    const later = replaceBatch(lab, lab, new Date("2026-12-01T10:02:04Z")).requests[0].metadata.name;
    expect(later > names[4]).toBe(true);
  });
  it("replaces only what was picked, sized against the whole cluster", () => {
    const b = replaceBatch(lab, [node("lab-cp-1", true)], new Date("2026-12-01T10:02:03Z"));
    expect(b.requests.map((r) => r.spec.nodeName)).toEqual(["lab-cp-1"]);
    expect(b.controlPlane).toEqual(["lab-cp-1"]);
    expect(b.workers).toEqual([]);
  });
  it.each(["Draining", "Creating", "Joining", "Pending"])("%s is in progress", (s) => expect(tone(s)).toBe("warning"));
  it("shows the end states", () => {
    expect(tone("Done")).toBe("success");
    expect(tone("Refused")).toBe("danger");
    expect(tone("Failed")).toBe("danger");
  });
});

describe("the agent on the installer host", () => {
  const now = Date.parse("2026-12-15T12:00:00Z");
  it("is none without a ConfigMap, stale after three minutes", () => {
    expect(machineAgentView(null, now).agent).toBe("none");
    expect(machineAgentView({ data: {} }, now).agent).toBe("none");
    expect(machineAgentView({ data: { heartbeat: "2026-12-15T11:59:30Z" } }, now).agent).toBe("ok");
    expect(machineAgentView({ data: { heartbeat: "2026-12-15T11:50:00Z" } }, now).agent).toBe("stale");
  });
  it("reports the template", () => {
    const v = machineAgentView({ data: { heartbeat: "2026-12-15T11:59:30Z", bundle: "2026.12.15-3f9a1c2", templateState: "Completed",
      templateBundle: "2026.12.15-3f9a1c2", templateMessage: "ok", templateCompletionTime: "2026-12-15T09:00:00Z" } }, now);
    expect(v.bundle).toBe("2026.12.15-3f9a1c2");
    expect(v.template).toEqual({ state: "Completed", message: "ok", bundle: "2026.12.15-3f9a1c2", completed: "2026-12-15T09:00:00Z", os: "" });
    expect(machineAgentView(null, now).template.state).toBe("");
  });
  it("lists the node operating systems the bundle carries", () => {
    const v = machineAgentView({ data: { heartbeat: "2026-12-15T11:59:30Z", nodeOS: "debian-13", templateNodeOS: "debian-13",
      nodeOSAvailable: "debian-13=Debian 13 (trixie);ubuntu-24.04=Ubuntu 24.04 LTS (noble);;<b>=x;bad" } }, now);
    expect(v.nodeOS).toBe("debian-13");
    expect(v.available).toEqual([{ id: "debian-13", name: "Debian 13 (trixie)" }, { id: "ubuntu-24.04", name: "Ubuntu 24.04 LTS (noble)" }]);
    expect(v.template.os).toBe("debian-13");
    expect(nodeOSName(v, "ubuntu-24.04")).toBe("Ubuntu 24.04 LTS (noble)");
    expect(nodeOSName(v, "something-else")).toBe("something-else");
    expect(machineAgentView(null, now).available).toEqual([]);
  });
});

describe("ongoingActivities", () => {
  it("is empty when nothing is happening", () => {
    expect(ongoingActivities(null)).toEqual([]);
    expect(ongoingActivities({ status: { conditions: [{ type: "Progressing", status: "False" }] } }, [{ spec: { replicas: 2 }, status: { readyReplicas: 2 } }], [{ status: { phase: "Completed" } }])).toEqual([]);
  });
  it("lists an update, a scaling pool and a node replacement", () => {
    const cv = { status: { conditions: [{ type: "Progressing", status: "True" }], update: { message: "Rolling node 2 of 5" } } };
    const pools = [{ metadata: { name: "workers" }, spec: { replicas: 3 }, status: { readyReplicas: 1 } }];
    const repl = [{ spec: { nodeName: "w-1" }, status: { phase: "Draining" } }, { spec: { nodeName: "w-2" }, status: { phase: "Failed" } }];
    expect(ongoingActivities(cv, pools, repl).map((o) => [o.title, o.detail])).toEqual([
      ["Cluster update", "Rolling node 2 of 5"], ["NodePool workers", "1 of 3 machines ready"], ["Replacing node w-1", "Draining"]]);
  });
});
