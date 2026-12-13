import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { enc, go, useRoute, type Route } from "./router";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

let seen: Route[] = [];
function Probe() { seen.push(useRoute()); return null; }

let root: Root;
let el: HTMLElement;
beforeEach(() => { seen = []; el = document.createElement("div"); root = createRoot(el); });
afterEach(() => { act(() => root.unmount()); location.hash = ""; });

const last = () => seen[seen.length - 1];
const hashChange = (h: string) => act(() => { location.hash = h; window.dispatchEvent(new HashChangeEvent("hashchange")); });

describe("useRoute", () => {
  it("defaults to the overview", () => {
    location.hash = "";
    act(() => root.render(<Probe />));
    expect(last().path).toBe("/overview");
    expect(last().parts).toEqual([]);
  });

  it("splits the hash into decoded parts and a query", () => {
    location.hash = "#/r/pods/team%20a/web-1/yaml?tab=events&x=1";
    act(() => root.render(<Probe />));
    expect(last().path).toBe("/r/pods/team%20a/web-1/yaml");
    expect(last().parts).toEqual(["r", "pods", "team a", "web-1", "yaml"]);
    expect(last().query.get("tab")).toBe("events");
  });

  it("follows hashchange events and stops after unmount", () => {
    location.hash = "#/overview";
    act(() => root.render(<Probe />));
    hashChange("#/projects");
    expect(last().parts).toEqual(["projects"]);
    const n = seen.length;
    act(() => root.unmount());
    root = createRoot(el);
    window.dispatchEvent(new HashChangeEvent("hashchange"));
    expect(seen.length).toBe(n);
  });
});

describe("go and enc", () => {
  it("go sets the hash", () => {
    go("#/r/nodes");
    expect(location.hash).toBe("#/r/nodes");
  });

  it("enc encodes and turns empty into _", () => {
    expect(enc("a b/c")).toBe("a%20b%2Fc");
    expect(enc("")).toBe("_");
  });
});
