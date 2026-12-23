"""Checks that Renovate's regex managers pair each `# renovate:` comment with its
own variable (and only that one), in bundle/versions.env and
bundle/os-templates.env and the Kubernetes lines in bundle/k8s-lines/, and that
the versions in the README table follow bundle/versions.env."""
import json
import re
import sys
from pathlib import Path

cfg = json.loads(Path("renovate.json").read_text())
ENV_FILES = ("bundle/versions.env", "bundle/os-templates.env",
             *sorted(str(p).replace("\\", "/") for p in Path("bundle/k8s-lines").glob("*.env")))
README = "README.md"
VARIABLE = r"([A-Z0-9_]+_(?:VERSION|RELEASE))=(\S+)"


# A new upstream release waits before it can be automerged (threat T1).
if cfg.get("minimumReleaseAge") != "7 days" or cfg.get("internalChecksFilter") != "strict":
    sys.exit("FAIL renovate.json: minimumReleaseAge must be 7 days with internalChecksFilter strict")


def read(path):
    p = Path(path)
    return p.read_text() if p.exists() else ""


def managers_for(path):
    """The regex managers whose managerFilePatterns match this file."""
    for mgr in cfg["customManagers"]:
        for pattern in mgr["managerFilePatterns"]:
            if re.search(pattern.strip("/"), path):
                yield mgr
                break


def want_in_env(text):
    """What a person reads: a comment line belongs to the next line, a trailing
    comment to its own line."""
    lines = text.splitlines()
    want = {}
    for i, line in enumerate(lines):
        m = re.search(r"# renovate: datasource=\S+ depName=(\S+)", line)
        if not m:
            continue
        target = line if not line.lstrip().startswith("#") else lines[i + 1]
        var = re.match(VARIABLE, target)
        want[m.group(1)] = var.group(2)
    return want


def got_from_renovate(path, text):
    got = {}
    for mgr in managers_for(path):
        for pat in mgr["matchStrings"]:
            for m in re.finditer(pat.replace("(?<", "(?P<"), text):
                dep = m.group("depName")
                if dep in got and got[dep] != m.group("currentValue"):
                    sys.exit(f"{path}: {dep} matched twice with different values")
                got[dep] = m.group("currentValue")
    return got


def compare(path, got, want):
    bad = False
    for dep in sorted(set(got) | set(want)):
        if got.get(dep) != want.get(dep):
            print(f"FAIL {path} {dep}: renovate sees {got.get(dep)}, file says {want.get(dep)}")
            bad = True
    return bad


failed = False
bundle = {}
for path in ENV_FILES:
    text = read(path)
    if not text:
        continue
    want = want_in_env(text)
    got = got_from_renovate(path, text)
    failed |= compare(path, got, want)
    bundle[path] = got
if failed:
    sys.exit(1)

# A version must look like one (catches upstream junk tags such as CoreDNS's
# "v011" that Renovate once proposed as an "update").
bad = [f"{d}={v}" for got in bundle.values() for d, v in got.items()
       if not re.fullmatch(r"v?\d+(\.\d+){0,2}([-+.][\w.-]+)?", v)]
if bad:
    sys.exit("FAIL not a version: " + ", ".join(bad))

# The README table: every marker is a bundle component, at the bundle's version.
readme = read(README)
if readme:
    got_readme = got_from_renovate(README, readme)
    components = bundle.get("bundle/versions.env", {})
    for dep, value in sorted(got_readme.items()):
        if dep not in components:
            print(f"FAIL {README} {dep}: not a component of bundle/versions.env")
            failed = True
        elif components[dep] != value:
            print(f"FAIL {README} {dep}: says {value}, bundle/versions.env has {components[dep]}")
            failed = True
    marked = len(re.findall(r"<!-- renovate: ", readme))
    if marked != len(got_readme):
        print(f"FAIL {README}: {marked} renovate markers, but Renovate matches {len(got_readme)}")
        failed = True
    if failed:
        sys.exit(1)

n_bundle = len(bundle.get("bundle/versions.env", {}))
n_lines = sum(len(g) for path, g in bundle.items() if path.startswith("bundle/k8s-lines/"))
n_os = len(bundle.get("bundle/os-templates.env", {}))
print(f"ok   {n_bundle} bundle components pair with their own version"
      f"; {n_os} OS templates; {n_lines} pins in the Kubernetes lines; README follows versions.env")
