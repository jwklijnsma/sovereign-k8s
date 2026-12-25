import { useState, type ReactNode } from "react";
import {
  Alert, Button, Card, CardBody, CardFooter, CardHeader, CardTitle, DescriptionList, DescriptionListDescription, DescriptionListGroup,
  DescriptionListTerm, Dropdown, DropdownItem, DropdownList, Divider, Flex, FlexItem, FormSelect, FormSelectOption, Gallery, Grid, GridItem,
  MenuToggle, Radio, SearchInput, Tab, TabTitleText, Tabs, Toolbar, ToolbarContent, ToolbarItem,
} from "@patternfly/react-core";
import { PlusCircleIcon } from "@patternfly/react-icons";
import { k8s, mergePatch } from "../api";
import { useLoad } from "../hooks";
import { dynKey, resource } from "../resources";
import { useApp } from "../state";
import { age } from "../util";
import { go, enc } from "../router";
import { DataTable } from "../components/DataTable";
import { Empty, Loading, LoadError, PageHeader, ProjectSelect, Section } from "../components/Layout";
import { ConfirmModal } from "../components/Modals";
import { Markdown } from "../components/Markdown";
import { StatusLabel } from "../components/Status";
import { ResourceIcon } from "../components/ResourceIcon";
import { OperatorIcon } from "./OperatorHub";
import { EventsTab, YamlTab } from "./ResourceDetail";

const CSV = "/apis/operators.sk8s.io/v1";
const owned = (csv: any): any[] => csv.spec?.customresourcedefinitions?.owned || [];
const watching = (csv: any) => csv.metadata.annotations?.["olm.targetNamespaces"] || "All namespaces";
// "clusters.postgresql.cnpg.io" -> plural "clusters", group "postgresql.cnpg.io"
const apiParts = (a: any) => { const i = a.name.indexOf("."); return { plural: a.name.slice(0, i), group: a.name.slice(i + 1) }; };
const b64 = (o: any) => btoa(unescape(encodeURIComponent(JSON.stringify(o))));

export function createInstanceHref(csv: any, a: any, ns: string) {
  const ex = (csv.spec?.almExamples || []).find((e: any) => e.kind === a.kind) ||
    { apiVersion: `${apiParts(a).group}/${a.version}`, kind: a.kind, metadata: { name: `example-${a.kind.toLowerCase()}` }, spec: {} };
  const obj = { ...ex, metadata: { ...(ex.metadata || {}), ...(ns ? { namespace: ns } : {}) } };
  return `#/import?example=${encodeURIComponent(b64(obj))}`;
}

function uninstall(csv: any, modal: (n: ReactNode) => void, toast: (t: string, v?: any) => void, after: () => void) {
  const ns = csv.metadata.namespace, sub = csv.metadata.annotations?.["operators.sk8s.io/subscription"];
  modal(<ConfirmModal title={`Uninstall ${csv.spec.displayName}?`} action="Uninstall"
    body={<>The operator stops running in <b>{ns}</b> and its deployments, service accounts and roles are removed. Its custom resource definitions and
      your instances (for example your databases) stay, so nothing is lost; delete them yourself if you no longer want them.</>}
    onConfirm={async () => {
      if (sub) await k8s(`${CSV}/namespaces/${ns}/subscriptions/${sub}`, { method: "DELETE" }).catch(() => {});
      await k8s(`${CSV}/namespaces/${ns}/clusterserviceversions/${csv.metadata.name}`, { method: "DELETE" });
      toast(`${csv.spec.displayName} is being uninstalled`);
      after();
    }} />);
}

export function InstalledOperators() {
  const { ns, modal, toast } = useApp();
  const [q, setQ] = useState("");
  const { data, error, reload } = useLoad(() => k8s(ns ? `${CSV}/namespaces/${ns}/clusterserviceversions` : `${CSV}/clusterserviceversions`), [ns], 10000);
  const items: any[] = (data?.items || []).filter((c: any) => !q || `${c.spec.displayName} ${c.metadata.name}`.toLowerCase().includes(q.toLowerCase()));
  return (
    <>
      <PageHeader title="Installed Operators" description="Operators run as cluster services; each one adds its own APIs. Install more from OperatorHub."
        actions={<Button variant="secondary" onClick={() => go("#/operatorhub")}>OperatorHub</Button>} />
      <Section fill>
        <Toolbar><ToolbarContent>
          <ToolbarItem><ProjectSelect /></ToolbarItem>
          <ToolbarItem><SearchInput placeholder="Filter by name" value={q} onChange={(_e, v) => setQ(v)} onClear={() => setQ("")} /></ToolbarItem>
        </ToolbarContent></Toolbar>
        {error ? <LoadError error={error} what="installed operators" /> : !data ? <Loading /> : items.length === 0 ? (
          <Empty title="No operators installed" body={ns ? `Nothing is installed in ${ns}.` : "Browse OperatorHub to install one."}
            actions={<Button onClick={() => go("#/operatorhub")}>Go to OperatorHub</Button>} />
        ) : (
          <DataTable label="Installed operators" rows={items} rowKey={(c: any) => c.metadata.uid}
            cols={[
              { title: "Name", width: 25, sort: (c: any) => c.spec.displayName, cell: (c: any) => (
                <Flex spaceItems={{ default: "spaceItemsSm" }} alignItems={{ default: "alignItemsCenter" }} flexWrap={{ default: "nowrap" }}>
                  <FlexItem><OperatorIcon pkg={c.spec} size={28} /></FlexItem>
                  <FlexItem><a href={`#/operators/${c.metadata.namespace}/${c.metadata.name}`}>{c.spec.displayName}</a><div className="sk8s-muted sk8s-small">{c.spec.version} provided by {c.spec.provider?.name}</div></FlexItem>
                </Flex>) },
              { title: "Namespace", sort: (c: any) => c.metadata.namespace, cell: (c: any) => <a href={`#/project/${c.metadata.namespace}`}>{c.metadata.namespace}</a> },
              { title: "Managed namespaces", cell: watching },
              { title: "Status", sort: (c: any) => c.status?.phase || "", cell: (c: any) => <><StatusLabel status={c.status?.phase || "Pending"} />{c.status?.phase !== "Succeeded" && c.status?.message && <div className="sk8s-muted sk8s-small">{c.status.message}</div>}</> },
              { title: "Last updated", cell: (c: any) => age(c.status?.lastUpdateTime || c.metadata.creationTimestamp) },
              { title: "Provided APIs", cell: (c: any) => owned(c).slice(0, 4).map((a: any) => (
                <div key={a.name}><a href={`#/operators/${c.metadata.namespace}/${c.metadata.name}/${a.kind}`}>{a.displayName || a.kind}</a></div>)) },
            ]}
            actions={(c: any) => [
              { title: "Edit Subscription", onClick: () => go(`#/operators/${c.metadata.namespace}/${c.metadata.name}/subscription`) },
              { isSeparator: true },
              { title: "Uninstall Operator", isDanger: true, onClick: () => uninstall(c, modal, toast, reload) },
            ]} />
        )}
      </Section>
    </>
  );
}

function Instances({ csv, api }: { csv: any; api: any }) {
  const { ns } = useApp();
  const { plural, group } = apiParts(api);
  const { data: crd } = useLoad(() => k8s(`/apis/apiextensions.k8s.io/v1/customresourcedefinitions/${api.name}`).catch(() => null), [api.name]);
  const namespaced = crd ? crd.spec.scope === "Namespaced" : true;
  const key = dynKey(group, api.version, plural, api.kind, namespaced);
  const r = resource(key)!;
  const { data, error } = useLoad(() => k8s(`/apis/${group}/${api.version}${namespaced && ns ? `/namespaces/${ns}` : ""}/${plural}`), [key, ns], 10000);
  return (
    <>
      <Toolbar><ToolbarContent>
        {namespaced && <ToolbarItem><ProjectSelect /></ToolbarItem>}
        <ToolbarItem align={{ default: "alignEnd" }}><Button icon={<PlusCircleIcon />} onClick={() => go(createInstanceHref(csv, api, namespaced ? ns : ""))}>Create {api.displayName || api.kind}</Button></ToolbarItem>
      </ToolbarContent></Toolbar>
      {error ? <LoadError error={error} what={api.kind} /> : !data ? <Loading /> : data.items.length === 0
        ? <Empty title={`No ${api.displayName || api.kind} yet`} body={api.description} actions={<Button onClick={() => go(createInstanceHref(csv, api, namespaced ? ns : ""))}>Create {api.displayName || api.kind}</Button>} />
        : <DataTable label={api.kind} rows={data.items} rowKey={(o: any) => o.metadata.uid} cols={[
            { title: "Name", sort: (o: any) => o.metadata.name, cell: (o: any) => <span className="sk8s-name"><ResourceIcon kind={api.kind} abbr={r.abbr} /><a href={`#/r/${key}/${enc(o.metadata.namespace)}/${o.metadata.name}`}>{o.metadata.name}</a></span> },
            ...(namespaced && !ns ? [{ title: "Namespace", cell: (o: any) => o.metadata.namespace }] : []),
            ...r.cols,
            { title: "Created", sort: (o: any) => o.metadata.creationTimestamp, cell: (o: any) => age(o.metadata.creationTimestamp) },
          ]} />}
    </>
  );
}

function SubscriptionTab({ csv, reloadCsv }: { csv: any; reloadCsv: () => void }) {
  const { toast, modal } = useApp();
  const ns = csv.metadata.namespace, name = csv.metadata.annotations?.["operators.sk8s.io/subscription"];
  const { data: sub, reload, error } = useLoad(() => k8s(`${CSV}/namespaces/${ns}/subscriptions/${name}`), [ns, name], 5000);
  const { data: pm } = useLoad(() => sub ? k8s(`${CSV}/packagemanifests/${sub.spec.name}`).catch(() => null) : Promise.resolve(null), [sub?.spec?.name]);
  if (error) return <Alert isInline variant="warning" title="No subscription">This operator has no Subscription any more, so it gets no updates. {error.message}</Alert>;
  if (!sub) return <Loading />;
  const patch = async (spec: any, msg: string) => {
    try { await k8s(`${CSV}/namespaces/${ns}/subscriptions/${name}`, mergePatch({ spec })); toast(msg); reload(); reloadCsv(); }
    catch (e: any) { toast(e.message, "danger"); }
  };
  const pending = sub.status?.pendingCSV && sub.status?.state?.endsWith("Pending");
  return (
    <Grid hasGutter>
      {pending && <GridItem><Alert variant="info" isInline title={`${sub.status.pendingCSV} is waiting for approval`}
        actionLinks={<Button variant="primary" size="sm" onClick={() => patch({ approvedCSV: sub.status.pendingCSV }, `Approved ${sub.status.pendingCSV}`)}>Approve</Button>}>
        This subscription uses manual approval: nothing changes until you approve.</Alert></GridItem>}
      <GridItem lg={6}>
        <Card isFullHeight><CardHeader><CardTitle>Subscription details</CardTitle></CardHeader><CardBody>
          <DescriptionList isCompact isHorizontal>
            <DescriptionListGroup><DescriptionListTerm>Update channel</DescriptionListTerm><DescriptionListDescription>
              <FormSelect aria-label="Channel" value={sub.spec.channel || pm?.status?.defaultChannel || ""} onChange={(_e, v) => patch({ channel: v }, `Channel set to ${v}`)}>
                {(pm?.status?.channels || [{ name: sub.spec.channel }]).map((c: any) => <FormSelectOption key={c.name} value={c.name} label={c.name} />)}
              </FormSelect></DescriptionListDescription></DescriptionListGroup>
            <DescriptionListGroup><DescriptionListTerm>Update approval</DescriptionListTerm><DescriptionListDescription>
              <Radio id="sa-auto" name="sa" label="Automatic" isChecked={sub.spec.installPlanApproval !== "Manual"} onChange={() => patch({ installPlanApproval: "Automatic" }, "Updates are installed automatically")} />
              <Radio id="sa-man" name="sa" label="Manual" isChecked={sub.spec.installPlanApproval === "Manual"} onChange={() => patch({ installPlanApproval: "Manual" }, "Updates wait for approval")} />
            </DescriptionListDescription></DescriptionListGroup>
            <DescriptionListGroup><DescriptionListTerm>Upgrade status</DescriptionListTerm><DescriptionListDescription><StatusLabel status={sub.status?.state || "Unknown"} /></DescriptionListDescription></DescriptionListGroup>
          </DescriptionList>
        </CardBody></Card>
      </GridItem>
      <GridItem lg={6}>
        <Card isFullHeight><CardHeader><CardTitle>Versions</CardTitle></CardHeader><CardBody>
          <DescriptionList isCompact isHorizontal>
            <DescriptionListGroup><DescriptionListTerm>Installed version</DescriptionListTerm><DescriptionListDescription>{sub.status?.installedCSV || "-"}</DescriptionListDescription></DescriptionListGroup>
            <DescriptionListGroup><DescriptionListTerm>Starting version</DescriptionListTerm><DescriptionListDescription>{sub.spec.startingCSV || "-"}</DescriptionListDescription></DescriptionListGroup>
            <DescriptionListGroup><DescriptionListTerm>Catalog source</DescriptionListTerm><DescriptionListDescription>{sub.spec.source} ({sub.spec.sourceNamespace || "sk8s-marketplace"})</DescriptionListDescription></DescriptionListGroup>
            <DescriptionListGroup><DescriptionListTerm>Subscription</DescriptionListTerm><DescriptionListDescription><a href={`#/r/subscriptions/${ns}/${name}/yaml`}>{name}</a></DescriptionListDescription></DescriptionListGroup>
          </DescriptionList>
        </CardBody>
        <CardFooter><Button variant="danger" onClick={() => uninstall(csv, modal, toast, () => go("#/operators"))}>Uninstall Operator</Button></CardFooter></Card>
      </GridItem>
    </Grid>
  );
}

export function OperatorDetail({ ns, name, tab }: { ns: string; name: string; tab?: string }) {
  const { modal, toast, ns: curNs } = useApp();
  const [open, setOpen] = useState(false);
  const { data: csv, error, reload } = useLoad(() => k8s(`${CSV}/namespaces/${ns}/clusterserviceversions/${name}`), [ns, name], 10000);
  const crumbs = [{ label: "Installed Operators", href: "#/operators" }, { label: name }];
  if (error) return <><PageHeader title={name} breadcrumbs={crumbs} /><Section><LoadError error={error} what={`operator ${name}`} /></Section></>;
  if (!csv) return <Loading />;
  const apis = owned(csv);
  const active = tab || "details";
  const base = `#/operators/${ns}/${name}`;
  const targetNs = curNs; // instances go into the chosen project, not the operator namespace
  return (
    <>
      <PageHeader title={csv.spec.displayName} breadcrumbs={[crumbs[0], { label: csv.spec.displayName }]}
        icon={<OperatorIcon pkg={csv.spec} size={40} />} status={<StatusLabel status={csv.status?.phase || "Pending"} />}
        description={`${csv.spec.version} provided by ${csv.spec.provider?.name || "-"}`}
        actions={<Dropdown isOpen={open} onOpenChange={setOpen} popperProps={{ position: "right" }}
          toggle={(ref) => <MenuToggle ref={ref} onClick={() => setOpen(!open)} isExpanded={open}>Actions</MenuToggle>}>
          <DropdownList>
            <DropdownItem key="sub" onClick={() => go(`${base}/subscription`)}>Edit Subscription</DropdownItem>
            <Divider component="li" key="d" />
            <DropdownItem key="un" isDanger onClick={() => uninstall(csv, modal, toast, () => go("#/operators"))}>Uninstall Operator</DropdownItem>
          </DropdownList></Dropdown>} />
      <Tabs activeKey={active} onSelect={(_e, k) => go(`${base}/${k}`)} usePageInsets className="sk8s-tabs" mountOnEnter unmountOnExit>
        {[["details", "Details"], ["yaml", "YAML"], ["subscription", "Subscription"], ["events", "Events"], ...apis.map((a) => [a.kind, a.displayName || a.kind])]
          .map(([k, t]) => <Tab key={k} eventKey={k} aria-controls={undefined} title={<TabTitleText>{t}</TabTitleText>} />)}
      </Tabs>
      <Section fill>
        {active === "details" && (
          <Grid hasGutter>
            {csv.status?.phase && csv.status.phase !== "Succeeded" && <GridItem><Alert isInline variant={csv.status.phase === "Failed" ? "danger" : "info"} title={csv.status.reason || csv.status.phase}>{csv.status.message}</Alert></GridItem>}
            {apis.length > 0 && <GridItem>
              <Gallery hasGutter minWidths={{ default: "260px" }}>
                {apis.map((a) => (
                  <Card key={a.name} isCompact>
                    <CardHeader><CardTitle><a href={`${base}/${a.kind}`}>{a.displayName || a.kind}</a></CardTitle></CardHeader>
                    <CardBody><div className="sk8s-small sk8s-muted">{a.name} · {a.version}</div><div className="sk8s-small pf-v6-u-mt-xs">{a.description}</div></CardBody>
                    <CardFooter><Button variant="link" isInline icon={<PlusCircleIcon />} onClick={() => go(createInstanceHref(csv, a, targetNs))}>Create instance</Button></CardFooter>
                  </Card>
                ))}
              </Gallery>
            </GridItem>}
            <GridItem lg={8}><Card isFullHeight><CardHeader><CardTitle>Description</CardTitle></CardHeader><CardBody><Markdown text={csv.spec.description} /></CardBody></Card></GridItem>
            <GridItem lg={4}><Card isFullHeight><CardHeader><CardTitle>Details</CardTitle></CardHeader><CardBody>
              <DescriptionList isCompact>
                <DescriptionListGroup><DescriptionListTerm>Provider</DescriptionListTerm><DescriptionListDescription>{csv.spec.provider?.name}</DescriptionListDescription></DescriptionListGroup>
                <DescriptionListGroup><DescriptionListTerm>Version</DescriptionListTerm><DescriptionListDescription>{csv.spec.version}</DescriptionListDescription></DescriptionListGroup>
                <DescriptionListGroup><DescriptionListTerm>Namespace</DescriptionListTerm><DescriptionListDescription>{ns}</DescriptionListDescription></DescriptionListGroup>
                <DescriptionListGroup><DescriptionListTerm>Managed namespaces</DescriptionListTerm><DescriptionListDescription>{watching(csv)}</DescriptionListDescription></DescriptionListGroup>
                {csv.spec.source && <DescriptionListGroup><DescriptionListTerm>Built from</DescriptionListTerm><DescriptionListDescription className="sk8s-mono sk8s-small sk8s-break">{csv.spec.source}</DescriptionListDescription></DescriptionListGroup>}
                {(csv.spec.links || []).length > 0 && <DescriptionListGroup><DescriptionListTerm>Links</DescriptionListTerm><DescriptionListDescription>
                  {csv.spec.links.map((l: any) => <div key={l.url}><a href={l.url} target="_blank" rel="noopener noreferrer">{l.name}</a></div>)}</DescriptionListDescription></DescriptionListGroup>}
                <DescriptionListGroup><DescriptionListTerm>Installed objects</DescriptionListTerm><DescriptionListDescription>{(csv.status?.objects || []).length}</DescriptionListDescription></DescriptionListGroup>
              </DescriptionList>
            </CardBody></Card></GridItem>
          </Grid>
        )}
        {active === "yaml" && <YamlTab key={csv.metadata.uid} r={resource("clusterserviceversions")!} o={csv} reload={reload} />}
        {active === "subscription" && <SubscriptionTab csv={csv} reloadCsv={reload} />}
        {active === "events" && <EventsTab o={csv} />}
        {apis.filter((a) => a.kind === active).map((a) => <Instances key={a.kind} csv={csv} api={a} />)}
      </Section>
    </>
  );
}
