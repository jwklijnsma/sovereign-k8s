"""tests/check_rendered.py: it must accept good renders and flag bad ones."""
import json

import pytest

GOOD_KEEPALIVED = """vrrp_script chk_api { script "x" }
vrrp_script chk_ingress { script "y" }
vrrp_instance VI_1 {
  unicast_peer { 192.168.1.11 }
  track_script { chk_api chk_ingress }
  virtual_ipaddress { 192.168.1.10 }
}
"""


@pytest.fixture
def out(tmp_path):
    d = tmp_path / "render"
    d.mkdir()
    return d


def check(run, out, **env):
    return run("tests/check_rendered.py", out, env=env)


def test_accepts_valid_files(run, out):
    (out / "addons_templates_00-namespaces.yaml").write_text("kind: Namespace\nmetadata: {name: a}\n---\n---\nkind: Namespace\nmetadata: {name: b}\n")
    (out / "node_base_templates_crictl.yaml").write_text("runtime-endpoint: unix:///run/containerd/containerd.sock\n")
    (out / "x.toml").write_text('version = 3\n[plugins]\n')
    (out / "keepalived_templates_keepalived.conf").write_text(GOOD_KEEPALIVED)
    (out / "subdir").mkdir()
    r = check(run, out)
    assert r.returncode == 0, r.stdout
    assert "3 Kubernetes documents" in r.stdout


@pytest.mark.parametrize("name,text,why", [
    ("a.yaml", "kind: [unclosed\n", "YAML that does not parse"),
    ("a.yaml", "metadata: {name: x}\n", "document without kind"),
    ("a.toml", "version = \n", "TOML that does not parse"),
    ("a.yaml", 'kind: ConfigMap\ndata:\n  template.json: "{nope"\n', "ConfigMap with bad template.json"),
    ("a.yaml", 'kind: Secret\nstringData:\n  config.yaml: "issuer: http://dex"\n', "dex issuer without https"),
    ("keepalived_templates_keepalived.conf", GOOD_KEEPALIVED.replace("chk_ingress", "chk_other"), "keepalived without chk_ingress"),
    ("keepalived_templates_keepalived.conf", GOOD_KEEPALIVED + "{\n", "keepalived with unbalanced braces"),
])
def test_flags_bad_files(run, out, name, text, why):
    (out / name).write_text(text)
    r = check(run, out)
    assert r.returncode == 1, f"{why} was accepted:\n{r.stdout}"
    assert f"FAIL {name}" in r.stdout


def test_traefik_must_be_host_network_with_keepalived(run, out):
    (out / "keepalived_templates_keepalived.conf").write_text(GOOD_KEEPALIVED)
    ds = {"kind": "DaemonSet", "spec": {"template": {"spec": {
        "hostNetwork": True, "nodeSelector": {"sk8s.io/ingress": ""},
        "containers": [{"args": ["--entrypoints.websecure.address=:443"]}]}}}}
    (out / "addons_templates_30-traefik.yaml").write_text(json.dumps(ds))
    assert check(run, out).returncode == 0

    ds["spec"]["template"]["spec"]["hostNetwork"] = False
    (out / "addons_templates_30-traefik.yaml").write_text(json.dumps(ds))
    r = check(run, out)
    assert r.returncode == 1 and "FAIL traefik" in r.stdout


def machines(out, items):
    (out / "machines.json").write_text(json.dumps(items))


def test_machine_types_vm(run, out):
    machines(out, [{"name": "cp1", "role": "control-plane", "type": "vm", "api": "qemu"}])
    assert check(run, out).returncode == 0
    machines(out, [{"name": "cp1", "role": "control-plane", "type": "lxc", "api": "lxc"}])
    r = check(run, out)
    assert r.returncode == 1 and "FAIL machine cp1" in r.stdout


def test_machine_types_lxc_keeps_registry_a_vm(run, out):
    machines(out, [
        {"name": "cp1", "role": "control-plane", "type": "lxc", "api": "lxc"},
        {"name": "reg", "role": "registry", "type": "vm", "api": "qemu"},
    ])
    r = check(run, out, EXPECT_LXC="1")
    assert r.returncode == 0, r.stdout
    assert "cp1=lxc, reg=vm" in r.stdout


def test_containerd_apparmor_follows_lxc(run, out):
    toml = out / "node_base_templates_containerd-config.toml"
    toml.write_text('version = 3\n[plugins."io.containerd.cri.v1.runtime"]\ndisable_apparmor = true\n')
    assert check(run, out, EXPECT_LXC="1").returncode == 0
    r = check(run, out)
    assert r.returncode == 1 and "disable_apparmor" in r.stdout


# ---- Cilium render pass (EXPECT_CILIUM) --------------------------------------
CILIUM_INIT = "kind: InitConfiguration\nskipPhases: [addon/kube-proxy]\n"
CILIUM_RESOURCES = """kind: CiliumLoadBalancerIPPool
metadata: {name: a}
---
kind: CiliumLoadBalancerIPPool
metadata: {name: b}
---
kind: CiliumClusterwideNetworkPolicy
metadata: {name: c}
---
kind: CiliumL2AnnouncementPolicy
metadata: {name: d}
"""


def cilium_values():
    """The builder's check values with a site registry: what a good render looks like."""
    import pathlib

    import yaml

    root = pathlib.Path(__file__).resolve().parents[2]
    return yaml.safe_load((root / "bundle" / "cilium-values-check.yaml").read_text())


def write_cilium(out, values, init=CILIUM_INIT, resources=CILIUM_RESOURCES):
    import yaml

    (out / "addons_templates_cilium_values.yaml").write_text(yaml.safe_dump(values))
    (out / "addons_templates_cilium_resources.yaml").write_text(resources)
    (out / "kubeadm_templates_kubeadm-init.yaml").write_text(init)


def test_cilium_pass_accepts_the_builder_values(run, out):
    write_cilium(out, cilium_values())
    r = check(run, out, EXPECT_CILIUM="1")
    assert r.returncode == 0, r.stdout
    assert "cilium checks done" in r.stdout


def test_cilium_values_are_not_kubernetes_documents(run, out):
    # Without EXPECT_CILIUM the values file is only parsed; empty is fine too.
    (out / "addons_templates_cilium_values.yaml").write_text("# cni.plugin is kube-router: not used.\n")
    assert check(run, out).returncode == 0
    (out / "addons_templates_cilium_values.yaml").write_text("- a\n- b\n")
    r = check(run, out)
    assert r.returncode == 1 and "not a mapping" in r.stdout


def _set(values, path, value):
    cur = values
    *parents, last = path.split(".")
    for part in parents:
        cur = cur[part]
    cur[last] = value
    return values


@pytest.mark.parametrize("path,value,why", [
    ("envoy.enabled", True, "envoy.enabled"),
    ("kubeProxyReplacement", "false", "kubeProxyReplacement"),
    ("image.repository", "quay.io/cilium/cilium", "not from the cluster registry"),
    ("operator.image.override", "quay.io/cilium/operator-generic:v1", "not from the cluster registry"),
    ("hubble.relay.image.repository", "quay.io/cilium/hubble-relay", "not from the cluster registry"),
    ("encryption.type", "ipsec", "encryption.type"),
])
def test_cilium_pass_flags_wrong_values(run, out, path, value, why):
    write_cilium(out, _set(cilium_values(), path, value))
    r = check(run, out, EXPECT_CILIUM="1")
    assert r.returncode == 1
    assert why in r.stdout, r.stdout


def test_cilium_pass_flags_keys_the_builder_does_not_check(run, out):
    values = cilium_values()
    values["newOption"] = {"enabled": True}
    del values["bandwidthManager"]
    write_cilium(out, values)
    r = check(run, out, EXPECT_CILIUM="1")
    assert r.returncode == 1
    assert "out of step" in r.stdout and "newOption.enabled" in r.stdout and "bandwidthManager.enabled" in r.stdout


def test_cilium_pass_needs_the_objects_and_no_kube_proxy(run, out):
    write_cilium(out, cilium_values(), init="kind: InitConfiguration\n---\nkind: KubeProxyConfiguration\n",
                 resources="kind: CiliumLoadBalancerIPPool\nmetadata: {name: a}\n")
    r = check(run, out, EXPECT_CILIUM="1")
    assert r.returncode == 1
    for want in ("no CiliumClusterwideNetworkPolicy", "no CiliumL2AnnouncementPolicy", "1 LoadBalancer pools", "must skip kube-proxy"):
        assert want in r.stdout, r.stdout


# ---- GitOps render pass (EXPECT_FLUX) ----------------------------------------
FLUX_CONTROLLERS = ["source-controller", "kustomize-controller", "helm-controller", "notification-controller"]


def write_flux(out, registry="registry.lab.example.eu:5000", log="debug", branch="production", watched=None, kinds=("HelmRepository", "HelmRelease")):
    import yaml

    kust = {
        "kind": "Kustomization", "resources": ["upstream.yaml"],
        "images": [{"name": f"ghcr.io/fluxcd/{c}", "newName": f"{registry}/fluxcd/{c}", "newTag": "v1.0.0"} for c in FLUX_CONTROLLERS],
        "patches": [{"target": {"kind": "Deployment", "name": c}, "patch": f"- op: add\n  value: --log-level={log}\n"} for c in FLUX_CONTROLLERS],
    }
    (out / "addons_templates_flux_kustomization.yaml").write_text(yaml.safe_dump(kust))
    docs = [
        {"kind": "GitRepository", "metadata": {"name": "cluster"}, "spec": {
            "url": "ssh://git@git.example.eu/platform/cluster.git", "interval": "2m", "ref": {"branch": branch}, "secretRef": {"name": "cluster-git"}}},
        {"kind": "Kustomization", "metadata": {"name": "cluster"}, "spec": {
            "path": "./clusters/lab", "prune": True, "sourceRef": {"kind": "GitRepository", "name": "cluster"}}},
    ] + [{"kind": k, "metadata": {"name": "x"}} for k in kinds]
    (out / "addons_templates_flux_flux-config.yaml").write_text(yaml.safe_dump_all(docs))
    refs = [{"apiVersion": "apps/v1", "kind": "Deployment", "namespace": "flux-system", "name": c} for c in (FLUX_CONTROLLERS if watched is None else watched)]
    payload = {"kind": "ConfigMap", "metadata": {"name": "payload-gitops"}, "data": {"apply": "false", "workloads.json": json.dumps(refs)}}
    (out / "addons_templates_payload.yaml").write_text(yaml.safe_dump(payload))


def test_flux_pass_accepts_a_good_render(run, out):
    write_flux(out)
    r = check(run, out, EXPECT_FLUX="1")
    assert r.returncode == 0, r.stdout
    assert "flux checks done" in r.stdout


@pytest.mark.parametrize("kwargs,why", [
    ({"registry": "ghcr.io"}, "not taken from the cluster registry"),
    ({"log": "info"}, "log level patches"),
    ({"branch": "main"}, "FAIL flux GitRepository"),
    ({"watched": ["source-controller"]}, "FAIL payload-gitops"),
    ({"kinds": ("HelmRepository",)}, "no HelmRelease"),
])
def test_flux_pass_flags_a_wrong_render(run, out, kwargs, why):
    write_flux(out, **kwargs)
    r = check(run, out, EXPECT_FLUX="1")
    assert r.returncode == 1
    assert why in r.stdout, r.stdout


# ---- GitOps render pass with Argo CD (EXPECT_ARGOCD) -------------------------
ARGO_WATCHED = ["argocd-application-controller", "argocd-server", "argocd-repo-server", "argocd-applicationset-controller",
                "argocd-notifications-controller", "argocd-redis"]


def write_argocd(out, registry="registry.lab.example.eu:5000", dex_replicas=0, insecure="true", admins=("admin@example.eu", "ops@example.eu", "platform-admins"),
                 default="", redirect="https://argocd.apps.lab.example.eu/auth/callback", watched=None, self_heal=False):
    import yaml

    def dump(name, docs):
        (out / name).write_text(yaml.safe_dump_all(docs))

    dump("addons_templates_argocd_kustomization.yaml", [{
        "kind": "Kustomization", "namespace": "argocd", "resources": ["namespace.yaml", "upstream.yaml", "route.yaml"],
        "images": [{"name": n, "newName": f"{registry}/x/y", "newTag": "v1"}
                   for n in ("quay.io/argoproj/argocd", "public.ecr.aws/docker/library/redis", "ghcr.io/dexidp/dex")],
        "patches": [{"target": {"kind": "Deployment", "name": "argocd-dex-server"},
                     "patch": f"- op: add\n  path: /spec/replicas\n  value: {dex_replicas}\n"}]}])
    oidc = {"clientID": "argocd", "issuer": "https://oauth.apps.lab.example.eu", "clientSecret": "$oidc.sk8s.clientSecret",
            "rootCA": "-----BEGIN CERTIFICATE-----\nMIIB\n-----END CERTIFICATE-----\n"}
    dump("addons_templates_argocd_settings.yaml", [
        {"kind": "ConfigMap", "metadata": {"name": "argocd-cm"}, "data": {
            "url": "https://argocd.apps.lab.example.eu", "admin.enabled": "true", "oidc.config": yaml.safe_dump(oidc)}},
        {"kind": "ConfigMap", "metadata": {"name": "argocd-cmd-params-cm"}, "data": {"server.insecure": insecure}},
        {"kind": "ConfigMap", "metadata": {"name": "argocd-rbac-cm"}, "data": {
            "policy.default": default, "policy.csv": "".join(f"g, {a}, role:admin\n" for a in admins)}},
        {"kind": "Secret", "metadata": {"name": "argocd-secret"}, "stringData": {"oidc.sk8s.clientSecret": "z"}}])
    dump("addons_templates_argocd_argocd-config.yaml", [
        {"kind": "Application", "metadata": {"name": "cluster"}, "spec": {
            "source": {"targetRevision": "production", "path": "clusters/lab"},
            "syncPolicy": {"automated": {"prune": True, "selfHeal": self_heal}}}},
        {"kind": "AppProject", "metadata": {"name": "shop"}}, {"kind": "ApplicationSet", "metadata": {"name": "shop"}}])
    dump("addons_templates_argocd_route.yaml", [{"kind": "Ingress", "metadata": {"name": "argocd-server"},
                                                 "spec": {"rules": [{"host": "argocd.apps.lab.example.eu"}]}}])
    dexcfg = {"issuer": "https://oauth.apps.lab.example.eu", "staticClients": [{"id": "sk8s-console"}, {"id": "argocd", "redirectURIs": [redirect]}]}
    dump("addons_templates_secrets.yaml", [{"kind": "Secret", "metadata": {"name": "dex"}, "stringData": {"config.yaml": yaml.safe_dump(dexcfg)}}])
    refs = [{"kind": "Deployment", "name": n} for n in (ARGO_WATCHED if watched is None else watched)]
    dump("addons_templates_payload.yaml", [{"kind": "ConfigMap", "metadata": {"name": "payload-gitops"},
                                            "data": {"apply": "false", "workloads.json": json.dumps(refs)}}])


def test_argocd_pass_accepts_a_good_render(run, out):
    write_argocd(out)
    r = check(run, out, EXPECT_ARGOCD="1")
    assert r.returncode == 0, r.stdout
    assert "argocd checks done" in r.stdout


@pytest.mark.parametrize("kwargs,why", [
    ({"registry": "quay.io"}, "not taken from the cluster registry"),
    ({"dex_replicas": 1}, "own Dex is not switched off"),
    ({"insecure": "false"}, "TLS must end at the router"),
    ({"admins": ("admin@example.eu",)}, "ops@example.eu is not an admin"),
    ({"default": "role:admin"}, "policy.default"),
    ({"redirect": "https://elsewhere.example.eu/auth/callback"}, "FAIL dex"),
    ({"watched": ARGO_WATCHED + ["argocd-dex-server"]}, "FAIL payload-gitops"),
    ({"self_heal": True}, "FAIL argocd Application"),
])
def test_argocd_pass_flags_a_wrong_render(run, out, kwargs, why):
    write_argocd(out, **kwargs)
    r = check(run, out, EXPECT_ARGOCD="1")
    assert r.returncode == 1
    assert why in r.stdout, r.stdout


# ---- Router protection ---------------------------------------------------------
def write_router(out, args, middlewares):
    import yaml

    docs = [
        {"kind": "ConfigMap", "metadata": {"name": "traefik-dynamic"}, "data": {"dynamic.yaml": yaml.safe_dump({"http": {"middlewares": middlewares}} if middlewares else {"tls": {}})}},
        {"kind": "Deployment", "spec": {"template": {"spec": {"containers": [{"args": args}]}}}},
    ]
    (out / "addons_templates_30-traefik.yaml").write_text(yaml.safe_dump_all(docs))


PROTECT = "--entrypoints.websecure.http.middlewares=sk8s-protect@file"
CHAIN = {"sk8s-protect": {"chain": {"middlewares": ["sk8s-headers", "sk8s-rate-limit"]}},
         "sk8s-headers": {"headers": {"stsSeconds": 31536000}}, "sk8s-rate-limit": {"rateLimit": {"average": 100, "burst": 300}}}


def test_router_protection_chain_is_complete(run, out):
    write_router(out, [PROTECT], CHAIN)
    assert check(run, out).returncode == 0
    # Protection switched off: no flag and no chain is fine too.
    write_router(out, ["--ping=true"], {})
    assert check(run, out).returncode == 0


@pytest.mark.parametrize("args,middlewares,why", [
    ([PROTECT], {k: v for k, v in CHAIN.items() if k != "sk8s-rate-limit"}, "undefined middlewares ['sk8s-rate-limit']"),
    ([PROTECT], {}, "chain []"),
    (["--entrypoints.websecure.http.middlewares=other@file"], CHAIN, "entry point uses ['other@file']"),
    (["--ping=true"], CHAIN, "does not use it"),
])
def test_router_protection_flags_a_broken_chain(run, out, args, middlewares, why):
    write_router(out, args, middlewares)
    r = check(run, out)
    assert r.returncode == 1
    assert why in r.stdout, r.stdout


# ---- MetalLB render pass (EXPECT_METALLB) -------------------------------------
def write_metallb(out, registry="registry.lab.example.eu:5000", l2_pools=("default", "dmz"), password=None, peer_port=1179, watched=("controller", "speaker"), auto_public=False):
    import yaml

    def dump(name, docs):
        (out / name).write_text(yaml.safe_dump_all(docs))

    dump("addons_templates_metallb_kustomization.yaml", [{"kind": "Kustomization", "resources": ["upstream.yaml"], "images": [
        {"name": f"quay.io/metallb/{c}", "newName": f"{registry}/metallb/{c}", "newTag": "v1"} for c in ("controller", "speaker")]}])
    r1 = {"myASN": 64512, "peerASN": 64512, "peerAddress": "192.168.1.1", "passwordSecret": {"name": "bgp-router1"}}
    if password:
        r1["password"] = password
    def obj(kind, name, spec):
        return {"kind": kind, "metadata": {"name": name}, "spec": spec}
    dump("addons_templates_metallb_metallb-config.yaml", [
        obj("IPAddressPool", "default", {"addresses": ["192.168.1.192/27"]}), obj("IPAddressPool", "dmz", {"addresses": ["192.168.1.230-192.168.1.239"]}),
        obj("IPAddressPool", "public", {"addresses": ["192.168.50.0/24"], "autoAssign": auto_public}),
        obj("L2Advertisement", "sk8s-layer2", {"ipAddressPools": list(l2_pools), "interfaces": ["ens18"], "nodeSelectors": [{"matchLabels": {"a": "b"}}]}),
        obj("BGPAdvertisement", "sk8s-bgp", {"ipAddressPools": ["public", "dmz"]}), obj("BGPAdvertisement", "public-aggregate", {"ipAddressPools": ["public"]}),
        obj("BGPPeer", "router1", r1),
        obj("BGPPeer", "router2", {"myASN": 64512, "peerASN": 65001, "peerPort": peer_port, "ebgpMultiHop": True, "nodeSelectors": [{"matchLabels": {"a": "b"}}]}),
        obj("Community", "sk8s-communities", {"communities": [{"name": "no-export", "value": "65535:65281"}, {"name": "internal", "value": "64512:100"}]})])
    kinds = {"controller": "Deployment", "speaker": "DaemonSet"}
    refs = [{"kind": kinds[n], "name": n} for n in watched]
    dump("addons_templates_payload.yaml", [{"kind": "ConfigMap", "metadata": {"name": "payload-loadbalancer"},
                                            "data": {"apply": "false", "workloads.json": json.dumps(refs)}}])


def test_metallb_pass_accepts_a_good_render(run, out):
    write_metallb(out)
    r = check(run, out, EXPECT_METALLB="1")
    assert r.returncode == 0, r.stdout
    assert "metallb checks done" in r.stdout


@pytest.mark.parametrize("kwargs,why", [
    ({"registry": "quay.io"}, "not taken from the cluster registry"),
    ({"l2_pools": ("default",)}, "FAIL metallb layer 2"),
    ({"password": "hunter2"}, "a password in the rendered configuration"),
    ({"peer_port": 179}, "FAIL metallb BGP peers"),
    ({"watched": ("controller",)}, "FAIL payload-loadbalancer"),
    ({"auto_public": True}, "FAIL metallb pools"),
])
def test_metallb_pass_flags_a_wrong_render(run, out, kwargs, why):
    write_metallb(out, **kwargs)
    r = check(run, out, EXPECT_METALLB="1")
    assert r.returncode == 1
    assert why in r.stdout, r.stdout
