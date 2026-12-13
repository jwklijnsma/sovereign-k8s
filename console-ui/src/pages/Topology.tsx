import { Button, Card, CardBody, CardFooter, CardHeader, CardTitle, Gallery, Label, LabelGroup, Toolbar, ToolbarContent, ToolbarItem } from "@patternfly/react-core";
import { ExternalLinkAltIcon } from "@patternfly/react-icons";
import { k8s } from "../api";
import { useLoad } from "../hooks";
import { useApp } from "../state";
import { go } from "../router";
import { Empty, Loading, PageHeader, ProjectSelect, Section } from "../components/Layout";
import { StatusLabel } from "../components/Status";
import { ResourceIcon } from "../components/ResourceIcon";

// Pod ring: one arc per desired pod, filled when the pod is ready.
function PodRing({ ready, want }: { ready: number; want: number }) {
  const n = Math.max(want, 1);
  const r = 26, c = 2 * Math.PI * r, gap = n > 1 ? 4 : 0, seg = c / n - gap;
  return (
    <svg viewBox="0 0 64 64" width="64" height="64" className="sk8s-ring" role="img" aria-label={`${ready} of ${want} pods ready`}>
      {Array.from({ length: n }, (_, i) => (
        <circle key={i} cx="32" cy="32" r={r} fill="none" strokeWidth="7" transform="rotate(-90 32 32)"
          className={want === 0 ? "sk8s-ring-idle" : i < ready ? "sk8s-ring-ok" : "sk8s-ring-wait"}
          strokeDasharray={`${seg} ${c - seg}`} strokeDashoffset={-i * (seg + gap)} />
      ))}
      <text x="32" y="37" textAnchor="middle" className="sk8s-ring-text">{want}</text>
    </svg>
  );
}

export function Topology() {
  const { ns } = useApp();
  const { data } = useLoad(async () => {
    if (!ns) return null;
    const [deps, svcs, ings] = await Promise.all(["/apis/apps/v1", "/api/v1", "/apis/networking.k8s.io/v1"].map((b, i) =>
      k8s(`${b}/namespaces/${ns}/${["deployments", "services", "ingresses"][i]}`).catch(() => ({ items: [] }))));
    return { deps: deps.items as any[], svcs: svcs.items as any[], ings: ings.items as any[] };
  }, [ns], 10000);
  const add = <Button onClick={() => go("#/add")}>Deploy image</Button>;
  return (
    <>
      <PageHeader title="Topology" actions={ns ? add : undefined} />
      <Section fill>
        <Toolbar><ToolbarContent><ToolbarItem><ProjectSelect allowAll={false} /></ToolbarItem></ToolbarContent></Toolbar>
        {!ns ? <Empty title="Choose a project" body="Topology shows the applications in one project." />
          : !data ? <Loading />
          : data.deps.length === 0 ? <Empty title="Nothing deployed yet" body="Deploy an image from the cluster registry to see it here." actions={add} />
          : (
            <Gallery hasGutter minWidths={{ default: "260px" }}>
              {data.deps.map((d) => {
                const sel = d.spec.selector.matchLabels || {};
                const svcs = data.svcs.filter((x) => x.spec.selector && Object.entries(x.spec.selector).every(([k, v]) => sel[k] === v));
                const hosts = data.ings.filter((i) => (i.spec.rules || []).some((r: any) => (r.http?.paths || []).some((p: any) => svcs.some((x) => x.metadata.name === p.backend?.service?.name))))
                  .flatMap((i) => (i.spec.rules || []).map((r: any) => (i.spec.tls?.length ? "https://" : "http://") + r.host));
                const ready = d.status?.readyReplicas || 0;
                return (
                  <Card key={d.metadata.uid} isCompact className="sk8s-topo">
                    <CardHeader actions={{ actions: hosts[0] ? <Button component="a" href={hosts[0]} target="_blank" rel="noopener noreferrer" variant="plain" aria-label="Open URL" icon={<ExternalLinkAltIcon />} /> : null, hasNoOffset: true }}>
                      <CardTitle><ResourceIcon kind="Deployment" abbr="D" /><a href={`#/r/deployments/${ns}/${d.metadata.name}`}>{d.metadata.name}</a></CardTitle>
                    </CardHeader>
                    <CardBody className="sk8s-topo-body">
                      <PodRing ready={ready} want={d.spec.replicas} />
                      <div>
                        <StatusLabel status={ready >= d.spec.replicas ? "Available" : "Progressing"} />
                        <div className="sk8s-muted sk8s-small pf-v6-u-mt-xs">{ready} of {d.spec.replicas} pods</div>
                        <div className="sk8s-mono sk8s-small sk8s-break">{d.spec.template.spec.containers[0].image}</div>
                      </div>
                    </CardBody>
                    {(svcs.length > 0 || hosts.length > 0) && (
                      <CardFooter>
                        <LabelGroup>
                          {svcs.map((s) => <Label key={s.metadata.name} isCompact icon={<ResourceIcon kind="Service" abbr="S" />} href={`#/r/services/${ns}/${s.metadata.name}`}>{s.metadata.name}</Label>)}
                          {hosts.map((h) => <Label key={h} isCompact color="blue" href={h}>{h.replace(/^https?:\/\//, "")}</Label>)}
                        </LabelGroup>
                      </CardFooter>
                    )}
                  </Card>
                );
              })}
            </Gallery>
          )}
      </Section>
    </>
  );
}
