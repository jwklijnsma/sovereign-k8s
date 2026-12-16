#!/usr/bin/env python3
"""Verifies a sovereign-k8s bundle archive *before* anything of it is trusted,
and unpacks it into a private staging directory.

    verify-import.py ARCHIVE PUBLIC_KEY STAGING_PARENT

Order (nothing outside a fresh 0700 staging directory is ever written):
  1. List the archive without extracting. Refuse absolute paths, "..",
     backslashes, links, devices, FIFOs, duplicate names, more than one
     top-level directory, and members outside it.
  2. Read SHA256SUMS and SHA256SUMS.sig into memory and verify the signature
     with the trusted builder key (openssl, ECDSA P-384 over SHA-384).
  3. Stream every member into the staging directory while hashing it; refuse
     a member that is not in the signed list, has another hash, or a listed
     file that is missing.
  4. Check manifest.json: schema, and every file it names is signed.

Prints the staged bundle directory on success. Exit code 1 and a reason on
stderr otherwise; the staging directory is removed again.
"""

import hashlib
import json
import os
import re
import shutil
import stat
import subprocess
import sys
import tarfile
import tempfile

TOP = re.compile(r"^sk8s-bundle-[A-Za-z0-9._+-]{1,80}$")
SAFE_PART = re.compile(r"^[A-Za-z0-9._+@=~%-][A-Za-z0-9._+@=,~%-]*$")
SUMS, SIG = "SHA256SUMS", "SHA256SUMS.sig"
MAX_SUMS = 4 << 20  # the checksum list is small; refuse an absurd one


class Refused(Exception):
    pass


def safe_rel(path):
    """A relative path inside the bundle, or Refused."""
    if not path or path.startswith("/") or "\\" in path or "\x00" in path:
        raise Refused(f"unsafe path {path!r}")
    parts = path.split("/")
    for p in parts:
        if p in ("", ".", "..") or not SAFE_PART.match(p):
            raise Refused(f"unsafe path {path!r}")
    return "/".join(parts)


def list_members(tf):
    """Pass 1: the shape of the archive, no data written."""
    top, files, dirs, seen = None, {}, set(), set()
    for m in tf:
        name = m.name.rstrip("/") if m.isdir() else m.name
        rel = safe_rel(name)
        if rel in seen:
            raise Refused(f"duplicate entry {rel!r}")
        seen.add(rel)
        first, _, rest = rel.partition("/")
        if top is None:
            if not TOP.match(first):
                raise Refused(f"unexpected top-level directory {first!r}")
            top = first
        elif first != top:
            raise Refused(f"more than one top-level directory ({top!r}, {first!r})")
        if m.isdir():
            if rest:
                dirs.add(rest)
        elif m.isreg():
            if not rest:
                raise Refused(f"file {rel!r} outside the bundle directory")
            files[rest] = m
        else:
            raise Refused(f"{rel!r} is a {'link' if (m.issym() or m.islnk()) else 'special file'}; bundles only hold files and directories")
    if top is None:
        raise Refused("empty archive")
    return top, files, dirs


def verify_signature(sums, sig, pubkey):
    with tempfile.TemporaryDirectory(prefix="sk8s-sig.") as d:
        a, b = os.path.join(d, SUMS), os.path.join(d, SIG)
        with open(a, "wb") as f:
            f.write(sums)
        with open(b, "wb") as f:
            f.write(sig)
        r = subprocess.run(["openssl", "dgst", "-sha384", "-verify", pubkey, "-signature", b, a],
                           capture_output=True, text=True, check=False)
        if r.returncode != 0 or "Verified OK" not in r.stdout:
            raise Refused("the signature of SHA256SUMS does not verify with the trusted builder key")


def parse_sums(sums):
    out = {}
    for n, line in enumerate(sums.decode("utf-8").splitlines(), 1):
        if not line.strip():
            continue
        m = re.match(r"^([0-9a-f]{64})  (.+)$", line)
        if not m:
            raise Refused(f"SHA256SUMS line {n} is malformed")
        rel = safe_rel(m.group(2))
        if rel in out:
            raise Refused(f"SHA256SUMS lists {rel!r} twice")
        if rel in (SUMS, SIG):
            raise Refused(f"SHA256SUMS lists {rel!r}")
        out[rel] = m.group(1)
    if not out:
        raise Refused("SHA256SUMS is empty")
    return out


def check_manifest(root, signed):
    try:
        with open(os.path.join(root, "manifest.json"), encoding="utf-8") as f:
            m = json.load(f)
    except (OSError, ValueError) as e:
        raise Refused(f"manifest.json: {e}") from e
    def need(cond, what):
        if not cond:
            raise Refused(f"manifest.json: {what}")
    need(isinstance(m, dict), "not an object")
    need(isinstance(m.get("bundle_version"), str) and m["bundle_version"], "no bundle_version")
    p = m.get("provenance")
    need(isinstance(p, dict) and isinstance(p.get("country"), str) and re.match(r"^[A-Z]{2}$", p["country"] or ""),
         "provenance.country must be a two-letter code")
    need(isinstance(m.get("versions"), dict), "no versions")
    imgs = m.get("images")
    need(isinstance(imgs, dict) and imgs, "no images")
    for k, v in imgs.items():
        need(isinstance(v, dict) and all(isinstance(v.get(f), str) and v.get(f) for f in ("repo", "tag", "file")),
             f"image {k!r} needs repo, tag and file")
        need(re.match(r"^sha256:[0-9a-f]{64}$", v.get("digest", "")), f"image {k!r} needs a sha256 digest")
        need(f"images/{safe_rel(v['file'])}" in signed, f"image file {v['file']!r} is not in the signed SHA256SUMS")
    for key in ("os_image", "lxc_image"):
        if key in m:
            need(isinstance(m[key], dict) and isinstance(m[key].get("file"), str), f"{key} needs a file")
    # Node operating systems: every file they name is one the builder signed.
    if "node_os" in m:
        nos = m["node_os"]
        need(isinstance(nos, dict) and isinstance(nos.get("available"), dict) and nos["available"], "node_os needs available")
        need(nos.get("default") in nos["available"], "node_os.default is not one of node_os.available")
        for osid, e in nos["available"].items():
            need(re.match(r"^[a-z0-9][a-z0-9.-]{0,31}$", osid or ""), f"node OS id {osid!r}")
            need(isinstance(e, dict) and isinstance(e.get("name"), str) and e["name"], f"node OS {osid!r} needs a name")
            kind, ext = ("rpms", ".rpm") if "rpms" in e else ("debs", ".deb")
            debs = e.get(kind)
            need(isinstance(debs, str) and debs and safe_rel(debs) == debs, f"node OS {osid!r} needs a {kind} directory")
            need(any(s.startswith(debs + "/") and s.endswith(ext) for s in signed), f"node OS {osid!r}: no signed packages in {debs}")
            for key in ("os_image", "lxc_image"):
                if key == "lxc_image" and key not in e:
                    continue
                img = e.get(key)
                need(isinstance(img, dict) and isinstance(img.get("path"), str) and isinstance(img.get("file"), str), f"node OS {osid!r} needs {key}")
                need(safe_rel(img["path"]) == img["path"] and img["path"] in signed, f"node OS {osid!r}: {key} {img['path']!r} is not in the signed SHA256SUMS")
    return m


def main():
    if len(sys.argv) != 4:
        sys.exit(__doc__.split("\n\n")[1])
    archive, pubkey, parent = sys.argv[1:]
    stage = tempfile.mkdtemp(prefix="stage.", dir=parent)  # mode 0700
    try:
        with tarfile.open(archive, "r:") as tf:  # plain tar only: what bundle/build.sh writes
            top, files, dirs = list_members(tf)
            for need_file in (SUMS, SIG, "manifest.json"):
                if need_file not in files:
                    raise Refused(f"the bundle has no {need_file}")
            if files[SUMS].size > MAX_SUMS or files[SIG].size > 4096:
                raise Refused("SHA256SUMS or its signature is implausibly large")
            sums = tf.extractfile(files[SUMS]).read()
            sig = tf.extractfile(files[SIG]).read()
            verify_signature(sums, sig, pubkey)
            signed = parse_sums(sums)

            unsigned = sorted(set(files) - set(signed) - {SUMS, SIG})
            if unsigned:
                raise Refused(f"files not covered by the signature: {', '.join(unsigned[:5])}")
            missing = sorted(set(signed) - set(files))
            if missing:
                raise Refused(f"signed files missing from the archive: {', '.join(missing[:5])}")

            root = os.path.join(stage, top)
            os.mkdir(root, 0o755)
            for d in sorted(dirs | {os.path.dirname(f) for f in files if "/" in f}):
                os.makedirs(os.path.join(root, d), 0o755, exist_ok=True)
            for rel, member in files.items():
                dst = os.path.join(root, rel)
                if os.path.commonpath([os.path.realpath(dst), os.path.realpath(root)]) != os.path.realpath(root):
                    raise Refused(f"{rel!r} escapes the staging directory")
                h = hashlib.sha256()
                src = tf.extractfile(member)
                with open(dst, "xb") as out:  # x: never follow or overwrite anything
                    while chunk := src.read(1 << 20):
                        h.update(chunk)
                        out.write(chunk)
                os.chmod(dst, 0o755 if member.mode & stat.S_IXUSR else 0o644)
                if rel in signed and h.hexdigest() != signed[rel]:
                    raise Refused(f"{rel} does not match its signed checksum")
            check_manifest(root, signed)
        print(root)
    except (Refused, tarfile.TarError, OSError, UnicodeDecodeError) as e:
        shutil.rmtree(stage, ignore_errors=True)
        print(f"bundle refused: {e}", file=sys.stderr)
        sys.exit(1)


if __name__ == "__main__":
    main()
