import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { api, ApiError, k8s, mergePatch, setUnauthorizedHandler } from "./api";

const fetchMock = vi.fn();
const reply = (status: number, body = "", statusText = "") =>
  fetchMock.mockResolvedValueOnce(new Response(body === "" ? null : body, { status, statusText }));

beforeEach(() => { fetchMock.mockReset(); vi.stubGlobal("fetch", fetchMock); });
afterEach(() => { vi.unstubAllGlobals(); setUnauthorizedHandler(() => {}); });

describe("api", () => {
  it("GETs JSON with the console header and same-origin cookies", async () => {
    reply(200, '{"kind":"PodList","items":[]}');
    await expect(api("/api/config")).resolves.toEqual({ kind: "PodList", items: [] });
    const [url, init] = fetchMock.mock.calls[0];
    expect(url).toBe("/api/config");
    expect(init.method).toBe("GET");
    expect(init.credentials).toBe("same-origin");
    expect(init.headers["X-Sk8s-Console"]).toBe("1");
    expect(init.headers["Content-Type"]).toBeUndefined();
    expect(init.body).toBeUndefined();
  });

  it("encodes objects as JSON and sends strings as they are", async () => {
    reply(201, "{}");
    await api("/x", { method: "POST", body: { a: 1 } });
    expect(fetchMock.mock.calls[0][1].body).toBe('{"a":1}');
    expect(fetchMock.mock.calls[0][1].headers["Content-Type"]).toBe("application/json");

    reply(200, "{}");
    await api("/x", { method: "PUT", body: "kind: Pod\n", contentType: "application/yaml" });
    expect(fetchMock.mock.calls[1][1].body).toBe("kind: Pod\n");
    expect(fetchMock.mock.calls[1][1].headers["Content-Type"]).toBe("application/yaml");
  });

  it("returns null for an empty answer and text in raw mode", async () => {
    reply(204);
    await expect(api("/x", { method: "DELETE" })).resolves.toBeNull();
    reply(200, "line 1\nline 2");
    await expect(api("/logs", { raw: true })).resolves.toBe("line 1\nline 2");
  });

  it("turns a Kubernetes Status into an ApiError with its message", async () => {
    reply(403, '{"kind":"Status","message":"pods is forbidden"}');
    const err = await api("/api/kubernetes/api/v1/pods").catch((e) => e);
    expect(err).toBeInstanceOf(ApiError);
    expect(err.status).toBe(403);
    expect(err.message).toBe("pods is forbidden");
  });

  it("keeps a plain-text error body, or the status text when empty", async () => {
    reply(502, "bad gateway");
    await expect(api("/x")).rejects.toMatchObject({ status: 502, message: "bad gateway" });
    reply(500, "", "Internal Server Error");
    await expect(api("/x")).rejects.toMatchObject({ status: 500, message: "Internal Server Error" });
  });

  it("calls the unauthorized handler on a 401, except for /auth/ calls", async () => {
    const onUnauth = vi.fn();
    setUnauthorizedHandler(onUnauth);
    reply(401, "{}");
    await expect(api("/api/me")).rejects.toMatchObject({ status: 401, message: "Not logged in" });
    expect(onUnauth).toHaveBeenCalledTimes(1);

    reply(401, '{"message":"wrong token"}');
    await expect(api("/auth/token", { method: "POST", body: { token: "x" } })).rejects.toMatchObject({ status: 401, message: "wrong token" });
    expect(onUnauth).toHaveBeenCalledTimes(1);
  });
});

describe("helpers", () => {
  it("k8s prefixes the Kubernetes proxy path", async () => {
    reply(200, "{}");
    await k8s("/api/v1/namespaces");
    expect(fetchMock.mock.calls[0][0]).toBe("/api/kubernetes/api/v1/namespaces");
  });

  it("mergePatch builds a PATCH with the merge-patch content type", () => {
    expect(mergePatch({ spec: { replicas: 3 } })).toEqual({
      method: "PATCH", contentType: "application/merge-patch+json", body: { spec: { replicas: 3 } },
    });
  });
});
