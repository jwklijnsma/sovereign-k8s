#!/usr/bin/env python3
"""Reports known, fixable vulnerabilities in the SBOMs of a bundle.

    python3 tools/osv_scan.py BUNDLE.tar|BUNDLE_DIR [--debian-release 13]

Asks https://api.osv.dev about the Go modules (images and nodes) and the
Debian packages of the images. Component names and versions leave the machine,
so CI only runs this when you switch it on. It reports and never fails: the
exit code is 0 unless the bundle has no SBOMs. Node .deb files are not checked.
"""

import argparse
import concurrent.futures
import json
import pathlib
import re
import sys
import tarfile
import urllib.parse
import urllib.request

API = "https://api.osv.dev/v1"


def read_sboms(bundle):
    """{name: document} of sbom/*.cdx.json in a bundle directory or tar."""
    path = pathlib.Path(bundle)
    if path.is_dir():
        return {str(f.relative_to(path / "sbom")): json.loads(f.read_text()) for f in (path / "sbom").rglob("*.cdx.json")}
    out = {}
    with tarfile.open(path) as tar:
        for m in tar:
            _, _, rest = m.name.partition("/")
            if m.isreg() and rest.startswith("sbom/") and rest.endswith(".cdx.json"):
                out[rest.removeprefix("sbom/")] = json.load(tar.extractfile(m))
    return out


def query_of(c, debian_release):
    """The OSV question for a component, or None when it isn't checked."""
    version = c.get("version", "")
    if c["purl"].startswith("pkg:golang/") and version:
        return ("Go", c["name"], version.removeprefix("v"))
    if c["purl"].startswith("pkg:deb/debian/"):
        # Debian publishes advisories per source package.
        props = {p["name"]: p["value"] for p in c.get("properties", [])}
        return (f"Debian:{debian_release}", props.get("sk8s:source", c["name"]),
                props.get("sk8s:source-version", version))
    return None


def fetch(url, body=None):
    req = urllib.request.Request(url, data=None if body is None else json.dumps(body).encode(),
                                 headers={"Content-Type": "application/json"})
    with urllib.request.urlopen(req, timeout=60) as r:  # noqa: S310 (fixed https URL)
        return json.load(r)


def fixed_in(vuln, ecosystem, name):
    """The versions that fix this package, per the advisory."""
    out = set()
    for a in vuln.get("affected", []):
        p = a.get("package", {})
        if p.get("name") == name and p.get("ecosystem") == ecosystem:
            out.update(e["fixed"] for r in a.get("ranges", []) for e in r.get("events", []) if "fixed" in e)
    return sorted(out)


def scan(sboms, debian_release, fetch=fetch):
    """[(ecosystem, package, version, id, fixed versions, where)] with a fix."""
    where = {}
    for doc_name, doc in sboms.items():
        if doc_name == "sources.cdx.json":
            continue
        for c in doc.get("components", []):
            q = query_of(c, debian_release)
            if q:
                where.setdefault(q, set()).add(doc_name.removeprefix("images/").removesuffix(".cdx.json"))
    queries = sorted(where)
    hits = []
    for i in range(0, len(queries), 500):
        batch = queries[i:i + 500]
        answer = fetch(f"{API}/querybatch", {"queries": [
            {"package": {"ecosystem": e, "name": n}, "version": v} for e, n, v in batch]})
        for q, result in zip(batch, answer["results"], strict=True):
            hits += [(q, v["id"]) for v in result.get("vulns", [])]
    ids = sorted({i for _, i in hits})
    with concurrent.futures.ThreadPoolExecutor(8) as pool:
        vulns = dict(zip(ids, pool.map(lambda i: fetch(f"{API}/vulns/{urllib.parse.quote(i)}"), ids), strict=True))
    found = []
    for (eco, name, version), vid in hits:
        fixes = fixed_in(vulns[vid], eco, name)
        if fixes:
            found.append((eco, name, version, vid, fixes, sorted(where[(eco, name, version)])))
    return sorted(found)


def report(found):
    lines = ["## Vulnerability scan of the bundle", ""]
    if not found:
        return "\n".join([*lines, "No known vulnerabilities with a fix available."])
    lines += [f"{len(found)} known vulnerabilities with a fix available (report only).", "",
              "| Package | Version | Advisory | Fixed in | In |", "|---|---|---|---|---|"]
    safe = lambda s: re.sub(r"[|\r\n]", " ", s)  # noqa: E731 - text from the API, inside a table
    for _, name, version, vid, fixes, places in found:
        lines.append("| " + " | ".join(safe(x) for x in (name, version, vid, ", ".join(fixes), ", ".join(places))) + " |")
    return "\n".join(lines)


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("bundle")
    ap.add_argument("--debian-release", default="13")
    args = ap.parse_args()
    sboms = read_sboms(args.bundle)
    if not sboms:
        sys.exit(f"no sbom/ in {args.bundle}")
    try:
        print(report(scan(sboms, args.debian_release)))
    except (OSError, ValueError, KeyError) as e:
        print(f"::warning::vulnerability scan did not finish: {e}", file=sys.stderr)


if __name__ == "__main__":
    main()
