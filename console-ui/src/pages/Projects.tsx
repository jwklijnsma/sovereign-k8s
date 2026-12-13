import {
  Button, Card, CardBody, CardHeader, CardTitle, DescriptionList, DescriptionListDescription, DescriptionListGroup, DescriptionListTerm,
  Grid, GridItem, Label, Progress, SearchInput, Toolbar, ToolbarContent, ToolbarItem,
} from "@patternfly/react-core";
import { useState } from "react";
import { api, k8s, type Project } from "../api";
import { useLoad, quantity } from "../hooks";
import { useApp } from "../state";
import { age, subjectList } from "../util";
import { DataTable } from "../components/DataTable";
import { Empty, Loading, LoadError, PageHeader, Section } from "../components/Layout";
import { ConfirmModal, CreateProjectModal, GrantAccessModal } from "../components/Modals";
import { StatusLabel } from "../components/Status";
import { ResourceIcon } from "../components/ResourceIcon";

export function Projects() {
  const { projects, reloadProjects, modal, toast, ns, setNs } = useApp();
  const [q, setQ] = useState("");
  const { loading } = useLoad(reloadProjects, [], 15000);
  const rows = projects.filter((p) => !q || p.name.includes(q) || (p.displayName || "").toLowerCase().includes(q.toLowerCase()));
  const create = <Button onClick={() => modal(<CreateProjectModal />)}>Create Project</Button>;
  const del = (p: Project) => modal(
    <ConfirmModal title={`Delete project ${p.name}?`} body={<>This deletes <b>{p.name}</b> and everything in it: workloads, volumes, secrets and access. This can't be undone.</>}
      onConfirm={async () => {
        await api(`/api/projects/${encodeURIComponent(p.name)}`, { method: "DELETE" });
        toast(`Project ${p.name} is being deleted`);
        if (ns === p.name) setNs("");
        await reloadProjects();
      }} />);
  return (
    <>
      <PageHeader title="Projects" description="A project is a namespace with its own access, quota and network isolation." actions={projects.length ? create : undefined} />
      <Section fill>
        {loading && !projects.length ? <Loading /> : !projects.length ? (
          <Empty title="No projects yet" body="Create a project to start deploying applications." actions={create} />
        ) : (
          <>
            <Toolbar><ToolbarContent><ToolbarItem><SearchInput placeholder="Filter by name" value={q} onChange={(_e, v) => setQ(v)} onClear={() => setQ("")} /></ToolbarItem></ToolbarContent></Toolbar>
            <DataTable<Project> label="Projects" rows={rows} rowKey={(p) => p.name}
              cols={[
                { title: "Name", sort: (p) => p.name, width: 25, cell: (p) => <><ResourceIcon kind="Project" abbr="PR" /><a href={`#/project/${p.name}`}>{p.name}</a>{!p.isProject && <Label isCompact variant="outline" className="pf-v6-u-ml-sm">namespace</Label>}</> },
                { title: "Display name", sort: (p) => p.displayName || "", cell: (p) => p.displayName || "-" },
                { title: "Status", sort: (p) => p.status, cell: (p) => <StatusLabel status={p.status} /> },
                { title: "Requester", sort: (p) => p.requester || "", cell: (p) => p.requester || "-" },
                { title: "Created", sort: (p) => p.created || "", cell: (p) => age(p.created) },
              ]}
              actions={(p) => [
                { title: "Open", onClick: () => { setNs(p.name); location.hash = `#/project/${p.name}`; } },
                { isSeparator: true },
                { title: "Delete project", onClick: () => del(p), isDanger: true },
              ]} />
          </>
        )}
      </Section>
    </>
  );
}

export function ProjectDetail({ name }: { name: string }) {
  const { setNs, modal } = useApp();
  const { data, error, reload } = useLoad(async () => {
    setNs(name);
    const [ns, quotas, rbs, pods, deps] = await Promise.all([
      k8s(`/api/v1/namespaces/${name}`), k8s(`/api/v1/namespaces/${name}/resourcequotas`).catch(() => ({ items: [] })),
      k8s(`/apis/rbac.authorization.k8s.io/v1/namespaces/${name}/rolebindings`).catch(() => ({ items: [] })),
      k8s(`/api/v1/namespaces/${name}/pods`).catch(() => ({ items: [] })), k8s(`/apis/apps/v1/namespaces/${name}/deployments`).catch(() => ({ items: [] }))]);
    return { ns, quotas, rbs, pods, deps };
  }, [name], 15000);
  if (error) return <><PageHeader title={name} breadcrumbs={[{ label: "Projects", href: "#/projects" }, { label: name }]} /><Section><LoadError error={error} what={`project ${name}`} /></Section></>;
  if (!data) return <Loading />;
  const a = data.ns.metadata.annotations || {};
  const quotaRows = data.quotas.items.flatMap((q: any) => Object.entries(q.status?.hard || {}).map(([k, v]) => ({ k: `${q.metadata.name}/${k}`, res: k, used: q.status.used?.[k] ?? "0", hard: v as string })));
  return (
    <>
      <PageHeader title={a["sk8s.io/display-name"] || name} icon={<ResourceIcon kind="Project" abbr="PR" />} status={<StatusLabel status={data.ns.status?.phase} />}
        description={a["sk8s.io/description"]} breadcrumbs={[{ label: "Projects", href: "#/projects" }, { label: name }]}
        actions={<Button variant="secondary" onClick={() => modal(<GrantAccessModal ns={name} onDone={reload} />)}>Grant access</Button>} />
      <Section fill>
        <Grid hasGutter>
          <GridItem lg={4}>
            <Card isFullHeight><CardHeader><CardTitle>Details</CardTitle></CardHeader><CardBody>
              <DescriptionList isCompact>
                <DescriptionListGroup><DescriptionListTerm>Name</DescriptionListTerm><DescriptionListDescription>{name}</DescriptionListDescription></DescriptionListGroup>
                <DescriptionListGroup><DescriptionListTerm>Requester</DescriptionListTerm><DescriptionListDescription>{a["sk8s.io/requester"] || "-"}</DescriptionListDescription></DescriptionListGroup>
                <DescriptionListGroup><DescriptionListTerm>Workloads</DescriptionListTerm><DescriptionListDescription>
                  <a href="#/r/deployments">{data.deps.items.length} deployments</a> · <a href="#/r/pods">{data.pods.items.length} pods</a></DescriptionListDescription></DescriptionListGroup>
                <DescriptionListGroup><DescriptionListTerm>Created</DescriptionListTerm><DescriptionListDescription>{age(data.ns.metadata.creationTimestamp)} ago</DescriptionListDescription></DescriptionListGroup>
              </DescriptionList>
            </CardBody></Card>
          </GridItem>
          <GridItem lg={8}>
            <Card isFullHeight><CardHeader><CardTitle>Resource quota</CardTitle></CardHeader><CardBody>
              {quotaRows.length === 0 ? <span className="sk8s-muted">No quota: this project can use whatever the cluster has.</span> :
                <Grid hasGutter>{quotaRows.map((r: any) => {
                  const pct = quantity(r.hard) ? Math.round((quantity(r.used) / quantity(r.hard)) * 100) : 0;
                  return <GridItem md={6} key={r.k}><Progress title={r.res} value={Math.min(100, pct)} size="sm" helperText={`${r.used} of ${r.hard}`}
                    variant={pct >= 100 ? "danger" : pct > 80 ? "warning" : undefined} aria-label={r.res} /></GridItem>;
                })}</Grid>}
            </CardBody></Card>
          </GridItem>
          <GridItem>
            <Card><CardHeader><CardTitle>Access</CardTitle></CardHeader><CardBody>
              {data.rbs.items.length === 0 ? <span className="sk8s-muted">No role bindings.</span> :
                <DataTable label="Access" rows={data.rbs.items} rowKey={(b: any) => b.metadata.name}
                  cols={[{ title: "Binding", sort: (b: any) => b.metadata.name, cell: (b: any) => <a href={`#/r/rolebindings/${name}/${b.metadata.name}`}>{b.metadata.name}</a> },
                    { title: "Role", sort: (b: any) => b.roleRef.name, cell: (b: any) => <Label isCompact color="blue">{b.roleRef.name}</Label> },
                    { title: "Subjects", cell: (b: any) => subjectList(b).map((s) => <div key={s}>{s}</div>) }]} />}
            </CardBody></Card>
          </GridItem>
        </Grid>
      </Section>
    </>
  );
}
