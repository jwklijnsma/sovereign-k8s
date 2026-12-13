// The small round kind badge OpenShift puts in front of resource names.
const colours: Record<string, string> = {
  Pod: "#0066cc", Deployment: "#004080", StatefulSet: "#004080", DaemonSet: "#004080", Job: "#4f5255", CronJob: "#4f5255",
  Service: "#3e8635", Ingress: "#3e8635", Node: "#8476d1", NodePool: "#8476d1", Project: "#73c5c5", Namespace: "#73c5c5",
};
export function ResourceIcon({ kind, abbr }: { kind: string; abbr: string }) {
  return <span className="sk8s-kind" style={{ background: colours[kind] || "#6a6e73" }} title={kind}>{abbr}</span>;
}
