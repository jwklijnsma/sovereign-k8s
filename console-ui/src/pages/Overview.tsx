import {
  Card, CardBody, CardFooter, CardHeader, CardTitle, DescriptionList, DescriptionListDescription, DescriptionListGroup,
  DescriptionListTerm, Flex, FlexItem, Grid, GridItem, Icon, Progress, ProgressMeasureLocation, Content, Spinner, Stack,
} from "@patternfly/react-core";
import { CheckCircleIcon, ExclamationCircleIcon, ExclamationTriangleIcon } from "@patternfly/react-icons";
import { k8s } from "../api";
import { useLoad, quantity, gib } from "../hooks";
import { useApp } from "../state";
import { age, nodeStatus, podStatus } from "../util";
import { PageHeader, Section } from "../components/Layout";
import { EuBadge } from "../components/Shell";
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

export function Overview() {
  const { config, ns, projects } = useApp();
  const { data } = useLoad(async () => {
    const pre = ns ? `/namespaces/${ns}` : "";
    const [cv, cos, nodes, pools, version, pods, deps, pvcs, events] = await Promise.all([
      opt("/apis/config.sk8s.io/v1/clusterversions/version"), opt("/apis/config.sk8s.io/v1/clusteroperators"),
      opt("/api/v1/nodes"), opt("/apis/sk8s.io/v1alpha1/nodepools"), opt("/version"), opt(`/api/v1${pre}/pods`),
      opt(`/apis/apps/v1${pre}/deployments`), opt(`/api/v1${pre}/persistentvolumeclaims`), opt(`/api/v1${pre}/events`)]);
    return { cv, cos, nodes, pools, version, pods, deps, pvcs, events };
  }, [ns], 15000);

  const nodes = data?.nodes?.items as any[] | undefined;
  const pods = data?.pods?.items as any[] | undefined;
  const readyNodes = nodes?.filter((n) => nodeStatus(n).startsWith("Ready")).length ?? 0;
  const running = pods?.filter((p) => ["Running", "Succeeded"].includes(podStatus(p))).length ?? 0;
  const badPods = pods ? pods.length - running - pods.filter((p) => podStatus(p) === "Pending").length : 0;
  const workers = data?.pools?.items?.reduce((a: number, p: any) => a + (p.status?.readyReplicas || 0), 0);
  const warnings = ((data?.events?.items || []) as any[]).filter((e) => e.type === "Warning")
    .sort((a, b) => +new Date(b.lastTimestamp || b.eventTime || 0) - +new Date(a.lastTimestamp || a.eventTime || 0)).slice(0, 12);

  // Requested vs allocatable — the scheduler's view of how full the cluster is.
  const alloc = (nodes || []).reduce((a, n) => ({ cpu: a.cpu + quantity(n.status?.allocatable?.cpu), mem: a.mem + quantity(n.status?.allocatable?.memory) }), { cpu: 0, mem: 0 });
  const req = (!ns && pods ? pods : []).filter((p) => !["Succeeded", "Failed"].includes(p.status?.phase)).reduce((a, p) => {
    for (const c of p.spec.containers || []) { a.cpu += quantity(c.resources?.requests?.cpu); a.mem += quantity(c.resources?.requests?.memory); }
    return a;
  }, { cpu: 0, mem: 0 });

  return (
    <>
      <PageHeader title="Overview" description={ns ? `Showing project ${ns}. Choose "All projects" in any list to see the whole cluster.` : undefined} />
      <Section fill>
        {!data ? <Spinner size="lg" /> : (
          <Grid hasGutter>
            <GridItem lg={3} md={6}>
              <Card isFullHeight>
                <CardHeader><CardTitle>Details</CardTitle></CardHeader>
                <CardBody>
                  <DescriptionList isCompact>
                    <DescriptionListGroup><DescriptionListTerm>Cluster</DescriptionListTerm><DescriptionListDescription>{config.clusterName}</DescriptionListDescription></DescriptionListGroup>
                    {data.cv?.status?.desired?.version && <DescriptionListGroup><DescriptionListTerm>Platform version</DescriptionListTerm><DescriptionListDescription><a href="#/settings">{data.cv.status.desired.version}</a></DescriptionListDescription></DescriptionListGroup>}
                    <DescriptionListGroup><DescriptionListTerm>Kubernetes</DescriptionListTerm><DescriptionListDescription>{data.version?.gitVersion || "-"}</DescriptionListDescription></DescriptionListGroup>
                    <DescriptionListGroup><DescriptionListTerm>Console</DescriptionListTerm><DescriptionListDescription>{config.version || "-"}</DescriptionListDescription></DescriptionListGroup>
                    {config.apiURL && <DescriptionListGroup><DescriptionListTerm>API server</DescriptionListTerm><DescriptionListDescription className="sk8s-mono sk8s-break">{config.apiURL}</DescriptionListDescription></DescriptionListGroup>}
                    {config.appsDomain && <DescriptionListGroup><DescriptionListTerm>Apps domain</DescriptionListTerm><DescriptionListDescription className="sk8s-mono sk8s-break">*.{config.appsDomain}</DescriptionListDescription></DescriptionListGroup>}
                    {config.registry && <DescriptionListGroup><DescriptionListTerm>Registry</DescriptionListTerm><DescriptionListDescription className="sk8s-mono sk8s-break">{config.registry}</DescriptionListDescription></DescriptionListGroup>}
                    <DescriptionListGroup><DescriptionListTerm>Supply chain</DescriptionListTerm><DescriptionListDescription><EuBadge /></DescriptionListDescription></DescriptionListGroup>
                  </DescriptionList>
                </CardBody>
                <CardFooter><a href="#/settings">View settings</a></CardFooter>
              </Card>
            </GridItem>

            <GridItem lg={6} md={12}><Stack hasGutter>
              <Card>
                <CardHeader><CardTitle>Status</CardTitle></CardHeader>
                <CardBody>
                  <Grid hasGutter>
                    {nodes && <GridItem sm={6}><Health ok={readyNodes === nodes.length} warn={readyNodes > 0} label="Nodes" href="#/r/nodes" detail={`${readyNodes} of ${nodes.length} ready`} /></GridItem>}
                    {pods && <GridItem sm={6}><Health ok={badPods === 0} warn label="Pods" href="#/r/pods" detail={badPods ? `${badPods} not running` : `${running} running`} /></GridItem>}
                    {data.pools && <GridItem sm={6}><Health ok label="Autoscaler" href="#/r/nodepools" detail={`${workers} worker(s) in ${data.pools.items.length} pool(s)`} /></GridItem>}
                    {data.cos && data.cos.items.length > 0 && (() => {
                      const cos = data.cos.items as any[];
                      const bad = cos.filter((c) => coStatus(c) === "Degraded" || coStatus(c) === "Unavailable");
                      return <GridItem sm={6}><Health ok={bad.length === 0} warn={bad.length < cos.length} label="Cluster operators" href="#/settings/clusteroperators"
                        detail={bad.length ? `${bad.map((c) => c.metadata.name).join(", ")} not healthy` : `${cos.length} of ${cos.length} available`} /></GridItem>;
                    })()}
                    <GridItem sm={6}><Health ok={warnings.length === 0} warn label="Events" href="#/r/events" detail={warnings.length ? `${warnings.length} recent warning(s)` : "No warnings"} /></GridItem>
                  </Grid>
                </CardBody>
              </Card>
              {!ns && nodes && pods && alloc.cpu > 0 && (
                <Card>
                  <CardHeader><CardTitle>Cluster utilization</CardTitle></CardHeader>
                  <CardBody>
                    <Usage title="CPU" used={req.cpu} total={alloc.cpu} fmt={(n) => n.toFixed(n < 10 ? 1 : 0) + " cores"} />
                    <div className="pf-v6-u-mt-lg" />
                    <Usage title="Memory" used={req.mem} total={alloc.mem} fmt={gib} />
                  </CardBody>
                </Card>
              )}
              <Card>
                <CardHeader><CardTitle>Inventory</CardTitle></CardHeader>
                <CardBody>
                  <div className="sk8s-inventory-list">
                    <Inventory n={nodes?.length} label="Nodes" href="#/r/nodes" bad={nodes ? nodes.length - readyNodes : 0} />
                    <Inventory n={data.pools?.items?.length} label="NodePools" href="#/r/nodepools" />
                    <Inventory n={pods?.length} label="Pods" href="#/r/pods" bad={badPods} />
                    <Inventory n={data.deps?.items?.length} label="Deployments" href="#/r/deployments" />
                    <Inventory n={data.pvcs?.items?.length} label="PersistentVolumeClaims" href="#/r/pvcs" />
                    <Inventory n={projects.length} label="Projects" href="#/projects" />
                  </div>
                </CardBody>
              </Card>
            </Stack></GridItem>

            <GridItem lg={3} md={6}>
              <Card isFullHeight>
                <CardHeader><CardTitle>Recent warnings</CardTitle></CardHeader>
                <CardBody className="sk8s-activity">
                  {warnings.length === 0 ? <Content component="p" className="sk8s-muted">No warnings. All quiet.</Content> : warnings.map((e) => (
                    <div key={e.metadata.uid} className="sk8s-activity-item">
                      <div className="sk8s-activity-head">
                        <Icon status="warning" size="sm"><ExclamationTriangleIcon /></Icon>
                        <b>{e.reason}</b><span className="sk8s-muted">{age(e.lastTimestamp || e.eventTime)}</span>
                      </div>
                      <div className="sk8s-muted sk8s-small">{e.involvedObject.namespace ? e.involvedObject.namespace + " / " : ""}{e.involvedObject.kind} {e.involvedObject.name}</div>
                      <div className="sk8s-small">{e.message}</div>
                    </div>
                  ))}
                </CardBody>
                <CardFooter><a href="#/r/events">View all events</a></CardFooter>
              </Card>
            </GridItem>
          </Grid>
        )}
      </Section>
    </>
  );
}
