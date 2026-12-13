import { useEffect, useRef, useState } from "react";
import { api, setUnauthorizedHandler, type Me } from "./api";
import { useRoute } from "./router";
import { useApp } from "./state";
import { Shell } from "./components/Shell";
import { Empty, Loading, Section } from "./components/Layout";
import { Login } from "./pages/Login";
import { Overview } from "./pages/Overview";
import { Projects, ProjectDetail } from "./pages/Projects";
import { ResourceList } from "./pages/ResourceList";
import { ResourceDetail } from "./pages/ResourceDetail";
import { Import } from "./pages/Import";
import { Add } from "./pages/Add";
import { Topology } from "./pages/Topology";
import { Access } from "./pages/Access";
import { Settings } from "./pages/Settings";
import { OperatorHub } from "./pages/OperatorHub";
import { OperatorInstall } from "./pages/OperatorInstall";
import { InstalledOperators, OperatorDetail } from "./pages/InstalledOperators";

export function App() {
  const route = useRoute();
  const { me, setMe } = useApp();
  const [checked, setChecked] = useState(false);
  const returnTo = useRef("");

  // Any 401 sends the user to the login page and back here afterwards.
  useEffect(() => setUnauthorizedHandler(() => {
    if (location.hash !== "#/login") { returnTo.current = location.hash; location.hash = "#/login"; }
    setMe(null);
  }), [setMe]);

  useEffect(() => {
    if (me || route.parts[0] === "login") { setChecked(true); return; }
    api<Me>("/api/me").then(setMe, () => {}).finally(() => setChecked(true));
  }, [me, route.parts, setMe]);

  if (route.parts[0] === "login") return <Login returnTo={returnTo.current} onLoggedIn={() => { setChecked(false); setMe(null); }} />;
  if (!me) return checked ? null : <Loading />;

  const [p0, p1, p2, p3, p4] = route.parts;
  let page;
  switch (p0) {
    case undefined: case "overview": page = <Overview />; break;
    case "projects": page = <Projects />; break;
    case "project": page = <ProjectDetail name={p1} />; break;
    case "r": page = p2 ? <ResourceDetail key={`${p1}/${p2}/${p3}`} rkey={p1} ns={p2} name={p3} tab={p4} />
      : <ResourceList key={p1} rkey={p1} initialQuery={route.query.get("q") || ""} />; break;
    case "import": page = <Import key={(route.query.get("template") || "") + (route.query.get("example") || "")} template={route.query.get("template")} example={route.query.get("example")} />; break;
    case "operatorhub": page = p1 === "install" ? <OperatorInstall key={p2} name={p2} /> : <OperatorHub />; break;
    case "operators": page = p1 ? <OperatorDetail key={`${p1}/${p2}`} ns={p1} name={p2} tab={p3} /> : <InstalledOperators />; break;
    case "add": page = <Add />; break;
    case "topology": page = <Topology />; break;
    case "access": page = <Access projectOnly={false} />; break;
    case "project-access": page = <Access projectOnly />; break;
    case "settings": page = <Settings tab={p1} />; break;
    default: page = <Section><Empty kind="error" title="Page not found" body={<a href="#/overview">Go to the overview</a>} /></Section>;
  }
  return <Shell path={"/" + route.parts.join("/")}>{page}</Shell>;
}
