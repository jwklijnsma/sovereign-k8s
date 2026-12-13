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
