import { useRef, useState } from "react";
import {
  Button, Card, CardBody, CardHeader, CardTitle, DescriptionList, DescriptionListDescription, DescriptionListGroup,
  DescriptionListTerm, Flex, FlexItem, Grid, GridItem, Icon, Progress, ProgressMeasureLocation, Content, Spinner, Stack,
  Tab, Tabs, TabTitleText,
} from "@patternfly/react-core";
import { Table, Tbody, Td, Th, Thead, Tr } from "@patternfly/react-table";
import { PauseIcon, PlayIcon } from "@patternfly/react-icons";
import { CheckCircleIcon, ExclamationCircleIcon, ExclamationTriangleIcon } from "@patternfly/react-icons";
import { k8s } from "../api";
import { useLoad, quantity, gib } from "../hooks";
import { useApp } from "../state";
import { age, isControlPlane, nodeStatus, ongoingActivities, podStatus } from "../util";
import { PageHeader, Section } from "../components/Layout";
import { EuBadge } from "../components/Shell";
import { GettingStarted } from "../components/GettingStarted";
import { ResourceIcon } from "../components/ResourceIcon";
import { coStatus } from "./Settings";

const opt = (p: string) => k8s(p).catch(() => null);

function Health({ ok, warn, label, detail, href }: { ok: boolean; warn?: boolean; label: string; detail: string; href: string }) {
  return (
    <Flex spaceItems={{ default: "spaceItemsSm" }} alignItems={{ default: "alignItemsFlexStart" }} className="sk8s-health">
      <FlexItem>
        <Icon status={ok ? "success" : warn ? "warning" : "danger"}>{ok ? <CheckCircleIcon /> : warn ? <ExclamationTriangleIcon /> : <ExclamationCircleIcon />}</Icon>
      </FlexItem>
      <FlexItem><a href={href}><b>{label}</b></a><div className="sk8s-muted">{detail}</div></FlexItem>
    </Flex>
  );
}

function Inventory({ n, label, href, bad }: { n?: number | string | null; label: string; href: string; bad?: number }) {
  if (n === null || n === undefined) return null;
  return (
    <a className="sk8s-inventory" href={href}>
      <span className="sk8s-inventory-n">{n}</span> {label}
      {!!bad && <span className="sk8s-inventory-bad"><ExclamationCircleIcon /> {bad}</span>}
    </a>
  );
}

function Usage({ title, used, total, fmt }: { title: string; used: number; total: number; fmt: (n: number) => string }) {
  const pct = total ? Math.min(100, Math.round((used / total) * 100)) : 0;
  return (
    <Progress value={pct} title={title} measureLocation={ProgressMeasureLocation.outside} size="sm"
      variant={pct > 90 ? "danger" : pct > 75 ? "warning" : undefined}
      helperText={`${fmt(used)} requested of ${fmt(total)} allocatable`} aria-label={title} />
  );
}

const when = (ts?: string) => (ts ? new Date(ts).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" }) : "");
const evTime = (e: any) => e.lastTimestamp || e.eventTime || e.metadata?.creationTimestamp;
const evLink = (e: any) => {
  const o = e.involvedObject || {};
  const plural: Record<string, string> = { Pod: "pods", Deployment: "deployments", Node: "nodes", Service: "services", StatefulSet: "statefulsets", DaemonSet: "daemonsets" };
  return plural[o.kind] ? `#/r/${plural[o.kind]}/${encodeURIComponent(o.namespace || "_")}/${encodeURIComponent(o.name)}` : "#/r/events";
};

export function Overview() {
  const { config, ns, projects } = useApp();
  const { data } = useLoad(async () => {
    const pre = ns ? `/namespaces/${ns}` : "";
    const [cv, cos, nodes, pools, version, pods, deps, pvcs, events, repl] = await Promise.all([
      opt("/apis/config.sk8s.io/v1/clusterversions/version"), opt("/apis/config.sk8s.io/v1/clusteroperators"),
      opt("/api/v1/nodes"), opt("/apis/sk8s.io/v1alpha1/nodepools"), opt("/version"), opt(`/api/v1${pre}/pods`),
      opt(`/apis/apps/v1${pre}/deployments`), opt(`/api/v1${pre}/persistentvolumeclaims`), opt(`/api/v1${pre}/events`),
      opt("/apis/sk8s.io/v1alpha1/nodereplacements")]);
    return { cv, cos, nodes, pools, version, pods, deps, pvcs, events, repl };
  }, [ns], 15000);

  // "Pause" freezes the list of recent events so it can be read.
  const [paused, setPaused] = useState(false);
  const frozen = useRef<any[] | null>(null);

  const nodes = data?.nodes?.items as any[] | undefined;
  const pods = data?.pods?.items as any[] | undefined;
  const readyNodes = nodes?.filter((n) => nodeStatus(n).startsWith("Ready")).length ?? 0;
  const cpNodes = nodes?.filter(isControlPlane) ?? [];
  const cpReady = cpNodes.filter((n) => nodeStatus(n).startsWith("Ready")).length;
  const running = pods?.filter((p) => ["Running", "Succeeded"].includes(podStatus(p))).length ?? 0;
  const badPods = pods ? pods.length - running - pods.filter((p) => podStatus(p) === "Pending").length : 0;
  const workers = data?.pools?.items?.reduce((a: number, p: any) => a + (p.status?.readyReplicas || 0), 0);
  const byTime = (a: any, b: any) => +new Date(evTime(b) || 0) - +new Date(evTime(a) || 0);
  const allEvents = ((data?.events?.items || []) as any[]).slice().sort(byTime);
  const warnings = allEvents.filter((e) => e.type === "Warning").slice(0, 12);
  const live = allEvents.slice(0, 15);
  if (!paused) frozen.current = live;
  const recent = paused && frozen.current ? frozen.current : live;
  const ongoing = ongoingActivities(data?.cv, data?.pools?.items, data?.repl?.items);
  const pendingPvc = ((data?.pvcs?.items || []) as any[]).filter((c) => c.status?.phase === "Pending").length;
  const cos = (data?.cos?.items || []) as any[];
  const badCos = cos.filter((c) => coStatus(c) === "Degraded" || coStatus(c) === "Unavailable");

  // Requested vs allocatable: the scheduler's view of how full the cluster is.
  const alloc = (nodes || []).reduce((a, n) => ({ cpu: a.cpu + quantity(n.status?.allocatable?.cpu), mem: a.mem + quantity(n.status?.allocatable?.memory), pods: a.pods + quantity(n.status?.allocatable?.pods) }), { cpu: 0, mem: 0, pods: 0 });
  const req = (!ns && pods ? pods : []).filter((p) => !["Succeeded", "Failed"].includes(p.status?.phase)).reduce((a, p) => {
    for (const c of p.spec.containers || []) { a.cpu += quantity(c.resources?.requests?.cpu); a.mem += quantity(c.resources?.requests?.memory); }
    return a;
  }, { cpu: 0, mem: 0 });

  return (
    <>
      <PageHeader title="Overview" description={ns ? `Showing project ${ns}. Choose "All projects" in any list to see the whole cluster.` : undefined} />
      <Tabs activeKey="cluster" className="sk8s-tabs" aria-label="Overview"><Tab eventKey="cluster" aria-controls={undefined} title={<TabTitleText>Cluster</TabTitleText>} /></Tabs>
      <Section fill>
        {!data ? <Spinner size="lg" /> : (
          <Stack hasGutter>
            <GettingStarted />
            <Grid hasGutter>
              <GridItem lg={3} md={6}><Stack hasGutter>
                <Card>
                  <CardHeader actions={{ actions: <a href="#/settings">View settings</a> }}><CardTitle>Details</CardTitle></CardHeader>
                  <CardBody>
                    <DescriptionList isCompact>
                      <DescriptionListGroup><DescriptionListTerm>Cluster</DescriptionListTerm><DescriptionListDescription>{config.clusterName}</DescriptionListDescription></DescriptionListGroup>
                      {config.apiURL && <DescriptionListGroup><DescriptionListTerm>API server</DescriptionListTerm><DescriptionListDescription className="sk8s-mono sk8s-break">{config.apiURL}</DescriptionListDescription></DescriptionListGroup>}
                      {config.appsDomain && <DescriptionListGroup><DescriptionListTerm>Apps domain</DescriptionListTerm><DescriptionListDescription className="sk8s-mono sk8s-break">*.{config.appsDomain}</DescriptionListDescription></DescriptionListGroup>}
                      {data.cv?.status?.desired?.version && <DescriptionListGroup><DescriptionListTerm>Platform version</DescriptionListTerm><DescriptionListDescription><a href="#/settings">{data.cv.status.desired.version}</a></DescriptionListDescription></DescriptionListGroup>}
                      <DescriptionListGroup><DescriptionListTerm>Kubernetes</DescriptionListTerm><DescriptionListDescription>{data.version?.gitVersion || "-"}</DescriptionListDescription></DescriptionListGroup>
                      <DescriptionListGroup><DescriptionListTerm>Console</DescriptionListTerm><DescriptionListDescription>{config.version || "-"}</DescriptionListDescription></DescriptionListGroup>
                      {config.registry && <DescriptionListGroup><DescriptionListTerm>Registry</DescriptionListTerm><DescriptionListDescription className="sk8s-mono sk8s-break">{config.registry}</DescriptionListDescription></DescriptionListGroup>}
                      <DescriptionListGroup><DescriptionListTerm>Supply chain</DescriptionListTerm><DescriptionListDescription><EuBadge /></DescriptionListDescription></DescriptionListGroup>
                    </DescriptionList>
                  </CardBody>
                </Card>
                <Card>
                  <CardHeader><CardTitle>Cluster inventory</CardTitle></CardHeader>
                  <CardBody>
                    <div className="sk8s-inventory-list">
                      <Inventory n={nodes?.length} label="Nodes" href="#/r/nodes" bad={nodes ? nodes.length - readyNodes : 0} />
                      <Inventory n={data.pools?.items?.length} label="NodePools" href="#/r/nodepools" />
                      <Inventory n={pods?.length} label="Pods" href="#/r/pods" bad={badPods} />
                      <Inventory n={data.deps?.items?.length} label="Deployments" href="#/r/deployments" />
                      <Inventory n={data.pvcs?.items?.length} label="PersistentVolumeClaims" href="#/r/pvcs" bad={pendingPvc} />
                      <Inventory n={projects.length} label="Projects" href="#/projects" />
                    </div>
                  </CardBody>
                </Card>
              </Stack></GridItem>

              <GridItem lg={6} md={12}><Stack hasGutter>
                <Card>
                  <CardHeader actions={{ actions: <a href="#/r/events">View all events</a> }}><CardTitle>Status</CardTitle></CardHeader>
                  <CardBody>
                    <Grid hasGutter>
                      {nodes && <GridItem sm={4}><Health ok={readyNodes === nodes.length} warn={readyNodes > 0} label="Nodes" href="#/r/nodes" detail={`${readyNodes} of ${nodes.length} ready`} /></GridItem>}
                      {cpNodes.length > 0 && <GridItem sm={4}><Health ok={cpReady === cpNodes.length} warn={cpReady > cpNodes.length / 2} label="Control plane" href="#/r/nodes" detail={`${cpReady} of ${cpNodes.length} ready`} /></GridItem>}
                      {cos.length > 0 && <GridItem sm={4}><Health ok={badCos.length === 0} warn={badCos.length < cos.length} label="Operators" href="#/settings/clusteroperators"
                        detail={badCos.length ? `${badCos.map((c) => c.metadata.name).join(", ")} not healthy` : `${cos.length} of ${cos.length} available`} /></GridItem>}
                      {data.pools && <GridItem sm={4}><Health ok label="Autoscaler" href="#/r/nodepools" detail={`${workers} worker(s) in ${data.pools.items.length} pool(s)`} /></GridItem>}
                      {data.pvcs && <GridItem sm={4}><Health ok={pendingPvc === 0} warn label="Storage" href="#/r/pvcs" detail={pendingPvc ? `${pendingPvc} claim(s) pending` : "All claims bound"} /></GridItem>}
                      {pods && <GridItem sm={4}><Health ok={badPods === 0} warn label="Pods" href="#/r/pods" detail={badPods ? `${badPods} not running` : `${running} running`} /></GridItem>}
                    </Grid>
                  </CardBody>
                  <CardBody className="sk8s-alerts">
                    {warnings.length === 0 ? <Content component="p" className="sk8s-muted">No warnings. All quiet.</Content> : warnings.map((e) => (
                      <div key={e.metadata.uid} className="sk8s-activity-item">
                        <div className="sk8s-activity-head">
                          <Icon status="warning" size="sm"><ExclamationTriangleIcon /></Icon>
                          <b>{e.reason}</b><span className="sk8s-muted">{age(evTime(e))}</span>
                          <a className="sk8s-alert-link" href={evLink(e)}>View details</a>
                        </div>
                        <div className="sk8s-muted sk8s-small">{e.involvedObject?.namespace ? e.involvedObject.namespace + " / " : ""}{e.involvedObject?.kind} {e.involvedObject?.name}</div>
                        <div className="sk8s-small">{e.message}</div>
                      </div>
                    ))}
                  </CardBody>
                </Card>
                {!ns && nodes && pods && alloc.cpu > 0 && (
                  <Card>
                    <CardHeader><CardTitle>Cluster utilization</CardTitle></CardHeader>
                    <CardBody>
                      <Table variant="compact" aria-label="Cluster utilization" borders={false}>
                        <Thead><Tr><Th>Resource</Th><Th>Requested</Th><Th>Of allocatable</Th></Tr></Thead>
                        <Tbody>
                          <Tr><Td dataLabel="Resource">CPU</Td><Td dataLabel="Requested">{req.cpu.toFixed(req.cpu < 10 ? 1 : 0)} cores</Td><Td dataLabel="Of allocatable"><Usage title="CPU" used={req.cpu} total={alloc.cpu} fmt={(n) => n.toFixed(n < 10 ? 1 : 0) + " cores"} /></Td></Tr>
                          <Tr><Td dataLabel="Resource">Memory</Td><Td dataLabel="Requested">{gib(req.mem)}</Td><Td dataLabel="Of allocatable"><Usage title="Memory" used={req.mem} total={alloc.mem} fmt={gib} /></Td></Tr>
                          {alloc.pods > 0 && <Tr><Td dataLabel="Resource">Pods</Td><Td dataLabel="Requested">{pods.length}</Td><Td dataLabel="Of allocatable"><Usage title="Pods" used={pods.length} total={alloc.pods} fmt={(n) => String(Math.round(n))} /></Td></Tr>}
                        </Tbody>
                      </Table>
                    </CardBody>
                  </Card>
                )}
              </Stack></GridItem>

              <GridItem lg={3} md={6}>
                <Card isFullHeight>
                  <CardHeader><CardTitle>Activity</CardTitle></CardHeader>
                  <CardBody className="sk8s-activity">
                    <Content component="h4" className="sk8s-activity-section">Ongoing</Content>
                    {ongoing.length === 0 ? <Content component="p" className="sk8s-muted sk8s-small">There are no ongoing activities.</Content> : ongoing.map((o) => (
                      <div key={o.title} className="sk8s-activity-item"><a href={o.href}><b>{o.title}</b></a><div className="sk8s-muted sk8s-small">{o.detail}</div></div>
                    ))}
                    <Flex className="sk8s-activity-section" justifyContent={{ default: "justifyContentSpaceBetween" }} alignItems={{ default: "alignItemsCenter" }}>
                      <FlexItem><Content component="h4">Recent events</Content></FlexItem>
                      <FlexItem><Button variant="link" isInline icon={paused ? <PlayIcon /> : <PauseIcon />} onClick={() => setPaused(!paused)}>{paused ? "Resume" : "Pause"}</Button></FlexItem>
                    </Flex>
                    {recent.length === 0 ? <Content component="p" className="sk8s-muted sk8s-small">No events yet.</Content> : recent.map((e) => (
                      <a key={e.metadata.uid} href={evLink(e)} className="sk8s-event">
                        <span className="sk8s-muted sk8s-small">{when(evTime(e))}</span>
                        <ResourceIcon kind={e.involvedObject?.kind} abbr={(e.involvedObject?.kind || "?").charAt(0)} />
                        <span className="sk8s-event-text sk8s-small">{e.message}</span>
                      </a>
                    ))}
                  </CardBody>
                </Card>
              </GridItem>
            </Grid>
          </Stack>
        )}
      </Section>
    </>
  );
}
