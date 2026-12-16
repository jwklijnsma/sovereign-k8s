import { useEffect, useState } from "react";
import { Button, SearchInput, Toolbar, ToolbarContent, ToolbarGroup, ToolbarItem } from "@patternfly/react-core";
import { k8s, mergePatch } from "../api";
import { useLoad } from "../hooks";
import { resource, listPath, objPath, type Res } from "../resources";
import { useApp } from "../state";
import { age } from "../util";
import { go, enc } from "../router";
import { DataTable, type Col } from "../components/DataTable";
import { Empty, Loading, PageHeader, ProjectSelect, Section } from "../components/Layout";
import { ConfirmModal, GrantAccessModal, ReplaceNodesModal } from "../components/Modals";
import { ResourceIcon } from "../components/ResourceIcon";

export function deleteObject(r: Res, o: any, modal: (n: any) => void, toast: (t: string) => void, after: () => void) {
  modal(<ConfirmModal title={`Delete ${r.kind}?`} body={<>Delete {r.kind} <b>{o.metadata.name}</b>{o.metadata.namespace ? <> in project <b>{o.metadata.namespace}</b></> : null}?</>}
    onConfirm={async () => {
      await k8s(objPath(r, o.metadata.namespace || "", o.metadata.name), { method: "DELETE" });
      toast(`${r.kind} ${o.metadata.name} deleted`);
      after();
    }} />);
}

export function ResourceList({ rkey, initialQuery }: { rkey: string; initialQuery: string }) {
  const r = resource(rkey)!;
  const { ns, modal, toast } = useApp();
  const [q, setQ] = useState(initialQuery);
  useEffect(() => setQ(initialQuery), [rkey, initialQuery]);
  const { data, error, loading, reload } = useLoad(() => k8s(listPath(r, ns)), [rkey, ns], 10000);
  if (!r) return <Section><Empty kind="error" title="Unknown resource" body={rkey} /></Section>;

  const scoped = r.ns && ns;
  const items: any[] = (data?.items || []).filter((o: any) => !q || o.metadata.name.includes(q));
  const href = (o: any) => `#/r/${rkey}/${enc(o.metadata.namespace)}/${encodeURIComponent(o.metadata.name)}`;
  const cols: Col<any>[] = [
    { title: "Name", width: 25, sort: (o) => o.metadata.name, cell: (o) => <span className="sk8s-name"><ResourceIcon kind={r.kind} abbr={r.abbr} /><a href={href(o)}>{o.metadata.name}</a></span> },
    ...(r.ns && !ns ? [{ title: "Project", sort: (o: any) => o.metadata.namespace, cell: (o: any) => <a href={`#/project/${o.metadata.namespace}`}>{o.metadata.namespace}</a> }] : []),
    ...r.cols,
    { title: "Created", sort: (o) => -new Date(o.metadata.creationTimestamp).getTime(), cell: (o) => age(o.metadata.creationTimestamp) },
  ];

  const why = error?.status === 404 && (r.calico || r.cilium)
    ? { t: `${r.calico ? "Calico" : "Cilium"} is not installed`, b: "This cluster uses another network plugin (cni.plugin in cluster.yml)." }
    : error?.status === 404 && r.metallb ? { t: "MetalLB is not installed", b: "This cluster has no MetalLB (metallb.enabled in cluster.yml)." }
    : error?.status === 404 && r.gitops ? { t: `${r.g === "argoproj.io" ? "Argo CD" : "Flux"} is not installed`, b: "This cluster uses another GitOps provider, or none (gitops.provider in cluster.yml)." }
    : error?.status === 403 ? { t: "Restricted access", b: `You don't have access to ${r.title}${scoped ? ` in ${ns}` : ""}.` }
    : error ? { t: `Could not load ${r.title}`, b: error.message } : null;

  const createBtn = rkey === "rolebindings" && ns ? <Button onClick={() => modal(<GrantAccessModal ns={ns} onDone={reload} />)}>Grant access</Button>
    : rkey === "nodes" ? <Button variant="secondary" isDisabled={!data?.items?.length} onClick={() => modal(<ReplaceNodesModal all={data.items} nodes={data.items} />)}>Replace nodes</Button>
    : rkey === "nodereplacements" ? <Button onClick={() => go("#/r/nodes")}>Replace a node</Button>
    : rkey === "nodepools" ? <Button onClick={() => go("#/import?template=nodepool")}>Create NodePool</Button>
    : <Button onClick={() => go("#/import")}>Create {r.kind}</Button>;

  return (
    <>
      <PageHeader title={r.title} actions={createBtn} />
      <Section fill>
        <Toolbar>
          <ToolbarContent>
            {r.ns && <ToolbarItem><ProjectSelect /></ToolbarItem>}
            <ToolbarItem><SearchInput aria-label="Filter by name" placeholder="Filter by name" value={q} onChange={(_e, v) => setQ(v)} onClear={() => setQ("")} /></ToolbarItem>
            {data && <ToolbarGroup align={{ default: "alignEnd" }}><ToolbarItem><span className="sk8s-muted">{items.length} {items.length === 1 ? "item" : "items"}</span></ToolbarItem></ToolbarGroup>}
          </ToolbarContent>
        </Toolbar>
        {why ? <Empty kind={error?.status === 403 ? "denied" : error?.status === 404 ? "empty" : "error"} title={why.t} body={why.b} />
          : !data && loading ? <Loading />
          : items.length === 0 ? <Empty title={`No ${r.title} found`} body={q ? `Nothing matches "${q}".` : scoped ? `There are no ${r.title} in ${ns}.` : undefined} />
          : <DataTable label={r.title} cols={cols} rows={items} rowKey={(o) => o.metadata.uid || o.metadata.namespace + "/" + o.metadata.name}
              actions={(o) => [
                { title: "Edit YAML", onClick: () => go(href(o) + "/yaml") },
                ...(rkey === "pods" ? [{ title: "View logs", onClick: () => go(href(o) + "/logs") }] : []),
                ...(rkey === "nodes" ? [{ title: "Replace node", onClick: () => modal(<ReplaceNodesModal all={data.items} nodes={[o]} />) }] : []),
                // Nothing is retried on the installer host by itself; for the autoscaler this skips the wait.
                ...(rkey === "nodereplacements" && o.status?.phase === "Failed" ? [{ title: "Retry", onClick: async () => {
                  try {
                    await k8s(objPath(r, "", o.metadata.name) + "/status", mergePatch({ status: { phase: "Pending", message: "Retry asked from the console", lastAttempt: null } }));
                    toast(`Retrying ${o.spec?.nodeName}`); reload();
                  } catch (e: any) { toast(e.message, "danger"); }
                } }] : []),
                { isSeparator: true },
                { title: `Delete ${r.kind}`, isDanger: true, onClick: () => deleteObject(r, o, modal, toast, reload) },
              ]} />}
      </Section>
    </>
  );
}
