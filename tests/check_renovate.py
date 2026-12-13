"""Checks that Renovate's regex manager pairs each `# renovate:` comment in
bundle/versions.env with its own variable (and only that one)."""
import json
import re
import sys
from pathlib import Path

cfg = json.loads(Path("renovate.json").read_text())
text = Path("bundle/versions.env").read_text()
lines = text.splitlines()

# What a person reads: a comment line belongs to the next line, a trailing
# comment to its own line.
want = {}
for i, line in enumerate(lines):
    m = re.search(r"# renovate: datasource=\S+ depName=(\S+)", line)
    if not m:
        continue
    target = line if not line.lstrip().startswith("#") else lines[i + 1]
    var = re.match(r"([A-Z0-9_]+_VERSION)=(\S+)", target)
    want[m.group(1)] = var.group(2)

got = {}
for mgr in cfg["customManagers"]:
    for pat in mgr["matchStrings"]:
        for m in re.finditer(pat.replace("(?<", "(?P<"), text):
            dep = m.group("depName")
            if dep in got and got[dep] != m.group("currentValue"):
                sys.exit(f"{dep}: matched twice with different values")
            got[dep] = m.group("currentValue")

if got != want:
    for dep in sorted(set(got) | set(want)):
        if got.get(dep) != want.get(dep):
            print(f"FAIL {dep}: renovate sees {got.get(dep)}, file says {want.get(dep)}")
    sys.exit(1)
# A version must look like one (catches upstream junk tags such as CoreDNS's
# "v011" that Renovate once proposed as an "update").
bad = [f"{d}={v}" for d, v in got.items() if not re.fullmatch(r"v?\d+\.\d+(\.\d+)?([-+.][\w.-]+)?", v)]
if bad:
    sys.exit("FAIL not a version: " + ", ".join(bad))
print(f"ok   {len(got)} bundle components pair with their own version")
