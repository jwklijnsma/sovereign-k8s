import { Card, CardBody, CardHeader, CardTitle, DescriptionList, DescriptionListDescription, DescriptionListGroup, DescriptionListTerm, Grid, GridItem, Label, LabelGroup } from "@patternfly/react-core";
import { k8s } from "../api";
import { useLoad } from "../hooks";
import { useApp } from "../state";
import { Loading, PageHeader, Section } from "../components/Layout";
import { EuBadge } from "../components/Shell";

const Row = ({ t, children }: { t: string; children: React.ReactNode }) =>
  <DescriptionListGroup><DescriptionListTerm>{t}</DescriptionListTerm><DescriptionListDescription>{children || "-"}</DescriptionListDescription></DescriptionListGroup>;

export function Settings() {
  const { config, me } = useApp();
  const { data } = useLoad(async () => {
    const [version, vap] = await Promise.all([k8s("/version").catch(() => ({})), k8s("/apis/admissionregistration.k8s.io/v1/validatingadmissionpolicies").catch(() => null)]);
    return { version, vap };
  }, []);
  if (!data) return <Loading />;
  const policies = (data.vap?.items || []).filter((p: any) => p.metadata.name.startsWith("sk8s-"));
  return (
    <>
      <PageHeader title="Cluster settings" />
      <Section fill>
        <Grid hasGutter>
          <GridItem lg={6}>
            <Card isFullHeight><CardHeader><CardTitle>Cluster</CardTitle></CardHeader><CardBody>
              <DescriptionList isHorizontal isCompact>
                <Row t="Name">{config.clusterName}</Row>
                <Row t="Kubernetes">{data.version.gitVersion} ({data.version.platform})</Row>
                <Row t="Console">{config.version}</Row>
                <Row t="API for kubectl"><span className="sk8s-mono sk8s-break">{config.apiURL}</span></Row>
                <Row t="Apps domain"><span className="sk8s-mono">{config.appsDomain && `*.${config.appsDomain}`}</span></Row>
                <Row t="Registry"><span className="sk8s-mono">{config.registry}</span></Row>
                <Row t="Login">{[config.sso && "Single sign-on (Dex)", config.tokenLogin && "API token"].filter(Boolean).join(", ")}</Row>
              </DescriptionList>
            </CardBody></Card>
          </GridItem>
          <GridItem lg={6}>
            <Card isFullHeight><CardHeader><CardTitle>Supply chain</CardTitle></CardHeader><CardBody>
              <DescriptionList isHorizontal isCompact>
                <Row t="Images"><EuBadge /></Row>
                <Row t="Admission policies">{data.vap === null ? <span className="sk8s-muted">Not visible to you</span> :
                  policies.length ? <LabelGroup numLabels={10}>{policies.map((p: any) => <Label key={p.metadata.name} isCompact color="green">{p.metadata.name}</Label>)}</LabelGroup> : "None"}</Row>
                <Row t="You">{me?.username}{me?.isClusterAdmin && <Label isCompact color="purple" className="pf-v6-u-ml-sm">cluster-admin</Label>}</Row>
                <Row t="Your groups">{me?.groups?.length ? <LabelGroup numLabels={6}>{me.groups.map((g) => <Label key={g} isCompact variant="outline">{g}</Label>)}</LabelGroup> : "-"}</Row>
              </DescriptionList>
            </CardBody></Card>
          </GridItem>
        </Grid>
      </Section>
    </>
  );
}
