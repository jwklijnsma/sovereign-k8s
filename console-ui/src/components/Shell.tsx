import { useState, type ReactNode } from "react";
import {
  Button, Divider, Dropdown, DropdownGroup, DropdownItem, DropdownList, Label, Masthead, MastheadBrand, MastheadContent, MastheadLogo,
  MastheadMain, MastheadToggle, MenuToggle, Nav, NavExpandable, NavItem, NavList, Page, PageSidebar, PageSidebarBody,
  PageToggleButton, Select, SelectList, SelectOption, Toolbar, ToolbarContent, ToolbarGroup, ToolbarItem,
} from "@patternfly/react-core";
import { BellIcon, CheckIcon, CodeIcon, CogIcon, CopyIcon, MoonIcon, PlusCircleIcon, SignOutAltIcon, SunIcon, UserIcon } from "@patternfly/react-icons";
import { api, k8s } from "../api";
import { useLoad } from "../hooks";
import { go } from "../router";
import { useApp, type Perspective, type Theme } from "../state";
import { systemIsDark, toggledTheme } from "../util";
import { LoginCommandModal } from "./Modals";

// One click between light and dark, next to the user menu (which also has
// "System default").
export function ThemeToggle() {
  const { theme, setTheme, dark } = useApp();
  const label = dark ? "Switch to the light theme" : "Switch to the dark theme";
  return (
    <Button variant="plain" aria-label={label} title={label} onClick={() => setTheme(toggledTheme(theme, systemIsDark()))}
      icon={dark ? <SunIcon /> : <MoonIcon />} />
  );
}

type Group = { title: string; items: [string, string][] };
const NAV: Record<Perspective, Group[]> = {
  admin: [
    { title: "Home", items: [["Overview", "/overview"], ["Projects", "/projects"], ["Events", "/r/events"]] },
    { title: "Workloads", items: [["Pods", "/r/pods"], ["Deployments", "/r/deployments"], ["StatefulSets", "/r/statefulsets"], ["DaemonSets", "/r/daemonsets"],
      ["Jobs", "/r/jobs"], ["CronJobs", "/r/cronjobs"], ["ConfigMaps", "/r/configmaps"], ["Secrets", "/r/secrets"]] },
    { title: "Operators", items: [["OperatorHub", "/operatorhub"], ["Installed Operators", "/operators"]] },
    { title: "Networking", items: [["Services", "/r/services"], ["Routes", "/r/ingresses"], ["NetworkPolicies", "/r/networkpolicies"]] },
    { title: "Calico", items: [["IP pools", "/r/ippools"], ["Global network policies", "/r/globalnetworkpolicies"], ["Calico network policies", "/r/calicopolicies"],
      ["Global network sets", "/r/globalnetworksets"], ["Host endpoints", "/r/hostendpoints"], ["BGP peers", "/r/bgppeers"],
      ["BGP configuration", "/r/bgpconfigurations"], ["Felix configuration", "/r/felixconfigurations"]] },
    { title: "Cilium", items: [["Cilium network policies", "/r/ciliumnetworkpolicies"], ["Clusterwide policies", "/r/ciliumclusterwidepolicies"],
      ["LoadBalancer IP pools", "/r/ciliumlbpools"], ["Cilium nodes", "/r/ciliumnodes"], ["BGP cluster configs", "/r/ciliumbgpclusterconfigs"],
      ["L2 announcement policies", "/r/ciliuml2policies"]] },
    { title: "MetalLB", items: [["Address pools", "/r/metallbpools"], ["Layer 2 advertisements", "/r/metallbl2"],
      ["BGP peers", "/r/metallbpeers"], ["BGP advertisements", "/r/metallbadvertisements"]] },
    { title: "GitOps", items: [["Git repositories", "/r/gitrepositories"], ["Kustomizations", "/r/kustomizations"],
      ["Helm repositories", "/r/helmrepositories"], ["Helm releases", "/r/helmreleases"], ["Applications", "/r/applications"],
      ["ApplicationSets", "/r/applicationsets"], ["Argo CD projects", "/r/appprojects"]] },
    { title: "Storage", items: [["PersistentVolumeClaims", "/r/pvcs"], ["PersistentVolumes", "/r/pvs"], ["StorageClasses", "/r/storageclasses"]] },
    { title: "Compute", items: [["Nodes", "/r/nodes"], ["NodePools", "/r/nodepools"], ["Node replacements", "/r/nodereplacements"]] },
    { title: "User Management", items: [["Users & Groups", "/access"], ["RoleBindings", "/r/rolebindings"], ["ClusterRoleBindings", "/r/clusterrolebindings"],
      ["Roles", "/r/roles"], ["ClusterRoles", "/r/clusterroles"], ["ServiceAccounts", "/r/serviceaccounts"]] },
    { title: "Administration", items: [["Cluster Settings", "/settings"], ["ClusterOperators", "/settings/clusteroperators"], ["ResourceQuotas", "/r/resourcequotas"], ["LimitRanges", "/r/limitranges"],
      ["CustomResourceDefinitions", "/r/crds"]] },
  ],
  dev: [
    { title: "", items: [["+Add", "/add"], ["Topology", "/topology"], ["Project", "/projects"], ["Project access", "/project-access"], ["Operator-backed services", "/operators"]] },
    { title: "Workloads", items: [["Deployments", "/r/deployments"], ["Pods", "/r/pods"], ["Services", "/r/services"], ["Routes", "/r/ingresses"],
      ["ConfigMaps", "/r/configmaps"], ["Secrets", "/r/secrets"], ["PVCs", "/r/pvcs"], ["Events", "/r/events"]] },
  ],
};

// A nav item is active on its own page and on detail pages below it.
const isActive = (href: string, path: string) => path === href || (path.startsWith(href + "/") && !(href === "/settings" && path.startsWith("/settings/clusteroperators")));

function PerspectiveSwitcher() {
  const { perspective, setPerspective } = useApp();
  const [open, setOpen] = useState(false);
  const label = perspective === "dev" ? "Developer" : "Administrator";
  return (
    <Select isOpen={open} onOpenChange={setOpen} selected={perspective}
      onSelect={(_e, v) => { setOpen(false); setPerspective(v as Perspective); go(v === "dev" ? "#/topology" : "#/overview"); }}
      toggle={(ref) => (
        <MenuToggle ref={ref} isExpanded={open} onClick={() => setOpen(!open)} isFullWidth className="sk8s-perspective"
          icon={perspective === "dev" ? <CodeIcon /> : <CogIcon />}>{label}</MenuToggle>
      )}>
      <SelectList>
        <SelectOption value="admin" icon={<CogIcon />} description="Cluster, nodes, access">Administrator</SelectOption>
        <SelectOption value="dev" icon={<CodeIcon />} description="Deploy and run apps">Developer</SelectOption>
      </SelectList>
    </Select>
  );
}

function Sidebar({ path }: { path: string }) {
  const { perspective } = useApp();
  return (
    <PageSidebar>
      <PageSidebarBody>
        <PerspectiveSwitcher />
      </PageSidebarBody>
      <PageSidebarBody isFilled>
        <Nav aria-label="Console">
          <NavList>
            {NAV[perspective].map((g) => {
              const items = g.items.map(([t, h]) => <NavItem key={h} itemId={h} to={"#" + h} isActive={isActive(h, path)}>{t}</NavItem>);
              if (!g.title) return items;
              const here = g.items.some(([, h]) => isActive(h, path));
              return <NavExpandable key={g.title} title={g.title} groupId={g.title} isActive={here} isExpanded={here}>{items}</NavExpandable>;
            })}
          </NavList>
        </Nav>
      </PageSidebarBody>
    </PageSidebar>
  );
}

function UserMenu() {
  const { me, config, setMe, theme, setTheme, modal, toast } = useApp();
  const [open, setOpen] = useState(false);
  const copyLogin = async () => {
    try {
      const t = await api<{ token: string; server?: string; expiry: string }>("/api/token");
      const cmd = `kubectl config set-credentials ${me!.username} --token=${t.token}` +
        (t.server ? ` && kubectl config set-cluster ${config.clusterName} --server=${t.server}` : "");
      modal(<LoginCommandModal cmd={cmd} expiry={t.expiry} />);
    } catch (e: any) { toast(e.message, "danger"); }
  };
  const logout = async () => {
    await api("/auth/logout", { method: "POST" }).catch(() => {});
    setMe(null);
    go("#/login");
  };
  const themes: [Theme, string][] = [["system", "System default"], ["light", "Light"], ["dark", "Dark"]];
  return (
    <Dropdown isOpen={open} onOpenChange={setOpen} popperProps={{ position: "right" }}
      toggle={(ref) => <MenuToggle ref={ref} variant="plainText" isExpanded={open} onClick={() => setOpen(!open)} icon={<UserIcon />}>{me?.username}</MenuToggle>}>
      <DropdownList>
        <DropdownItem key="cmd" icon={<CopyIcon />} onClick={() => { setOpen(false); copyLogin(); }} description="kubectl credentials for this session">Copy login command</DropdownItem>
      </DropdownList>
      <Divider />
      <DropdownGroup label="Theme">
        <DropdownList>
          {themes.map(([t, l]) => (
            <DropdownItem key={t} onClick={() => setTheme(t)} icon={theme === t ? <CheckIcon /> : <span className="sk8s-icon-space" />}>{l}</DropdownItem>
          ))}
        </DropdownList>
      </DropdownGroup>
      <Divider />
      <DropdownList>
        <DropdownItem key="out" icon={<SignOutAltIcon />} onClick={logout}>Log out</DropdownItem>
      </DropdownList>
    </Dropdown>
  );
}

// Warning events as a number next to a bell, like the console's notifications;
// it opens the event list.
function NotificationBell() {
  const { data } = useLoad(() => k8s("/api/v1/events").catch(() => null), [], 30000);
  const n = ((data?.items || []) as any[]).filter((e) => e.type === "Warning").length;
  return <Button variant="plain" aria-label={`${n} warning events`} title="Warning events" component="a" href="#/r/events" icon={<BellIcon />}>{n > 0 ? n : null}</Button>;
}

function CreateMenu() {
  const [open, setOpen] = useState(false);
  return (
    <Dropdown isOpen={open} onOpenChange={setOpen} popperProps={{ position: "right" }}
      toggle={(ref) => <MenuToggle ref={ref} variant="plain" aria-label="Create" isExpanded={open} onClick={() => setOpen(!open)}><PlusCircleIcon /></MenuToggle>}>
      <DropdownList>
        <DropdownItem key="yaml" to="#/import" onClick={() => setOpen(false)}>Import YAML</DropdownItem>
        <DropdownItem key="add" to="#/add" onClick={() => setOpen(false)}>Add to project</DropdownItem>
        <DropdownItem key="hub" to="#/operatorhub" onClick={() => setOpen(false)}>Install an operator</DropdownItem>
      </DropdownList>
    </Dropdown>
  );
}

export function EuBadge() {
  return <Label className="sk8s-eu" isCompact icon={<img src="./favicon.svg" alt="" width={14} height={14} />}>EU-built images only</Label>;
}

export function Shell({ path, children }: { path: string; children: ReactNode }) {
  const { config } = useApp();
  const masthead = (
    <Masthead>
      <MastheadMain>
        <MastheadToggle><PageToggleButton isHamburgerButton aria-label="Navigation" /></MastheadToggle>
        <MastheadBrand>
          <MastheadLogo href="#/overview" className="sk8s-brand">
            <img src="./favicon.svg" alt="" width={30} height={30} />
            <span className="sk8s-brand-name">sovereign<b>-k8s</b></span>
          </MastheadLogo>
        </MastheadBrand>
      </MastheadMain>
      <MastheadContent>
        <Toolbar isFullHeight isStatic>
          <ToolbarContent>
            <ToolbarGroup align={{ default: "alignEnd" }} alignItems="center">
              <ToolbarItem alignSelf="center" visibility={{ default: "hidden", md: "visible" }}><span className="sk8s-cluster">{config.clusterName}</span></ToolbarItem>
              <ToolbarItem visibility={{ default: "hidden", lg: "visible" }}><EuBadge /></ToolbarItem>
              <ToolbarItem><NotificationBell /></ToolbarItem>
              <ToolbarItem><CreateMenu /></ToolbarItem>
              <ToolbarItem><ThemeToggle /></ToolbarItem>
              <ToolbarItem><UserMenu /></ToolbarItem>
            </ToolbarGroup>
          </ToolbarContent>
        </Toolbar>
      </MastheadContent>
    </Masthead>
  );
  return <Page masthead={masthead} sidebar={<Sidebar path={path} />} isManagedSidebar isContentFilled>{children}</Page>;
}
