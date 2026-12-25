import { useState } from "react";
import {
  Alert, Button, Card, CardBody, CardHeader, CardTitle, DescriptionList, DescriptionListDescription, DescriptionListGroup, DescriptionListTerm,
  Flex, FlexItem, Grid, GridItem, Label, LabelGroup, Progress, ProgressMeasureLocation, ProgressSize, Switch, Tab, TabTitleText, Tabs, Title,
} from "@patternfly/react-core";
import { CheckCircleIcon, ExclamationCircleIcon, InProgressIcon } from "@patternfly/react-icons";
import { k8s, mergePatch } from "../api";
import { useLoad } from "../hooks";
import { cond } from "../resources";
import { useApp } from "../state";
import { age, machineAgentView, nodeOSName, updateView, uploadBundle } from "../util";
import { AGENT_CM, AgentHint, RebuildTemplateModal, UpdateClusterModal } from "../components/Modals";
import { go } from "../router";
import { DataTable } from "../components/DataTable";
import { Loading, PageHeader, Section } from "../components/Layout";
import { EuBadge } from "../components/Shell";
import { StatusLabel } from "../components/Status";

const CFG = "/apis/config.sk8s.io/v1";
const Row = ({ t, children }: { t: string; children: React.ReactNode }) =>
  <DescriptionListGroup><DescriptionListTerm>{t}</DescriptionListTerm><DescriptionListDescription>{children || "-"}</DescriptionListDescription></DescriptionListGroup>;

// The OpenShift way of showing a cluster operator: one status, the worst one.
export function coStatus(co: any): string {
  if (cond(co, "Degraded") === "True") return "Degraded";
  if (cond(co, "Available") === "False") return "Unavailable";
  if (cond(co, "Progressing") === "True") return "Progressing";
  if (cond(co, "Available") === "True") return "Available";
  return "Unknown";
}
const coMessage = (co: any) => {
  for (const t of ["Degraded", "Available", "Progressing"]) {
    const c = (co.status?.conditions || []).find((x: any) => x.type === t);
    if (c?.message && ((t === "Degraded" && c.status === "True") || (t === "Available" && c.status === "False") || (t === "Progressing" && c.status === "True"))) return c.message;
  }
  return "";
};

// Upload a signed bundle to the in-cluster updater (cluster-admins).
function UploadBundle({ onDone }: { onDone: () => void }) {
  const { toast } = useApp();
  const [pct, setPct] = useState<number | null>(null);
  const pick = (f: File | undefined) => {
    if (!f) return;
    setPct(0);
    uploadBundle(f, setPct)
      .then((r) => { toast(`Bundle ${r.version} uploaded and verified`, "success"); onDone(); })
      .catch((e) => toast(e.message, "danger"))
      .finally(() => setPct(null));
  };
  if (pct !== null)
    return <Progress className="pf-v6-u-mt-sm" value={pct} title={pct < 100 ? "Uploading the bundle" : "Verifying the signature and checksums"}
      measureLocation={ProgressMeasureLocation.outside} size={ProgressSize.sm} />;
  return <Button variant="secondary" component="label" className="pf-v6-u-mt-sm">
    Upload bundle
    <input type="file" accept=".tar" hidden onChange={(e) => pick(e.target.files?.[0])} />
  </Button>;
}

// Update card: what the updater offers, the running update, or why
// nothing can be offered.
function UpdatePanel({ cv, reload }: { cv: any; reload: () => void }) {
  const { me, modal } = useApp();
  const u = updateView(cv);
  const current = cv?.status?.desired?.version || "unknown";
  const ask = () => modal(<UpdateClusterModal current={current} update={u.available} onDone={reload} />);
  const admin = !!me?.isClusterAdmin;
  const where = u.inCluster ? "the cluster's updater" : "the installer host";
  if (u.state === "Running")
    return <Alert isInline variant="info" customIcon={<InProgressIcon />} className="pf-v6-u-mt-md" title={`Updating to ${u.target}`}>
      <span className="sk8s-mono sk8s-small">{u.message}</span></Alert>;
  const failed = u.state === "Failed" && u.target !== current;
  const upload = u.inCluster && u.agent === "ok" && admin ? <UploadBundle onDone={reload} /> : null;
  return <>
    {failed && <Alert isInline variant="danger" className="pf-v6-u-mt-md" title={`Update to ${u.target} failed`}
      actionLinks={u.available?.version === u.target && admin ? <Button variant="link" isInline onClick={ask}>Try again</Button> : undefined}>{u.message}</Alert>}
    {u.agent === "none" ? (
      <Alert isInline isPlain variant="info" className="pf-v6-u-mt-md" title="Updates come as signed bundles">
        Run <span className="sk8s-mono">./sk8s.sh deploy</span> once with this release on the installer host: it installs the in-cluster
        updater, and after that bundles are uploaded and installed from this page.
      </Alert>
    ) : u.agent === "stale" ? (
      <Alert isInline variant="warning" className="pf-v6-u-mt-md" title="The updater is not reporting">
        Nothing from {where} for {age(cv?.status?.update?.heartbeat)}.{" "}
        {u.inCluster ? <>Check the <span className="sk8s-mono">sk8s-updater</span> pod in <span className="sk8s-mono">sk8s-system</span>.</>
          : <>Check <span className="sk8s-mono">systemctl status sk8s-update-agent</span> there.</>}
      </Alert>
    ) : u.available && !failed ? (
      <Alert isInline variant="custom" className="pf-v6-u-mt-md" title={`Update available: ${u.available.version}`}
        actionLinks={admin ? <Button variant="primary" onClick={ask}>Update</Button> : <span className="sk8s-muted sk8s-small">A cluster-admin can update.</span>}>
        {u.available.kubernetes && <>Kubernetes {u.available.kubernetes}, </>}built in {u.available.builtIn || "?"}
        {u.available.builtAt && <> on {new Date(u.available.builtAt).toLocaleString()}</>}; signature and checksums verified by {where}.
      </Alert>
    ) : !failed && (
      <div className="sk8s-small sk8s-muted pf-v6-u-mt-md">
        No newer bundle. {u.inCluster ? "Upload a signed bundle, or push one from the EU builder (bundle/push.sh)." : <>Import one with <span className="sk8s-mono">./sk8s.sh bundle-import</span> to update.</>}
      </div>
    )}
    {upload}
    {u.inCluster && <AutoUpdate cv={cv} admin={admin} reload={reload} />}
  </>;
}

// Install a bundle as soon as the cluster's updater has verified it (ClusterVersion
// spec.autoUpdate.enabled). A failed update is not retried by itself.
function AutoUpdate({ cv, admin, reload }: { cv: any; admin: boolean; reload: () => void }) {
  const { toast } = useApp();
  const on = cv?.spec?.autoUpdate?.enabled === true;
  return (
    <div className="pf-v6-u-mt-md">
      <Switch id="sk8s-auto-update" label="Update automatically" isChecked={on} isDisabled={!admin}
        onChange={async (_e, v) => {
          try {
            await k8s(`${CFG}/clusterversions/version`, mergePatch({ spec: { autoUpdate: { enabled: v } } }));
            toast(v ? "Automatic updates are on" : "Automatic updates are off", "info");
            reload();
          } catch (e: any) { toast(e.message, "danger"); }
        }} />
      <div className="sk8s-small sk8s-muted pf-v6-u-mt-sm">
        A new bundle that the cluster has verified is installed right away, one node at a time, without anyone clicking Update.
        A bundle older than the running release is never installed this way. If an update fails it is reported here and not retried by itself.
      </div>
    </div>
  );
}

// Node template: built on the installer host (it has the Proxmox host and
// the bundle's OS image); this card asks for it and shows how it went.
function TemplateCard({ cv }: { cv: any }) {
  const { me, modal } = useApp();
  const { data: cm, reload } = useLoad(() => k8s(AGENT_CM).catch(() => null), [], 10000);
  if (cm === undefined) return null;
  const a = machineAgentView(cm), t = a.template;
  const running = cv?.status?.desired?.version || "";
  const asked = cv?.spec?.desiredTemplate?.requestedTime || "";
  const waiting = !!asked && asked !== cm?.data?.templateRequest;
  const behind = a.agent === "ok" && !!a.bundle && !!running && a.bundle !== running;
  return (
    <Card><CardHeader actions={{ actions: me?.isClusterAdmin
      ? <Button variant="secondary" isDisabled={a.agent !== "ok" || behind || t.state === "Running" || waiting} onClick={() => modal(<RebuildTemplateModal agent={a} onDone={reload} />)}>Build new template</Button> : undefined }}>
      <CardTitle>Node template</CardTitle></CardHeader><CardBody>
      <DescriptionList isHorizontal isCompact>
        <Row t="Agent on the installer host">{a.agent === "ok" ? <StatusLabel status="Ready" /> : a.agent === "stale" ? <>Not reporting for {age(a.heartbeat)}</> : "Not running"}</Row>
        <Row t="Bundle there">{a.bundle}</Row>
        <Row t="Node operating system">{a.nodeOS && <>{nodeOSName(a, a.nodeOS)}{a.available.length > 1 && <span className="sk8s-muted"> ({a.available.length} in the bundle)</span>}</>}</Row>
        <Row t="Template">{t.state === "Running" || waiting ? <><StatusLabel status="Progressing" /> <span className="sk8s-mono sk8s-small">{waiting ? "Waiting for the agent" : t.message}</span></>
          : t.state === "Completed" ? <>Built from bundle <b>{t.bundle}</b>{t.os && <> with {nodeOSName(a, t.os)}</>}{t.completed && <> on {new Date(t.completed).toLocaleString()}</>}</>
          : t.state === "Failed" ? <StatusLabel status="Failed" /> : "Built when the cluster was installed"}</Row>
      </DescriptionList>
      {t.state === "Failed" && !waiting && <Alert isInline variant="danger" className="pf-v6-u-mt-md" title="The template was not built">{t.message}</Alert>}
      {behind && <Alert isInline variant="warning" className="pf-v6-u-mt-md" title="The installer host has another bundle than the cluster runs">
        It has {a.bundle}, the cluster runs {running}. Import the cluster's bundle there first: <span className="sk8s-mono">./sk8s.sh bundle-import</span>.</Alert>}
      {a.agent !== "ok" && <AgentHint what="A new node template and replacing control-plane nodes need it." />}
      <div className="sk8s-small sk8s-muted pf-v6-u-mt-md">New machines come from the template. Existing nodes move to it when they are replaced: <a href="#/r/nodes">Compute, Nodes, Replace nodes</a>.</div>
    </CardBody></Card>
  );
}

function Details({ cv, cos, reload }: { cv: any; cos: any[]; reload: () => void }) {
  const { config, me } = useApp();
  const { data: vap } = useLoad(() => k8s("/apis/admissionregistration.k8s.io/v1/validatingadmissionpolicies").catch(() => null), []);
  const { data: version } = useLoad(() => k8s("/version").catch(() => ({})), []);
  const policies = (vap?.items || []).filter((p: any) => p.metadata.name.startsWith("sk8s-"));
  const st = cv?.status || {};
  const ok = cos.filter((c) => coStatus(c) === "Available").length;
  const progressing = cond(cv, "Progressing") === "True", failing = cond(cv, "Failing") === "True";
  const upd = updateView(cv);
  return (
    <Grid hasGutter>
      <GridItem>
        <Card><CardBody>
          <Flex spaceItems={{ default: "spaceItems2xl" }} flexWrap={{ default: "wrap" }}>
            <FlexItem>
              <div className="sk8s-muted sk8s-small">Current version</div>
              <Title headingLevel="h2" size="2xl">{st.desired?.version || "unknown"}</Title>
            </FlexItem>
            <FlexItem>
              <div className="sk8s-muted sk8s-small">Update status</div>
              <div className="sk8s-cv-status">
                {failing ? <><ExclamationCircleIcon className="sk8s-bad" /> Failing</> : upd.state === "Running" ? <><InProgressIcon /> Updating</> : progressing ? <><InProgressIcon /> Rolling out</>
                  : upd.available ? <><ExclamationCircleIcon className="sk8s-warn" /> Update available</> : <><CheckCircleIcon className="sk8s-ok" /> Up to date</>}
              </div>
              <div className="sk8s-small sk8s-muted">{(st.conditions || []).find((c: any) => c.type === (failing ? "Failing" : "Progressing"))?.message}</div>
            </FlexItem>
            <FlexItem>
              <div className="sk8s-muted sk8s-small">Cluster operators</div>
              <a href="#/settings/clusteroperators" className="sk8s-cv-status">{ok} of {cos.length} available</a>
            </FlexItem>
            <FlexItem>
              <div className="sk8s-muted sk8s-small">Channel</div>
              <div className="sk8s-cv-status">{cv?.spec?.channel || "stable"}</div>
            </FlexItem>
          </Flex>
          <UpdatePanel cv={cv} reload={reload} />
        </CardBody></Card>
      </GridItem>
      <GridItem lg={6}>
        <Card isFullHeight><CardHeader><CardTitle>Cluster</CardTitle></CardHeader><CardBody>
          <DescriptionList isHorizontal isCompact>
            <Row t="Name">{config.clusterName}</Row>
            <Row t="Kubernetes">{version?.gitVersion} {version?.platform && `(${version.platform})`}</Row>
            <Row t="Console">{config.version}</Row>
            <Row t="API for kubectl"><span className="sk8s-mono sk8s-break">{config.apiURL}</span></Row>
            <Row t="Apps domain"><span className="sk8s-mono">{config.appsDomain && `*.${config.appsDomain}`}</span></Row>
            <Row t="Registry"><span className="sk8s-mono">{config.registry}</span></Row>
            <Row t="Login">{[config.sso && "Single sign-on (Dex)", config.tokenLogin && "API token"].filter(Boolean).join(", ")}</Row>
          </DescriptionList>
        </CardBody></Card>
      </GridItem>
      <GridItem lg={6}>
        <Card isFullHeight><CardHeader><CardTitle>Supply chain</CardTitle></CardHeader><CardBody>
          <DescriptionList isHorizontal isCompact>
            <Row t="Images"><EuBadge /></Row>
            <Row t="Built in">{st.history?.[0]?.builtIn}</Row>
            <Row t="Built at">{st.history?.[0]?.builtAt}</Row>
            <Row t="Admission policies">{vap === null ? <span className="sk8s-muted">Not visible to you</span> :
              policies.length ? <LabelGroup numLabels={10}>{policies.map((p: any) => <Label key={p.metadata.name} isCompact color="green">{p.metadata.name}</Label>)}</LabelGroup> : "None"}</Row>
            <Row t="You">{me?.username}{me?.isClusterAdmin && <Label isCompact color="purple" className="pf-v6-u-ml-sm">cluster-admin</Label>}</Row>
          </DescriptionList>
        </CardBody></Card>
      </GridItem>
      <GridItem><TemplateCard cv={cv} /></GridItem>
      <GridItem>
        <Card><CardHeader><CardTitle>Update history</CardTitle></CardHeader><CardBody>
          {(st.history || []).length === 0 ? <span className="sk8s-muted">No history yet.</span> :
            <DataTable label="Update history" rows={st.history} rowKey={(h: any) => h.version + h.startedTime} cols={[
              { title: "Version", cell: (h: any) => <b>{h.version}</b> },
              { title: "State", cell: (h: any) => <StatusLabel status={h.state} /> },
              { title: "Kubernetes", cell: (h: any) => h.kubernetes || "-" },
              { title: "Started", cell: (h: any) => h.startedTime ? new Date(h.startedTime).toLocaleString() : "-" },
              { title: "Completed", cell: (h: any) => h.completionTime ? new Date(h.completionTime).toLocaleString() : "-" },
            ]} />}
        </CardBody></Card>
      </GridItem>
    </Grid>
  );
}

function Operators({ cos }: { cos: any[] }) {
  return (
    <DataTable label="Cluster operators" rows={cos} rowKey={(c: any) => c.metadata.name} cols={[
      { title: "Name", width: 20, sort: (c: any) => c.metadata.name, cell: (c: any) => <a href={`#/r/clusteroperators/_/${c.metadata.name}`}>{c.metadata.name}</a> },
      { title: "Status", sort: coStatus, cell: (c: any) => <StatusLabel status={coStatus(c)} /> },
      { title: "Version", cell: (c: any) => c.status?.versions?.[0]?.version || "-" },
      { title: "Since", sort: (c: any) => (c.status?.conditions || [])[0]?.lastTransitionTime || "", cell: (c: any) => age((c.status?.conditions || []).find((x: any) => x.type === "Available")?.lastTransitionTime) },
      { title: "Message", cell: (c: any) => <span className="sk8s-small">{coMessage(c)}</span> },
    ]} />
  );
}

function Configuration({ cv, cos, reload }: { cv: any; cos: any[]; reload: () => void }) {
  const { toast } = useApp();
  const [busy, setBusy] = useState("");
  const overrides: any[] = cv?.spec?.overrides || [];
  const unmanaged = new Set(overrides.filter((o) => o.unmanaged).map((o) => o.name));
  const managedByOp = cos.filter((c) => !["InstallerManaged"].includes((c.status?.conditions || []).find((x: any) => x.type === "Upgradeable")?.reason) || unmanaged.has(c.metadata.name));
  const set = async (name: string, isManaged: boolean) => {
    setBusy(name);
    const next = [...overrides.filter((o) => o.name !== name), ...(isManaged ? [] : [{ name, unmanaged: true }])];
    try {
      await k8s(`${CFG}/clusterversions/version`, mergePatch({ spec: { overrides: next } }));
      toast(isManaged ? `${name} is managed again: the operator repairs drift` : `${name} is unmanaged: your changes stay`, isManaged ? "success" : "info");
      reload();
    } catch (e: any) { toast(e.message, "danger"); }
    setBusy("");
  };
  return (
    <>
      <Alert isInline variant="warning" className="pf-v6-u-mb-md" title="Unmanaged components are not repaired">
        sk8s-operator puts every managed component back the way the installer left it when someone changes or deletes it. Mark a component
        unmanaged to change it by hand (for example while debugging); the next <span className="sk8s-mono">./sk8s.sh deploy</span> still updates it.
      </Alert>
      <DataTable label="Component management" rows={managedByOp} rowKey={(c: any) => c.metadata.name} cols={[
        { title: "Component", sort: (c: any) => c.metadata.name, cell: (c: any) => c.metadata.name },
        { title: "Status", cell: (c: any) => <StatusLabel status={coStatus(c)} /> },
        { title: "Managed by the operator", cell: (c: any) => (
          <Switch id={`m-${c.metadata.name}`} aria-label={`Manage ${c.metadata.name}`} isChecked={!unmanaged.has(c.metadata.name)} isDisabled={busy === c.metadata.name}
            label={unmanaged.has(c.metadata.name) ? "Unmanaged" : "Managed"} onChange={(_e, v) => set(c.metadata.name, v)} />) },
      ]} />
    </>
  );
}

export function Settings({ tab }: { tab?: string }) {
  const active = tab || "details";
  const { data, reload } = useLoad(async () => {
    const [cv, cos] = await Promise.all([k8s(`${CFG}/clusterversions/version`).catch(() => null), k8s(`${CFG}/clusteroperators`).catch(() => ({ items: [] }))]);
    return { cv, cos: (cos.items as any[]).sort((a, b) => a.metadata.name.localeCompare(b.metadata.name)) };
  }, [], 10000);
  return (
    <>
      <PageHeader title="Cluster Settings" />
      <Tabs activeKey={active} onSelect={(_e, k) => go(`#/settings/${k}`)} usePageInsets className="sk8s-tabs" mountOnEnter unmountOnExit>
        {[["details", "Details"], ["clusteroperators", "ClusterOperators"], ["configuration", "Configuration"]].map(([k, t]) =>
          <Tab key={k} eventKey={k} aria-controls={undefined} title={<TabTitleText>{t}</TabTitleText>} />)}
      </Tabs>
      <Section fill>
        {!data ? <Loading /> : !data.cv && active !== "details" ? <Alert isInline variant="info" title="sk8s-operator is not running yet">Deploy the addons with ./sk8s.sh deploy addons.</Alert> : <>
          {active === "details" && <Details cv={data.cv} cos={data.cos} reload={reload} />}
          {active === "clusteroperators" && <Operators cos={data.cos} />}
          {active === "configuration" && <Configuration cv={data.cv} cos={data.cos} reload={reload} />}
        </>}
      </Section>
    </>
  );
}
