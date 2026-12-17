import { useState } from "react";
import { Button, Card, CardBody, CardExpandableContent, CardHeader, CardTitle, Content, Grid, GridItem } from "@patternfly/react-core";
import { BookOpenIcon, FlagIcon, ListIcon } from "@patternfly/react-icons";
import { store } from "../util";

const KEY = "sk8s.gettingStarted";

// A dismissible card of next steps at the top of the overview. Every link goes
// to a page of this console; the choice to hide it is kept in the browser.
export function GettingStarted({ docsURL }: { docsURL?: string }) {
  const [hidden, setHidden] = useState(store.get(KEY) === "hidden");
  const [expanded, setExpanded] = useState(true);
  if (hidden) return null;
  const column = (icon: React.ReactNode, title: string, text: string, links: [string, string][]) => (
    <GridItem md={4}>
      <Content component="h3" className="sk8s-gs-title">{icon} {title}</Content>
      <Content component="p" className="sk8s-muted sk8s-small">{text}</Content>
      <ul className="sk8s-gs-links">{links.map(([t, h]) => <li key={h}><a href={h}>{t} →</a></li>)}</ul>
    </GridItem>
  );
  return (
    <Card isExpanded={expanded} className="sk8s-getting-started">
      <CardHeader onExpand={() => setExpanded(!expanded)} toggleButtonProps={{ "aria-label": "Getting started", "aria-expanded": expanded }}
        actions={{ actions: <Button variant="plain" aria-label="Hide getting started" onClick={() => { store.set(KEY, "hidden"); setHidden(true); }}>×</Button>, hasNoOffset: true }}>
        <CardTitle>Getting started</CardTitle>
      </CardHeader>
      <CardExpandableContent>
        <CardBody>
          <Grid hasGutter>
            {column(<ListIcon />, "Set up your cluster", "Check the basics and decide who may do what.",
              [["Review cluster settings", "#/settings"], ["Give people access", "#/access"]])}
            {column(<BookOpenIcon />, "Run your first app", "Create a project and deploy something into it.",
              [["Create a project", "#/projects"], ["Import YAML", "#/import"], ["Browse OperatorHub", "#/operatorhub"]])}
            {column(<FlagIcon />, "Learn more", "The guides ship with this release.",
              docsURL ? [["Read the documentation", docsURL]] : [["See the nodes", "#/r/nodes"], ["See the node pools", "#/r/nodepools"]])}
          </Grid>
        </CardBody>
      </CardExpandableContent>
    </Card>
  );
}
