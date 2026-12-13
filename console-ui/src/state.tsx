import { createContext, useCallback, useContext, useEffect, useMemo, useState, type ReactNode } from "react";
import { Alert, AlertActionCloseButton, AlertGroup } from "@patternfly/react-core";
import { api, type Config, type Me, type Project } from "./api";
import { store } from "./util";

export type Perspective = "admin" | "dev";
export type Theme = "system" | "light" | "dark";
type Toast = { id: number; title: string; variant: "success" | "danger" | "info" };

type Ctx = {
  config: Config; me: Me | null; setMe: (m: Me | null) => void;
  projects: Project[]; reloadProjects: () => Promise<Project[]>;
  ns: string; setNs: (ns: string) => void;
  perspective: Perspective; setPerspective: (p: Perspective) => void;
  theme: Theme; setTheme: (t: Theme) => void;
  toast: (title: string, variant?: Toast["variant"]) => void;
  modal: (node: ReactNode) => void; closeModal: () => void;
};

const AppCtx = createContext<Ctx>(null as unknown as Ctx);
export const useApp = () => useContext(AppCtx);

const applyTheme = (t: Theme) => {
  const dark = t === "dark" || (t === "system" && matchMedia("(prefers-color-scheme: dark)").matches);
  document.documentElement.classList.toggle("pf-v6-theme-dark", dark);
};

export function AppProvider({ config, children }: { config: Config; children: ReactNode }) {
  const [me, setMe] = useState<Me | null>(null);
  const [projects, setProjects] = useState<Project[]>([]);
  const [ns, setNsState] = useState(store.get("sk8s.ns"));
  const [perspective, setPerspectiveState] = useState<Perspective>(store.get("sk8s.perspective", "admin") === "dev" ? "dev" : "admin");
  const [theme, setThemeState] = useState<Theme>((store.get("sk8s.theme", "system") as Theme) || "system");
  const [toasts, setToasts] = useState<Toast[]>([]);
  const [modalNode, setModalNode] = useState<ReactNode>(null);

  const setNs = useCallback((v: string) => { setNsState(v); store.set("sk8s.ns", v); }, []);
  const setPerspective = useCallback((p: Perspective) => { setPerspectiveState(p); store.set("sk8s.perspective", p); }, []);
  const setTheme = useCallback((t: Theme) => { setThemeState(t); store.set("sk8s.theme", t); }, []);

  useEffect(() => {
    applyTheme(theme);
    const mq = matchMedia("(prefers-color-scheme: dark)");
    const on = () => applyTheme(theme);
    mq.addEventListener("change", on);
    return () => mq.removeEventListener("change", on);
  }, [theme]);

  const toast = useCallback((title: string, variant: Toast["variant"] = "success") => {
    const id = Date.now() + Math.random();
    setToasts((t) => [...t, { id, title, variant }]);
    setTimeout(() => setToasts((t) => t.filter((x) => x.id !== id)), variant === "danger" ? 8000 : 4000);
  }, []);

  // Keep the selected project valid: drop one that is gone; users who are not
  // cluster admins always work inside one of their projects.
  const reloadProjects = useCallback(async () => {
    let ps: Project[] = [];
    try { ps = await api<Project[]>("/api/projects"); } catch { /* none visible */ }
    setProjects(ps);
    setNsState((cur) => {
      let next = cur && ps.some((p) => p.name === cur) ? cur : "";
      if (!next && !me?.isClusterAdmin && ps.length) next = ps[0].name;
      store.set("sk8s.ns", next);
      return next;
    });
    return ps;
  }, [me]);

  useEffect(() => { if (me) reloadProjects(); }, [me, reloadProjects]);

  const value = useMemo<Ctx>(() => ({
    config, me, setMe, projects, reloadProjects, ns, setNs, perspective, setPerspective, theme, setTheme, toast,
    modal: setModalNode, closeModal: () => setModalNode(null),
  }), [config, me, projects, reloadProjects, ns, setNs, perspective, setPerspective, theme, setTheme, toast]);

  return (
    <AppCtx.Provider value={value}>
      {children}
      {modalNode}
      <AlertGroup isToast isLiveRegion>
        {toasts.map((t) => (
          <Alert key={t.id} variant={t.variant} title={t.title} timeout={false}
            actionClose={<AlertActionCloseButton onClose={() => setToasts((x) => x.filter((y) => y.id !== t.id))} />} />
        ))}
      </AlertGroup>
    </AppCtx.Provider>
  );
}
