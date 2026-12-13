import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import "@patternfly/react-core/dist/styles/base.css";
// The pf-v6-u-* utility classes (spacing, text alignment) used in the pages.
import "@patternfly/react-styles/css/utilities/Spacing/spacing.css";
import "@patternfly/react-styles/css/utilities/Text/text.css";
import "@patternfly/react-log-viewer/dist/esm/LogViewer/css/log-viewer.css";
import "./app.css";
import { api, type Config } from "./api";
import { AppProvider } from "./state";
import { App } from "./App";

(async () => {
  const config = await api<Config>("/api/config").catch(() => ({ clusterName: "sovereign-k8s" }) as Config);
  document.title = `${config.clusterName} · sovereign-k8s`;
  if (!location.hash) location.hash = "#/overview";
  createRoot(document.getElementById("root")!).render(
    <StrictMode>
      <AppProvider config={config}><App /></AppProvider>
    </StrictMode>,
  );
})();
