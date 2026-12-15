import type { ReactNode } from "react";
import { Label, LabelGroup } from "@patternfly/react-core";
import { StatusLabel } from "./components/Status";
import { k8s } from "./api";
import { nodeRoles, nodeStatus, podStatus, ready, restarts, subjectList } from "./util";

export type Column = { title: string; cell: (o: any) => ReactNode; sort?: (o: any) => string | number; width?: 10 | 15 | 20 | 25 | 30 | 40 | 50 | 60 };
export type Res = {
  key: string; title: string; kind: string; g?: string; v: string; plural: string;
  ns?: boolean; scale?: boolean; calico?: boolean; cilium?: boolean; gitops?: boolean; metallb?: boolean; abbr: string; cols: Column[];
};

export const cond = (o: any, type: string): string => (o?.status?.conditions || []).find((c: any) => c.type === type)?.status || "Unknown";
const condText = (o: any, type: string, yes: string, no: string) => (cond(o, type) === "True" ? yes : cond(o, type) === "False" ? no : "Unknown");
const mono = (s: ReactNode) => <span className="sk8s-mono">{s}</span>;
const labels = (m?: Record<string, string>) =>
  m && Object.keys(m).length ? (
    <LabelGroup numLabels={3}>{Object.entries(m).map(([k, v]) => <Label key={k} isCompact variant="outline">{v ? `${k}=${v}` : k}</Label>)}</LabelGroup>
  ) : "-";
const lines = (xs: string[]) => (xs.length ? xs.map((x) => <div key={x}>{x}</div>) : "-");
// "AS 64512 → 65001 (eBGP)" for a MetalLB peer.
export const bgpSession = (o: any): string => {
  const mine = o?.spec?.myASN, peer = o?.spec?.peerASN;
  if (!mine || !peer) return "-";
  return `AS ${mine} → ${peer} (${mine === peer ? "iBGP" : "eBGP"})`;
};
// The Ready condition of a Flux object, as a status the labels know.
export const fluxReady = (o: any): string => {
  if (o?.spec?.suspend) return "Suspended";
  const c = (o?.status?.conditions || []).find((x: any) => x.type === "Ready");
  return !c ? "Pending" : c.status === "True" ? "Ready" : c.reason === "Progressing" || c.status === "Unknown" ? "Progressing" : "Failed";
};
// Argo CD: sync and health of an Application, as statuses the labels know.
export const argoSync = (o: any): string => {
  const s = o?.status?.sync?.status;
  return s === "Synced" ? "Ready" : s === "OutOfSync" ? "Pending" : "Unknown";
};
export const argoHealth = (o: any): string => {
  const h = o?.status?.health?.status;
  return h === "Healthy" ? "Available" : h === "Degraded" ? "Degraded" : h === "Missing" ? "Failed"
    : h === "Progressing" ? "Progressing" : h === "Suspended" ? "Suspended" : "Unknown";
};
// "2 ingress, 1 egress" for a Cilium policy (spec, or several in specs).
export const ciliumRules = (o: any): string => {
  const specs: any[] = [...(o?.spec ? [o.spec] : []), ...(o?.specs || [])];
  const count = (keys: string[]) => specs.reduce((n, sp) => n + keys.reduce((m, k) => m + (sp?.[k] || []).length, 0), 0);
  const parts = [[count(["ingress", "ingressDeny"]), "ingress"], [count(["egress", "egressDeny"]), "egress"]]
    .filter(([n]) => (n as number) > 0).map(([n, what]) => `${n} ${what}`);
  return parts.join(", ") || "-";
};
const of = (a: number, b: number) => `${a} of ${b}`;

const defs: Omit<Res, "key">[] = [
  { title: "Pods", kind: "Pod", v: "v1", plural: "pods", ns: true, abbr: "P", cols: [
    { title: "Status", cell: (o) => <StatusLabel status={podStatus(o)} />, sort: podStatus },
    { title: "Ready", cell: ready },
    { title: "Restarts", cell: restarts, sort: restarts },
    { title: "Node", cell: (o) => o.spec.nodeName || "-", sort: (o) => o.spec.nodeName || "" }] },
  { title: "Deployments", kind: "Deployment", g: "apps", v: "v1", plural: "deployments", ns: true, scale: true, abbr: "D", cols: [
    { title: "Status", cell: (o) => <StatusLabel status={(o.status?.availableReplicas || 0) >= o.spec.replicas ? "Available" : "Progressing"} /> },
    { title: "Pods", cell: (o) => of(o.status?.readyReplicas || 0, o.spec.replicas) }] },
  { title: "StatefulSets", kind: "StatefulSet", g: "apps", v: "v1", plural: "statefulsets", ns: true, scale: true, abbr: "SS", cols: [
    { title: "Pods", cell: (o) => of(o.status?.readyReplicas || 0, o.spec.replicas) }] },
  { title: "DaemonSets", kind: "DaemonSet", g: "apps", v: "v1", plural: "daemonsets", ns: true, abbr: "DS", cols: [
    { title: "Pods", cell: (o) => of(o.status?.numberReady || 0, o.status?.desiredNumberScheduled || 0) }] },
  { title: "Jobs", kind: "Job", g: "batch", v: "v1", plural: "jobs", ns: true, abbr: "J", cols: [
    { title: "Completions", cell: (o) => of(o.status?.succeeded || 0, o.spec.completions ?? 1) }] },
  { title: "CronJobs", kind: "CronJob", g: "batch", v: "v1", plural: "cronjobs", ns: true, abbr: "CJ", cols: [
    { title: "Schedule", cell: (o) => mono(o.spec.schedule) },
    { title: "Suspended", cell: (o) => (o.spec.suspend ? "Yes" : "No") }] },
  { title: "Services", kind: "Service", v: "v1", plural: "services", ns: true, abbr: "S", cols: [
    { title: "Type", cell: (o) => o.spec.type, sort: (o) => o.spec.type },
    { title: "Cluster IP", cell: (o) => mono(o.spec.clusterIP) },
    { title: "External IP", cell: (o) => (o.status?.loadBalancer?.ingress || []).map((i: any) => i.ip || i.hostname).join(", ") || "-" },
    { title: "Ports", cell: (o) => mono((o.spec.ports || []).map((p: any) => `${p.port}/${p.protocol}`).join(", ")) }] },
  { title: "Routes", kind: "Ingress", g: "networking.k8s.io", v: "v1", plural: "ingresses", ns: true, abbr: "RT", cols: [
    { title: "Location", cell: (o) => (o.spec.rules || []).map((r: any) => {
      const u = `${o.spec.tls?.length ? "https" : "http"}://${r.host}`;
      return <div key={u}><a href={u} target="_blank" rel="noopener noreferrer">{u}</a></div>;
    }) }] },
  { title: "NetworkPolicies", kind: "NetworkPolicy", g: "networking.k8s.io", v: "v1", plural: "networkpolicies", ns: true, abbr: "NP", cols: [
    { title: "Pod selector", cell: (o) => (o.spec.podSelector?.matchLabels ? labels(o.spec.podSelector.matchLabels) : "All pods") }] },
  { title: "PersistentVolumeClaims", kind: "PersistentVolumeClaim", v: "v1", plural: "persistentvolumeclaims", ns: true, abbr: "PVC", cols: [
    { title: "Status", cell: (o) => <StatusLabel status={o.status?.phase} /> },
    { title: "Capacity", cell: (o) => o.status?.capacity?.storage || o.spec.resources?.requests?.storage },
    { title: "StorageClass", cell: (o) => o.spec.storageClassName || "-" }] },
  { title: "PersistentVolumes", kind: "PersistentVolume", v: "v1", plural: "persistentvolumes", abbr: "PV", cols: [
    { title: "Status", cell: (o) => <StatusLabel status={o.status?.phase} /> },
    { title: "Capacity", cell: (o) => o.spec.capacity?.storage },
    { title: "Claim", cell: (o) => (o.spec.claimRef ? `${o.spec.claimRef.namespace}/${o.spec.claimRef.name}` : "-") }] },
  { title: "StorageClasses", kind: "StorageClass", g: "storage.k8s.io", v: "v1", plural: "storageclasses", abbr: "SC", cols: [
    { title: "Provisioner", cell: (o) => o.provisioner },
    { title: "Default", cell: (o) => (o.metadata.annotations?.["storageclass.kubernetes.io/is-default-class"] === "true" ? <Label isCompact color="blue">Default</Label> : "") }] },
  { title: "ConfigMaps", kind: "ConfigMap", v: "v1", plural: "configmaps", ns: true, abbr: "CM", cols: [
    { title: "Keys", cell: (o) => Object.keys(o.data || {}).length }] },
  { title: "Secrets", kind: "Secret", v: "v1", plural: "secrets", ns: true, abbr: "S", cols: [{ title: "Type", cell: (o) => o.type, sort: (o) => o.type }] },
  { title: "Nodes", kind: "Node", v: "v1", plural: "nodes", abbr: "N", cols: [
    { title: "Status", cell: (o) => <StatusLabel status={nodeStatus(o)} />, sort: nodeStatus },
    { title: "Roles", cell: nodeRoles, sort: nodeRoles },
    { title: "Pool", cell: (o) => o.metadata.labels?.["sk8s.io/nodepool"] || "-" },
    { title: "Address", cell: (o) => mono((o.status?.addresses || []).find((a: any) => a.type === "InternalIP")?.address) },
    { title: "Version", cell: (o) => o.status?.nodeInfo?.kubeletVersion },
    { title: "OS", width: 20, cell: (o) => o.status?.nodeInfo?.osImage || "-", sort: (o) => o.status?.nodeInfo?.osImage || "" }] },
  { title: "NodePools", kind: "NodePool", g: "sk8s.io", v: "v1alpha1", plural: "nodepools", abbr: "NP", cols: [
    { title: "Machines", cell: (o) => of(o.status?.readyReplicas || 0, o.spec.replicas) },
    { title: "Autoscaling", cell: (o) => (o.spec.autoscaling?.enabled ? `${o.spec.autoscaling.minReplicas}–${o.spec.autoscaling.maxReplicas}` : "Off") },
    { title: "Machine size", cell: (o) => `${o.spec.template.cores} CPU, ${Math.round(o.spec.template.memoryMiB / 1024)} GiB` }] },
  { title: "Node replacements", kind: "NodeReplacement", g: "sk8s.io", v: "v1alpha1", plural: "nodereplacements", abbr: "NR", cols: [
    { title: "Node", cell: (o) => <a href={`#/r/nodes/_/${encodeURIComponent(o.spec?.nodeName || "")}`}>{o.spec?.nodeName}</a>, sort: (o) => o.spec?.nodeName || "" },
    { title: "Status", cell: (o) => <StatusLabel status={o.status?.phase || "Pending"} />, sort: (o) => o.status?.phase || "Pending" },
    { title: "Message", width: 30, cell: (o) => o.status?.message || "Waiting for its turn" }] },
  { title: "RoleBindings", kind: "RoleBinding", g: "rbac.authorization.k8s.io", v: "v1", plural: "rolebindings", ns: true, abbr: "RB", cols: [
    { title: "Role", cell: (o) => `${o.roleRef.kind}/${o.roleRef.name}` },
    { title: "Subjects", cell: (o) => lines(subjectList(o)) }] },
  { title: "ClusterRoleBindings", kind: "ClusterRoleBinding", g: "rbac.authorization.k8s.io", v: "v1", plural: "clusterrolebindings", abbr: "CRB", cols: [
    { title: "Role", cell: (o) => `${o.roleRef.kind}/${o.roleRef.name}` },
    { title: "Subjects", cell: (o) => lines(subjectList(o)) }] },
  { title: "Roles", kind: "Role", g: "rbac.authorization.k8s.io", v: "v1", plural: "roles", ns: true, abbr: "R", cols: [{ title: "Rules", cell: (o) => (o.rules || []).length }] },
  { title: "ClusterRoles", kind: "ClusterRole", g: "rbac.authorization.k8s.io", v: "v1", plural: "clusterroles", abbr: "CR", cols: [{ title: "Rules", cell: (o) => (o.rules || []).length }] },
  { title: "ServiceAccounts", kind: "ServiceAccount", v: "v1", plural: "serviceaccounts", ns: true, abbr: "SA", cols: [] },
  { title: "ResourceQuotas", kind: "ResourceQuota", v: "v1", plural: "resourcequotas", ns: true, abbr: "RQ", cols: [
    { title: "Used / hard", cell: (o) => lines(Object.entries(o.status?.hard || {}).map(([k, v]) => `${k}: ${o.status.used?.[k] ?? 0} / ${v}`)) }] },
  { title: "LimitRanges", kind: "LimitRange", v: "v1", plural: "limitranges", ns: true, abbr: "LR", cols: [] },
  { title: "CustomResourceDefinitions", kind: "CustomResourceDefinition", g: "apiextensions.k8s.io", v: "v1", plural: "customresourcedefinitions", abbr: "CRD", cols: [
    { title: "Group", cell: (o) => o.spec.group, sort: (o) => o.spec.group }, { title: "Scope", cell: (o) => o.spec.scope }] },
  { title: "IP pools", kind: "IPPool", g: "crd.projectcalico.org", v: "v1", plural: "ippools", calico: true, abbr: "IP", cols: [
    { title: "CIDR", cell: (o) => mono(o.spec.cidr) },
    { title: "Encapsulation", cell: (o) => (o.spec.vxlanMode && o.spec.vxlanMode !== "Never" ? `VXLAN ${o.spec.vxlanMode}` : o.spec.ipipMode && o.spec.ipipMode !== "Never" ? `IPIP ${o.spec.ipipMode}` : "None") },
    { title: "NAT out", cell: (o) => (o.spec.natOutgoing ? "Yes" : "No") },
    { title: "Use", cell: (o) => (o.spec.allowedUses || ["Workload", "Tunnel"]).join(", ") },
    { title: "Disabled", cell: (o) => (o.spec.disabled ? "Yes" : "") }] },
  { title: "Global network policies", kind: "GlobalNetworkPolicy", g: "crd.projectcalico.org", v: "v1", plural: "globalnetworkpolicies", calico: true, abbr: "GNP", cols: [
    { title: "Tier", cell: (o) => o.spec.tier || "default" }, { title: "Order", cell: (o) => o.spec.order ?? "", sort: (o) => o.spec.order ?? 0 },
    { title: "Selector", cell: (o) => mono(o.spec.selector || "all()") }, { title: "Types", cell: (o) => (o.spec.types || []).join(", ") }] },
  { title: "Calico network policies", kind: "NetworkPolicy", g: "crd.projectcalico.org", v: "v1", plural: "networkpolicies", ns: true, calico: true, abbr: "CNP", cols: [
    { title: "Order", cell: (o) => o.spec.order ?? "" }, { title: "Selector", cell: (o) => mono(o.spec.selector || "all()") }] },
  { title: "Global network sets", kind: "GlobalNetworkSet", g: "crd.projectcalico.org", v: "v1", plural: "globalnetworksets", calico: true, abbr: "GNS", cols: [
    { title: "Nets", cell: (o) => (o.spec.nets || []).length }] },
  { title: "Host endpoints", kind: "HostEndpoint", g: "crd.projectcalico.org", v: "v1", plural: "hostendpoints", calico: true, abbr: "HEP", cols: [
    { title: "Node", cell: (o) => o.spec.node }, { title: "Interface", cell: (o) => o.spec.interfaceName }] },
  { title: "BGP peers", kind: "BGPPeer", g: "crd.projectcalico.org", v: "v1", plural: "bgppeers", calico: true, abbr: "BGP", cols: [
    { title: "Peer", cell: (o) => mono(o.spec.peerIP || o.spec.peerSelector || "") }, { title: "AS", cell: (o) => o.spec.asNumber },
    { title: "Nodes", cell: (o) => o.spec.nodeSelector || o.spec.node || "all()" }] },
  { title: "BGP configuration", kind: "BGPConfiguration", g: "crd.projectcalico.org", v: "v1", plural: "bgpconfigurations", calico: true, abbr: "BGP", cols: [
    { title: "AS", cell: (o) => o.spec.asNumber }, { title: "Node mesh", cell: (o) => (o.spec.nodeToNodeMeshEnabled === false ? "Off" : "On") },
    { title: "Announced", cell: (o) => [...(o.spec.serviceClusterIPs || []), ...(o.spec.serviceExternalIPs || []), ...(o.spec.serviceLoadBalancerIPs || [])].map((c: any) => c.cidr).join(", ") || "-" }] },
  { title: "Felix configuration", kind: "FelixConfiguration", g: "crd.projectcalico.org", v: "v1", plural: "felixconfigurations", calico: true, abbr: "FC", cols: [
    { title: "Dataplane", cell: (o) => (o.spec.bpfEnabled ? "eBPF" : o.spec.nftablesMode === "Enabled" ? "nftables" : "iptables") },
    { title: "WireGuard", cell: (o) => (o.spec.wireguardEnabled ? "On" : "Off") }, { title: "Log", cell: (o) => o.spec.logSeverityScreen || "" }] },
  { title: "Cilium network policies", kind: "CiliumNetworkPolicy", g: "cilium.io", v: "v2", plural: "ciliumnetworkpolicies", ns: true, cilium: true, abbr: "CNP", cols: [
    { title: "Endpoints", cell: (o) => mono(JSON.stringify((o.spec?.endpointSelector || o.specs?.[0]?.endpointSelector || {}).matchLabels || {})) },
    { title: "Rules", cell: (o) => ciliumRules(o) }] },
  { title: "Cilium clusterwide policies", kind: "CiliumClusterwideNetworkPolicy", g: "cilium.io", v: "v2", plural: "ciliumclusterwidenetworkpolicies", cilium: true, abbr: "CCNP", cols: [
    { title: "Applies to", cell: (o) => (o.spec?.nodeSelector ? "Nodes" : "Pods") }, { title: "Rules", cell: (o) => ciliumRules(o) }] },
  { title: "LoadBalancer IP pools", kind: "CiliumLoadBalancerIPPool", g: "cilium.io", v: "v2", plural: "ciliumloadbalancerippools", cilium: true, abbr: "LB", cols: [
    { title: "Addresses", cell: (o) => mono((o.spec?.blocks || []).map((b: any) => b.cidr || `${b.start}-${b.stop || b.start}`).join(", ")) },
    { title: "Disabled", cell: (o) => (o.spec?.disabled ? "Yes" : "") },
    { title: "Free", cell: (o) => (o.status?.conditions || []).find((c: any) => c.type === "cilium.io/IPsAvailable")?.message ?? "" }] },
  { title: "Cilium nodes", kind: "CiliumNode", g: "cilium.io", v: "v2", plural: "ciliumnodes", cilium: true, abbr: "CN", cols: [
    { title: "Address", cell: (o) => mono((o.spec?.addresses || []).find((a: any) => a.type === "InternalIP")?.ip || "") },
    { title: "Pod CIDRs", cell: (o) => mono((o.spec?.ipam?.podCIDRs || []).join(", ")) },
    { title: "Encryption key", cell: (o) => (o.spec?.encryption?.key ? `#${o.spec.encryption.key}` : "") }] },
  { title: "BGP cluster configs", kind: "CiliumBGPClusterConfig", g: "cilium.io", v: "v2", plural: "ciliumbgpclusterconfigs", cilium: true, abbr: "BGP", cols: [
    { title: "Instances", cell: (o) => (o.spec?.bgpInstances || []).map((i: any) => `${i.name} (AS ${i.localASN ?? "?"})`).join(", ") },
    { title: "Peers", cell: (o) => (o.spec?.bgpInstances || []).reduce((n: number, i: any) => n + (i.peers || []).length, 0) }] },
  { title: "L2 announcement policies", kind: "CiliumL2AnnouncementPolicy", g: "cilium.io", v: "v2alpha1", plural: "ciliuml2announcementpolicies", cilium: true, abbr: "L2", cols: [
    { title: "Announces", cell: (o) => [o.spec?.loadBalancerIPs && "LoadBalancer IPs", o.spec?.externalIPs && "External IPs"].filter(Boolean).join(", ") || "-" },
    { title: "Interfaces", cell: (o) => (o.spec?.interfaces || []).join(", ") || "all" }] },
  { title: "Address pools", kind: "IPAddressPool", g: "metallb.io", v: "v1beta1", plural: "ipaddresspools", ns: true, metallb: true, abbr: "LB", cols: [
    { title: "Addresses", cell: (o) => mono((o.spec?.addresses || []).join(", ")) },
    { title: "Auto assign", cell: (o) => (o.spec?.autoAssign === false ? "No" : "Yes") },
    { title: "In use", cell: (o) => (o.status ? `${(o.status.assignedIPv4 ?? 0) + (o.status.assignedIPv6 ?? 0)} of ${(o.status.assignedIPv4 ?? 0) + (o.status.assignedIPv6 ?? 0) + (o.status.availableIPv4 ?? 0) + (o.status.availableIPv6 ?? 0)}` : "") }] },
  { title: "Layer 2 advertisements", kind: "L2Advertisement", g: "metallb.io", v: "v1beta1", plural: "l2advertisements", ns: true, metallb: true, abbr: "L2", cols: [
    { title: "Pools", cell: (o) => (o.spec?.ipAddressPools || []).join(", ") || "all" },
    { title: "Interfaces", cell: (o) => (o.spec?.interfaces || []).join(", ") || "all" }] },
  { title: "BGP peers", kind: "BGPPeer", g: "metallb.io", v: "v1beta2", plural: "bgppeers", ns: true, metallb: true, abbr: "BGP", cols: [
    { title: "Peer", cell: (o) => mono(`${o.spec?.peerAddress ?? ""}${o.spec?.peerPort && o.spec.peerPort !== 179 ? `:${o.spec.peerPort}` : ""}`) },
    { title: "AS", cell: (o) => bgpSession(o) }, { title: "Hold time", cell: (o) => o.spec?.holdTime || "" }] },
  { title: "BGP advertisements", kind: "BGPAdvertisement", g: "metallb.io", v: "v1beta1", plural: "bgpadvertisements", ns: true, metallb: true, abbr: "ADV", cols: [
    { title: "Pools", cell: (o) => (o.spec?.ipAddressPools || []).join(", ") || "all" },
    { title: "Aggregation", cell: (o) => `/${o.spec?.aggregationLength ?? 32}` },
    { title: "Communities", cell: (o) => (o.spec?.communities || []).join(", ") || "-" }] },
  { title: "Git repositories", kind: "GitRepository", g: "source.toolkit.fluxcd.io", v: "v1", plural: "gitrepositories", ns: true, gitops: true, abbr: "GIT", cols: [
    { title: "URL", cell: (o) => mono(o.spec?.url || "") },
    { title: "Ref", cell: (o) => o.spec?.ref?.branch || o.spec?.ref?.tag || o.spec?.ref?.semver || o.spec?.ref?.commit || "" },
    { title: "Ready", cell: (o) => <StatusLabel status={fluxReady(o)} /> }, { title: "Revision", cell: (o) => mono(o.status?.artifact?.revision || "") }] },
  { title: "Kustomizations", kind: "Kustomization", g: "kustomize.toolkit.fluxcd.io", v: "v1", plural: "kustomizations", ns: true, gitops: true, abbr: "KS", cols: [
    { title: "Source", cell: (o) => `${o.spec?.sourceRef?.kind || ""}/${o.spec?.sourceRef?.name || ""}` }, { title: "Path", cell: (o) => mono(o.spec?.path || "./") },
    { title: "Ready", cell: (o) => <StatusLabel status={fluxReady(o)} /> }, { title: "Applied", cell: (o) => mono(o.status?.lastAppliedRevision || "") }] },
  { title: "Helm repositories", kind: "HelmRepository", g: "source.toolkit.fluxcd.io", v: "v1", plural: "helmrepositories", ns: true, gitops: true, abbr: "HR", cols: [
    { title: "URL", cell: (o) => mono(o.spec?.url || "") }, { title: "Type", cell: (o) => o.spec?.type || "default" }] },
  { title: "Helm releases", kind: "HelmRelease", g: "helm.toolkit.fluxcd.io", v: "v2", plural: "helmreleases", ns: true, gitops: true, abbr: "HR", cols: [
    { title: "Chart", cell: (o) => o.spec?.chart?.spec?.chart || o.spec?.chartRef?.name || "" }, { title: "Version", cell: (o) => o.status?.history?.[0]?.chartVersion || o.spec?.chart?.spec?.version || "" },
    { title: "Ready", cell: (o) => <StatusLabel status={fluxReady(o)} /> }] },
  { title: "Applications", kind: "Application", g: "argoproj.io", v: "v1alpha1", plural: "applications", ns: true, gitops: true, abbr: "APP", cols: [
    { title: "Project", cell: (o) => o.spec?.project || "default" },
    { title: "Source", cell: (o) => mono(`${o.spec?.source?.repoURL || o.spec?.sources?.[0]?.repoURL || ""} ${o.spec?.source?.path || o.spec?.source?.chart || ""}`.trim()) },
    { title: "Sync", cell: (o) => <StatusLabel status={argoSync(o)} /> }, { title: "Health", cell: (o) => <StatusLabel status={argoHealth(o)} /> }] },
  { title: "ApplicationSets", kind: "ApplicationSet", g: "argoproj.io", v: "v1alpha1", plural: "applicationsets", ns: true, gitops: true, abbr: "AS", cols: [
    { title: "Generators", cell: (o) => (o.spec?.generators || []).map((g: any) => Object.keys(g)[0]).join(", ") || "-" },
    { title: "Applications", cell: (o) => (o.status?.resources || []).length || "" }] },
  { title: "Argo CD projects", kind: "AppProject", g: "argoproj.io", v: "v1alpha1", plural: "appprojects", ns: true, gitops: true, abbr: "PRJ", cols: [
    { title: "Repositories", cell: (o) => lines(o.spec?.sourceRepos || []) },
    { title: "Destinations", cell: (o) => lines((o.spec?.destinations || []).map((d: any) => `${d.namespace || "*"} @ ${d.name || d.server || "*"}`)) }] },
  { title: "ClusterOperators", kind: "ClusterOperator", g: "config.sk8s.io", v: "v1", plural: "clusteroperators", abbr: "CO", cols: [
    { title: "Version", cell: (o) => (o.status?.versions || [])[0]?.version || "-" },
    { title: "Available", cell: (o) => <StatusLabel status={condText(o, "Available", "Available", "Unavailable")} /> },
    { title: "Degraded", cell: (o) => cond(o, "Degraded") === "True" ? <StatusLabel status="Degraded" /> : "-" }] },
  { title: "Installed Operators", kind: "ClusterServiceVersion", g: "operators.sk8s.io", v: "v1", plural: "clusterserviceversions", ns: true, abbr: "CSV", cols: [
    { title: "Version", cell: (o) => o.spec.version }, { title: "Status", cell: (o) => <StatusLabel status={o.status?.phase || "Pending"} /> }] },
  { title: "Subscriptions", kind: "Subscription", g: "operators.sk8s.io", v: "v1", plural: "subscriptions", ns: true, abbr: "SUB", cols: [
    { title: "Package", cell: (o) => o.spec.name }, { title: "Channel", cell: (o) => o.spec.channel || "default" },
    { title: "Installed", cell: (o) => o.status?.installedCSV || "-" }, { title: "State", cell: (o) => o.status?.state || "-" }] },
  { title: "CatalogSources", kind: "CatalogSource", g: "operators.sk8s.io", v: "v1", plural: "catalogsources", ns: true, abbr: "CS", cols: [
    { title: "Display name", cell: (o) => o.spec.displayName }, { title: "Packages", cell: (o) => o.status?.packages ?? "-" },
    { title: "State", cell: (o) => <StatusLabel status={o.status?.state === "READY" ? "Ready" : o.status?.state || "Unknown"} /> }] },
  { title: "PackageManifests", kind: "PackageManifest", g: "operators.sk8s.io", v: "v1", plural: "packagemanifests", abbr: "PM", cols: [
    { title: "Catalog", cell: (o) => o.status?.catalogSourceDisplayName || o.status?.catalogSource }] },
  { title: "Events", kind: "Event", v: "v1", plural: "events", ns: true, abbr: "E", cols: [
    { title: "Type", cell: (o) => <StatusLabel status={o.type === "Warning" ? "Warning" : "Normal"} />, sort: (o) => o.type },
    { title: "Reason", cell: (o) => o.reason, sort: (o) => o.reason },
    { title: "Object", cell: (o) => `${o.involvedObject.kind}/${o.involvedObject.name}` },
    { title: "Message", cell: (o) => o.message }] },
];

const keys = ["pods", "deployments", "statefulsets", "daemonsets", "jobs", "cronjobs", "services", "ingresses", "networkpolicies", "pvcs", "pvs",
  "storageclasses", "configmaps", "secrets", "nodes", "nodepools", "nodereplacements", "rolebindings", "clusterrolebindings", "roles", "clusterroles", "serviceaccounts",
  "resourcequotas", "limitranges", "crds", "ippools", "globalnetworkpolicies", "calicopolicies", "globalnetworksets", "hostendpoints", "bgppeers",
  "bgpconfigurations", "felixconfigurations", "ciliumnetworkpolicies", "ciliumclusterwidepolicies", "ciliumlbpools", "ciliumnodes",
  "ciliumbgpclusterconfigs", "ciliuml2policies", "metallbpools", "metallbl2", "metallbpeers", "metallbadvertisements", "gitrepositories", "kustomizations", "helmrepositories", "helmreleases", "applications", "applicationsets", "appprojects", "clusteroperators", "clusterserviceversions", "subscriptions", "catalogsources",
  "packagemanifests", "events"];
export const R: Record<string, Res> = Object.fromEntries(defs.map((d, i) => [keys[i], { ...d, key: keys[i] }]));

const base = (r: Res) => (r.g ? `/apis/${r.g}/${r.v}` : `/api/${r.v}`);
export const listPath = (r: Res, ns?: string) => base(r) + (r.ns && ns ? `/namespaces/${encodeURIComponent(ns)}` : "") + "/" + r.plural;
export const objPath = (r: Res, ns: string, name: string) =>
  base(r) + (r.ns ? `/namespaces/${encodeURIComponent(ns)}` : "") + `/${r.plural}/${encodeURIComponent(name)}`;
export const findByKind = (apiVersion: string, kind: string) =>
  Object.values(R).find((r) => r.kind === kind && (r.g ? `${r.g}/${r.v}` : r.v) === apiVersion);

// Custom resources of installed operators: "cr~<group>~<version>~<plural>~<Kind>~<n|c>".
export function dynKey(group: string, version: string, plural: string, kind: string, namespaced: boolean) {
  return ["cr", group, version, plural, kind, namespaced ? "n" : "c"].join("~");
}
export function resource(key: string): Res | undefined {
  if (R[key]) return R[key];
  const p = key.split("~");
  if (p[0] !== "cr" || p.length !== 6) return undefined;
  return { key, title: p[4], kind: p[4], g: p[1] || undefined, v: p[2], plural: p[3], ns: p[5] === "n", abbr: p[4].replace(/[a-z]/g, "").slice(0, 3) || p[4][0],
    cols: [{ title: "Status", cell: (o: any) => <StatusLabel status={o.status?.phase || (cond(o, "Ready") === "True" ? "Ready" : o.status ? cond(o, "Ready") === "False" ? "NotReady" : "Unknown" : "Pending")} /> }] };
}

// Kinds the console does not know (an operator's CRDs): ask API discovery.
const disc = new Map<string, Promise<any>>();
export async function resolveKind(apiVersion: string, kind: string): Promise<Res | undefined> {
  const known = findByKind(apiVersion, kind);
  if (known) return known;
  const path = apiVersion.includes("/") ? `/apis/${apiVersion}` : `/api/${apiVersion}`;
  if (!disc.has(path)) disc.set(path, k8s(path).catch(() => null));
  const d = await disc.get(path);
  if (!d) disc.delete(path);
  const hit = (d?.resources || []).find((r: any) => r.kind === kind && !r.name.includes("/"));
  if (!hit) return undefined;
  const [g, v] = apiVersion.includes("/") ? apiVersion.split("/") : ["", apiVersion];
  return resource(dynKey(g, v, hit.name, kind, hit.namespaced));
}
