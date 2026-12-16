"""tests/check_renovate.py must pass on the repo and catch a mispaired comment."""
import json
import re
import shutil

from conftest import REPO


def copy_repo_files(tmp_path):
    (tmp_path / "bundle").mkdir()
    shutil.copy(REPO / "renovate.json", tmp_path / "renovate.json")
    shutil.copy(REPO / "bundle" / "versions.env", tmp_path / "bundle" / "versions.env")
    shutil.copy(REPO / "bundle" / "os-templates.env", tmp_path / "bundle" / "os-templates.env")
    shutil.copy(REPO / "README.md", tmp_path / "README.md")
    return tmp_path / "bundle" / "versions.env"


def test_passes_on_the_repo(run):
    r = run("tests/check_renovate.py")
    assert r.returncode == 0, r.stdout + r.stderr
    assert "bundle components pair with their own version" in r.stdout
    assert "README follows versions.env" in r.stdout


def test_both_comment_styles_pair(tmp_path, run):
    env = copy_repo_files(tmp_path)
    env.write_text(
        "GO_VERSION=1.27.5   # renovate: datasource=golang-version depName=go\n"
        "# renovate: datasource=github-tags depName=kubernetes/kubernetes\n"
        "KUBERNETES_VERSION=v1.37.4\n"
        "PAUSE_VERSION=3.10.2\n"
    )
    (tmp_path / "README.md").unlink()
    r = run("tests/check_renovate.py", cwd=tmp_path)
    assert r.returncode == 0, r.stdout
    assert "ok   2 bundle components" in r.stdout


def test_catches_a_regex_that_grabs_the_wrong_line(tmp_path, run):
    env = copy_repo_files(tmp_path)
    env.write_text(
        "# renovate: datasource=github-tags depName=kubernetes/kubernetes\n"
        "KUBERNETES_VERSION=v1.37.4\n"
    )
    cfg = json.loads((tmp_path / "renovate.json").read_text())
    # A pattern that pairs the comment with a version that isn't on the next line.
    cfg["customManagers"][0]["matchStrings"] = [
        "# renovate: datasource=(?<datasource>[a-z-]+) depName=(?<depName>[^\\s]+)\\n[A-Z0-9_]+_VERSION=v(?<currentValue>\\S+)"
    ]
    (tmp_path / "renovate.json").write_text(json.dumps(cfg))
    r = run("tests/check_renovate.py", cwd=tmp_path)
    assert r.returncode == 1
    assert "FAIL bundle/versions.env kubernetes/kubernetes: renovate sees 1.37.4, file says v1.37.4" in r.stdout


def test_catches_a_comment_renovate_misses(tmp_path, run):
    env = copy_repo_files(tmp_path)
    env.write_text("# renovate: datasource=github-tags depName=a/b\n\nX_VERSION=1\n")
    r = run("tests/check_renovate.py", cwd=tmp_path)
    assert r.returncode != 0


def test_os_templates_pair_with_their_release(tmp_path, run):
    copy_repo_files(tmp_path)
    (tmp_path / "bundle" / "os-templates.env").write_text(
        "# renovate: datasource=endoflife-date depName=alpine-linux\n"
        "ALPINE_LXC_RELEASE=3.24\n"
        "# renovate: datasource=endoflife-date depName=ubuntu\n"
        "UBUNTU_RELEASE=26.04\n"
    )
    r = run("tests/check_renovate.py", cwd=tmp_path)
    assert r.returncode == 0, r.stdout + r.stderr
    assert "2 OS templates" in r.stdout


def test_catches_an_os_template_comment_renovate_misses(tmp_path, run):
    copy_repo_files(tmp_path)
    # A comment that is not followed directly by its variable
    (tmp_path / "bundle" / "os-templates.env").write_text(
        "# renovate: datasource=endoflife-date depName=alpine-linux\n\nALPINE_LXC_RELEASE=3.24\n"
    )
    r = run("tests/check_renovate.py", cwd=tmp_path)
    assert r.returncode != 0


def test_catches_a_readme_version_that_lags_behind(tmp_path, run):
    copy_repo_files(tmp_path)
    readme = tmp_path / "README.md"
    current = re.search(r"^KUBERNETES_VERSION=(\S+)", (tmp_path / "bundle" / "versions.env").read_text(), re.MULTILINE).group(1)
    readme.write_text(readme.read_text().replace(
        f"{current}<!-- renovate:", "v0.0.1<!-- renovate:", 1))
    r = run("tests/check_renovate.py", cwd=tmp_path)
    assert r.returncode == 1
    assert f"README.md kubernetes/kubernetes: says v0.0.1, bundle/versions.env has {current}" in r.stdout


def test_catches_a_readme_marker_that_is_not_a_component(tmp_path, run):
    copy_repo_files(tmp_path)
    readme = tmp_path / "README.md"
    readme.write_text(readme.read_text().replace(
        "depName=kubernetes/kubernetes -->", "depName=kubernetes/nothing -->"))
    r = run("tests/check_renovate.py", cwd=tmp_path)
    assert r.returncode == 1
    assert "kubernetes/nothing: not a component of bundle/versions.env" in r.stdout


def test_catches_a_readme_marker_renovate_does_not_match(tmp_path, run):
    copy_repo_files(tmp_path)
    readme = tmp_path / "README.md"
    # a marker after text that is not a version: Renovate has nothing to bump
    readme.write_text(readme.read_text() + "\nlatest<!-- renovate: datasource=github-tags depName=a/b -->\n")
    r = run("tests/check_renovate.py", cwd=tmp_path)
    assert r.returncode == 1
    assert "renovate markers, but Renovate matches" in r.stdout
