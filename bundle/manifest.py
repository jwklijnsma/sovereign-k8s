#!/usr/bin/env python3
"""Writes manifest.json for a sovereign-k8s bundle.

The manifest says what is in the bundle (versions, images with the digest
they must have once imported, the OS image) and where it was built
(provenance). The deploy side refuses a bundle whose provenance country is
not in the EU/EEA, and checks every image digest on import.
"""

import argparse
import datetime
import hashlib
import json
import os
import pathlib
import re
import socket


def read_env(path):
    out = {}
    for line in pathlib.Path(path).read_text().splitlines():
        line = line.split("#", 1)[0].strip()
        m = re.match(r"^([A-Z0-9_]+)=(.*)$", line)
        if m:
            out[m.group(1)] = m.group(2).strip().strip('"')
    return out


def file_hash(path, algo):
    h = hashlib.new(algo)
    with open(path, "rb") as f:
        for chunk in iter(lambda: f.read(1 << 20), b""):
            h.update(chunk)
    return h.hexdigest()


NODE_OS_NAMES = {
    "debian-12": "Debian 12 (bookworm)",
    "debian-13": "Debian 13 (trixie)",
    "ubuntu-24.04": "Ubuntu 24.04 LTS (noble)",
    "ubuntu-26.04": "Ubuntu 26.04 LTS (resolute)",
    "fedora-coreos": "Fedora CoreOS (stable, experimental)",
}


def image_entry(out, rel_dir, pattern="*"):
    """The one image file in out/rel_dir, with its path in the bundle and its hashes."""
    d = pathlib.Path(out) / rel_dir
    files = sorted(p for p in d.glob(pattern) if p.is_file()) if d.is_dir() else []
    if not files:
        return None
    f = files[0]
    return {"file": f.name, "path": f"{rel_dir}/{f.name}", "sha1": file_hash(f, "sha1"), "sha256": file_hash(f, "sha256")}


def node_os(out, ids):
    """What the bundle carries per node operating system. The first id is the
    default and lives in debs/, os/ and lxc/; the others in node-os/<id>/."""
    available = {}
    for i, osid in enumerate(ids):
        if osid not in NODE_OS_NAMES:
            raise SystemExit(f"unknown node OS {osid!r} in NODE_OS")
        base = "" if i == 0 else f"node-os/{osid}/"
        vm = image_entry(out, base + "os")
        fedora = osid.startswith("fedora")
        kind, ext = ("rpms", "*.rpm") if fedora else ("debs", "*.deb")
        pkgs = pathlib.Path(out) / (base + kind)
        if vm is None:
            raise SystemExit(f"no OS image for {osid} in {base}os")
        if not any(pkgs.glob(ext)):
            raise SystemExit(f"no node packages for {osid} in {base}{kind}")
        entry = {"name": NODE_OS_NAMES[osid], "family": osid.split("-")[0], kind: base + kind, "os_image": vm}
        lxc = image_entry(out, base + "lxc", "*.tar.*")
        if lxc:
            entry["lxc_image"] = lxc
        available[osid] = entry
    return {"default": ids[0], "available": available}


def main():
    ap = argparse.ArgumentParser()
    for a in ("versions", "images", "digests", "sources", "out", "bundle-version", "sk8s-version", "source-commit"):
        ap.add_argument("--" + a, required=True)
    args = ap.parse_args()

    env = read_env(args.versions)
    versions = {k[: -len("_VERSION")].lower().replace("_", "-"): v for k, v in env.items() if k.endswith("_VERSION")}
    versions["sovereign-k8s"] = args.sk8s_version

    digests = dict(line.split() for line in pathlib.Path(args.digests).read_text().splitlines() if line.strip())
    images = {}
    for line in pathlib.Path(args.images).read_text().splitlines():
        if not line.strip():
            continue
        key, repo, tag = line.split()
        images[key] = {"repo": repo, "tag": tag, "file": f"{key}.tar", "digest": digests[key]}

    sources = []
    if os.path.exists(args.sources):
        for line in pathlib.Path(args.sources).read_text().splitlines():
            if line.strip():
                name, tag, commit = line.split()
                sources.append({"name": name, "tag": tag, "commit": commit})

    os_dir = pathlib.Path(args.out) / "os"
    os_files = sorted(p for p in os_dir.glob("*") if p.is_file())
    if not os_files:
        raise SystemExit("no OS image in " + str(os_dir))
    os_image = {"file": os_files[0].name, "sha1": file_hash(os_files[0], "sha1"), "sha256": file_hash(os_files[0], "sha256")}

    # Root filesystem for LXC nodes (bundle/build.sh lxc); optional, so a
    # VM-only bundle stays valid.
    lxc_dir = pathlib.Path(args.out) / "lxc"
    lxc_files = sorted(p for p in lxc_dir.glob("*.tar.*") if p.is_file()) if lxc_dir.is_dir() else []
    lxc_image = None
    if lxc_files:
        lxc_image = {"file": lxc_files[0].name, "sha1": file_hash(lxc_files[0], "sha1"), "sha256": file_hash(lxc_files[0], "sha256")}

    manifest = {
        "schema": 1,
        "bundle_version": args.bundle_version,
        "provenance": {
            "country": os.environ["SK8S_BUILD_COUNTRY"],
            "builder": os.environ.get("SK8S_BUILDER_NAME") or socket.gethostname(),
            "built_at": datetime.datetime.now(datetime.UTC).strftime("%Y-%m-%dT%H:%M:%SZ"),
            "source_commit": args.source_commit,
            "ci_run": os.environ.get("GITHUB_SERVER_URL", "") and
            f"{os.environ.get('GITHUB_SERVER_URL')}/{os.environ.get('GITHUB_REPOSITORY')}/actions/runs/{os.environ.get('GITHUB_RUN_ID')}",
            "debian_mirror": env.get("DEBIAN_MIRROR"),
        },
        "versions": versions,
        "os_image": os_image,
        "images": images,
        "sources": sources,
    }
    if lxc_image:
        manifest["lxc_image"] = lxc_image
    # Node operating systems (NODE_OS from versions.env or the environment).
    # os_image and lxc_image above stay: they are the default one's, and what
    # an installer from before this field reads.
    ids = (os.environ.get("NODE_OS") or env.get("NODE_OS") or "").split()
    if ids:
        manifest["node_os"] = node_os(args.out, ids)
    pathlib.Path(args.out, "manifest.json").write_text(json.dumps(manifest, indent=2) + "\n")
    print(f"manifest.json: {len(images)} images, {len(sources)} sources, built in {manifest['provenance']['country']}")


if __name__ == "__main__":
    main()
