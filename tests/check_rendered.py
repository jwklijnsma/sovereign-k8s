"""Parses every rendered template (YAML or TOML) and runs a few sanity checks."""
import glob
import json
import os
import sys
import tomllib

import yaml

out = sys.argv[1]
bad = 0
docs_seen = 0
for path in sorted(glob.glob(os.path.join(out, "*"))):
    if os.path.isdir(path):
        continue
    name = os.path.basename(path)
    with open(path) as f:
        text = f.read()
    try:
        if name == "keepalived_templates_keepalived.conf":
            for want in ("vrrp_instance", "unicast_peer", "track_script", "virtual_ipaddress", "chk_api", "chk_ingress"):
                if want not in text:
                    raise ValueError(f"keepalived.conf lacks {want}")
            if text.count("{") != text.count("}"):
                raise ValueError("keepalived.conf: unbalanced braces")
        elif name == "addons_templates_cilium_values.yaml":
            # Helm values, not Kubernetes objects (empty unless cni.plugin is cilium).
            vals = yaml.safe_load(text)
            if vals is not None and not isinstance(vals, dict):
                raise ValueError("Cilium values are not a mapping")
        elif name.endswith(".toml"):
            tomllib.loads(text)
        elif name.endswith((".yaml", ".yml")):
            for d in yaml.safe_load_all(text):
                if d is None:
                    continue
                docs_seen += 1
                if not ({"kind", "version", "runtime-endpoint"} & set(d)):
                    raise ValueError("document without kind")
                if d.get("kind") == "ConfigMap" and "template.json" in d.get("data", {}):
                    json.loads(d["data"]["template.json"])
                if d.get("kind") == "Secret" and "config.yaml" in d.get("stringData", {}):
                    cfg = yaml.safe_load(d["stringData"]["config.yaml"])
                    assert cfg["issuer"].startswith("https://"), "dex issuer"
        print(f"ok   {name}")
    except Exception as e:  # noqa: BLE001
        bad += 1
        print(f"FAIL {name}: {e}")
# With keepalived the router is a host-network DaemonSet on the ingress nodes.
traefik = os.path.join(out, "addons_templates_30-traefik.yaml")
if os.path.exists(traefik) and os.path.exists(os.path.join(out, "keepalived_templates_keepalived.conf")):
    with open(traefik) as f:
        tdocs = [d for d in yaml.safe_load_all(f.read()) if d]
    ds = next((d for d in tdocs if d["kind"] == "DaemonSet"), None)
    pod = ds["spec"]["template"]["spec"] if ds else {}
    args = pod["containers"][0]["args"] if ds else []
    if not (pod.get("hostNetwork") and pod.get("nodeSelector") == {"sk8s.io/ingress": ""}
            and "--entrypoints.websecure.address=:443" in args):
        bad += 1
        print("FAIL traefik: not a host-network DaemonSet on :443 with keepalived")
# Router protection: the chain the 443 entry point names must be defined, with
# every middleware it lists (a missing one makes Traefik refuse every request).
if os.path.exists(traefik):
    with open(traefik) as f:
        rdocs = [d for d in yaml.safe_load_all(f.read()) if d]
    wl = next((d for d in rdocs if d["kind"] in ("DaemonSet", "Deployment")), None)
    rargs = wl["spec"]["template"]["spec"]["containers"][0].get("args", []) if wl else []
    dyn = next((d for d in rdocs if d["kind"] == "ConfigMap" and "dynamic.yaml" in d.get("data", {})), None)
    mws = ((yaml.safe_load(dyn["data"]["dynamic.yaml"]) or {}).get("http") or {}).get("middlewares") or {} if dyn else {}
    named = [a.split("=", 1)[1] for a in rargs if a.startswith("--entrypoints.websecure.http.middlewares=")]
    if named:
        chain = (mws.get("sk8s-protect") or {}).get("chain", {}).get("middlewares", [])
        missing = [m for m in chain if m not in mws]
        if named != ["sk8s-protect@file"] or not chain or missing:
            bad += 1
            print(f"FAIL traefik: entry point uses {named}, chain {chain}, undefined middlewares {missing}")
    elif "sk8s-protect" in mws:
        bad += 1
        print("FAIL traefik: a protection chain is defined but the 443 entry point does not use it")
# Cross-checks for the Calico render pass.
calico_cfg = os.path.join(out, "addons_templates_calico_calico-config.yaml")
if os.path.exists(calico_cfg) and os.environ.get("EXPECT_CALICO"):
    with open(calico_cfg) as f:
        docs = [d for d in yaml.safe_load_all(f.read()) if d]
    kinds = [d["kind"] for d in docs]
    for want in ("IPPool", "FelixConfiguration", "BGPConfiguration", "BGPPeer", "KubeControllersConfiguration", "GlobalNetworkPolicy"):
        if want not in kinds:
            bad += 1
            print(f"FAIL calico-config: no {want}")
    felix = next(d for d in docs if d["kind"] == "FelixConfiguration")["spec"]
    if not (felix.get("bpfEnabled") is True and felix.get("bpfExternalServiceMode") == "DSR" and felix.get("routeRefreshInterval") == "90s"):
        bad += 1
        print(f"FAIL felix spec: {felix}")
    bgp = next(d for d in docs if d["kind"] == "BGPConfiguration")["spec"]
    if {"cidr": "192.168.1.192/27"} not in bgp.get("serviceLoadBalancerIPs", []) or bgp.get("bindMode") != "NodeIP":
        bad += 1
        print(f"FAIL bgp spec: {bgp}")
    with open(os.path.join(out, "kubeadm_templates_kubeadm-init.yaml")) as f:
        init = f.read()
    if "addon/kube-proxy" not in init or "KubeProxyConfiguration" in init:
        bad += 1
        print("FAIL kubeadm: eBPF dataplane must skip kube-proxy")
    print("calico checks done")
# Cross-checks for the Cilium render pass.
cilium_values = os.path.join(out, "addons_templates_cilium_values.yaml")
if os.path.exists(cilium_values) and os.environ.get("EXPECT_CILIUM"):

    def key_paths(d, prefix=""):
        """Every key path of a nested mapping (lists and scalars are leaves)."""
        paths = set()
        for k, v in d.items():
            if isinstance(v, dict) and v:
                paths |= key_paths(v, f"{prefix}{k}.")
            else:
                paths.add(f"{prefix}{k}")
        return paths

    with open(cilium_values) as f:
        vals = yaml.safe_load(f.read()) or {}
    registry = vals.get("image", {}).get("repository", "").split("/")[0]
    wants = {
        "kubeProxyReplacement": "true", "routingMode": "native", "l7Proxy": False,
        "ipv4NativeRoutingCIDR": "10.244.0.0/16", "policyEnforcementMode": "always",
    }
    for k, want in wants.items():
        if vals.get(k) != want:
            bad += 1
            print(f"FAIL cilium values: {k} = {vals.get(k)!r}, want {want!r}")
    nested = {
        "envoy.enabled": False, "encryption.enabled": True, "encryption.type": "wireguard",
        "hubble.relay.enabled": True, "hubble.tls.enabled": True, "ipam.mode": "cluster-pool",
        "bgpControlPlane.enabled": True, "operator.replicas": 3, "socketLB.enabled": True,
    }
    for path, want in nested.items():
        cur = vals
        for part in path.split("."):
            cur = cur.get(part) if isinstance(cur, dict) else None
        if cur != want:
            bad += 1
            print(f"FAIL cilium values: {path} = {cur!r}, want {want!r}")
    images = [vals.get("image", {}).get("repository", ""), vals.get("operator", {}).get("image", {}).get("override", ""),
              vals.get("hubble", {}).get("relay", {}).get("image", {}).get("repository", "")]
    if not registry or not all(i.startswith(registry + "/cilium/") for i in images):
        bad += 1
        print(f"FAIL cilium values: images not from the cluster registry: {images}")
    # The builder renders the chart with bundle/cilium-values-check.yaml: it
    # must set exactly the keys the installer sets.
    check_file = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "bundle", "cilium-values-check.yaml")
    if os.path.exists(check_file):
        with open(check_file) as f:
            want_keys = key_paths(yaml.safe_load(f.read()))
        got_keys = key_paths(vals)
        if got_keys != want_keys:
            bad += 1
            print(f"FAIL bundle/cilium-values-check.yaml is out of step with the installer: "
                  f"missing {sorted(got_keys - want_keys)}, stale {sorted(want_keys - got_keys)}")
    with open(os.path.join(out, "addons_templates_cilium_resources.yaml")) as f:
        rkinds = [d["kind"] for d in yaml.safe_load_all(f.read()) if d]
    for want in ("CiliumLoadBalancerIPPool", "CiliumClusterwideNetworkPolicy", "CiliumL2AnnouncementPolicy"):
        if want not in rkinds:
            bad += 1
            print(f"FAIL cilium resources: no {want}")
    if rkinds.count("CiliumLoadBalancerIPPool") != 2:
        bad += 1
        print(f"FAIL cilium resources: {rkinds.count('CiliumLoadBalancerIPPool')} LoadBalancer pools, want 2")
    with open(os.path.join(out, "kubeadm_templates_kubeadm-init.yaml")) as f:
        init = f.read()
    if "addon/kube-proxy" not in init or "KubeProxyConfiguration" in init:
        bad += 1
        print("FAIL kubeadm: Cilium's kube-proxy replacement must skip kube-proxy")
    print("cilium checks done")
# Cross-checks for the GitOps (Flux) render pass.
flux_kust = os.path.join(out, "addons_templates_flux_kustomization.yaml")
if os.path.exists(flux_kust) and os.environ.get("EXPECT_FLUX"):
    with open(flux_kust) as f:
        kust = yaml.safe_load(f.read()) or {}
    controllers = ["source-controller", "kustomize-controller", "helm-controller", "notification-controller"]
    imgs = {i["name"]: i for i in kust.get("images", [])}
    for c in controllers:
        img = imgs.get(f"ghcr.io/fluxcd/{c}")
        if not img or not img["newName"].endswith(f":5000/fluxcd/{c}") or not str(img.get("newTag", "")).startswith("v"):
            bad += 1
            print(f"FAIL flux kustomization: {c} is not taken from the cluster registry: {img}")
    targets = sorted(p["target"]["name"] for p in kust.get("patches", []))
    if targets != sorted(controllers) or not all("--log-level=debug" in p["patch"] for p in kust.get("patches", [])):
        bad += 1
        print(f"FAIL flux kustomization: log level patches for {targets}")
    if kust.get("resources") != ["upstream.yaml"]:
        bad += 1
        print(f"FAIL flux kustomization: resources {kust.get('resources')}")
    with open(os.path.join(out, "addons_templates_flux_flux-config.yaml")) as f:
        fdocs = [d for d in yaml.safe_load_all(f.read()) if d]
    by_kind = {}
    for d in fdocs:
        by_kind.setdefault(d["kind"], []).append(d)
    git = (by_kind.get("GitRepository") or [{}])[0].get("spec", {})
    if not (git.get("url", "").startswith("ssh://") and git.get("ref") == {"branch": "production"}
            and git.get("secretRef") == {"name": "cluster-git"} and git.get("interval") == "2m"):
        bad += 1
        print(f"FAIL flux GitRepository: {git}")
    ks = (by_kind.get("Kustomization") or [{}])[0].get("spec", {})
    if not (ks.get("path") == "./clusters/lab" and ks.get("prune") is True
            and ks.get("sourceRef") == {"kind": "GitRepository", "name": "cluster"}):
        bad += 1
        print(f"FAIL flux Kustomization: {ks}")
    for want in ("HelmRepository", "HelmRelease"):
        if want not in by_kind:
            bad += 1
            print(f"FAIL flux config: no {want} from gitops.flux.resources")
    with open(os.path.join(out, "addons_templates_payload.yaml")) as f:
        pdocs = [d for d in yaml.safe_load_all(f.read()) if d]
    gitops = next((d for d in pdocs if d["metadata"]["name"] == "payload-gitops"), None)
    watched = sorted(w["name"] for w in json.loads(gitops["data"]["workloads.json"])) if gitops else []
    if not gitops or gitops["data"].get("apply") != "false" or watched != sorted(controllers):
        bad += 1
        print(f"FAIL payload-gitops: watches {watched}")
    print("flux checks done")
# Cross-checks for the GitOps (Argo CD) render pass.
argo_kust = os.path.join(out, "addons_templates_argocd_kustomization.yaml")
if os.path.exists(argo_kust) and os.environ.get("EXPECT_ARGOCD"):

    def load_all(name):
        with open(os.path.join(out, name)) as f:
            return [d for d in yaml.safe_load_all(f.read()) if d]

    kust = (load_all("addons_templates_argocd_kustomization.yaml") or [{}])[0]
    imgs = {i["name"]: i["newName"] for i in kust.get("images", [])}
    for name in ("quay.io/argoproj/argocd", "public.ecr.aws/docker/library/redis", "ghcr.io/dexidp/dex"):
        if ":5000/" not in imgs.get(name, ""):
            bad += 1
            print(f"FAIL argocd kustomization: {name} is not taken from the cluster registry: {imgs.get(name)}")
    if kust.get("namespace") != "argocd" or kust.get("resources") != ["namespace.yaml", "upstream.yaml", "route.yaml"]:
        bad += 1
        print(f"FAIL argocd kustomization: namespace {kust.get('namespace')}, resources {kust.get('resources')}")
    dexoff = [p for p in kust.get("patches", []) if p.get("target", {}).get("name") == "argocd-dex-server"]
    if not dexoff or "value: 0" not in dexoff[0].get("patch", ""):
        bad += 1
        print("FAIL argocd kustomization: Argo CD's own Dex is not switched off")
    settings = {d["metadata"]["name"]: d for d in load_all("addons_templates_argocd_settings.yaml")}
    cm = settings.get("argocd-cm", {}).get("data", {})
    oidc = yaml.safe_load(cm.get("oidc.config", "")) or {}
    if not (cm.get("url", "").startswith("https://argocd.apps.") and oidc.get("clientID") == "argocd"
            and oidc.get("issuer", "").startswith("https://oauth.apps.") and oidc.get("clientSecret") == "$oidc.sk8s.clientSecret"
            and "BEGIN CERTIFICATE" in oidc.get("rootCA", "")):
        bad += 1
        print(f"FAIL argocd-cm: url {cm.get('url')}, oidc {dict(oidc, rootCA='...')}")
    if cm.get("admin.enabled") != "true":
        bad += 1
        print(f"FAIL argocd-cm: admin.enabled = {cm.get('admin.enabled')!r} with local_admin: true")
    if settings.get("argocd-cmd-params-cm", {}).get("data", {}).get("server.insecure") != "true":
        bad += 1
        print("FAIL argocd-cmd-params-cm: TLS must end at the router (server.insecure)")
    rbac = settings.get("argocd-rbac-cm", {}).get("data", {})
    for who in ("admin@example.eu", "ops@example.eu", "platform-admins"):
        if f"g, {who}, role:admin" not in rbac.get("policy.csv", ""):
            bad += 1
            print(f"FAIL argocd-rbac-cm: {who} is not an admin")
    if rbac.get("policy.default") != "":
        bad += 1
        print(f"FAIL argocd-rbac-cm: policy.default = {rbac.get('policy.default')!r}, want no access")
    if "oidc.sk8s.clientSecret" not in settings.get("argocd-secret", {}).get("stringData", {}):
        bad += 1
        print("FAIL argocd-secret: no OIDC client secret")
    adocs = load_all("addons_templates_argocd_argocd-config.yaml")
    app = next((d for d in adocs if d["kind"] == "Application"), {}).get("spec", {})
    if not (app.get("source", {}).get("targetRevision") == "production" and app.get("source", {}).get("path") == "clusters/lab"
            and app.get("syncPolicy", {}).get("automated") == {"prune": True, "selfHeal": False}):
        bad += 1
        print(f"FAIL argocd Application: {app}")
    for want in ("AppProject", "ApplicationSet"):
        if want not in [d["kind"] for d in adocs]:
            bad += 1
            print(f"FAIL argocd config: no {want} from gitops.argocd.resources")
    route = (load_all("addons_templates_argocd_route.yaml") or [{}])[0]
    if route.get("spec", {}).get("rules", [{}])[0].get("host", "") != cm.get("url", "x").removeprefix("https://"):
        bad += 1
        print("FAIL argocd route: host differs from argocd-cm url")
    dex = next(d for d in load_all("addons_templates_secrets.yaml") if d["kind"] == "Secret" and "config.yaml" in d.get("stringData", {}))
    clients = {c["id"]: c for c in yaml.safe_load(dex["stringData"]["config.yaml"])["staticClients"]}
    if clients.get("argocd", {}).get("redirectURIs") != [cm.get("url", "") + "/auth/callback"] or "sk8s-console" not in clients:
        bad += 1
        print(f"FAIL dex: clients {sorted(clients)}, argocd redirect {clients.get('argocd', {}).get('redirectURIs')}")
    gitops = next((d for d in load_all("addons_templates_payload.yaml") if d["metadata"]["name"] == "payload-gitops"), None)
    watched = sorted(w["name"] for w in json.loads(gitops["data"]["workloads.json"])) if gitops else []
    if not gitops or "argocd-server" not in watched or "argocd-dex-server" in watched or len(watched) != 6:
        bad += 1
        print(f"FAIL payload-gitops: watches {watched}")
    print("argocd checks done")
# Cross-checks for the MetalLB render pass.
mlb_kust = os.path.join(out, "addons_templates_metallb_kustomization.yaml")
if os.path.exists(mlb_kust) and os.environ.get("EXPECT_METALLB"):
    with open(mlb_kust) as f:
        kust = yaml.safe_load(f.read()) or {}
    imgs = {i["name"]: i for i in kust.get("images", [])}
    for c in ("controller", "speaker"):
        img = imgs.get(f"quay.io/metallb/{c}")
        if not img or not img["newName"].endswith(f":5000/metallb/{c}"):
            bad += 1
            print(f"FAIL metallb kustomization: {c} is not taken from the cluster registry: {img}")
    with open(os.path.join(out, "addons_templates_metallb_metallb-config.yaml")) as f:
        mdocs = [d for d in yaml.safe_load_all(f.read()) if d]
    by = {}
    for d in mdocs:
        by.setdefault(d["kind"], {})[d["metadata"]["name"]] = d.get("spec", {})
    pools = by.get("IPAddressPool", {})
    if sorted(pools) != ["default", "dmz", "public"] or pools.get("public", {}).get("autoAssign") is not False:
        bad += 1
        print(f"FAIL metallb pools: {pools}")
    l2 = by.get("L2Advertisement", {}).get("sk8s-layer2", {})
    if l2.get("ipAddressPools") != ["default", "dmz"] or l2.get("interfaces") != ["ens18"] or not l2.get("nodeSelectors"):
        bad += 1
        print(f"FAIL metallb layer 2: {l2}")
    adv = by.get("BGPAdvertisement", {})
    if adv.get("sk8s-bgp", {}).get("ipAddressPools") != ["public", "dmz"] or "public-aggregate" not in adv:
        bad += 1
        print(f"FAIL metallb BGP advertisements: {adv}")
    peers = by.get("BGPPeer", {})
    r1, r2 = peers.get("router1", {}), peers.get("router2", {})
    if not (r1.get("myASN") == 64512 and r1.get("peerASN") == 64512 and r1.get("passwordSecret") == {"name": "bgp-router1"}
            and r2.get("peerASN") == 65001 and r2.get("peerPort") == 1179 and r2.get("ebgpMultiHop") is True and r2.get("nodeSelectors")):
        bad += 1
        print(f"FAIL metallb BGP peers: {peers}")
    if "password" in json.dumps(peers).replace("passwordSecret", ""):
        bad += 1
        print("FAIL metallb BGP peers: a password in the rendered configuration (must be a Secret reference)")
    comm = by.get("Community", {}).get("sk8s-communities", {}).get("communities", [])
    if {c["name"]: c["value"] for c in comm} != {"no-export": "65535:65281", "internal": "64512:100"}:
        bad += 1
        print(f"FAIL metallb communities: {comm}")
    with open(os.path.join(out, "addons_templates_payload.yaml")) as f:
        lb = next((d for d in yaml.safe_load_all(f.read()) if d and d["metadata"]["name"] == "payload-loadbalancer"), None)
    watched = sorted(w["kind"] + "/" + w["name"] for w in json.loads(lb["data"]["workloads.json"])) if lb else []
    if watched != ["DaemonSet/speaker", "Deployment/controller"]:
        bad += 1
        print(f"FAIL payload-loadbalancer: watches {watched}")
    print("metallb checks done")
# Node replacement from the console: the autoscaler may read NodeReplacements
# and write their status (never create or delete them), knows the VM template
# of the fixed workers, and the CRD the installer applies is the one it uses.
auto = os.path.join(out, "addons_templates_60-autoscaler.yaml")
if os.path.exists(auto):
    with open(auto) as f:
        adocs = [d for d in yaml.safe_load_all(f.read()) if d]
    role = next(d for d in adocs if d["kind"] == "ClusterRole" and d["metadata"]["name"] == "sk8s-autoscaler")
    verbs = {res: set(r["verbs"]) for r in role["rules"] if any(g == "sk8s.io" for g in r["apiGroups"]) for res in r["resources"]}
    if not ({"get", "list"} <= verbs.get("nodereplacements", set()) and "patch" in verbs.get("nodereplacements/status", set())):
        bad += 1
        print(f"FAIL autoscaler: cannot run NodeReplacements ({verbs})")
    if verbs.get("nodereplacements", set()) & {"create", "delete", "update", "patch", "*"}:
        bad += 1
        print("FAIL autoscaler: may create or change NodeReplacements itself")
    dep = next(d for d in adocs if d["kind"] == "Deployment")
    env = {e["name"]: e.get("value") for e in dep["spec"]["template"]["spec"]["containers"][0]["env"]}
    for k in ("SK8S_TEMPLATE_VMID", "SK8S_TEMPLATE_NODE", "SK8S_TEMPLATE_STORAGE", "SK8S_TEMPLATE_POOL"):
        if not env.get(k):
            bad += 1
            print(f"FAIL autoscaler: {k} is not set")
    if not str(env.get("SK8S_TEMPLATE_VMID", "")).isdigit():
        bad += 1
        print(f"FAIL autoscaler: SK8S_TEMPLATE_VMID = {env.get('SK8S_TEMPLATE_VMID')!r}")
    crd_file = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "deploy", "crds", "sk8s.io_nodereplacements.yaml")
    with open(crd_file) as f:
        crd = yaml.safe_load(f)
    ver = crd["spec"]["versions"][0]
    props = ver["schema"]["openAPIV3Schema"]["properties"]
    if (crd["spec"]["scope"] != "Cluster" or "status" not in ver.get("subresources", {})
            or "nodeName" not in props["spec"]["properties"] or "machine" not in props["status"]["properties"]):
        bad += 1
        print("FAIL NodeReplacement CRD: scope, status subresource or fields")
    with open(os.path.join(out, "addons_templates_45-rbac.yaml")) as f:
        admin = next(d for d in yaml.safe_load_all(f.read()) if d and d["metadata"]["name"] == "sk8s-nodepool-admin")
    # Asking for a replacement destroys machines (control plane included): cluster admins only.
    if any("nodereplacements" in r["resources"] and set(r["verbs"]) - {"get", "list", "watch"} for r in admin["rules"]):
        bad += 1
        print("FAIL sk8s-nodepool-admin: may request node replacements")
    cv_file = os.path.join(os.path.dirname(crd_file), "config.sk8s.io_clusterversions.yaml")
    with open(cv_file) as f:
        cvspec = yaml.safe_load(f)["spec"]["versions"][0]["schema"]["openAPIV3Schema"]["properties"]["spec"]["properties"]
    if "requestedTime" not in cvspec.get("desiredTemplate", {}).get("properties", {}):
        bad += 1
        print("FAIL ClusterVersion CRD: no spec.desiredTemplate")
    if "executor" not in props["status"]["properties"]:
        bad += 1
        print("FAIL NodeReplacement CRD: no status.executor")
    print("node replacement checks done")
# Machine list: VM or LXC per machine (guest.type / guest.roles).
machines_file = os.path.join(out, "machines.json")
if os.path.exists(machines_file):
    with open(machines_file) as f:
        machines = json.load(f)
    want = "lxc" if os.environ.get("EXPECT_LXC") else "vm"
    for m in machines:
        expect = "vm" if (os.environ.get("EXPECT_LXC") and m["role"] == "registry") else want
        api = "lxc" if expect == "lxc" else "qemu"
        if m.get("type") != expect or m.get("api") != api:
            bad += 1
            print(f"FAIL machine {m['name']}: type {m.get('type')}/{m.get('api')}, want {expect}/{api}")
    print(f"machines: {', '.join(m['name'] + '=' + m['type'] for m in machines)}")
containerd = os.path.join(out, "node_base_templates_containerd-config.toml")
if os.path.exists(containerd):
    with open(containerd) as f:
        cri = tomllib.loads(f.read())["plugins"]["io.containerd.cri.v1.runtime"]
    if bool(cri.get("disable_apparmor")) != bool(os.environ.get("EXPECT_LXC")):
        bad += 1
        print(f"FAIL containerd disable_apparmor = {cri.get('disable_apparmor')}")
print(f"{docs_seen} Kubernetes documents")
sys.exit(1 if bad else 0)
