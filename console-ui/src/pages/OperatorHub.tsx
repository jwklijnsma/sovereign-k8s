import { useMemo, useState } from "react";
import {
  Button, Card, CardBody, CardFooter, CardHeader, CardTitle, Checkbox, Content, DescriptionList, DescriptionListDescription,
  DescriptionListGroup, DescriptionListTerm, Flex, FlexItem, Gallery, Grid, GridItem, Label, Modal, ModalBody, ModalHeader,
  SearchInput, Title, Toolbar, ToolbarContent, ToolbarItem,
} from "@patternfly/react-core";
import { CheckCircleIcon, ExternalLinkAltIcon } from "@patternfly/react-icons";
import { k8s } from "../api";
import { useLoad } from "../hooks";
import { useApp } from "../state";
import { go } from "../router";
import { Empty, Loading, LoadError, PageHeader, Section } from "../components/Layout";
import { Markdown } from "../components/Markdown";

export type Pkg = any;

export function OperatorIcon({ pkg, size = 48 }: { pkg: { icon?: string; displayName?: string }; size?: number }) {
  // Only data: images from the catalog; anything else gets the initials.
  if (pkg.icon?.startsWith("data:image/")) return <img src={pkg.icon} alt="" width={size} height={size} className="sk8s-op-icon" />;
  return <span className="sk8s-op-icon sk8s-op-initials" style={{ width: size, height: size, fontSize: size / 2.6 }}>{(pkg.displayName || "?").slice(0, 2)}</span>;
}

function PackageModal({ pm, installed, onClose }: { pm: Pkg; installed: boolean; onClose: () => void }) {
  const s = pm.status;
  const ch = (s.channels || []).find((c: any) => c.name === s.defaultChannel) || s.channels?.[0] || {};
  return (
    <Modal isOpen onClose={onClose} variant="large" aria-labelledby="pkg-title">
      <ModalHeader labelId="pkg-title">
        <Flex alignItems={{ default: "alignItemsCenter" }} spaceItems={{ default: "spaceItemsMd" }}>
          <FlexItem><OperatorIcon pkg={s} size={56} /></FlexItem>
          <FlexItem>
            <Title headingLevel="h2" id="pkg-title">{s.displayName}</Title>
            <div className="sk8s-muted">{ch.version} provided by {s.provider?.name}</div>
          </FlexItem>
        </Flex>
        <div className="pf-v6-u-mt-md">
          {installed ? <Button variant="secondary" onClick={() => { onClose(); go("#/operators"); }} icon={<CheckCircleIcon />}>Installed — view operator</Button>
            : <Button onClick={() => { onClose(); go(`#/operatorhub/install/${encodeURIComponent(pm.metadata.name)}`); }}>Install</Button>}
        </div>
      </ModalHeader>
      <ModalBody>
        <Grid hasGutter>
          <GridItem md={4}>
            <DescriptionList isCompact>
              <DescriptionListGroup><DescriptionListTerm>Channel</DescriptionListTerm><DescriptionListDescription>{s.defaultChannel}</DescriptionListDescription></DescriptionListGroup>
              <DescriptionListGroup><DescriptionListTerm>Version</DescriptionListTerm><DescriptionListDescription>{ch.version}</DescriptionListDescription></DescriptionListGroup>
              {s.capabilities && <DescriptionListGroup><DescriptionListTerm>Capability level</DescriptionListTerm><DescriptionListDescription>{s.capabilities}</DescriptionListDescription></DescriptionListGroup>}
              <DescriptionListGroup><DescriptionListTerm>Source</DescriptionListTerm><DescriptionListDescription>{s.catalogSourceDisplayName || s.catalogSource}</DescriptionListDescription></DescriptionListGroup>
              <DescriptionListGroup><DescriptionListTerm>Provider</DescriptionListTerm><DescriptionListDescription>{s.provider?.name}</DescriptionListDescription></DescriptionListGroup>
              {s.source && <DescriptionListGroup><DescriptionListTerm>Built from</DescriptionListTerm><DescriptionListDescription className="sk8s-break"><span className="sk8s-mono sk8s-small">{s.source}</span></DescriptionListDescription></DescriptionListGroup>}
              {(s.links || []).length > 0 && <DescriptionListGroup><DescriptionListTerm>Links</DescriptionListTerm><DescriptionListDescription>
                {s.links.map((l: any) => <div key={l.url}><a href={l.url} target="_blank" rel="noopener noreferrer">{l.name} <ExternalLinkAltIcon /></a></div>)}</DescriptionListDescription></DescriptionListGroup>}
              {(s.categories || []).length > 0 && <DescriptionListGroup><DescriptionListTerm>Categories</DescriptionListTerm><DescriptionListDescription>{s.categories.join(", ")}</DescriptionListDescription></DescriptionListGroup>}
            </DescriptionList>
          </GridItem>
          <GridItem md={8}>
            <Markdown text={s.description || s.shortDescription} />
            {(ch.owned || []).length > 0 && <>
              <Title headingLevel="h3" className="pf-v6-u-mt-lg pf-v6-u-mb-sm">Provided APIs</Title>
              <Gallery hasGutter minWidths={{ default: "220px" }}>
                {ch.owned.map((a: any) => (
                  <Card key={a.name} isCompact isPlain className="sk8s-api-card"><CardTitle>{a.displayName || a.kind}</CardTitle>
                    <CardBody><div className="sk8s-small sk8s-muted">{a.kind} · {a.version}</div><div className="sk8s-small">{a.description}</div></CardBody></Card>
                ))}
              </Gallery>
            </>}
          </GridItem>
        </Grid>
      </ModalBody>
    </Modal>
  );
}

export function OperatorHub() {
  const { modal, closeModal } = useApp();
  const [q, setQ] = useState("");
  const [cats, setCats] = useState<string[]>([]);
  const [installedOnly, setInstalledOnly] = useState(false);
  const { data, error } = useLoad(async () => {
    const [pms, csvs] = await Promise.all([k8s("/apis/operators.sk8s.io/v1/packagemanifests"), k8s("/apis/operators.sk8s.io/v1/clusterserviceversions").catch(() => ({ items: [] }))]);
    return { pms: pms.items as Pkg[], installed: new Set<string>((csvs.items as any[]).map((c) => c.metadata.labels?.["operators.sk8s.io/package"])) };
  }, [], 30000);
  const allCats = useMemo(() => [...new Set((data?.pms || []).flatMap((p) => p.status?.categories || []))].sort(), [data]);
  const shown = (data?.pms || []).filter((p) => {
    const s = p.status || {};
    if (installedOnly && !data!.installed.has(p.metadata.name)) return false;
    if (cats.length && !(s.categories || []).some((c: string) => cats.includes(c))) return false;
    const hay = `${s.displayName} ${s.shortDescription} ${s.provider?.name} ${p.metadata.name}`.toLowerCase();
    return !q || hay.includes(q.toLowerCase());
  }).sort((a, b) => (a.status?.displayName || "").localeCompare(b.status?.displayName || ""));

  return (
    <>
      <PageHeader title="OperatorHub" description="Operators from the catalogs of this cluster. Every one is built from source on the EU builder and comes in the signed bundle, so installing needs no internet." />
      <Section fill>
        {error ? <LoadError error={error} what="the operator catalog" /> : !data ? <Loading /> : data.pms.length === 0 ? (
          <Empty title="The catalog is empty" body="This bundle has no operators, or sk8s-operator has not read the catalog yet." />
        ) : (
          <Grid hasGutter>
            <GridItem lg={2} md={3}>
              <Title headingLevel="h3" size="md" className="pf-v6-u-mb-sm">Categories</Title>
              <div className="sk8s-filter-list">
                <Button variant="link" isInline onClick={() => setCats([])} className={cats.length ? "" : "sk8s-filter-active"}>All items</Button>
                {allCats.map((c) => (
                  <Checkbox key={c} id={`cat-${c}`} label={c} isChecked={cats.includes(c)} onChange={(_e, v) => setCats(v ? [...cats, c] : cats.filter((x) => x !== c))} />
                ))}
              </div>
              <Title headingLevel="h3" size="md" className="pf-v6-u-mt-lg pf-v6-u-mb-sm">Install state</Title>
              <Checkbox id="installed-only" label="Installed" isChecked={installedOnly} onChange={(_e, v) => setInstalledOnly(v)} />
            </GridItem>
            <GridItem lg={10} md={9}>
              <Toolbar><ToolbarContent>
                <ToolbarItem><SearchInput placeholder="Filter by keyword…" value={q} onChange={(_e, v) => setQ(v)} onClear={() => setQ("")} /></ToolbarItem>
                <ToolbarItem align={{ default: "alignEnd" }}><span className="sk8s-muted">{shown.length} items</span></ToolbarItem>
              </ToolbarContent></Toolbar>
              {shown.length === 0 ? <Empty title="No operators match" body="Clear the filters to see the whole catalog." /> : (
                <Gallery hasGutter minWidths={{ default: "240px" }} maxWidths={{ default: "320px" }}>
                  {shown.map((p) => {
                    const s = p.status || {};
                    const installed = data.installed.has(p.metadata.name);
                    return (
                      <Card key={p.metadata.name} isClickable isCompact className="sk8s-tile">
                        <CardHeader selectableActions={{ onClickAction: () => modal(<PackageModal pm={p} installed={installed} onClose={closeModal} />), selectableActionAriaLabelledby: `tile-${p.metadata.name}` }}>
                          <Flex justifyContent={{ default: "justifyContentSpaceBetween" }} alignItems={{ default: "alignItemsFlexStart" }}>
                            <FlexItem><OperatorIcon pkg={s} /></FlexItem>
                            {installed && <FlexItem><Label isCompact color="green" icon={<CheckCircleIcon />}>Installed</Label></FlexItem>}
                          </Flex>
                        </CardHeader>
                        <CardTitle id={`tile-${p.metadata.name}`}>{s.displayName}</CardTitle>
                        <CardBody>
                          <div className="sk8s-muted sk8s-small pf-v6-u-mb-sm">provided by {s.provider?.name}</div>
                          <Content component="p" className="sk8s-tile-desc">{s.shortDescription}</Content>
                        </CardBody>
                        <CardFooter><Label isCompact variant="outline">{s.catalogSourceDisplayName || s.catalogSource}</Label></CardFooter>
                      </Card>
                    );
                  })}
                </Gallery>
              )}
            </GridItem>
          </Grid>
        )}
      </Section>
    </>
  );
}
