import { useEffect, useState, type ReactNode } from "react";
import {
  Alert, Button, Card, CardBody, CardHeader, CardTitle, Checkbox, DescriptionList, DescriptionListDescription, DescriptionListGroup,
  DescriptionListTerm, Dropdown, DropdownItem, DropdownList, Divider, FormSelect, FormSelectOption, Grid, GridItem, Label, LabelGroup,
  MenuToggle, Tab, TabTitleText, Tabs, TextArea, Toolbar, ToolbarContent, ToolbarItem,
} from "@patternfly/react-core";
import { MinusIcon, PlusIcon } from "@patternfly/react-icons";
import { LogViewer, LogViewerSearch } from "@patternfly/react-log-viewer";
import * as yaml from "js-yaml";
import { k8s, mergePatch } from "../api";
import { useLoad } from "../hooks";
import { resource, objPath, type Res } from "../resources";
import { useApp } from "../state";
import { age, clean, nodeRoles, nodeStatus, podStatus, restarts } from "../util";
import { go, enc } from "../router";
import { DataTable } from "../components/DataTable";
import { Empty, Loading, LoadError, PageHeader, Section } from "../components/Layout";
import { AutoscalingModal, ReplaceNodesModal } from "../components/Modals";
import { StatusLabel } from "../components/Status";
import { ResourceIcon } from "../components/ResourceIcon";
import { deleteObject } from "./ResourceList";

const Item = ({ term, children }: { term: string; children: ReactNode }) => (
  <DescriptionListGroup><DescriptionListTerm>{term}</DescriptionListTerm><DescriptionListDescription>{children ?? "-"}</DescriptionListDescription></DescriptionListGroup>
);
const kv = (m?: Record<string, string>) => m && Object.keys(m).length
  ? <LabelGroup numLabels={8}>{Object.entries(m).map(([k, v]) => <Label key={k} isCompact variant="outline">{v ? `${k}=${v}` : k}</Label>)}</LabelGroup> : "-";

function Scaler({ value, onChange, label }: { value: number; onChange: (n: number) => Promise<void>; label: string }) {
  const [busy, setBusy] = useState(false);
  const set = async (n: number) => { setBusy(true); try { await onChange(n); } finally { setBusy(false); } };
  return (
    <div className="sk8s-scaler">
      <Button variant="plain" aria-label={`Decrease ${label}`} onClick={() => set(Math.max(0, value - 1))} isDisabled={busy || value <= 0} icon={<MinusIcon />} />
      <div className="sk8s-scaler-ring"><span>{value}</span><small>{label}</small></div>
      <Button variant="plain" aria-label={`Increase ${label}`} onClick={() => set(value + 1)} isDisabled={busy} icon={<PlusIcon />} />
    </div>
  );
}

function Details({ rkey, o, reload }: { rkey: string; o: any; reload: () => void }) {
  const r = resource(rkey)!;
  const m = o.metadata;
  const { modal, toast } = useApp();
  const scale = (path: string, msg?: (n: number) => string) => async (n: number) => {
    await k8s(path + "/scale", mergePatch({ spec: { replicas: n } }));
    if (msg) toast(msg(n), "info");
    reload();
  };
  let top: ReactNode = null;
  let extra: ReactNode = null;
  let below: ReactNode = null;

  if (r.scale) {
    top = <Scaler value={o.spec.replicas} label={o.spec.replicas === 1 ? "pod" : "pods"} onChange={scale(objPath(r, m.namespace, m.name))} />;
    extra = <>
      <Item term="Ready">{o.status?.readyReplicas || 0} of {o.spec.replicas}</Item>
      <Item term="Images"><span className="sk8s-mono">{(o.spec.template.spec.containers || []).map((c: any) => <div key={c.name}>{c.image}</div>)}</span></Item>
      <Item term="Selector">{kv(o.spec.selector?.matchLabels)}</Item>
    </>;
  }
  if (rkey === "pods") {
    extra = <>
      <Item term="Status"><StatusLabel status={podStatus(o)} /></Item>
      <Item term="Node">{o.spec.nodeName ? <a href={`#/r/nodes/_/${o.spec.nodeName}`}>{o.spec.nodeName}</a> : "-"}</Item>
      <Item term="Pod IP"><span className="sk8s-mono">{o.status?.podIP || "-"}</span></Item>
      <Item term="Restarts">{restarts(o)}</Item>
    </>;
    below = (
      <Card className="pf-v6-u-mt-md"><CardHeader><CardTitle>Containers</CardTitle></CardHeader><CardBody>
        <DataTable label="Containers" rows={o.spec.containers} rowKey={(c: any) => c.name} cols={[
          { title: "Name", cell: (c: any) => c.name },
          { title: "Image", cell: (c: any) => <span className="sk8s-mono">{c.image}</span> },
          { title: "State", cell: (c: any) => {
            const st = (o.status?.containerStatuses || []).find((x: any) => x.name === c.name)?.state;
            return <StatusLabel status={!st ? "Pending" : st.running ? "Running" : st.waiting?.reason || st.terminated?.reason || "Unknown"} />;
          } },
          { title: "Restarts", cell: (c: any) => (o.status?.containerStatuses || []).find((x: any) => x.name === c.name)?.restartCount ?? 0 },
          { title: "Ports", cell: (c: any) => (c.ports || []).map((p: any) => `${p.containerPort}/${p.protocol || "TCP"}`).join(", ") || "-" },
        ]} />
      </CardBody></Card>);
  }
  if (rkey === "nodes") {
    const ni = o.status?.nodeInfo || {};
    extra = <>
      <Item term="Status"><StatusLabel status={nodeStatus(o)} /></Item>
      <Item term="Roles">{nodeRoles(o)}</Item>
      <Item term="Operating system">{ni.osImage}</Item>
      <Item term="Kernel">{ni.kernelVersion}</Item>
      <Item term="Runtime">{ni.containerRuntimeVersion}</Item>
      <Item term="Capacity">{o.status?.capacity?.cpu} CPU · {o.status?.capacity?.memory}</Item>
      <Item term="Allocatable">{o.status?.allocatable?.cpu} CPU · {o.status?.allocatable?.memory}</Item>
      <Item term="Taints">{(o.spec.taints || []).map((t: any) => <div key={t.key + t.effect} className="sk8s-mono">{`${t.key}=${t.value || ""}:${t.effect}`}</div>)}</Item>
    </>;
    below = (
      <Card className="pf-v6-u-mt-md"><CardHeader><CardTitle>Conditions</CardTitle></CardHeader><CardBody>
        <DataTable label="Conditions" rows={o.status?.conditions || []} rowKey={(c: any) => c.type} cols={[
          { title: "Type", cell: (c: any) => c.type }, { title: "Status", cell: (c: any) => c.status },
          { title: "Reason", cell: (c: any) => c.reason }, { title: "Updated", cell: (c: any) => age(c.lastTransitionTime) },
          { title: "Message", cell: (c: any) => c.message }]} />
      </CardBody></Card>);
  }
  if (rkey === "nodepools") {
    const as = o.spec.autoscaling || {};
    const t = o.spec.template;
    top = <Scaler value={o.spec.replicas} label={o.spec.replicas === 1 ? "machine" : "machines"}
      onChange={scale(`/apis/sk8s.io/v1alpha1/nodepools/${m.name}`, (n) => `NodePool ${m.name}: ${n} machine(s) requested`)} />;
    extra = <>
      <Item term="Ready">{o.status?.readyReplicas || 0} of {o.spec.replicas}</Item>
      <Item term="Autoscaling">{as.enabled ? `On, ${as.minReplicas}–${as.maxReplicas} machines` : "Off"}{" "}
        <Button variant="link" isInline onClick={() => modal(<AutoscalingModal pool={o} onDone={reload} />)}>Edit</Button></Item>
      <Item term="Machine size">{t.cores} CPU, {t.memoryMiB} MiB, disk {t.diskSize || "from template"}</Item>
      <Item term="Proxmox">template {t.templateVMID} on {t.templateNode}{t.placement?.length ? `, placed on ${t.placement.join(", ")}` : ""}</Item>
      <Item term="Addresses"><span className="sk8s-mono">{t.network.rangeStart} – {t.network.rangeEnd}</span></Item>
      <Item term="Last event">{o.status?.message || "-"}</Item>
    </>;
    below = (
      <Card className="pf-v6-u-mt-md"><CardHeader><CardTitle>Machines</CardTitle></CardHeader><CardBody>
        {(o.status?.machines || []).length === 0 ? <span className="sk8s-muted">No machines. The autoscaler adds them when pods can't be scheduled.</span> :
          <DataTable label="Machines" rows={o.status.machines} rowKey={(mc: any) => mc.name} cols={[
            { title: "Name", sort: (mc: any) => mc.name, cell: (mc: any) => <a href={`#/r/nodes/_/${mc.name}`}>{mc.name}</a> },
            { title: "Phase", sort: (mc: any) => mc.phase, cell: (mc: any) => <StatusLabel status={mc.phase} /> },
            { title: "VMID", sort: (mc: any) => mc.vmid, cell: (mc: any) => mc.vmid },
            { title: "Proxmox node", cell: (mc: any) => mc.pveNode },
            { title: "IP", cell: (mc: any) => <span className="sk8s-mono">{mc.ip}</span> },
            { title: "Message", cell: (mc: any) => mc.message || "" }]} />}
      </CardBody></Card>);
  }

  if (!below && Array.isArray(o.status?.conditions) && o.status.conditions.length) {
    below = (
      <Card className="pf-v6-u-mt-md"><CardHeader><CardTitle>Conditions</CardTitle></CardHeader><CardBody>
        <DataTable label="Conditions" rows={o.status.conditions} rowKey={(c: any) => c.type} cols={[
          { title: "Type", cell: (c: any) => c.type }, { title: "Status", cell: (c: any) => c.status },
          { title: "Reason", cell: (c: any) => c.reason || "-" }, { title: "Updated", cell: (c: any) => age(c.lastTransitionTime) },
          { title: "Message", cell: (c: any) => c.message || "" }]} />
      </CardBody></Card>);
  }
  return (
    <>
      <Grid hasGutter>
        <GridItem lg={top ? 8 : 12}>
          <Card isFullHeight><CardHeader><CardTitle>{r.kind} details</CardTitle></CardHeader><CardBody>
            <DescriptionList columnModifier={{ default: "1Col", md: "2Col" }} isCompact>
              <Item term="Name">{m.name}</Item>
              {m.namespace && <Item term="Project"><a href={`#/project/${m.namespace}`}>{m.namespace}</a></Item>}
              {extra}
              <Item term="Labels">{kv(m.labels)}</Item>
              <Item term="Created">{new Date(m.creationTimestamp).toLocaleString()} ({age(m.creationTimestamp)} ago)</Item>
              <Item term="Owner">{(m.ownerReferences || []).map((x: any) => `${x.kind}/${x.name}`).join(", ") || "-"}</Item>
            </DescriptionList>
          </CardBody></Card>
        </GridItem>
        {top && <GridItem lg={4}><Card isFullHeight><CardHeader><CardTitle>Scale</CardTitle></CardHeader><CardBody className="sk8s-center">{top}</CardBody></Card></GridItem>}
      </Grid>
      {below}
    </>
  );
}

export function YamlTab({ r, o, reload }: { r: Res; o: any; reload: () => void }) {
  const { toast } = useApp();
  const [text, setText] = useState(() => yaml.dump(clean(o), { noRefs: true, lineWidth: 140 }));
  const [err, setErr] = useState("");
  const [busy, setBusy] = useState(false);
  const save = async () => {
    setBusy(true); setErr("");
    try {
      await k8s(objPath(r, o.metadata.namespace || "", o.metadata.name), { method: "PUT", body: yaml.load(text) });
      toast(`${r.kind} ${o.metadata.name} saved`);
      reload();
    } catch (e: any) { setErr(e.message); }
    setBusy(false);
  };
  return (
    <>
      {err && <Alert isInline variant="danger" title="Could not save" className="pf-v6-u-mb-md">{err}</Alert>}
      <TextArea aria-label="YAML" className="sk8s-yaml" value={text} onChange={(_e, v) => setText(v)} spellCheck={false} resizeOrientation="vertical" />
      <div className="sk8s-actions">
        <Button onClick={save} isLoading={busy} isDisabled={busy}>Save</Button>
        <Button variant="secondary" onClick={() => setText(yaml.dump(clean(o), { noRefs: true, lineWidth: 140 }))}>Reload</Button>
      </div>
    </>
  );
}

function LogsTab({ pod }: { pod: any }) {
  const cs: string[] = [...(pod.spec.initContainers || []), ...pod.spec.containers].map((c: any) => c.name);
  const [c, setC] = useState(pod.spec.containers[0].name);
  const [prev, setPrev] = useState(false);
  const { data, error, reload } = useLoad(() => k8s<string>(`/api/v1/namespaces/${pod.metadata.namespace}/pods/${pod.metadata.name}/log?tailLines=1000&container=${encodeURIComponent(c)}${prev ? "&previous=true" : ""}`, { raw: true }), [c, prev], 5000);
  const lines = error ? error.message : data === undefined ? "Loading…" : data || "(no output)";
  return (
    <LogViewer data={lines} height={560} hasLineNumbers scrollToRow={lines.split("\n").length} theme="dark"
      toolbar={
        <Toolbar><ToolbarContent>
          <ToolbarItem><FormSelect aria-label="Container" value={c} onChange={(_e, v) => setC(v)}>{cs.map((n) => <FormSelectOption key={n} value={n} label={n} />)}</FormSelect></ToolbarItem>
          <ToolbarItem alignSelf="center"><Checkbox id="prev" label="Previous run" isChecked={prev} onChange={(_e, v) => setPrev(v)} /></ToolbarItem>
          <ToolbarItem><LogViewerSearch placeholder="Search logs" minSearchChars={2} /></ToolbarItem>
          <ToolbarItem><Button variant="secondary" onClick={reload}>Reload</Button></ToolbarItem>
        </ToolbarContent></Toolbar>
      } />
  );
}

export function EventsTab({ o }: { o: any }) {
  const ns = o.metadata.namespace;
  const { data } = useLoad(() => k8s((ns ? `/api/v1/namespaces/${ns}/events` : "/api/v1/events") + `?fieldSelector=${encodeURIComponent(`involvedObject.name=${o.metadata.name}`)}`).catch(() => ({ items: [] })), [o.metadata.uid], 10000);
  if (!data) return <Loading />;
  if (!data.items.length) return <Empty title="No events" body="Nothing has happened to this object recently." />;
  return <DataTable label="Events" rows={data.items} rowKey={(e: any) => e.metadata.uid} cols={[
    { title: "Type", sort: (e: any) => e.type, cell: (e: any) => <StatusLabel status={e.type} /> },
    { title: "Reason", sort: (e: any) => e.reason, cell: (e: any) => e.reason },
    { title: "Message", cell: (e: any) => e.message },
    { title: "Count", cell: (e: any) => e.count ?? 1 },
    { title: "Last seen", sort: (e: any) => -new Date(e.lastTimestamp || e.eventTime || 0).getTime(), cell: (e: any) => age(e.lastTimestamp || e.eventTime) }]} />;
}

export function ResourceDetail({ rkey, ns: nsPart, name, tab }: { rkey: string; ns: string; name: string; tab?: string }) {
  const r = resource(rkey)!;
  const ns = nsPart === "_" ? "" : nsPart;
  const { modal, toast } = useApp();
  const [open, setOpen] = useState(false);
  const { data: o, error, reload } = useLoad(() => k8s(objPath(r, ns, name)), [rkey, ns, name], rkey === "nodepools" || rkey === "pods" ? 10000 : 0);
  const active = tab || "details";
  useEffect(() => setOpen(false), [active]);
  if (!r) return <Section><Empty kind="error" title="Unknown resource" body={rkey} /></Section>;
  const crumbs = [{ label: r.title, href: `#/r/${rkey}` }, { label: name }];
  if (error) return <><PageHeader title={name} breadcrumbs={crumbs} /><Section><LoadError error={error} what={`${r.kind} ${name}`} /></Section></>;
  if (!o) return <Loading />;

  const base = `#/r/${rkey}/${enc(ns)}/${encodeURIComponent(name)}`;
  const tabs = ["details", "yaml", ...(rkey === "pods" ? ["logs"] : []), "events"];
  const status = rkey === "pods" ? podStatus(o) : rkey === "nodes" ? nodeStatus(o) : o.status?.phase;
  const actions: ReactNode[] = [
    ...(rkey === "nodepools" ? [<DropdownItem key="as" onClick={() => modal(<AutoscalingModal pool={o} onDone={reload} />)}>Edit autoscaling</DropdownItem>] : []),
    ...(rkey === "nodes" ? [<DropdownItem key="cordon" onClick={async () => {
      try { await k8s(`/api/v1/nodes/${name}`, mergePatch({ spec: { unschedulable: !o.spec.unschedulable } })); toast(o.spec.unschedulable ? `${name} is schedulable` : `${name} is cordoned`); reload(); }
      catch (e: any) { toast(e.message, "danger"); }
    }}>{o.spec.unschedulable ? "Mark as schedulable" : "Mark as unschedulable"}</DropdownItem>,
    <DropdownItem key="replace" onClick={async () => {
      const all = await k8s("/api/v1/nodes").then((l) => l.items, () => [o]);
      modal(<ReplaceNodesModal all={all} nodes={[o]} />);
    }}>Replace node</DropdownItem>] : []),
    <DropdownItem key="yaml" onClick={() => go(base + "/yaml")}>Edit {r.kind}</DropdownItem>,
    <Divider key="d" component="li" />,
    <DropdownItem key="del" isDanger onClick={() => deleteObject(r, o, modal, toast, () => go(`#/r/${rkey}`))}>Delete {r.kind}</DropdownItem>,
  ];

  return (
    <>
      <PageHeader title={name} icon={<ResourceIcon kind={r.kind} abbr={r.abbr} />} breadcrumbs={crumbs}
        status={status ? <StatusLabel status={status} /> : undefined}
        actions={<Dropdown isOpen={open} onOpenChange={setOpen} popperProps={{ position: "right" }}
          toggle={(ref) => <MenuToggle ref={ref} onClick={() => setOpen(!open)} isExpanded={open}>Actions</MenuToggle>}>
          <DropdownList>{actions}</DropdownList></Dropdown>} />
      <Tabs activeKey={active} onSelect={(_e, k) => go(`${base}/${k}`)} className="sk8s-tabs" usePageInsets mountOnEnter unmountOnExit>
        {tabs.map((t) => <Tab key={t} eventKey={t} aria-controls={undefined} title={<TabTitleText>{t === "yaml" ? "YAML" : t[0].toUpperCase() + t.slice(1)}</TabTitleText>} />)}
      </Tabs>
      <Section fill>
        {active === "details" && <Details rkey={rkey} o={o} reload={reload} />}
        {active === "yaml" && <YamlTab key={o.metadata.uid} r={r} o={o} reload={reload} />}
        {active === "logs" && rkey === "pods" && <LogsTab pod={o} />}
        {active === "events" && <EventsTab o={o} />}
      </Section>
    </>
  );
}

