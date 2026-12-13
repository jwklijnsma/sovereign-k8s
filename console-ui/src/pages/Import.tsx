import { useState } from "react";
import { Alert, Button, TextArea } from "@patternfly/react-core";
import * as yaml from "js-yaml";
import { k8s } from "../api";
import { listPath, resolveKind } from "../resources";
import { useApp } from "../state";
import { go, enc } from "../router";
import { PageHeader, ProjectSelect, Section } from "../components/Layout";

// The example uses a generic private range; change it to your own network.
const NODEPOOL = { apiVersion: "sk8s.io/v1alpha1", kind: "NodePool", metadata: { name: "workers-large" },
  spec: { replicas: 0, autoscaling: { enabled: true, minReplicas: 0, maxReplicas: 3 },
    template: { templateVMID: 9000, templateNode: "pve1", cores: 8, memoryMiB: 16384, diskSize: "60G",
      network: { cidr: "192.168.1.0/24", gateway: "192.168.1.1", rangeStart: "192.168.1.200", rangeEnd: "192.168.1.219", nameservers: ["192.168.1.1"] },
      labels: { "node.sk8s.io/size": "large" } } } };

export function Import({ template, example }: { template?: string | null; example?: string | null }) {
  const { ns, toast } = useApp();
  const [text, setText] = useState(() => {
    if (template === "nodepool") return yaml.dump(NODEPOOL);
    if (example) { try { return yaml.dump(JSON.parse(decodeURIComponent(escape(atob(example))))); } catch { /* ignore a broken link */ } }
    return "";
  });
  const [err, setErr] = useState("");
  const [busy, setBusy] = useState(false);
  const create = async () => {
    setBusy(true); setErr("");
    try {
      const docs = (yaml.loadAll(text) as any[]).filter(Boolean);
      if (!docs.length) throw new Error("Paste at least one object.");
      for (const o of docs) {
        const r = await resolveKind(o.apiVersion, o.kind);
        if (!r) throw new Error(`Unsupported kind ${o.apiVersion}/${o.kind}`);
        const target = r.ns ? o.metadata?.namespace || ns : "";
        if (r.ns && !target) throw new Error(`${o.kind} ${o.metadata?.name}: choose a project or set metadata.namespace`);
        await k8s(listPath(r, target), { method: "POST", body: o });
        toast(`${o.kind} ${o.metadata.name} created`);
        if (docs.length === 1) go(`#/r/${r.key}/${enc(target)}/${encodeURIComponent(o.metadata.name)}`);
      }
    } catch (e: any) { setErr(e.message); }
    setBusy(false);
  };
  return (
    <>
      <PageHeader title="Import YAML" description="Paste one or more objects, separated by ---. Images must come from the cluster registry." actions={<ProjectSelect allowAll={false} />} />
      <Section fill>
        {err && <Alert isInline variant="danger" title="Could not create" className="pf-v6-u-mb-md">{err}</Alert>}
        <TextArea aria-label="YAML" className="sk8s-yaml" value={text} onChange={(_e, v) => setText(v)} spellCheck={false} resizeOrientation="vertical"
          placeholder={"apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: example\n…"} />
        <div className="sk8s-actions">
          <Button onClick={create} isLoading={busy} isDisabled={busy || !text.trim()}>Create</Button>
          <Button variant="link" onClick={() => history.back()}>Cancel</Button>
        </div>
      </Section>
    </>
  );
}
