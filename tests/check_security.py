#!/usr/bin/env python3
"""Security baseline checks (docs/security/controls.md): runs on the
rendered templates of tests/render-templates.yml and on the repository.

    python3 tests/check_security.py RENDER_OUT [--lxc]

Every check names the control it protects (SK8S-SEC-xxx, ISO 27001 Annex A,
BIO2), so a failure says what would be weakened.
"""
import base64
import glob
import json
import os
import re
import subprocess
import sys

import yaml

out = sys.argv[1]
lxc = "--lxc" in sys.argv
repo = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
fails = []


def check(ok, what):
    if not ok:
        fails.append(what)


def load(name):
    with open(os.path.join(out, name)) as f:
        return [d for d in yaml.safe_load_all(f) if d]


def text(path):
    with open(os.path.join(repo, path)) as f:
        return f.read()


# SK8S-SEC-003 admission: registry-only images, fail closed, debug containers too.
pol = load("addons_templates_05-image-policy.yaml")
policies = [d for d in pol if d["kind"] == "ValidatingAdmissionPolicy"]
check(len(policies) >= 4, "SEC-003: image policies missing")
for p in policies:
    check(p["spec"].get("failurePolicy") == "Fail", f"SEC-003: {p['metadata']['name']} is not fail-closed (A.8.7, A.5.21)")
pods = next(p for p in policies if p["metadata"]["name"].endswith("-pods"))
res = pods["spec"]["matchConstraints"]["resourceRules"][0]["resources"]
check("pods/ephemeralcontainers" in res, "SEC-003: kubectl debug (pods/ephemeralcontainers) bypasses the registry policy")
for b in (d for d in pol if d["kind"] == "ValidatingAdmissionPolicyBinding"):
    check(b["spec"].get("validationActions") == ["Deny"], f"SEC-003: {b['metadata']['name']} does not deny")

# SK8S-SEC-008/009 API server: Secrets encrypted at rest, audit log; kubelet locked down.
kadm = load("kubeadm_templates_kubeadm-init.yaml")
cc = next(d for d in kadm if d["kind"] == "ClusterConfiguration")
args = {a["name"]: a["value"] for a in cc["apiServer"]["extraArgs"]}
for k in ("encryption-provider-config", "audit-policy-file", "audit-log-path", "authentication-config"):
    check(k in args, f"SEC-008/009: kube-apiserver lacks --{k} (A.8.24 / A.8.15)")
check(args.get("profiling") == "false", "kube-apiserver profiling on")
check(args.get("anonymous-auth") != "true", "kube-apiserver anonymous auth on")
check(int(args.get("audit-log-maxage", 0)) >= 90, "SEC-009: audit logs kept less than 90 days (BIO2 logging)")
kl = next(d for d in kadm if d["kind"] == "KubeletConfiguration")
check(kl.get("authentication", {}).get("anonymous", {}).get("enabled") is False, "kubelet allows anonymous requests")
check(kl.get("authorization", {}).get("mode") == "Webhook", "kubelet authorization is not Webhook")
check(kl.get("readOnlyPort", 1) == 0, "kubelet read-only port open")
enc = load("kubeadm_templates_encryption-config.yaml")[0]
prov = enc["resources"][0]["providers"]
check("secretbox" in prov[0], "SEC-008: Secrets are not encrypted with secretbox first")
key = prov[0].get("secretbox", {}).get("keys", [{}])[0].get("secret", "")
check(len(base64.b64decode(key or "")) == 32, "SEC-008: encryption key is not 32 bytes")
aud = load("kubeadm_templates_audit-policy.yaml")[0]
for r in aud["rules"]:
    for g in r.get("resources", []):
        if "secrets" in g.get("resources", []):
            check(r["level"] in ("None", "Metadata"), "SEC-009: the audit log would record Secret contents")

# SK8S-SEC-002 registry: the writable importer is loopback-only, sandboxed, time-limited.
imp = load("registry_templates_import.yml")[0]
check(imp["http"]["addr"].startswith("127.0.0.1:"), "SEC-002: registry importer not bound to loopback")
with open(os.path.join(out, "registry_templates_sk8s-registry-import.service")) as fh:
    svc = fh.read()
for want in ("RuntimeMaxSec=", "IPAddressDeny=any", "IPAddressAllow=localhost", "NoNewPrivileges=yes"):
    check(want in svc, f"SEC-002: importer unit lacks {want}")
serve = load("registry_templates_serve.yml")[0]
check(serve["storage"]["delete"]["enabled"] is False and serve["storage"]["maintenance"]["readonly"]["enabled"] is True,
      "SEC-002: serving registry is writable")
check("tls" in serve["http"], "SEC-002: serving registry without TLS")
tasks = text("roles/registry/tasks/main.yml")
check("always:" in tasks and tasks.index("Start the import instance") < tasks.index("always:") < tasks.index("Stop the import instance"),
      "SEC-002: importer is not stopped in an always: section")

# SK8S-SEC-004/005 Proxmox: TLS verified, token privilege-separated and pool-scoped.
auto = load("addons_templates_60-autoscaler.yaml")
dep = next(d for d in auto if d["kind"] == "Deployment")
env = {e["name"]: e.get("value") for e in dep["spec"]["template"]["spec"]["containers"][0]["env"]}
check(env.get("PVE_INSECURE") == "false", "SEC-004: autoscaler skips Proxmox TLS verification")
check(env.get("PVE_CA_FILE"), "SEC-004: autoscaler has no Proxmox CA")
np = [d for d in auto if d["kind"] == "NodePool"]
check(all(d["spec"]["template"].get("pool") for d in np), "SEC-005: autoscaled VMs outside the cluster pool")
acc = text("roles/proxmox_access/tasks/main.yml")
check("--privsep 0" not in acc and "--privsep 1" in acc, "SEC-005: autoscaler token not privilege-separated")
check(not re.search(r"pveum acl modify / ", acc), "SEC-005: autoscaler granted rights on / (whole Proxmox cluster)")
cl = yaml.safe_load(text("group_vars/all/cluster.yml"))
check(cl["proxmox"]["api_insecure"] is False and cl["proxmox"].get("allow_insecure_tls") is False,
      "SEC-004: example cluster.yml turns Proxmox TLS verification off")

for f, cmd in (("roles/proxmox_template/tasks/vm.yml", "qm create"), ("roles/proxmox_template/tasks/lxc.yml", "pct create")):
    block = text(f)[text(f).index(cmd):][:400]
    check("--pool {{ sk8s_pve_pool }}" in block, f"SEC-005: the template ({f}) is created outside the cluster pool, so the autoscaler cannot clone it")
acc_loop = acc[acc.index("Put the cluster's guests"):][:700]
check("sk8s_pool_vmid_first" in acc_loop, "SEC-005: autoscaled VMs outside the fixed VMID block are not moved into the pool")
check("--hard-dereference" in text("bundle/build.sh"), "SEC-001: packed bundles may contain hard links that bundle-import refuses")

# A.8.13 backups: scheduled etcd snapshots on the control planes.
bk = text("roles/kubeadm/tasks/main.yml")
check("backup.yml" in bk, "A.8.13: no scheduled etcd snapshots")
script = os.path.join(out, "kubeadm_templates_sk8s-etcd-backup.sh")
check(os.path.exists(script) and subprocess.run(["bash", "-n", script], check=False).returncode == 0,
      "A.8.13: etcd backup script missing or not valid bash")

# SK8S-SEC-006 LXC stays an explicit opt-in; VMs are the default.
check(cl["guest"]["type"] == "vm", "SEC-006: default guest type is not vm")
check(cl["guest"].get("accept_shared_kernel") is False, "SEC-006: shared-kernel LXC accepted by default")
check("accept_shared_kernel" in text("roles/preflight/tasks/main.yml"), "SEC-006: preflight does not gate LXC")

# SK8S-SEC-007 SSH host keys are verified everywhere.
cfg = text("ansible.cfg")
check("host_key_checking = True" in cfg and "StrictHostKeyChecking=accept-new" in cfg, "SEC-007: Ansible skips SSH host keys")
for path in glob.glob(os.path.join(repo, "roles/**/*.yml"), recursive=True) + [os.path.join(repo, "site.yml")]:
    with open(path) as fh:
        t = fh.read()
    check("StrictHostKeyChecking=no" not in t and "UserKnownHostsFile=/dev/null" not in t,
          f"SEC-007: {os.path.relpath(path, repo)} disables SSH host key checks")

# SK8S-SEC-001 bundle import verifies before it extracts.
sk = text("sk8s.sh")
imp_block = sk[sk.index("bundle-import)"):sk.index("bundle-info)")]
check("verify-import.py" in imp_block and "tar -x" not in imp_block, "SEC-001: bundle-import extracts before verifying")

# SK8S-SEC-012 workloads: no privilege escalation in sovereign-k8s' own pods.
own = ["50-console", "60-autoscaler", "40-dex", "57-updater"]
for f in own:
    for d in load(f"addons_templates_{f}.yaml"):
        if d.get("kind") in ("Deployment", "DaemonSet", "StatefulSet"):
            for c in d["spec"]["template"]["spec"]["containers"]:
                sc = c.get("securityContext", {})
                check(sc.get("allowPrivilegeEscalation") is False and sc.get("runAsNonRoot") is True,
                      f"SEC-012: {d['metadata']['name']}/{c['name']} may escalate or run as root")
                check("ALL" in sc.get("capabilities", {}).get("drop", []), f"SEC-012: {d['metadata']['name']}/{c['name']} keeps capabilities")

# SK8S-SEC-013 CI: third-party actions pinned to a commit.
for wf in glob.glob(os.path.join(repo, ".github/workflows/*.yml")):
    with open(wf) as fh:
        wf_text = fh.read()
    for m in re.finditer(r"uses:\s*([^\s#]+)", wf_text):
        ref = m.group(1)
        if ref.startswith("./"):
            continue
        check(re.search(r"@[0-9a-f]{40}$", ref), f"SEC-013: {os.path.basename(wf)} uses {ref} (not pinned to a commit SHA)")

# SK8S-SEC-024 the Go toolchain of go.mod is the one the bundle ships with.
gov = re.search(r"^GO_VERSION=([0-9.]+)", text("bundle/versions.env"), re.MULTILINE)
tc = re.search(r"^toolchain go([0-9.]+)$", text("go.mod"), re.MULTILINE)
check(gov and tc and gov.group(1) == tc.group(1),
      "SEC-024: go.mod toolchain differs from GO_VERSION in bundle/versions.env (CI would test another standard library)")

# SK8S-SEC-030 in-cluster updates: the updater has no SSH key and no host
# access of its own, the builder's token can only upload, node shells live in
# their own privileged namespace, and the registry VM verifies every pulled
# bundle before anything is imported.
upd = load("addons_templates_57-updater.yaml")
dep = next(d for d in upd if d.get("kind") == "Deployment")
pod = dep["spec"]["template"]["spec"]
check(not pod.get("hostNetwork") and not pod.get("hostPID") and all("hostPath" not in v for v in pod.get("volumes", [])),
      "SEC-030: sk8s-updater must not use the host's network, PIDs or paths")
check(not any("ssh" in json.dumps(v).lower() for v in pod.get("volumes", [])), "SEC-030: sk8s-updater must not get an SSH key")
reg_alias = [h for a in pod.get("hostAliases", []) for h in a.get("hostnames", [])]
check(len(reg_alias) == 1, "sk8s-updater must reach the registry by its own address (hostAliases), not via upstream DNS")
role = next(d for d in upd if d.get("kind") == "ClusterRole" and d["metadata"]["name"] == "sk8s-bundle-uploader")
check(role["rules"] == [{"apiGroups": ["update.sk8s.io"], "resources": ["bundles"], "verbs": ["create"]}],
      "SEC-030: sk8s-bundle-uploader may do more than upload bundles")
nss = {d["metadata"]["name"]: d["metadata"]["labels"].get("pod-security.kubernetes.io/enforce")
       for d in load("addons_templates_00-namespaces.yaml") if d.get("kind") == "Namespace"}
check(nss.get("sk8s-node-shell") == "privileged" and nss.get("sk8s-system") == "restricted",
      "SEC-030: node shells need their own privileged namespace; sk8s-system stays restricted")
pull = text("roles/registry/files/sk8s-registry-pull.sh")
check(0 < pull.find("openssl dgst -sha384 -verify") < pull.find('"$import"') and "sha256sum --quiet --strict -c" in pull,
      "SEC-030: the registry pull must verify the signature and checksums before importing")
state_task = text("roles/addons/tasks/updater.yml")
check("inventory_file" not in state_task,
      "SEC-030: inventory_file is empty for hosts added at runtime; use ansible_inventory_sources")
check("--exclude=./ssh" in state_task, "SEC-030: the installer state given to the cluster must not contain the SSH key")
check("--proto \"=https\"" in text("bundle/push.sh"), "SEC-030: bundle/push.sh must only push over HTTPS")

# local-path-provisioner runs its helper pods with the service account named
# by SERVICE_ACCOUNT_NAME (default "local-path-provisioner-service-account");
# it must be the one that exists, or no PVC is ever provisioned.
lp = next(d for d in load("addons_templates_25-local-path.yaml") if d.get("kind") == "Deployment")
lps = lp["spec"]["template"]["spec"]
lpenv = {e["name"]: e.get("value") for e in lps["containers"][0].get("env", [])}
check(lpenv.get("SERVICE_ACCOUNT_NAME") == lps["serviceAccountName"],
      "local-path-provisioner: SERVICE_ACCOUNT_NAME must name its own service account")

# Tasks delegated to localhost run on the installer host or inside
# sk8s-updater, which has no sudo: they must not inherit "become".
for _f in glob.glob("roles/*/tasks/*.yml"):
    _blocks = re.split(r"\n(?=\s*- name:)", text(_f))
    for _b in _blocks:
        if re.search(r"^\s*delegate_to: localhost\s*$", _b, re.MULTILINE):
            check(re.search(r"^\s*become: false", _b, re.MULTILINE) is not None,
                  f"{_f}: a task delegated to localhost needs become: false (no sudo in sk8s-updater)")

# SK8S-SEC-031 router: limits per client address and HSTS on everything under *.apps.
_tr = load("addons_templates_30-traefik.yaml")
_args = next(d for d in _tr if d["kind"] in ("DaemonSet", "Deployment"))["spec"]["template"]["spec"]["containers"][0]["args"]
_dyn = yaml.safe_load(next(d for d in _tr if d["kind"] == "ConfigMap" and "dynamic.yaml" in d.get("data", {}))["data"]["dynamic.yaml"])
_mw = (_dyn.get("http") or {}).get("middlewares") or {}
check("--entrypoints.websecure.http.middlewares=sk8s-protect@file" in _args, "SEC-031: the router's protection chain is not on the 443 entry point (A.8.20)")
check((_mw.get("sk8s-protect") or {}).get("chain", {}).get("middlewares") == ["sk8s-headers", "sk8s-open-requests", "sk8s-rate-limit"],
      "SEC-031: the router's protection chain lacks headers, open-request or rate limits")
check(all(m in _mw for m in ("sk8s-headers", "sk8s-open-requests", "sk8s-rate-limit")), "SEC-031: a middleware of the protection chain is not defined")
_rl = (_mw.get("sk8s-rate-limit") or {}).get("rateLimit", {})
check(0 < _rl.get("average", 0) <= _rl.get("burst", 0) and "sourceCriterion" not in _rl,
      "SEC-031: rate limit must count per connection address (no client-supplied header) with burst >= average")
check((_mw.get("sk8s-open-requests") or {}).get("inFlightReq", {}).get("amount", 0) >= 10, "SEC-031: open-request limit missing")
check((_mw.get("sk8s-headers") or {}).get("headers", {}).get("stsSeconds", 0) >= 31536000, "SEC-031: HSTS shorter than a year")

# SK8S-SEC-032 Flux: locked down unless cluster.yml says otherwise; images from the cluster registry.
_fk = (load("addons_templates_flux_kustomization.yaml") or [None])[0] if os.path.exists(os.path.join(out, "addons_templates_flux_kustomization.yaml")) else None
if _fk:
    _p = {p["target"]["name"]: p["patch"] for p in _fk.get("patches", [])}
    for _c in ("kustomize-controller", "helm-controller", "notification-controller"):
        check("--no-cross-namespace-refs=true" in _p.get(_c, ""), f"SEC-032: Flux {_c} may use sources of other namespaces (A.8.3)")
    check("--no-remote-bases=true" in _p.get("kustomize-controller", ""), "SEC-032: Flux kustomize-controller may fetch bases from URLs (A.5.21)")
    check(all(":5000/" in i.get("newName", "") for i in _fk.get("images", [])) and len(_fk.get("images", [])) == 4,
          "SEC-032: a Flux image does not come from the cluster registry")

# SK8S-SEC-033 Argo CD: single sign-on with the cluster CA, no admin by default, its own Dex off.
_ak = (load("addons_templates_argocd_kustomization.yaml") or [None])[0] if os.path.exists(os.path.join(out, "addons_templates_argocd_kustomization.yaml")) else None
if _ak:
    _s = {d["metadata"]["name"]: d for d in load("addons_templates_argocd_settings.yaml")}
    _cm = _s["argocd-cm"]["data"]
    _oidc = yaml.safe_load(_cm["oidc.config"])
    _rbac = _s["argocd-rbac-cm"]["data"]
    check(_oidc.get("issuer", "").startswith("https://") and "BEGIN CERTIFICATE" in _oidc.get("rootCA", "")
          and _oidc.get("clientSecret", "").startswith("$"), "SEC-033: Argo CD login must use the cluster's Dex over TLS with its CA and a secret reference")
    check(_rbac.get("policy.default", "x") in ("", "role:readonly"), "SEC-033: Argo CD gives every user more than read access by default (A.8.2)")
    check("role:admin" not in _rbac.get("policy.default", ""), "SEC-033: Argo CD default role is admin")
    check(_cm.get("url", "").startswith("https://"), "SEC-033: Argo CD url is not https")
    check(any(p.get("target", {}).get("name") == "argocd-dex-server" and "value: 0" in p.get("patch", "") for p in _ak.get("patches", [])),
          "SEC-033: Argo CD's own Dex is running next to the cluster's")
    check(all(":5000/" in i.get("newName", "") for i in _ak.get("images", [])) and len(_ak.get("images", [])) == 3,
          "SEC-033: an Argo CD image does not come from the cluster registry")
    check("exec.enabled" not in _cm, "SEC-033: the web terminal (exec) of Argo CD must stay off")

# SK8S-SEC-034 Cilium: images from the cluster registry, Hubble relay only over TLS, no Envoy from elsewhere.
_cvf = os.path.join(out, "addons_templates_cilium_values.yaml")
_cv = None
if os.path.exists(_cvf):
    with open(_cvf) as _f:
        _cv = yaml.safe_load(_f.read())
if _cv:
    _h = _cv.get("hubble", {})
    check(":5000/" in _cv.get("image", {}).get("repository", "") and ":5000/" in _cv.get("operator", {}).get("image", {}).get("override", ""),
          "SEC-034: a Cilium image does not come from the cluster registry")
    check(not _h.get("relay", {}).get("enabled") or (_h.get("tls", {}).get("enabled") is True), "SEC-034: Hubble relay without TLS to the agents")
    check(_h.get("relay", {}).get("enabled") or _h.get("listenAddress") == "", "SEC-034: Hubble listens on the node network without a relay")
    check(_cv.get("envoy", {}).get("enabled") is False and _h.get("ui", {}).get("enabled") is False, "SEC-034: Envoy or Hubble UI enabled without an EU-built image")

# SK8S-SEC-039 MetalLB: images from the cluster registry, BGP passwords only as Secret references.
_mf = os.path.join(out, "addons_templates_metallb_kustomization.yaml")
_mk = (load("addons_templates_metallb_kustomization.yaml") or [None])[0] if os.path.exists(_mf) else None
if _mk:
    check(all(":5000/" in i.get("newName", "") for i in _mk.get("images", [])) and len(_mk.get("images", [])) == 2,
          "SEC-039: a MetalLB image does not come from the cluster registry")
    for _d in load("addons_templates_metallb_metallb-config.yaml"):
        if _d["kind"] == "BGPPeer":
            check("password" not in _d.get("spec", {}), f"SEC-039: BGP peer {_d['metadata']['name']} has its password in the configuration (A.5.17)")

if fails:
    print("\n".join("FAIL " + f for f in fails))
    sys.exit(1)
print("ok   security baseline holds (admission, API server, registry, Proxmox, LXC gate, SSH, bundle import, workloads, in-cluster updates, router limits, GitOps, Cilium and MetalLB when rendered, CI pins)")
