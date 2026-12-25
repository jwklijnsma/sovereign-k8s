"""bundle/sbom.py: components come from what is in the images and the bundle."""
import io
import json
import shutil
import subprocess
import tarfile

import pytest

STATUS = """Package: tzdata
Status: install ok installed
Architecture: all
Version: 2026a-1

Package: gone
Status: deinstall ok config-files
Version: 1
"""


def add(tar, name, data):
    info = tarfile.TarInfo(name)
    info.size = len(data)
    tar.addfile(info, io.BytesIO(data))


def layer(files):
    buf = io.BytesIO()
    with tarfile.open(fileobj=buf, mode="w") as t:
        for name, data in files.items():
            add(t, name, data)
    return buf.getvalue()


@pytest.mark.skipif(not shutil.which("go"), reason="needs Go")
def test_sbom(run, tmp_path):
    go = shutil.which("go")
    (tmp_path / "go.mod").write_text("module example.eu/tool\n\ngo 1.24\n")
    (tmp_path / "main.go").write_text("package main\n\nfunc main() {}\n")
    subprocess.run([go, "build", "-ldflags", "-s -w", "-o", "tool", "."], cwd=tmp_path, check=True)
    tool = (tmp_path / "tool").read_bytes()

    out = tmp_path / "bundle"
    (out / "images").mkdir(parents=True)
    (out / "bin").mkdir()
    (out / "debs").mkdir()
    (out / "bin" / "tool").write_bytes(tool)
    (out / "debs" / "conntrack_1%3a1.4.8-2_amd64.deb").write_bytes(b"deb")
    with tarfile.open(out / "images" / "app.tar", "w") as t:
        add(t, "a/layer.tar", layer({"var/lib/dpkg/status": STATUS.encode(), "old": tool}))
        add(t, "b/layer.tar", layer({".wh.old": b"", "usr/bin/tool": tool}))
        add(t, "manifest.json", json.dumps([{"Layers": ["a/layer.tar", "b/layer.tar"]}]).encode())
    (tmp_path / "sources.txt").write_text("runc v1.6.1 " + "a" * 40 + "\n")

    r = run("bundle/sbom.py", "--out", out, "--go", go, "--sources", tmp_path / "sources.txt",
            "--version", "test", "--node-os", "ubuntu-26.04")
    assert r.returncode == 0, r.stderr

    def purls(name):
        doc = json.loads((out / "sbom" / name).read_text())
        assert doc["bomFormat"] == "CycloneDX"
        return [c["purl"] for c in doc["components"]]

    image = purls("images/app.cdx.json")
    assert "pkg:deb/debian/tzdata@2026a-1?arch=all" in image
    assert "pkg:golang/example.eu/tool" in image
    assert any(p.startswith("pkg:golang/stdlib@1.") for p in image)
    assert not any("gone" in p for p in image)
    assert "pkg:deb/ubuntu/conntrack@1:1.4.8-2?arch=amd64&distro=ubuntu-26.04" in purls("nodes.cdx.json")
    assert purls("sources.cdx.json") == ["pkg:generic/runc@v1.6.1?vcs_commit=" + "a" * 40]
