import { useState, type FormEvent, type ReactNode } from "react";
import {
  Alert, Button, ClipboardCopy, Form, FormGroup, FormHelperText, FormSelect, FormSelectOption, HelperText, HelperTextItem,
  Modal, ModalBody, ModalFooter, ModalHeader, NumberInput, Switch, TextArea, TextInput, ToggleGroup, ToggleGroupItem,
} from "@patternfly/react-core";
import { api, k8s, mergePatch, type Project } from "../api";
import { useApp } from "../state";
import { go } from "../router";
import { useLoad } from "../hooks";
import { machineAgentView, nodeOSName, replaceBatch, type MachineAgent } from "../util";

const DNS = /^[a-z0-9]([-a-z0-9]*[a-z0-9])?$/;

// FormModal: one dialog shape for every form — submit runs, errors show inline.
function FormModal({ title, description, submitLabel = "Save", danger, children, onSubmit, valid = true }: {
  title: string; description?: ReactNode; submitLabel?: string; danger?: boolean; children?: ReactNode;
  onSubmit: () => Promise<void>; valid?: boolean;
}) {
  const { closeModal } = useApp();
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState("");
  const submit = async (e?: FormEvent) => {
    e?.preventDefault();
    setBusy(true); setErr("");
    try { await onSubmit(); closeModal(); } catch (x: any) { setErr(x.message); setBusy(false); }
  };
  return (
    <Modal isOpen onClose={closeModal} variant="small" aria-labelledby="sk8s-modal-title">
      <ModalHeader title={title} labelId="sk8s-modal-title" titleIconVariant={danger ? "warning" : undefined} description={danger ? undefined : description} />
      <ModalBody>
        {danger && description}
        {children && <Form id="sk8s-modal-form" onSubmit={submit}>{children}</Form>}
        {err && <Alert isInline variant="danger" title={err} className="pf-v6-u-mt-md" />}
      </ModalBody>
      <ModalFooter>
        <Button variant={danger ? "danger" : "primary"} onClick={() => submit()} isLoading={busy} isDisabled={busy || !valid}>{submitLabel}</Button>
        <Button variant="link" onClick={closeModal}>Cancel</Button>
      </ModalFooter>
    </Modal>
  );
}

export function ConfirmModal({ title, body, action = "Delete", onConfirm }: { title: string; body: ReactNode; action?: string; onConfirm: () => Promise<void> }) {
  return <FormModal title={title} description={body} submitLabel={action} danger onSubmit={onConfirm} />;
}

export function CreateProjectModal() {
  const { toast, setNs, reloadProjects } = useApp();
  const [name, setName] = useState("");
  const [displayName, setDisplayName] = useState("");
  const [description, setDescription] = useState("");
  const bad = name !== "" && (!DNS.test(name) || name.length > 63);
  return (
    <FormModal title="Create Project" submitLabel="Create" valid={name !== "" && !bad}
      description="A project is a namespace with its own access, quota and network isolation."
      onSubmit={async () => {
        const p = await api<Project>("/api/projects", { method: "POST", body: { name, displayName, description } });
        toast(`Project ${p.name} created`);
        await reloadProjects();
        setNs(p.name);
        go(`#/project/${p.name}`);
      }}>
      <FormGroup label="Name" isRequired fieldId="p-name">
        <TextInput id="p-name" value={name} onChange={(_e, v) => setName(v)} validated={bad ? "error" : "default"} autoFocus placeholder="my-project" />
        <FormHelperText><HelperText><HelperTextItem variant={bad ? "error" : "default"}>Lower-case letters, digits and '-'; at most 63 characters.</HelperTextItem></HelperText></FormHelperText>
      </FormGroup>
      <FormGroup label="Display name" fieldId="p-dn"><TextInput id="p-dn" value={displayName} onChange={(_e, v) => setDisplayName(v)} /></FormGroup>
      <FormGroup label="Description" fieldId="p-desc"><TextArea id="p-desc" value={description} onChange={(_e, v) => setDescription(v)} rows={3} resizeOrientation="vertical" /></FormGroup>
    </FormModal>
  );
}

const ROLES = [
  { value: "admin", label: "Admin", help: "Everything in the project, including who has access." },
  { value: "edit", label: "Edit", help: "Create and change workloads; no access management." },
  { value: "view", label: "View", help: "Read only; secrets stay hidden." },
];

export function GrantAccessModal({ ns, onDone }: { ns: string; onDone?: () => void }) {
  const { toast } = useApp();
  const [kind, setKind] = useState("User");
  const [name, setName] = useState("");
  const [role, setRole] = useState("view");
  return (
    <FormModal title={`Grant access to ${ns}`} submitLabel="Grant access" valid={name.trim() !== ""}
      onSubmit={async () => {
        const n = name.trim();
        const subj = kind === "ServiceAccount" ? { kind, name: n, namespace: ns } : { kind, name: n, apiGroup: "rbac.authorization.k8s.io" };
        await k8s(`/apis/rbac.authorization.k8s.io/v1/namespaces/${ns}/rolebindings`, { method: "POST", body: {
          apiVersion: "rbac.authorization.k8s.io/v1", kind: "RoleBinding",
          metadata: { generateName: `${role}-`, namespace: ns },
          roleRef: { apiGroup: "rbac.authorization.k8s.io", kind: "ClusterRole", name: role }, subjects: [subj] } });
        toast(`${kind} ${n} is now ${role} in ${ns}`);
        onDone?.();
      }}>
      <FormGroup label="Subject" fieldId="g-kind" role="radiogroup">
        <ToggleGroup aria-label="Subject kind">
          {["User", "Group", "ServiceAccount"].map((k) => <ToggleGroupItem key={k} text={k === "ServiceAccount" ? "Service account" : k} isSelected={kind === k} onChange={() => setKind(k)} />)}
        </ToggleGroup>
      </FormGroup>
      <FormGroup label="Name" isRequired fieldId="g-name">
        <TextInput id="g-name" value={name} onChange={(_e, v) => setName(v)} autoFocus
          placeholder={kind === "User" ? "user@example.eu" : kind === "Group" ? "developers" : "deployer"} />
        <FormHelperText><HelperText><HelperTextItem>{kind === "ServiceAccount" ? `A service account in ${ns}.` : "As the identity provider sends it (e-mail address or group name)."}</HelperTextItem></HelperText></FormHelperText>
      </FormGroup>
      <FormGroup label="Role" fieldId="g-role">
        <FormSelect id="g-role" value={role} onChange={(_e, v) => setRole(v)}>
          {ROLES.map((r) => <FormSelectOption key={r.value} value={r.value} label={`${r.label} — ${r.help}`} />)}
        </FormSelect>
      </FormGroup>
    </FormModal>
  );
}

export function AutoscalingModal({ pool, onDone }: { pool: any; onDone?: () => void }) {
  const { toast } = useApp();
  const as = pool.spec.autoscaling || {};
  const [enabled, setEnabled] = useState(!!as.enabled);
  const [min, setMin] = useState<number>(as.minReplicas ?? 0);
  const [max, setMax] = useState<number>(as.maxReplicas ?? 3);
  const num = (v: string | number) => Math.max(0, Math.min(100, Number(v) || 0));
  return (
    <FormModal title={`Autoscaling for ${pool.metadata.name}`} valid={max >= min}
      onSubmit={async () => {
        await k8s(`/apis/sk8s.io/v1alpha1/nodepools/${pool.metadata.name}`, mergePatch({ spec: { autoscaling: { enabled, minReplicas: min, maxReplicas: max } } }));
        toast("Autoscaling saved");
        onDone?.();
      }}>
      <FormGroup fieldId="a-on">
        <Switch id="a-on" label="Scale machines automatically" isChecked={enabled} onChange={(_e, v) => setEnabled(v)} />
        <FormHelperText><HelperText><HelperTextItem>Adds workers when pods can't be scheduled; removes idle workers after 10 minutes.</HelperTextItem></HelperText></FormHelperText>
      </FormGroup>
      <FormGroup label="Minimum machines" fieldId="a-min">
        <NumberInput id="a-min" value={min} min={0} onMinus={() => setMin(num(min - 1))} onPlus={() => setMin(num(min + 1))}
          onChange={(e) => setMin(num((e.target as HTMLInputElement).value))} isDisabled={!enabled} />
      </FormGroup>
      <FormGroup label="Maximum machines" fieldId="a-max">
        <NumberInput id="a-max" value={max} min={0} onMinus={() => setMax(num(max - 1))} onPlus={() => setMax(num(max + 1))}
          onChange={(e) => setMax(num((e.target as HTMLInputElement).value))} isDisabled={!enabled} validated={max < min ? "error" : "default"} />
        {max < min && <FormHelperText><HelperText><HelperTextItem variant="error">The maximum must be at least the minimum.</HelperTextItem></HelperText></FormHelperText>}
      </FormGroup>
    </FormModal>
  );
}

export function LoginCommandModal({ cmd, expiry }: { cmd: string; expiry: string }) {
  const { closeModal } = useApp();
  return (
    <Modal isOpen onClose={closeModal} variant="medium" aria-labelledby="sk8s-login-title">
      <ModalHeader title="Log in with kubectl" labelId="sk8s-login-title" description={`Your token is valid until ${new Date(expiry).toLocaleString()}.`} />
      <ModalBody>
        <ClipboardCopy isCode isReadOnly variant="expansion" hoverTip="Copy" clickTip="Copied">{cmd}</ClipboardCopy>
      </ModalBody>
      <ModalFooter><Button variant="primary" onClick={closeModal}>Close</Button></ModalFooter>
    </Modal>
  );
}

// Update the cluster to a bundle the installer host has imported. Only sets
// ClusterVersion spec.desiredUpdate; the update agent on the installer host
// (./sk8s.sh update-agent) runs the deploy.
export function UpdateClusterModal({ current, update, onDone }: { current: string; update: any; onDone?: () => void }) {
  const { toast } = useApp();
  return (
    <FormModal title={`Update to ${update.version}`} submitLabel="Update"
      description={<>
        <p>From <b>{current}</b> to <b>{update.version}</b>{update.kubernetes && <> (Kubernetes {update.kubernetes})</>}.
          Built in {update.builtIn || "?"}{update.builtAt && <> on {new Date(update.builtAt).toLocaleString()}</>}, signature verified on the installer host.</p>
        <p className="pf-v6-u-mt-sm">The control plane and then the workers are upgraded one node at a time; pods move while a node is drained.
          This takes 15 to 45 minutes. Progress shows on this page.</p>
      </>}
      onSubmit={async () => {
        await k8s("/apis/config.sk8s.io/v1/clusterversions/version",
          mergePatch({ spec: { desiredUpdate: { version: update.version, requestedTime: new Date().toISOString() } } }));
        toast(`Update to ${update.version} requested`, "info");
        onDone?.();
      }} />
  );
}

export const AGENT_CM = "/api/v1/namespaces/sk8s-system/configmaps/sk8s-installer-agent";
const AgentHint = ({ what }: { what: string }) => (
  <Alert isInline variant="warning" className="pf-v6-u-mt-md" title="The agent on the installer host is not reporting">
    {what} Start it there, once:
    <ClipboardCopy isCode isReadOnly hoverTip="Copy" clickTip="Copied" className="pf-v6-u-mt-sm">./sk8s.sh update-agent install</ClipboardCopy>
  </Alert>);

// Replace nodes: each node is made again from the current VM template (a
// newer operating system, newer node software). One NodeReplacement per node,
// carried out one at a time: workers by sk8s-autoscaler, control-plane nodes
// by the agent on the installer host, which has what such a join needs.
export function ReplaceNodesModal({ all, nodes, onDone }: { all: any[]; nodes: any[]; onDone?: () => void }) {
  const { toast, closeModal } = useApp();
  const { data: cm } = useLoad(() => k8s(AGENT_CM).catch(() => null), []);
  const plan = replaceBatch(all, nodes);
  const n = plan.requests.length;
  const kept = plan.kept.length > 0 && (
    <p className="pf-v6-u-mt-md">Not included: control-plane {plan.kept.length === 1 ? "node" : "nodes"} <b>{plan.kept.join(", ")}</b>.
      A control plane of fewer than three nodes cannot give one up; it is replaced by installing the cluster again.</p>);
  if (n === 0) return (
    <Modal isOpen onClose={closeModal} variant="small" aria-labelledby="sk8s-replace-title">
      <ModalHeader title={nodes.length === 1 ? `Replace ${nodes[0].metadata.name}` : "Replace nodes"} labelId="sk8s-replace-title" />
      <ModalBody>{kept || "There are no nodes to replace."}</ModalBody>
      <ModalFooter><Button variant="primary" onClick={closeModal}>Close</Button></ModalFooter>
    </Modal>);
  const list = (l: string[]) => <b>{l.join(", ")}</b>;
  return (
    <FormModal danger title={n === 1 ? `Replace ${plan.requests[0].spec.nodeName}?` : `Replace ${n} nodes?`}
      submitLabel={n === 1 ? "Replace node" : "Replace nodes"}
      description={<>
        <p>{n === 1 ? "The node is" : "The nodes are"} made again from the current VM template{n > 1 && ", one at a time"}: the pods move to other nodes,
          the machine is destroyed and a new one with the same name and address joins the cluster. The next node starts only when the previous one is Ready again.</p>
        {plan.workers.length > 0 && <p className="pf-v6-u-mt-sm">{plan.workers.length === 1 ? "Worker" : "Workers"} {list(plan.workers)}{plan.controlPlane.length > 0 && " first"}.
          Data on a node's own disk (local-path volumes) is lost.</p>}
        {plan.controlPlane.length > 0 && <p className="pf-v6-u-mt-sm">{plan.workers.length > 0 ? "Then control-plane" : "Control-plane"} {plan.controlPlane.length === 1 ? "node" : "nodes"} {list(plan.controlPlane)},
          by the agent on the installer host. etcd is saved first and keeps its majority.</p>}
        {plan.controlPlane.length > 0 && cm !== undefined && machineAgentView(cm).agent !== "ok" &&
          <AgentHint what="The control-plane nodes wait until it runs." />}
        {kept}
      </>}
      onSubmit={async () => {
        for (const r of plan.requests) await k8s("/apis/sk8s.io/v1alpha1/nodereplacements", { method: "POST", body: r });
        toast(n === 1 ? `Replacement of ${plan.requests[0].spec.nodeName} requested` : `Replacement of ${n} nodes requested`, "info");
        onDone?.();
        go("#/r/nodereplacements");
      }} />
  );
}

// Build the node template again from the bundle on the installer host,
// optionally with another operating system that bundle carries. Only writes
// the request (ClusterVersion spec.desiredTemplate); the agent on the
// installer host does the work, and refuses an OS its bundle does not have.
export function RebuildTemplateModal({ agent, onDone }: { agent: MachineAgent; onDone?: () => void }) {
  const { toast } = useApp();
  const [os, setOs] = useState(agent.nodeOS);
  const choice = agent.available.length > 1;
  return (
    <FormModal title="Build a new node template?" submitLabel="Build template"
      description={<>
        <p>The agent on the installer host builds the node template again from its bundle: the operating system image and the node software of that bundle.
          This takes 5 to 15 minutes and does not touch running nodes.</p>
        <p className="pf-v6-u-mt-sm">New NodePool machines use the new template at once. Existing nodes move to it when you replace them (Compute, Nodes, Replace nodes).</p>
      </>}
      onSubmit={async () => {
        const want: Record<string, string> = { requestedTime: new Date().toISOString(), nodeOS: choice ? os : "" };
        await k8s("/apis/config.sk8s.io/v1/clusterversions/version", mergePatch({ spec: { desiredTemplate: want } }));
        toast(choice && os !== agent.nodeOS ? `New node template with ${nodeOSName(agent, os)} requested` : "New node template requested", "info");
        onDone?.();
      }}>
      {choice && <FormGroup label="Operating system of the nodes" fieldId="t-os">
        <FormSelect id="t-os" value={os} onChange={(_e, v) => setOs(v)} aria-label="Operating system of the nodes">
          {agent.available.map((o) => <FormSelectOption key={o.id} value={o.id} label={o.id === agent.nodeOS ? `${o.name} (now)` : o.name} />)}
        </FormSelect>
        <FormHelperText><HelperText><HelperTextItem>The ones the bundle on the installer host carries. Nodes get it when they are replaced; nothing changes in place.</HelperTextItem></HelperText></FormHelperText>
      </FormGroup>}
    </FormModal>
  );
}
export { AgentHint };
