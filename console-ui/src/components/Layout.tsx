import type { ReactNode } from "react";
import {
  Breadcrumb, BreadcrumbItem, Bullseye, Content, EmptyState, EmptyStateBody, EmptyStateFooter, EmptyStateActions,
  Flex, FlexItem, FormSelect, FormSelectOption, PageSection, Spinner, Title,
} from "@patternfly/react-core";
import { CubesIcon, ExclamationCircleIcon, LockIcon } from "@patternfly/react-icons";
import { useApp } from "../state";

export function PageHeader({ title, description, actions, breadcrumbs, icon, status }: {
  title: ReactNode; description?: ReactNode; actions?: ReactNode; icon?: ReactNode; status?: ReactNode;
  breadcrumbs?: { label: string; href?: string }[];
}) {
  return (
    <PageSection className="sk8s-page-header" hasBodyWrapper={false}>
      {breadcrumbs && (
        <Breadcrumb className="pf-v6-u-mb-md">
          {breadcrumbs.map((b, i) => (
            <BreadcrumbItem key={i} to={b.href} isActive={!b.href}>{b.label}</BreadcrumbItem>
          ))}
        </Breadcrumb>
      )}
      <Flex alignItems={{ default: "alignItemsCenter" }} flexWrap={{ default: "wrap" }} spaceItems={{ default: "spaceItemsMd" }}>
        {icon && <FlexItem>{icon}</FlexItem>}
        <FlexItem><Title headingLevel="h1">{title}</Title></FlexItem>
        {status && <FlexItem>{status}</FlexItem>}
        {actions && <FlexItem align={{ default: "alignRight" }}>{actions}</FlexItem>}
      </Flex>
      {description && <Content component="p" className="sk8s-subtitle">{description}</Content>}
    </PageSection>
  );
}

// The project switcher that sits above namespaced lists, like OpenShift's.
export function ProjectSelect({ allowAll = true }: { allowAll?: boolean }) {
  const { projects, ns, setNs, me } = useApp();
  const showAll = allowAll && (me?.isClusterAdmin || projects.length > 1);
  return (
    <FormSelect aria-label="Project" value={ns} onChange={(_e, v) => setNs(v)} className="sk8s-project-select">
      {showAll && <FormSelectOption value="" label="All projects" />}
      {!showAll && !ns && <FormSelectOption value="" label="Choose a project" isPlaceholder />}
      {projects.map((p) => (
        <FormSelectOption key={p.name} value={p.name} label={`Project: ${p.displayName ? `${p.displayName} (${p.name})` : p.name}`} />
      ))}
    </FormSelect>
  );
}

export const Loading = () => <Bullseye className="sk8s-loading"><Spinner size="xl" aria-label="Loading" /></Bullseye>;

export function Empty({ title, body, actions, kind = "empty" }: { title: string; body?: ReactNode; actions?: ReactNode; kind?: "empty" | "error" | "denied" }) {
  const icon = kind === "error" ? ExclamationCircleIcon : kind === "denied" ? LockIcon : CubesIcon;
  return (
    <EmptyState titleText={title} headingLevel="h2" icon={icon} variant="sm" status={kind === "error" ? "danger" : undefined}>
      {body && <EmptyStateBody>{body}</EmptyStateBody>}
      {actions && <EmptyStateFooter><EmptyStateActions>{actions}</EmptyStateActions></EmptyStateFooter>}
    </EmptyState>
  );
}

export function LoadError({ error, what }: { error: any; what: string }) {
  if (error?.status === 403) return <Empty kind="denied" title="Restricted access" body={`You don't have access to ${what}.`} />;
  return <Empty kind="error" title={`Could not load ${what}`} body={error?.message} />;
}

export const Section = ({ children, fill }: { children: ReactNode; fill?: boolean }) =>
  <PageSection hasBodyWrapper={false} isFilled={fill}>{children}</PageSection>;
