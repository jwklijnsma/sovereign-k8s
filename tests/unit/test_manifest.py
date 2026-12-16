"""bundle/manifest.py: what goes into manifest.json, and what makes it refuse."""
import hashlib
import importlib.util
import json

import pytest
from conftest import REPO

spec = importlib.util.spec_from_file_location("manifest", REPO / "bundle" / "manifest.py")
manifest = importlib.util.module_from_spec(spec)
spec.loader.exec_module(manifest)


def test_read_env_ignores_comments_and_quotes(tmp_path):
    p = tmp_path / "versions.env"
    p.write_text(
        "# a comment\n"
        "GO_VERSION=1.27.5   # renovate: datasource=golang-version depName=go\n"
        'DEBIAN_MIRROR="https://deb.debian.org/debian"\n'
        "lower_case=ignored\n"
        "\n"
        "  # KUBERNETES_VERSION=v0.0.0\n"
        "KUBERNETES_VERSION=v1.37.4\n"
    )
    assert manifest.read_env(p) == {
        "GO_VERSION": "1.27.5",
        "DEBIAN_MIRROR": "https://deb.debian.org/debian",
        "KUBERNETES_VERSION": "v1.37.4",
    }


def test_read_env_on_the_real_versions_file():
    env = manifest.read_env(REPO / "bundle" / "versions.env")
    assert env["KUBERNETES_VERSION"].startswith("v")
    assert all(k == k.upper() for k in env)


@pytest.mark.parametrize("algo", ["sha1", "sha256"])
def test_file_hash(tmp_path, algo):
    data = b"x" * (3 << 20)  # more than one 1 MiB chunk
    p = tmp_path / "f"
    p.write_bytes(data)
    assert manifest.file_hash(p, algo) == hashlib.new(algo, data).hexdigest()


def bundle_inputs(tmp_path, lxc=True, sources=True):
    (tmp_path / "versions.env").write_text("KUBERNETES_VERSION=v1.37.4\nCRI_TOOLS_VERSION=v1.37.0\nDEBIAN_MIRROR=http://mirror\n")
    (tmp_path / "images.txt").write_text("kube-apiserver k8s/kube-apiserver v1.37.4\n\npause k8s/pause 3.10.2\n")
    (tmp_path / "digests.txt").write_text("kube-apiserver sha256:aaa\npause sha256:bbb\n")
    if sources:
        (tmp_path / "sources.txt").write_text("kubernetes v1.37.4 abc123\n")
    out = tmp_path / "out"
    (out / "os").mkdir(parents=True)
    (out / "os" / "debian.qcow2").write_bytes(b"disk")
    if lxc:
        (out / "lxc").mkdir()
        (out / "lxc" / "rootfs.tar.zst").write_bytes(b"rootfs")
    return [
        "--versions", tmp_path / "versions.env", "--images", tmp_path / "images.txt",
        "--digests", tmp_path / "digests.txt", "--sources", tmp_path / "sources.txt",
        "--out", out, "--bundle-version", "2026.12.0", "--sk8s-version", "v0.9.0", "--source-commit", "deadbeef",
    ], out


def test_writes_manifest(tmp_path, run):
    args, out = bundle_inputs(tmp_path)
    env = {"SK8S_BUILD_COUNTRY": "NL", "SK8S_BUILDER_NAME": "builder-ams",
           "GITHUB_SERVER_URL": "https://github.com", "GITHUB_REPOSITORY": "o/r", "GITHUB_RUN_ID": "42"}
    r = run("bundle/manifest.py", *args, env=env)
    assert r.returncode == 0, r.stderr
    assert "2 images, 1 sources, built in NL" in r.stdout

    m = json.loads((out / "manifest.json").read_text())
    assert m["schema"] == 1 and m["bundle_version"] == "2026.12.0"
    assert m["versions"] == {"kubernetes": "v1.37.4", "cri-tools": "v1.37.0", "sovereign-k8s": "v0.9.0"}
    assert m["images"]["pause"] == {"repo": "k8s/pause", "tag": "3.10.2", "file": "pause.tar", "digest": "sha256:bbb"}
    assert m["sources"] == [{"name": "kubernetes", "tag": "v1.37.4", "commit": "abc123"}]
    assert m["os_image"]["file"] == "debian.qcow2"
    assert m["os_image"]["sha256"] == hashlib.sha256(b"disk").hexdigest()
    assert m["lxc_image"]["sha1"] == hashlib.sha1(b"rootfs").hexdigest()
    prov = m["provenance"]
    assert prov["country"] == "NL" and prov["builder"] == "builder-ams" and prov["source_commit"] == "deadbeef"
    assert prov["ci_run"] == "https://github.com/o/r/actions/runs/42"
    assert prov["debian_mirror"] == "http://mirror"


def test_vm_only_bundle_without_sources(tmp_path, run):
    args, out = bundle_inputs(tmp_path, lxc=False, sources=False)
    r = run("bundle/manifest.py", *args, env={"SK8S_BUILD_COUNTRY": "DE"})
    assert r.returncode == 0, r.stderr
    m = json.loads((out / "manifest.json").read_text())
    assert "lxc_image" not in m
    assert m["sources"] == []
    assert m["provenance"]["ci_run"] == ""  # not built in CI


def test_refuses_without_os_image(tmp_path, run):
    args, out = bundle_inputs(tmp_path)
    (out / "os" / "debian.qcow2").unlink()
    r = run("bundle/manifest.py", *args, env={"SK8S_BUILD_COUNTRY": "NL"})
    assert r.returncode != 0 and "no OS image" in r.stderr
    assert not (out / "manifest.json").exists()


def test_refuses_without_build_country(tmp_path, run):
    args, out = bundle_inputs(tmp_path)
    r = run("bundle/manifest.py", *args)
    assert r.returncode != 0 and "SK8S_BUILD_COUNTRY" in r.stderr
    assert not (out / "manifest.json").exists()


def test_refuses_image_without_digest(tmp_path, run):
    args, out = bundle_inputs(tmp_path)
    (tmp_path / "digests.txt").write_text("kube-apiserver sha256:aaa\n")
    r = run("bundle/manifest.py", *args, env={"SK8S_BUILD_COUNTRY": "NL"})
    assert r.returncode != 0 and "KeyError" in r.stderr
    assert not (out / "manifest.json").exists()


def node_os_inputs(tmp_path, ids=("debian-13", "ubuntu-24.04")):
    """A bundle with node operating systems: the first in debs/ os/ lxc/, the rest in node-os/<id>/."""
    args, out = bundle_inputs(tmp_path)
    for i, osid in enumerate(ids):
        base = out if i == 0 else out / "node-os" / osid
        pk, ext = ("rpms", "rpm") if osid.startswith("fedora") else ("debs", "deb")
        (base / pk).mkdir(parents=True, exist_ok=True)
        (base / pk / f"keepalived.{ext}").write_bytes(b"pkg " + osid.encode())
        if i:
            (base / "os").mkdir()
            (base / "os" / f"{osid}.img").write_bytes(b"disk " + osid.encode())
    return args, out


def test_node_operating_systems(tmp_path, run):
    args, out = node_os_inputs(tmp_path)
    r = run("bundle/manifest.py", *args, env={"SK8S_BUILD_COUNTRY": "NL", "NODE_OS": "debian-13 ubuntu-24.04"})
    assert r.returncode == 0, r.stderr
    m = json.loads((out / "manifest.json").read_text())
    nos = m["node_os"]
    assert nos["default"] == "debian-13" and list(nos["available"]) == ["debian-13", "ubuntu-24.04"]
    deb, ubu = nos["available"]["debian-13"], nos["available"]["ubuntu-24.04"]
    # the default keeps the old layout, and os_image / lxc_image stay what an older installer reads
    assert deb["debs"] == "debs" and deb["os_image"]["path"] == "os/debian.qcow2" and deb["lxc_image"]["path"] == "lxc/rootfs.tar.zst"
    assert m["os_image"]["file"] == deb["os_image"]["file"] and m["os_image"]["sha256"] == deb["os_image"]["sha256"]
    assert deb["name"] == "Debian 13 (trixie)" and deb["family"] == "debian"
    assert ubu["debs"] == "node-os/ubuntu-24.04/debs" and ubu["family"] == "ubuntu"
    assert ubu["os_image"] == {"file": "ubuntu-24.04.img", "path": "node-os/ubuntu-24.04/os/ubuntu-24.04.img",
                               "sha1": hashlib.sha1(b"disk ubuntu-24.04").hexdigest(), "sha256": hashlib.sha256(b"disk ubuntu-24.04").hexdigest()}
    assert "lxc_image" not in ubu  # no LXC root filesystem built for it


def test_fedora_coreos_has_rpms_and_no_lxc(tmp_path, run):
    args, out = node_os_inputs(tmp_path, ids=("debian-13", "fedora-coreos"))
    r = run("bundle/manifest.py", *args, env={"SK8S_BUILD_COUNTRY": "NL", "NODE_OS": "debian-13 fedora-coreos"})
    assert r.returncode == 0, r.stderr
    fc = json.loads((out / "manifest.json").read_text())["node_os"]["available"]["fedora-coreos"]
    assert fc["family"] == "fedora" and fc["rpms"] == "node-os/fedora-coreos/rpms" and "debs" not in fc
    assert "lxc_image" not in fc


def test_fedora_coreos_without_rpms_is_refused(tmp_path, run):
    args, out = node_os_inputs(tmp_path, ids=("debian-13", "fedora-coreos"))
    (out / "node-os/fedora-coreos/rpms/keepalived.rpm").unlink()
    r = run("bundle/manifest.py", *args, env={"SK8S_BUILD_COUNTRY": "NL", "NODE_OS": "debian-13 fedora-coreos"})
    assert r.returncode != 0 and "no node packages for fedora-coreos" in r.stderr


def test_node_os_from_the_versions_file(tmp_path, run):
    args, out = node_os_inputs(tmp_path, ids=("debian-13",))
    with (tmp_path / "versions.env").open("a") as f:
        f.write('NODE_OS="debian-13"\n')
    r = run("bundle/manifest.py", *args, env={"SK8S_BUILD_COUNTRY": "NL"})
    assert r.returncode == 0, r.stderr
    assert json.loads((out / "manifest.json").read_text())["node_os"]["default"] == "debian-13"


@pytest.mark.parametrize(("ids", "breakit", "want"), [
    ("debian-13 nixos-25", None, "unknown node OS"),
    ("debian-13 ubuntu-24.04", "node-os/ubuntu-24.04/os/ubuntu-24.04.img", "no OS image for ubuntu-24.04"),
    ("debian-13 ubuntu-24.04", "node-os/ubuntu-24.04/debs/keepalived.deb", "no node packages for ubuntu-24.04"),
    ("debian-13", "debs/keepalived.deb", "no node packages for debian-13"),
])
def test_refuses_an_incomplete_node_os(tmp_path, run, ids, breakit, want):
    args, out = node_os_inputs(tmp_path)
    if breakit:
        (out / breakit).unlink()
    r = run("bundle/manifest.py", *args, env={"SK8S_BUILD_COUNTRY": "NL", "NODE_OS": ids})
    assert r.returncode != 0 and want in r.stderr
