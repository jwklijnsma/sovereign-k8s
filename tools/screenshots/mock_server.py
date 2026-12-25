"""Mock console backend for documentation screenshots: example data only."""
import json
import time, os, re, sys, mimetypes
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import urlparse

STATIC = sys.argv[1]
T = "2026-12-01T09:00:00Z"
def meta(name, ns=None, labels=None, **kw):
    m = {"name": name, "uid": f"uid-{ns or 'c'}-{name}", "creationTimestamp": T}
    if ns: m["namespace"] = ns
    if labels: m["labels"] = labels
    m.update(kw); return m
def conds(**kw):
    return [{"type": k, "status": v, "lastTransitionTime": T, "reason": "AsExpected", "message": ""} for k, v in kw.items()]

VER = "2026.12.15-3f9a1c2"
def node(name, ip, cp, cpu, mem, old=False, pool=True):
    labels = {"kubernetes.io/hostname": name}
    if cp: labels["node-role.kubernetes.io/control-plane"] = ""
    else:
        labels["node-role.kubernetes.io/worker"] = ""
        if pool: labels["sk8s.io/nodepool"] = "workers"
    return {"apiVersion": "v1", "kind": "Node", "metadata": meta(name, labels=labels), "spec": {},
            "status": {"conditions": [{"type": "Ready", "status": "True", "lastTransitionTime": T}],
                       "allocatable": {"cpu": str(cpu), "memory": f"{mem}Gi", "pods": "110"}, "capacity": {"cpu": str(cpu), "memory": f"{mem}Gi"},
                       "addresses": [{"type": "InternalIP", "address": ip}, {"type": "Hostname", "address": name}],
                       "nodeInfo": {"kubeletVersion": "v1.37.4", "osImage": "Debian GNU/Linux 12 (bookworm)" if old else "Debian GNU/Linux 13 (trixie)",
                                    "kernelVersion": "6.1.0-40-amd64" if old else "6.12.48+deb13-amd64", "containerRuntimeVersion": "containerd://2.2.1", "architecture": "amd64"}}}
NODES = [node("lab-cp-1", "192.168.1.61", True, 4, 8), node("lab-cp-2", "192.168.1.62", True, 4, 8), node("lab-cp-3", "192.168.1.63", True, 4, 8),
         node("lab-worker-1", "192.168.1.71", False, 4, 8, pool=False), node("lab-worker-2", "192.168.1.72", False, 4, 8, old=True, pool=False),
         node("lab-worker-3", "192.168.1.73", False, 4, 8, old=True, pool=False), node("lab-workers-9004", "192.168.1.120", False, 4, 8)]
def rep(name, nodename, created, phase=None, msg=None, by="autoscaler"):
    r = {"apiVersion": "sk8s.io/v1alpha1", "kind": "NodeReplacement", "metadata": dict(meta(name), creationTimestamp=created), "spec": {"nodeName": nodename}}
    if phase: r["status"] = {"phase": phase, "message": msg, "executor": by}
    return r
C = "2026-12-15T09:15:00Z"
REPS = [rep("r20261215-091500-01-lab-worker-1", "lab-worker-1", C, "Done", "made again from the current template"),
        rep("r20261215-091500-02-lab-worker-2", "lab-worker-2", C, "Joining", "joining the cluster"),
        rep("r20261215-091500-03-lab-worker-3", "lab-worker-3", C),
        rep("r20261215-091500-04-lab-cp-2", "lab-cp-2", C, "Pending", "a control-plane node: waits for the agent on the installer host (./sk8s.sh update-agent)", "installer"),
        rep("r20261215-091500-05-lab-cp-3", "lab-cp-3", C),
        rep("r20261215-091500-06-lab-cp-1", "lab-cp-1", C)]
AGENT = {"apiVersion": "v1", "kind": "ConfigMap", "metadata": meta("sk8s-installer-agent", "sk8s-system"),
         "data": {"heartbeat": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()), "bundle": VER, "templateState": "Completed", "templateBundle": VER,
                  "templateRequest": "2026-12-15T07:40:00Z", "nodeOS": "debian-13", "templateNodeOS": "debian-13",
                  "nodeOSAvailable": "debian-13=Debian 13 (trixie);ubuntu-24.04=Ubuntu 24.04 LTS (noble)", "templateMessage": "", "templateCompletionTime": "2026-12-15T07:52:00Z"}}
def pod(name, ns, nodename, cpu="100m", mem="128Mi", image="registry.lab.example.eu:5000/shop/web:1.4.2", restarts=0):
    return {"apiVersion": "v1", "kind": "Pod", "metadata": meta(name, ns, {"app": name.rsplit("-", 2)[0]}),
            "spec": {"nodeName": nodename, "containers": [{"name": "main", "image": image, "resources": {"requests": {"cpu": cpu, "memory": mem}}}]},
            "status": {"phase": "Running", "podIP": "10.244.1.%d" % (10 + len(name)), "containerStatuses": [{"name": "main", "ready": True, "restartCount": restarts, "state": {"running": {"startedAt": T}}}]}}
PODS = []
for i, (n, ns, cpu, mem) in enumerate([("web-6d9f7c5b8-x2kqp", "shop", "250m", "256Mi"), ("web-6d9f7c5b8-m8rtz", "shop", "250m", "256Mi"), ("api-7b5c9d6f4-q9wkl", "shop", "500m", "512Mi"),
        ("api-7b5c9d6f4-t4hnv", "shop", "500m", "512Mi"), ("orders-db-1", "shop", "500m", "1Gi"), ("orders-db-2", "shop", "500m", "1Gi"), ("worker-5f8d7c9b6-zp4mx", "shop", "250m", "256Mi"),
        ("docs-84c6b7d9f-l2vnc", "intranet", "100m", "128Mi"), ("wiki-0", "intranet", "250m", "512Mi"), ("coredns-6c8d9b7f5-abcde", "kube-system", "100m", "70Mi"),
        ("coredns-6c8d9b7f5-fghij", "kube-system", "100m", "70Mi"), ("cilium-operator-5d7f8c9b6-klmno", "kube-system", "100m", "128Mi"), ("traefik-x7k2m", "sk8s-ingress", "100m", "128Mi"),
        ("traefik-p9d4w", "sk8s-ingress", "100m", "128Mi"), ("console-6f7d8c9b5-rstuv", "sk8s-console", "50m", "64Mi"), ("console-6f7d8c9b5-wxyza", "sk8s-console", "50m", "64Mi"),
        ("dex-7c8d9f6b5-bcdef", "sk8s-auth", "50m", "64Mi"), ("sk8s-operator-5b6c7d8f9-ghijk", "sk8s-system", "50m", "64Mi"), ("metrics-server-8d9f7c6b5-lmnop", "kube-system", "100m", "200Mi"),
        ("source-controller-7d8f9c6b5-qrstu", "flux-system", "50m", "64Mi"), ("kustomize-controller-6c7d8f9b5-vwxyz", "flux-system", "100m", "64Mi")]):
    PODS.append(pod(n, ns, NODES[3 + i % 3]["metadata"]["name"] if ns in ("shop", "intranet") else NODES[i % 3]["metadata"]["name"], cpu, mem))
for i in range(3):
    PODS.append(pod(f"cilium-{'abc'[i]}8x2q", "kube-system", NODES[i]["metadata"]["name"], "100m", "256Mi"))
    PODS.append(pod(f"kube-apiserver-lab-cp-{i+1}", "kube-system", f"lab-cp-{i+1}", "250m", "512Mi"))
    PODS.append(pod(f"etcd-lab-cp-{i+1}", "kube-system", f"lab-cp-{i+1}", "100m", "256Mi"))
def deploy(name, ns, n):
    return {"apiVersion": "apps/v1", "kind": "Deployment", "metadata": meta(name, ns, generation=1), "spec": {"replicas": n},
            "status": {"replicas": n, "readyReplicas": n, "availableReplicas": n, "updatedReplicas": n, "observedGeneration": 1}}
DEPLOYS = [deploy("web", "shop", 2), deploy("api", "shop", 2), deploy("worker", "shop", 1), deploy("docs", "intranet", 1), deploy("coredns", "kube-system", 2),
           deploy("console", "sk8s-console", 2), deploy("dex", "sk8s-auth", 1), deploy("sk8s-operator", "sk8s-system", 1), deploy("metrics-server", "kube-system", 1)]
PVCS = [{"apiVersion": "v1", "kind": "PersistentVolumeClaim", "metadata": meta(n, ns), "spec": {"resources": {"requests": {"storage": s}}, "storageClassName": "sk8s-local", "accessModes": ["ReadWriteOnce"]},
         "status": {"phase": "Bound", "capacity": {"storage": s}}} for n, ns, s in [("orders-db-1", "shop", "20Gi"), ("orders-db-2", "shop", "20Gi"), ("wiki-data", "intranet", "10Gi")]]
def co(name, version, avail="True", prog="False", degr="False", msg=""):
    c = conds(Available=avail, Progressing=prog, Degraded=degr, Upgradeable="True")
    if msg: c[1]["message"] = msg
    return {"apiVersion": "config.sk8s.io/v1", "kind": "ClusterOperator", "metadata": meta(name), "spec": {},
            "status": {"conditions": c, "versions": [{"name": "operator", "version": version}], "relatedObjects": []}}
COS = [co("console", VER), co("dns", "v1.14.3"), co("gitops", "v2.10.2"), co("identity", "v2.46.1"), co("ingress", "v3.8.3"), co("metrics", "v0.9.2"),
       co("network", "v1.20.5"), co("node-autoscaling", VER), co("operator-lifecycle", VER), co("storage", "v0.0.36"), co("updates", VER)]
CV = {"apiVersion": "config.sk8s.io/v1", "kind": "ClusterVersion", "metadata": meta("version"), "spec": {"channel": "stable", "desiredUpdate": {"version": VER}},
      "status": {"desired": {"version": VER}, "observedGeneration": 1, "conditions": conds(Available="True", Progressing="False", Failing="False"),
                 "history": [{"version": VER, "state": "Completed", "startedTime": "2026-12-15T07:10:00Z", "completionTime": "2026-12-15T07:31:00Z"},
                             {"version": "2026.12.01-a41d0be", "state": "Completed", "startedTime": T, "completionTime": "2026-12-01T09:24:00Z"}], "availableUpdates": []}}
POOLS = [{"apiVersion": "sk8s.io/v1alpha1", "kind": "NodePool", "metadata": meta("workers"),
          "spec": {"replicas": 3, "autoscaling": {"enabled": True, "minReplicas": 2, "maxReplicas": 6}, "template": {"cores": 4, "memoryMiB": 8192, "diskGB": 60}},
          "status": {"readyReplicas": 3, "replicas": 3, "phase": "Ready", "conditions": conds(Ready="True")}},
         {"apiVersion": "sk8s.io/v1alpha1", "kind": "NodePool", "metadata": meta("batch"),
          "spec": {"replicas": 0, "autoscaling": {"enabled": True, "minReplicas": 0, "maxReplicas": 4}, "template": {"cores": 8, "memoryMiB": 16384, "diskGB": 80}},
          "status": {"readyReplicas": 0, "replicas": 0, "phase": "Ready", "conditions": conds(Ready="True")}}]
def cr(api, kind, name, ns=None, spec=None, status=None):
    return {"apiVersion": api, "kind": kind, "metadata": meta(name, ns), "spec": spec or {}, "status": status or {}}
ready = {"conditions": [{"type": "Ready", "status": "True", "reason": "Succeeded", "lastTransitionTime": T}]}
DATA = {
  "/version": {"gitVersion": "v1.37.4", "major": "1", "minor": "37"},
  "/apis/config.sk8s.io/v1/clusterversions/version": CV,
  "/apis/config.sk8s.io/v1/clusterversions": [CV],
  "/apis/config.sk8s.io/v1/clusteroperators": COS,
  "/api/v1/nodes": NODES, "/apis/sk8s.io/v1alpha1/nodepools": POOLS, "/apis/sk8s.io/v1alpha1/nodereplacements": REPS,
  "/api/v1/namespaces/sk8s-system/configmaps/sk8s-installer-agent": AGENT, "/api/v1/pods": PODS, "/apis/apps/v1/deployments": DEPLOYS,
  "/api/v1/persistentvolumeclaims": PVCS, "/api/v1/events": [],
  "/apis/crd.projectcalico.org/v1/ippools": [
      cr("crd.projectcalico.org/v1", "IPPool", "default-ipv4-ippool", spec={"cidr": "10.244.0.0/16", "vxlanMode": "CrossSubnet", "ipipMode": "Never", "natOutgoing": True, "blockSize": 26}),
      cr("crd.projectcalico.org/v1", "IPPool", "loadbalancer", spec={"cidr": "192.168.1.192/27", "vxlanMode": "Never", "ipipMode": "Never", "natOutgoing": False, "allowedUses": ["LoadBalancer"]}),
      cr("crd.projectcalico.org/v1", "IPPool", "batch", spec={"cidr": "10.245.0.0/18", "vxlanMode": "Always", "ipipMode": "Never", "natOutgoing": True, "disabled": True})],
  "/apis/cilium.io/v2/ciliumloadbalancerippools": [
      cr("cilium.io/v2", "CiliumLoadBalancerIPPool", "default", spec={"blocks": [{"cidr": "192.168.1.192/27"}]}, status={"conditions": [{"type": "cilium.io/IPsAvailable", "status": "True", "message": "27"}]}),
      cr("cilium.io/v2", "CiliumLoadBalancerIPPool", "dmz", spec={"blocks": [{"start": "192.168.1.230", "stop": "192.168.1.239"}], "serviceSelector": {"matchLabels": {"zone": "dmz"}}}, status={"conditions": [{"type": "cilium.io/IPsAvailable", "status": "True", "message": "8"}]}),
      cr("cilium.io/v2", "CiliumLoadBalancerIPPool", "spare", spec={"blocks": [{"cidr": "192.168.1.240/29"}], "disabled": True}, status={"conditions": [{"type": "cilium.io/IPsAvailable", "status": "True", "message": "8"}]})],
  "/apis/cilium.io/v2/ciliumnetworkpolicies": [
      cr("cilium.io/v2", "CiliumNetworkPolicy", "web-from-router", "shop", {"endpointSelector": {"matchLabels": {"app": "web"}}, "ingress": [{}]}),
      cr("cilium.io/v2", "CiliumNetworkPolicy", "api-from-web", "shop", {"endpointSelector": {"matchLabels": {"app": "api"}}, "ingress": [{}], "egress": [{}, {}]}),
      cr("cilium.io/v2", "CiliumNetworkPolicy", "db-from-api", "shop", {"endpointSelector": {"matchLabels": {"app": "orders-db"}}, "ingress": [{}], "egressDeny": [{}]}),
      cr("cilium.io/v2", "CiliumNetworkPolicy", "wiki-dns-only", "intranet", {"endpointSelector": {"matchLabels": {"app": "wiki"}}, "egress": [{}]})],
  "/apis/metallb.io/v1beta1/ipaddresspools": [
      cr("metallb.io/v1beta1", "IPAddressPool", "default", "metallb-system", {"addresses": ["192.168.1.192/27"], "autoAssign": True}, {"assignedIPv4": 5, "availableIPv4": 27}),
      cr("metallb.io/v1beta1", "IPAddressPool", "public", "metallb-system", {"addresses": ["192.168.50.0/24", "192.168.51.10-192.168.51.20"], "autoAssign": False}, {"assignedIPv4": 12, "availableIPv4": 255}),
      cr("metallb.io/v1beta1", "IPAddressPool", "dmz", "metallb-system", {"addresses": ["192.168.1.230-192.168.1.239"], "autoAssign": True}, {"assignedIPv4": 2, "availableIPv4": 8})],
  "/apis/source.toolkit.fluxcd.io/v1/gitrepositories": [
      cr("source.toolkit.fluxcd.io/v1", "GitRepository", "cluster", "flux-system", {"url": "ssh://git@git.example.eu/platform/cluster.git", "ref": {"branch": "main"}, "interval": "5m"}, dict(ready, artifact={"revision": "main@sha1:4c1e9a7"})),
      cr("source.toolkit.fluxcd.io/v1", "GitRepository", "shop", "shop", {"url": "https://git.example.eu/shop/deploy.git", "ref": {"tag": "v1.4.2"}, "interval": "5m"}, dict(ready, artifact={"revision": "v1.4.2@sha1:9b2d3f0"})),
      cr("source.toolkit.fluxcd.io/v1", "GitRepository", "intranet", "intranet", {"url": "https://git.example.eu/intranet/deploy.git", "ref": {"branch": "main"}, "interval": "10m"},
         {"conditions": [{"type": "Ready", "status": "False", "reason": "GitOperationFailed", "lastTransitionTime": T}]})],
  "/apis/kustomize.toolkit.fluxcd.io/v1/kustomizations": [
      cr("kustomize.toolkit.fluxcd.io/v1", "Kustomization", "cluster", "flux-system", {"path": "./clusters/lab", "sourceRef": {"kind": "GitRepository", "name": "cluster"}, "prune": True}, dict(ready, lastAppliedRevision="main@sha1:4c1e9a7")),
      cr("kustomize.toolkit.fluxcd.io/v1", "Kustomization", "shop", "shop", {"path": "./production", "sourceRef": {"kind": "GitRepository", "name": "shop"}, "prune": True}, dict(ready, lastAppliedRevision="v1.4.2@sha1:9b2d3f0")),
      cr("kustomize.toolkit.fluxcd.io/v1", "Kustomization", "intranet", "intranet", {"path": "./", "sourceRef": {"kind": "GitRepository", "name": "intranet"}, "suspend": True}, dict(ready, lastAppliedRevision="main@sha1:77aa120"))],
}
PROJECTS = [{"name": n, "displayName": d, "description": desc, "status": "Active", "requester": "admin@example.eu", "created": T, "isProject": True}
            for n, d, desc in [("shop", "Web shop", "Storefront, API and order database"), ("intranet", "Intranet", "Docs and wiki")]]
CONFIG = {"clusterName": "lab", "version": VER, "apiURL": "https://api.lab.example.eu:6443", "appsDomain": "apps.lab.example.eu", "registry": "registry.lab.example.eu:5000", "sso": True, "tokenLogin": True}
ME = {"username": "admin@example.eu", "groups": ["platform-admins"], "isClusterAdmin": True}
SEEN = set()

def k8s(path):
    if path in DATA:
        v = DATA[path]
        return {"kind": "List", "apiVersion": "v1", "metadata": {"resourceVersion": "1"}, "items": v} if isinstance(v, list) else v
    m = re.match(r"^(/api/v1|/apis/[^/]+/[^/]+)/namespaces/([^/]+)/([^/]+)$", path)
    if m and (m.group(1) + "/" + m.group(3)) in DATA:
        items = [o for o in DATA[m.group(1) + "/" + m.group(3)] if o["metadata"].get("namespace") == m.group(2)]
        return {"kind": "List", "apiVersion": "v1", "metadata": {"resourceVersion": "1"}, "items": items}
    m = re.match(r"^(.*)/([^/]+)$", path)        # one object of a known list
    if m:
        base = re.sub(r"/namespaces/[^/]+", "", m.group(1))
        if base in DATA and isinstance(DATA[base], list):
            for o in DATA[base]:
                if o["metadata"]["name"] == m.group(2): return o
    SEEN.add(path)
    return None

class H(BaseHTTPRequestHandler):
    def log_message(self, *a): pass
    def send(self, code, body, ctype="application/json"):
        b = body if isinstance(body, bytes) else json.dumps(body).encode()
        ctype = ctype.replace("\r", "").replace("\n", "")  # the type can come from the request path; keep it out of the header line
        self.send_response(code); self.send_header("Content-Type", ctype); self.send_header("Content-Length", str(len(b))); self.end_headers(); self.wfile.write(b)
    def do_GET(self):
        p = urlparse(self.path).path
        if p == "/api/config": return self.send(200, CONFIG)
        if p == "/api/me": return self.send(200, ME)
        if p == "/api/projects": return self.send(200, PROJECTS)
        if p == "/__seen": return self.send(200, sorted(SEEN))
        if p.startswith("/api/kubernetes"):
            v = k8s(p[len("/api/kubernetes"):])
            if v is None:
                last = p.rstrip("/").split("/")[-1]
                if re.search(r"s$|ies$", last) and "/namespaces/" not in p or re.search(r"/namespaces/[^/]+/[^/]+$", p):
                    return self.send(200, {"kind": "List", "items": [], "metadata": {}})
                return self.send(404, {"kind": "Status", "code": 404, "message": "not found"})
            return self.send(200, v)
        # Only files found by walking STATIC are served: the request path picks
        # one from that list and is never used as a file name itself.
        files = {}
        for d, _, names in os.walk(STATIC):
            for n in names:
                full = os.path.join(d, n)
                files["/" + os.path.relpath(full, STATIC).replace(os.sep, "/")] = full
        f = files.get(p) or files["/index.html"]
        with open(f, "rb") as fh: self.send(200, fh.read(), mimetypes.guess_type(f)[0] or "application/octet-stream")
    do_POST = do_PUT = lambda self: self.send(200, {})

ThreadingHTTPServer(("127.0.0.1", 8765), H).serve_forever()
