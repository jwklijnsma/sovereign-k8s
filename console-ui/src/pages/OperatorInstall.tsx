import { useState } from "react";
import {
  ActionGroup, Alert, Button, Card, CardBody, Form, FormGroup, FormHelperText, Grid, GridItem, HelperText, HelperTextItem,
  Progress, Radio, TextInput, Title,
} from "@patternfly/react-core";
import { CheckCircleIcon } from "@patternfly/react-icons";
import { api, k8s } from "../api";
import { useLoad } from "../hooks";
import { useApp } from "../state";
import { go } from "../router";
import { Loading, LoadError, PageHeader, Section } from "../components/Layout";
import { OperatorIcon } from "./OperatorHub";

const DNS = /^[a-z0-9]([-a-z0-9]*[a-z0-9])?$/;

export function OperatorInstall({ name }: { name: string }) {
  const { toast, reloadProjects } = useApp();
  const { data: pm, error } = useLoad(() => k8s(`/apis/operators.sk8s.io/v1/packagemanifests/${encodeURIComponent(name)}`), [name]);
  const [channel, setChannel] = useState("");
  const [mode, setMode] = useState<"all" | "own">("all");
  const [ns, setNs] = useState("");
  const [approval, setApproval] = useState<"Automatic" | "Manual">("Automatic");
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState("");
  const [started, setStarted] = useState<{ ns: string } | null>(null);
  if (error) return <><PageHeader title="Install Operator" breadcrumbs={[{ label: "OperatorHub", href: "#/operatorhub" }, { label: name }]} /><Section><LoadError error={error} what={name} /></Section></>;
  if (!pm) return <Loading />;
  const s = pm.status;
  const modes: string[] = s.installModes || ["AllNamespaces"];
  const ch = channel || s.defaultChannel;
  const target = ns || s.suggestedNamespace || `${name}-system`;
  const badNs = !DNS.test(target);
  if (started) return <InstallProgress pkg={s} ns={started.ns} name={name} />;

  const install = async () => {
    setBusy(true); setErr("");
    try {
      // The namespace: a project if the user may create projects, else a plain namespace.
      const exists = await k8s(`/api/v1/namespaces/${target}`).then(() => true, (e) => (e.status === 404 ? false : true));
      if (!exists) {
        await api("/api/projects", { method: "POST", body: { name: target, displayName: s.displayName, description: `Namespace of the ${s.displayName} operator` } })
          .catch(() => k8s("/api/v1/namespaces", { method: "POST", body: { apiVersion: "v1", kind: "Namespace", metadata: { name: target } } }));
        await reloadProjects();
      }
      await k8s(`/apis/operators.sk8s.io/v1/namespaces/${target}/subscriptions`, { method: "POST", body: {
        apiVersion: "operators.sk8s.io/v1", kind: "Subscription", metadata: { name, namespace: target },
        spec: { name, source: s.catalogSource, sourceNamespace: s.catalogSourceNamespace, channel: ch, installPlanApproval: approval,
          ...(mode === "own" ? { targetNamespaces: [target] } : {}) } } });
      toast(`Installing ${s.displayName}`, "info");
      setStarted({ ns: target });
    } catch (e: any) { setErr(e.message); }
    setBusy(false);
  };

  return (
    <>
      <PageHeader title="Install Operator" breadcrumbs={[{ label: "OperatorHub", href: "#/operatorhub" }, { label: s.displayName }]}
        description="Install your operator by subscribing to one of its update channels. The operator is kept up to date with that channel." />
      <Section fill>
        <Grid hasGutter>
          <GridItem lg={8}>
            <Card><CardBody>
              <Form onSubmit={(e) => { e.preventDefault(); install(); }}>
                {err && <Alert isInline variant="danger" title="Could not install">{err}</Alert>}
                <FormGroup label="Update channel" role="radiogroup" isStack fieldId="ch">
                  {(s.channels || []).map((c: any) => <Radio key={c.name} id={`ch-${c.name}`} name="channel" label={c.name} description={`${c.currentCSV} (${c.version})`} isChecked={ch === c.name} onChange={() => setChannel(c.name)} />)}
                </FormGroup>
                <FormGroup label="Installation mode" role="radiogroup" isStack fieldId="mode">
                  <Radio id="mode-all" name="mode" label="All namespaces on the cluster (default)" description="The operator watches every namespace."
                    isChecked={mode === "all"} isDisabled={!modes.includes("AllNamespaces")} onChange={() => setMode("all")} />
                  <Radio id="mode-own" name="mode" label="A specific namespace on the cluster" description="The operator only watches its own namespace."
                    isChecked={mode === "own"} isDisabled={!modes.includes("OwnNamespace")} onChange={() => setMode("own")} />
                </FormGroup>
                <FormGroup label="Installed namespace" isRequired fieldId="ns">
                  <TextInput id="ns" value={target} onChange={(_e, v) => setNs(v)} validated={badNs ? "error" : "default"} />
                  <FormHelperText><HelperText><HelperTextItem variant={badNs ? "error" : "default"}>
                    {s.suggestedNamespace && target === s.suggestedNamespace ? "Operator recommended namespace. It is created if it does not exist." : "It is created if it does not exist."}
                  </HelperTextItem></HelperText></FormHelperText>
                </FormGroup>
                <FormGroup label="Update approval" role="radiogroup" isStack fieldId="approval">
                  <Radio id="ap-auto" name="approval" label="Automatic" description="New versions in the channel are installed as soon as they reach the catalog." isChecked={approval === "Automatic"} onChange={() => setApproval("Automatic")} />
                  <Radio id="ap-manual" name="approval" label="Manual" description="Every install and update waits until an administrator approves it." isChecked={approval === "Manual"} onChange={() => setApproval("Manual")} />
                </FormGroup>
                <ActionGroup>
                  <Button type="submit" isLoading={busy} isDisabled={busy || badNs}>Install</Button>
                  <Button variant="link" onClick={() => history.back()}>Cancel</Button>
                </ActionGroup>
              </Form>
            </CardBody></Card>
          </GridItem>
          <GridItem lg={4}>
            <Card><CardBody>
              <div className="sk8s-center pf-v6-u-mb-md"><OperatorIcon pkg={s} size={72} /></div>
              <Title headingLevel="h2" size="lg" className="pf-v6-u-text-align-center">{s.displayName}</Title>
              <p className="sk8s-muted sk8s-small pf-v6-u-text-align-center pf-v6-u-mb-md">provided by {s.provider?.name}</p>
              <p className="sk8s-small">{s.shortDescription}</p>
              {(s.channels?.find((c: any) => c.name === ch)?.owned || []).length > 0 && <>
                <Title headingLevel="h3" size="md" className="pf-v6-u-mt-md pf-v6-u-mb-sm">Provided APIs</Title>
                <ul className="sk8s-small">{s.channels.find((c: any) => c.name === ch).owned.map((a: any) => <li key={a.name}><b>{a.displayName || a.kind}</b> — {a.description || a.name}</li>)}</ul>
              </>}
            </CardBody></Card>
          </GridItem>
        </Grid>
      </Section>
    </>
  );
}

function InstallProgress({ pkg, ns, name }: { pkg: any; ns: string; name: string }) {
  const { data } = useLoad(async () => {
    const sub = await k8s(`/apis/operators.sk8s.io/v1/namespaces/${ns}/subscriptions/${name}`).catch(() => null);
    const csvName = sub?.status?.installedCSV || sub?.status?.currentCSV;
    const csv = csvName ? await k8s(`/apis/operators.sk8s.io/v1/namespaces/${ns}/clusterserviceversions/${csvName}`).catch(() => null) : null;
    return { sub, csv };
  }, [ns, name], 3000);
  const phase = data?.csv?.status?.phase;
  const pending = data?.sub?.status?.state?.endsWith("Pending");
  const done = phase === "Succeeded";
  const step = done ? 100 : phase === "Installing" ? 66 : data?.csv ? 50 : data?.sub ? 25 : 10;
  return (
    <>
      <PageHeader title="Install Operator" breadcrumbs={[{ label: "OperatorHub", href: "#/operatorhub" }, { label: pkg.displayName }]} />
      <Section fill>
        <Card><CardBody className="sk8s-install-progress">
          <OperatorIcon pkg={pkg} size={72} />
          <Title headingLevel="h2" className="pf-v6-u-mt-md">
            {done ? <><CheckCircleIcon className="sk8s-ok" /> Installed operator: ready for use</> : pending ? "Waiting for approval" : `Installing ${pkg.displayName}…`}
          </Title>
          <p className="sk8s-muted pf-v6-u-mb-md">
            {done ? `${pkg.displayName} runs in ${ns}. Create an instance of one of its APIs to start.`
              : pending ? "This subscription uses manual approval. Approve it on the operator's Subscription tab."
              : data?.csv?.status?.message || data?.sub?.status?.conditions?.slice(-1)[0]?.message || "Creating the operator's objects."}
          </p>
          <Progress value={step} size="sm" aria-label="Install progress" className="sk8s-install-bar" variant={phase === "Failed" ? "danger" : done ? "success" : undefined} />
          <div className="sk8s-actions sk8s-center">
            {data?.csv ? <Button onClick={() => go(`#/operators/${ns}/${data.csv.metadata.name}`)}>View operator</Button>
              : <Button variant="secondary" onClick={() => go("#/operators")}>View installed operators</Button>}
          </div>
        </CardBody></Card>
      </Section>
    </>
  );
}
