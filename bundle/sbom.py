#!/usr/bin/env python3
"""Writes CycloneDX SBOMs into a sovereign-k8s bundle (SK8S-SEC-020).

    sbom.py --out BUNDLE_DIR --go GO --sources sources.txt --version V

  sbom/images/<name>.cdx.json  one per container image
  sbom/nodes.cdx.json          binaries and Debian packages installed on nodes
  sbom/sources.cdx.json        every upstream source tag and commit built

Components are read from what was built: the module list Go records in each
binary ("go version -m") and the Debian package database of each image. No
third-party tool is used. Not listed: the JavaScript in web UIs, C code linked
into non-Go binaries (see sources.cdx.json), and RPMs or packages inside the
OS images.
"""

import argparse
import datetime
import json
import os
import pathlib
import subprocess
import tarfile
import tempfile
import urllib.parse


def purl(kind, name, version="", **qualifiers):
    p = f"pkg:{kind}/{urllib.parse.quote(name, safe='/')}"
    if version:
        p += "@" + urllib.parse.quote(version, safe=":~")
    if qualifiers:
        p += "?" + urllib.parse.urlencode(sorted(qualifiers.items()))
    return p


def component(kind, name, version, ptype="library", **qualifiers):
    c = {"type": ptype, "name": name, "purl": purl(kind, name, version, **qualifiers)}
    if version:
        c["version"] = version
    return c


def go_modules(go, path):
    """The components of a Go binary; none for any other file."""
    r = subprocess.run([go, "version", "-m", str(path)], capture_output=True, text=True, check=False)
    lines = r.stdout.splitlines()
    if r.returncode != 0 or not lines or ": go" not in lines[0]:
        return []
    stdlib = lines[0].rsplit(": go", 1)[1].split()[0]
    mods = []
    for line in lines[1:]:
        f = line.strip().split("\t")
        if f[0] in ("mod", "dep") and len(f) >= 2:
            mods.append((f[1], f[2] if len(f) > 2 else ""))
        elif f[0] == "=>" and mods and len(f) >= 3:  # replaced: what was compiled
            mods[-1] = (f[1], f[2])
    out = [component("golang", "stdlib", stdlib)]
    out += [component("golang", m, "" if v == "(devel)" else v) for m, v in mods]
    return out


def deb_status(text):
    """Installed packages of a dpkg status file."""
    out = []
    for block in text.split("\n\n"):
        f = dict(line.split(": ", 1) for line in block.splitlines() if ": " in line and not line.startswith(" "))
        if f.get("Status", "").endswith(" installed") and "Package" in f and "Version" in f:
            c = component("deb/debian", f["Package"], f["Version"], arch=f.get("Architecture", ""))
            if "Source" in f:  # "name" or "name (version)": what advisories are about
                name, _, version = f["Source"].partition(" ")
                c["properties"] = [{"name": "sk8s:source", "value": name}]
                if version:
                    c["properties"].append({"name": "sk8s:source-version", "value": version.strip("()")})
            out.append(c)
    return out


def image_components(go, archive):
    """Walks the layers of a "docker save" archive; later layers win."""
    found = {}  # path in the image -> components
    with tarfile.open(archive) as image, tempfile.TemporaryDirectory() as tmp:
        manifest = json.load(image.extractfile("manifest.json"))
        binary = pathlib.Path(tmp, "binary")
        for name in manifest[0]["Layers"]:
            with tarfile.open(fileobj=image.extractfile(name), mode="r:*") as layer:
                for m in layer:
                    path = m.name.removeprefix("./")
                    parent, _, base = path.rpartition("/")
                    if base.startswith(".wh."):  # deleted (or, ".wh..wh..opq", emptied) by this layer
                        gone = parent if base == ".wh..wh..opq" else f"{parent}/{base[4:]}".lstrip("/")
                        for p in [p for p in found if p == gone or p.startswith(gone + "/")]:
                            del found[p]
                        continue
                    if not m.isreg():
                        continue
                    found.pop(path, None)
                    if path == "var/lib/dpkg/status":
                        found[path] = deb_status(layer.extractfile(m).read().decode("utf-8", "replace"))
                        continue
                    src = layer.extractfile(m)
                    head = src.read(4)
                    if head == b"\x7fELF":
                        with open(binary, "wb") as out:
                            out.write(head)
                            while chunk := src.read(1 << 20):
                                out.write(chunk)
                        found[path] = go_modules(go, binary)
    return [c for comps in found.values() for c in comps]


def node_components(go, out, default_os):
    comps = []
    for d in ("bin", "cni"):
        for f in sorted(pathlib.Path(out, d).glob("*")):
            if f.is_file():
                comps += go_modules(go, f)
    for deb in sorted([*pathlib.Path(out, "debs").glob("*.deb"), *pathlib.Path(out).glob("node-os/*/debs/*.deb")]):
        parts = deb.stem.split("_")
        if len(parts) == 3:  # name_version_arch.deb
            # The distribution is the node-os directory; debs/ is the default one.
            osid = deb.parent.parent.name if deb.parent.parent.parent.name == "node-os" else default_os
            comps.append(component(f"deb/{osid.split('-')[0]}", parts[0], urllib.parse.unquote(parts[1]), arch=parts[2], distro=osid))
    return comps


def bom(name, version, components):
    stamp = int(os.environ.get("SOURCE_DATE_EPOCH") or 0)
    unique = {c["purl"]: c for c in components}
    return {
        "bomFormat": "CycloneDX",
        "specVersion": "1.5",
        "version": 1,
        "metadata": {
            "timestamp": datetime.datetime.fromtimestamp(stamp, datetime.UTC).strftime("%Y-%m-%dT%H:%M:%SZ"),
            "component": {"type": "application", "name": name, "version": version},
        },
        "components": [unique[p] for p in sorted(unique)],
    }


def write(path, doc):
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(json.dumps(doc, indent=1) + "\n")


def main():
    ap = argparse.ArgumentParser()
    for a in ("out", "go", "sources", "version"):
        ap.add_argument("--" + a, required=True)
    ap.add_argument("--node-os", default="debian", help="the node OS of debs/")
    args = ap.parse_args()
    out = pathlib.Path(args.out)
    sbom = out / "sbom"

    images = sorted((out / "images").glob("*.tar"))
    if not images:
        raise SystemExit(f"no images in {out / 'images'}: run the images step first")
    for archive in images:
        write(sbom / "images" / f"{archive.stem}.cdx.json", bom(archive.stem, args.version, image_components(args.go, archive)))
    write(sbom / "nodes.cdx.json", bom("nodes", args.version, node_components(args.go, out, args.node_os)))
    sources = []
    for line in pathlib.Path(args.sources).read_text().splitlines():
        if line.strip():
            name, tag, commit = line.split()
            c = component("generic", name, tag, vcs_commit=commit)
            sources.append(c)
    write(sbom / "sources.cdx.json", bom("sources", args.version, sources))
    print(f"sbom: {len(images)} images, {len(sources)} sources")


if __name__ == "__main__":
    main()
