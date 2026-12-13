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
