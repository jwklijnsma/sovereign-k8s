import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  age, applyTheme, asTheme, clean, isControlPlane, isDark, nodeRoles, replacePlan, replaceRequest, nodeStatus, podStatus, ready, restarts, store, subjectList, toggledTheme, tone, updateView,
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
  it("tells control-plane nodes from workers", () => {
    expect(isControlPlane(node("lab-cp-1", true))).toBe(true);
    expect(isControlPlane(node("lab-worker-1"))).toBe(false);
    expect(isControlPlane({ metadata: { name: "bare" } })).toBe(false);
  });
  it("plans workers in name order and keeps the control plane out", () => {
    const plan = replacePlan([node("lab-worker-2"), node("lab-cp-2", true), node("lab-worker-1"), node("lab-cp-1", true)]);
    expect(plan.workers).toEqual(["lab-worker-1", "lab-worker-2"]);
    expect(plan.controlPlane).toEqual(["lab-cp-1", "lab-cp-2"]);
    expect(replacePlan([])).toEqual({ workers: [], controlPlane: [] });
  });
  it("builds a NodeReplacement with a valid, sortable name", () => {
    const r = replaceRequest("lab-worker-1", new Date("2026-12-01T10:02:03.456Z"));
    expect(r).toEqual({ apiVersion: "sk8s.io/v1alpha1", kind: "NodeReplacement", metadata: { name: "lab-worker-1-20261201-100203" }, spec: { nodeName: "lab-worker-1" } });
    expect(r.metadata.name).toMatch(/^[a-z0-9]([-a-z0-9]*[a-z0-9])?$/);
    // one click on "Replace nodes": same time, so the queue runs in name order
    const t = new Date("2026-12-01T10:02:03Z");
    expect([replaceRequest("lab-worker-2", t), replaceRequest("lab-worker-1", t)].map((x) => x.metadata.name).sort()[0]).toBe("lab-worker-1-20261201-100203");
  });
  it.each(["Draining", "Creating", "Joining", "Pending"])("%s is in progress", (s) => expect(tone(s)).toBe("warning"));
  it("shows the end states", () => {
    expect(tone("Done")).toBe("success");
    expect(tone("Refused")).toBe("danger");
    expect(tone("Failed")).toBe("danger");
  });
});
