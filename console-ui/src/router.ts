import { useEffect, useState } from "react";

// Hash routes (#/r/pods/default/web-1/yaml) survive the SSO round trip
// (/auth/login?then=/#/...) and need nothing from the server.
export type Route = { parts: string[]; query: URLSearchParams; path: string };

const parse = (): Route => {
  const [path, q = ""] = location.hash.replace(/^#/, "").split("?");
  return { path: path || "/overview", parts: path.split("/").filter(Boolean).map(decodeURIComponent), query: new URLSearchParams(q) };
};

export function useRoute(): Route {
  const [r, setR] = useState(parse);
  useEffect(() => {
    const on = () => setR(parse());
    window.addEventListener("hashchange", on);
    return () => window.removeEventListener("hashchange", on);
  }, []);
  return r;
}

export const go = (hash: string) => { location.hash = hash; };
export const enc = (s: string) => encodeURIComponent(s || "_");
