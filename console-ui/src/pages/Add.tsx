import { useState } from "react";
import {
  ActionGroup, Alert, Button, Card, CardBody, Form, FormGroup, FormHelperText, FormSection, Grid, GridItem, HelperText, HelperTextItem,
  NumberInput, Switch, TextInput,
} from "@patternfly/react-core";
import { k8s } from "../api";
import { useApp } from "../state";
import { go } from "../router";
import { PageHeader, ProjectSelect, Section } from "../components/Layout";

const DNS = /^[a-z0-9]([-a-z0-9]*[a-z0-9])?$/;

export function Add() {
  const { ns, config, toast } = useApp();
  const [image, setImage] = useState("");
  const [name, setName] = useState("");
  const [port, setPort] = useState(8080);
  const [replicas, setReplicas] = useState(1);
  const [route, setRoute] = useState(true);
  const [err, setErr] = useState("");
  const [busy, setBusy] = useState(false);
  const host = `${name || "<name>"}-${ns || "<project>"}.${config.appsDomain || "apps.local"}`;
  const badName = name !== "" && !DNS.test(name);
  // Suggest a name from the image: registry/library/web-app:1.0 -> web-app
  const onImage = (v: string) => {
    setImage(v);
    if (!name || name === guess(image)) setName(guess(v));
  };

  const deploy = async () => {
    setBusy(true); setErr("");
    try {
      if (!ns) throw new Error("Choose a project first.");
      const labels = { app: name, "app.kubernetes.io/name": name };
      const sec = { allowPrivilegeEscalation: false, capabilities: { drop: ["ALL"] }, runAsNonRoot: true, seccompProfile: { type: "RuntimeDefault" } };
      await k8s(`/apis/apps/v1/namespaces/${ns}/deployments`, { method: "POST", body: { apiVersion: "apps/v1", kind: "Deployment",
        metadata: { name, labels }, spec: { replicas, selector: { matchLabels: { app: name } }, template: { metadata: { labels },
          spec: { containers: [{ name, image, ports: [{ containerPort: port }], securityContext: sec,
            resources: { requests: { cpu: "100m", memory: "128Mi" }, limits: { memory: "512Mi" } } }] } } } } });
      await k8s(`/api/v1/namespaces/${ns}/services`, { method: "POST", body: { apiVersion: "v1", kind: "Service",
        metadata: { name, labels }, spec: { selector: { app: name }, ports: [{ name: "http", port, targetPort: port }] } } });
      if (route) {
        await k8s(`/apis/networking.k8s.io/v1/namespaces/${ns}/ingresses`, { method: "POST", body: { apiVersion: "networking.k8s.io/v1", kind: "Ingress",
          metadata: { name, labels }, spec: { rules: [{ host, http: { paths: [{ path: "/", pathType: "Prefix", backend: { service: { name, port: { number: port } } } }] } }], tls: [{ hosts: [host] }] } } });
      }
      toast(`${name} deployed`);
      go("#/topology");
    } catch (e: any) { setErr(e.message); setBusy(false); }
  };

  return (
    <>
      <PageHeader title="Deploy image" description="Run a container image from the cluster registry, with a service and an HTTPS route." actions={<ProjectSelect allowAll={false} />} />
      <Section fill>
        <Grid hasGutter>
          <GridItem xl={7} lg={9}>
            <Card><CardBody>
              <Form onSubmit={(e) => { e.preventDefault(); deploy(); }}>
                {err && <Alert isInline variant="danger" title="Could not deploy">{err}</Alert>}
                <FormSection title="Image" titleElement="h2">
                  <FormGroup label="Image name" isRequired fieldId="d-image">
                    <TextInput id="d-image" className="sk8s-mono" value={image} onChange={(_e, v) => onImage(v)} autoFocus
                      placeholder={`${config.registry || "registry.example:5000"}/library/app:1.0`} />
                    <FormHelperText><HelperText><HelperTextItem>Only images in the cluster registry run here: built in Europe, signed, and checked on import.</HelperTextItem></HelperText></FormHelperText>
                  </FormGroup>
                </FormSection>
                <FormSection title="General" titleElement="h2">
                  <FormGroup label="Name" isRequired fieldId="d-name">
                    <TextInput id="d-name" value={name} onChange={(_e, v) => setName(v)} validated={badName ? "error" : "default"} />
                    <FormHelperText><HelperText><HelperTextItem variant={badName ? "error" : "default"}>Used for the deployment, service and route. Lower-case letters, digits and '-'.</HelperTextItem></HelperText></FormHelperText>
                  </FormGroup>
                  <Grid hasGutter>
                    <GridItem md={6}><FormGroup label="Container port" fieldId="d-port">
                      <NumberInput id="d-port" value={port} min={1} max={65535} onMinus={() => setPort(Math.max(1, port - 1))} onPlus={() => setPort(Math.min(65535, port + 1))}
                        onChange={(e) => setPort(Math.max(1, Math.min(65535, Number((e.target as HTMLInputElement).value) || 1)))} widthChars={6} />
                    </FormGroup></GridItem>
                    <GridItem md={6}><FormGroup label="Pods" fieldId="d-rep">
                      <NumberInput id="d-rep" value={replicas} min={0} max={50} onMinus={() => setReplicas(Math.max(0, replicas - 1))} onPlus={() => setReplicas(Math.min(50, replicas + 1))}
                        onChange={(e) => setReplicas(Math.max(0, Math.min(50, Number((e.target as HTMLInputElement).value) || 0)))} />
                    </FormGroup></GridItem>
                  </Grid>
                </FormSection>
                <FormSection title="Routing" titleElement="h2">
                  <FormGroup fieldId="d-route">
                    <Switch id="d-route" label="Create a route to the application" isChecked={route} onChange={(_e, v) => setRoute(v)} />
                    {route && <FormHelperText><HelperText><HelperTextItem>Reachable at <span className="sk8s-mono">https://{host}</span></HelperTextItem></HelperText></FormHelperText>}
                  </FormGroup>
                </FormSection>
                <ActionGroup>
                  <Button type="submit" isLoading={busy} isDisabled={busy || !ns || !image || !name || badName}>Create</Button>
                  <Button variant="link" onClick={() => history.back()}>Cancel</Button>
                </ActionGroup>
              </Form>
            </CardBody></Card>
          </GridItem>
        </Grid>
      </Section>
    </>
  );
}

function guess(image: string) {
  const last = image.split("/").pop() || "";
  const n = last.split(/[:@]/)[0].toLowerCase().replace(/[^a-z0-9-]/g, "-").replace(/^-+|-+$/g, "");
  return n.slice(0, 50);
}
