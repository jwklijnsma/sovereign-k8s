// Every Kubernetes call goes through /api/kubernetes/ with the user's own
// token, so the UI shows and changes only what Kubernetes RBAC allows.
export class ApiError extends Error {
  constructor(public status: number, message: string) {
    super(message);
  }
}

let onUnauthorized: () => void = () => {};
export const setUnauthorizedHandler = (fn: () => void) => { onUnauthorized = fn; };

type Opts = { method?: string; body?: unknown; raw?: boolean; contentType?: string };

export async function api<T = any>(path: string, { method = "GET", body, raw = false, contentType = "application/json" }: Opts = {}): Promise<T> {
  const headers: Record<string, string> = { "X-Sk8s-Console": "1", Accept: "application/json" };
  if (body !== undefined) headers["Content-Type"] = contentType;
  const res = await fetch(path, {
    method, headers, credentials: "same-origin",
    body: body === undefined ? undefined : typeof body === "string" ? body : JSON.stringify(body),
  });
  if (res.status === 401 && !path.startsWith("/auth/")) {
    onUnauthorized();
    throw new ApiError(401, "Not logged in");
  }
  const text = await res.text();
  if (!res.ok) {
    let msg = text;
    try { msg = JSON.parse(text).message || text; } catch { /* plain text */ }
    throw new ApiError(res.status, msg || res.statusText);
  }
  if (raw) return text as T;
  return (text ? JSON.parse(text) : null) as T;
}

export const k8s = <T = any>(p: string, opts?: Opts) => api<T>("/api/kubernetes" + p, opts);
export const mergePatch = (body: unknown): Opts => ({ method: "PATCH", contentType: "application/merge-patch+json", body });

export type Config = { clusterName: string; version?: string; apiURL?: string; appsDomain?: string; registry?: string; sso?: boolean; tokenLogin?: boolean };
export type Me = { username: string; groups?: string[]; isClusterAdmin?: boolean };
export type Project = { name: string; displayName?: string; description?: string; status: string; requester?: string; created?: string; isProject?: boolean };
