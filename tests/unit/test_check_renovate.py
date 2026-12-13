"""tests/check_renovate.py must pass on the repo and catch a mispaired comment."""
import json
import shutil

from conftest import REPO


def copy_repo_files(tmp_path):
    (tmp_path / "bundle").mkdir()
    shutil.copy(REPO / "renovate.json", tmp_path / "renovate.json")
    shutil.copy(REPO / "bundle" / "versions.env", tmp_path / "bundle" / "versions.env")
    return tmp_path / "bundle" / "versions.env"


def test_passes_on_the_repo(run):
    r = run("tests/check_renovate.py")
    assert r.returncode == 0, r.stdout + r.stderr
    assert "bundle components pair with their own version" in r.stdout


def test_both_comment_styles_pair(tmp_path, run):
    env = copy_repo_files(tmp_path)
    env.write_text(
        "GO_VERSION=1.27.5   # renovate: datasource=golang-version depName=go\n"
        "# renovate: datasource=github-tags depName=kubernetes/kubernetes\n"
        "KUBERNETES_VERSION=v1.37.4\n"
        "PAUSE_VERSION=3.10.2\n"
    )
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
    assert "FAIL kubernetes/kubernetes: renovate sees 1.37.4, file says v1.37.4" in r.stdout


def test_catches_a_comment_renovate_misses(tmp_path, run):
    env = copy_repo_files(tmp_path)
    env.write_text("# renovate: datasource=github-tags depName=a/b\n\nX_VERSION=1\n")
    r = run("tests/check_renovate.py", cwd=tmp_path)
    assert r.returncode != 0
