"""The older Kubernetes lines (bundle/k8s-lines/<minor>.env) and the K8S_MINOR switch of bundle/build.sh."""
import os
import re
import subprocess

import pytest
from conftest import REPO

LINES = sorted((REPO / "bundle" / "k8s-lines").glob("*.env"))
NEEDED = {"KUBERNETES_VERSION", "ETCD_VERSION", "COREDNS_VERSION", "CRI_TOOLS_VERSION"}


def read_env(path):
    out = {}
    for line in path.read_text().splitlines():
        m = re.match(r"^([A-Z0-9_]+)=(\S+)", line)
        if m:
            out[m.group(1)] = m.group(2)
    return out


def test_the_lines_asked_for_exist():
    assert {p.stem for p in LINES} >= {"1.36", "1.37"}


@pytest.mark.parametrize("path", LINES, ids=lambda p: p.stem)
def test_a_line_pins_what_it_overrides_and_stays_on_its_minor(path):
    env = read_env(path)
    assert set(env) == NEEDED, f"{path.name}: pins {sorted(env)}"
    minor = path.stem
    assert env["KUBERNETES_VERSION"].startswith(f"v{minor}."), env
    assert env["CRI_TOOLS_VERSION"].startswith(f"v{minor}."), env


@pytest.mark.parametrize("path", LINES, ids=lambda p: p.stem)
def test_a_line_is_older_than_the_default(path):
    default = read_env(REPO / "bundle" / "versions.env")["KUBERNETES_VERSION"]
    as_tuple = lambda v: tuple(int(x) for x in v.lstrip("v").split("."))
    assert as_tuple(read_env(path)["KUBERNETES_VERSION"])[:2] < as_tuple(default)[:2]


def build(*args, minor):
    env = {k: v for k, v in os.environ.items() if not k.startswith("SK8S_")}
    env["K8S_MINOR"] = minor
    return subprocess.run(["bash", str(REPO / "bundle" / "build.sh"), *args], cwd=REPO, env=env,
                          capture_output=True, text=True, check=False)


def test_build_refuses_an_unknown_line(tmp_path):
    r = build("nosuchstep", minor="1.99")
    assert r.returncode != 0
    assert "no Kubernetes 1.99 line" in r.stderr and "1.36" in r.stderr and "1.37" in r.stderr


def test_build_refuses_a_malformed_minor():
    r = build("nosuchstep", minor="latest")
    assert r.returncode != 0 and "write it like 1.37" in r.stderr


def test_build_accepts_a_line_and_the_default(tmp_path):
    work = {"SK8S_WORK": str(tmp_path)}
    for minor in ("1.37", "1.36", read_env(REPO / "bundle" / "versions.env")["KUBERNETES_VERSION"][1:5]):
        env = {k: v for k, v in os.environ.items() if not k.startswith("SK8S_")} | work | {"K8S_MINOR": minor}
        r = subprocess.run(["bash", str(REPO / "bundle" / "build.sh"), "nosuchstep"], cwd=REPO, env=env,
                           capture_output=True, text=True, check=False)
        assert "unknown step nosuchstep" in r.stderr, f"{minor}: {r.stderr}"


def test_the_effective_versions_carry_the_line(tmp_path):
    env = {k: v for k, v in os.environ.items() if not k.startswith("SK8S_")} | {"SK8S_WORK": str(tmp_path), "K8S_MINOR": "1.37"}
    subprocess.run(["bash", str(REPO / "bundle" / "build.sh"), "nosuchstep"], cwd=REPO, env=env, capture_output=True, check=False)
    eff = read_env(tmp_path / "versions.effective.env")
    assert eff["KUBERNETES_VERSION"] == read_env(REPO / "bundle" / "k8s-lines" / "1.37.env")["KUBERNETES_VERSION"]
    assert eff["GO_VERSION"]  # the rest of versions.env is still there
