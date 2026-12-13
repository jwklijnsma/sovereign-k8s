import { Button, Card, CardBody, CardHeader, CardTitle, Label, LabelGroup, Toolbar, ToolbarContent, ToolbarItem } from "@patternfly/react-core";
import { UserIcon, UsersIcon } from "@patternfly/react-icons";
import { k8s } from "../api";
import { useLoad } from "../hooks";
import { R } from "../resources";
import { useApp } from "../state";
import { subjectList } from "../util";
import { DataTable } from "../components/DataTable";
import { Empty, Loading, PageHeader, ProjectSelect, Section } from "../components/Layout";
import { GrantAccessModal } from "../components/Modals";
import { deleteObject } from "./ResourceList";

type Who = { kind: string; name: string; roles: { role: string; scope: string }[] };

export function Access({ projectOnly }: { projectOnly: boolean }) {
  const { ns, modal, toast } = useApp();
  const { data, reload } = useLoad(async () => {
    const [rbs, crbs] = await Promise.all([
      k8s(ns ? `/apis/rbac.authorization.k8s.io/v1/namespaces/${ns}/rolebindings` : "/apis/rbac.authorization.k8s.io/v1/rolebindings").catch(() => ({ items: [] })),
      projectOnly ? { items: [] } : k8s("/apis/rbac.authorization.k8s.io/v1/clusterrolebindings").catch(() => ({ items: [] }))]);
    return { rbs: rbs.items as any[], crbs: crbs.items as any[] };
  }, [ns, projectOnly], 15000);

  const who: Record<string, Who> = {};
  const add = (b: any, scope: string) => (b.subjects || []).filter((s: any) => s.kind !== "ServiceAccount" && !s.name.startsWith("system:")).forEach((s: any) => {
    (who[s.kind + ":" + s.name] ||= { kind: s.kind, name: s.name, roles: [] }).roles.push({ role: b.roleRef.name, scope });
  });
  data?.rbs.forEach((b) => add(b, b.metadata.namespace));
  data?.crbs.forEach((b) => add(b, "cluster"));
  const people = Object.values(who);
  const grant = ns ? <Button onClick={() => modal(<GrantAccessModal ns={ns} onDone={reload} />)}>Grant access</Button> : undefined;

  return (
    <>
      <PageHeader title={projectOnly ? "Project access" : "Users & Groups"} actions={grant}
        description="Users and groups come from the identity provider (Dex: local users, LDAP, Keycloak or Authentik). Access is plain Kubernetes RBAC." />
      <Section fill>
        <Toolbar><ToolbarContent><ToolbarItem><ProjectSelect allowAll={!projectOnly} /></ToolbarItem></ToolbarContent></Toolbar>
        {!data ? <Loading /> : (
          <>
            <Card className="pf-v6-u-mb-md"><CardHeader><CardTitle>Who has access</CardTitle></CardHeader><CardBody>
              {people.length === 0 ? <Empty title="No users or groups" body="No user or group bindings here yet." actions={grant} /> :
                <DataTable<Who> label="Users and groups" rows={people} rowKey={(w) => w.kind + w.name} cols={[
                  { title: "Name", sort: (w) => w.name, width: 30, cell: (w) => <span className="sk8s-name">{w.kind === "Group" ? <UsersIcon /> : <UserIcon />} {w.name}</span> },
                  { title: "Kind", sort: (w) => w.kind, cell: (w) => w.kind },
                  { title: "Roles", cell: (w) => <LabelGroup numLabels={5}>{w.roles.map((r, i) => <Label key={i} isCompact color={r.scope === "cluster" ? "purple" : "blue"}>{r.role} · {r.scope}</Label>)}</LabelGroup> },
                ]} />}
            </CardBody></Card>
            <Card><CardHeader><CardTitle>Role bindings{ns ? ` in ${ns}` : ""}</CardTitle></CardHeader><CardBody>
              {data.rbs.length === 0 ? <span className="sk8s-muted">No role bindings.</span> :
                <DataTable label="Role bindings" rows={data.rbs} rowKey={(b: any) => b.metadata.uid} cols={[
                  { title: "Name", sort: (b: any) => b.metadata.name, cell: (b: any) => <a href={`#/r/rolebindings/${b.metadata.namespace}/${b.metadata.name}`}>{b.metadata.name}</a> },
                  { title: "Project", sort: (b: any) => b.metadata.namespace, cell: (b: any) => b.metadata.namespace },
                  { title: "Role", sort: (b: any) => b.roleRef.name, cell: (b: any) => <Label isCompact color="blue">{b.roleRef.name}</Label> },
                  { title: "Subjects", cell: (b: any) => subjectList(b).map((s) => <div key={s}>{s}</div>) },
                ]} actions={(b: any) => [{ title: "Remove access", isDanger: true, onClick: () => deleteObject(R.rolebindings, b, modal, toast, reload) }]} />}
            </CardBody></Card>
          </>
        )}
      </Section>
    </>
  );
}
