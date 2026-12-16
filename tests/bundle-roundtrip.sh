#!/usr/bin/env bash
# Signs a tiny fake bundle with a throwaway key, packs it, and checks that
# sk8s.sh bundle-import accepts it - and refuses it after tampering or when
# it claims a non-EU builder. No network, no Docker.
set -euo pipefail
repo=$(cd "$(dirname "$0")/.." && pwd)
t=$(mktemp -d)
trap '[ -n "${KEEP:-}" ] || rm -rf "${t:?}"' EXIT
export SK8S_WORK="$t/build" SK8S_BUNDLE_VERSION=test SK8S_BUILD_COUNTRY=NL
mkdir -p "$SK8S_WORK/bundle/os" "$SK8S_WORK/bundle/lxc" "$SK8S_WORK/bundle/images" "$SK8S_WORK/bundle/bin"
# Two node operating systems: the default in debs/ os/ lxc/, the other in node-os/<id>/.
export NODE_OS="debian-13 ubuntu-24.04"
mkdir -p "$SK8S_WORK/bundle/debs" "$SK8S_WORK/bundle/node-os/ubuntu-24.04/debs" "$SK8S_WORK/bundle/node-os/ubuntu-24.04/os"
echo deb > "$SK8S_WORK/bundle/debs/keepalived_1_amd64.deb"
echo deb > "$SK8S_WORK/bundle/node-os/ubuntu-24.04/debs/keepalived_1_amd64.deb"
echo vm > "$SK8S_WORK/bundle/node-os/ubuntu-24.04/os/ubuntu-24.04-server-cloudimg-amd64.img"
echo vm > "$SK8S_WORK/bundle/os/debian-13-genericcloud-amd64.qcow2"
echo ct > "$SK8S_WORK/bundle/lxc/debian-trixie-sk8s-lxc-amd64.tar.zst"
echo img > "$SK8S_WORK/bundle/images/pause.tar"
echo bin > "$SK8S_WORK/bundle/bin/kubeadm"
echo "pause k8s/pause 3.10.1" > "$SK8S_WORK/images.txt"
echo "pause sha256:$(printf '0%.0s' $(seq 64))" > "$SK8S_WORK/digests.txt"
echo "kubernetes v1.37.4 $(printf 'a%.0s' $(seq 40))" > "$SK8S_WORK/sources.txt"
python3 "$repo/bundle/manifest.py" --versions "$repo/bundle/versions.env" --images "$SK8S_WORK/images.txt" \
  --digests "$SK8S_WORK/digests.txt" --sources "$SK8S_WORK/sources.txt" --out "$SK8S_WORK/bundle" \
  --bundle-version test --sk8s-version test --source-commit deadbeef
python3 -c 'import json,sys; m=json.load(open(sys.argv[1])); assert m["lxc_image"]["file"].endswith(".tar.zst"), m' \
  "$SK8S_WORK/bundle/manifest.json" || { echo "FAIL: no lxc_image in the manifest"; exit 1; }
echo "ok: manifest lists the LXC image"
python3 -c 'import json,sys; m=json.load(open(sys.argv[1])); n=m["node_os"]; assert n["default"]=="debian-13" and sorted(n["available"])==["debian-13","ubuntu-24.04"], n' \
  "$SK8S_WORK/bundle/manifest.json" || { echo "FAIL: node_os in the manifest"; exit 1; }
echo "ok: manifest lists the node operating systems"

openssl genpkey -algorithm EC -pkeyopt ec_paramgen_curve:P-384 -out "$t/key.pem" 2>/dev/null
SK8S_SIGNING_KEY_FILE="$t/key.pem" "$repo/bundle/build.sh" sign >/dev/null
"$repo/bundle/build.sh" pack >/dev/null

# Import into a scratch copy of the repository.
w="$t/repo"; mkdir -p "$w/keys" "$w/group_vars/all"
mkdir -p "$w/bundle"; cp "$repo/bundle/verify-import.py" "$w/bundle/"
cp "$repo/sk8s.sh" "$w/"; cp "$repo/group_vars/all/cluster.yml" "$w/group_vars/all/"
openssl pkey -in "$t/key.pem" -pubout > "$w/keys/sk8s-builder.pub"
grep -q "built .* in NL" < <(cd "$w" && ./sk8s.sh bundle-import "$SK8S_WORK/sk8s-bundle-test.tar") \
  || { echo "FAIL: good bundle not accepted"; exit 1; }
echo "ok: signed bundle imported"

# Tamper with a file: the import must fail.
mkdir -p "$t/x" && tar -C "$t/x" -xf "$SK8S_WORK/sk8s-bundle-test.tar"
echo evil > "$t/x/sk8s-bundle-test/bin/kubeadm"
tar -C "$t/x" -cf "$t/tampered.tar" sk8s-bundle-test
if (cd "$w" && ./sk8s.sh bundle-import "$t/tampered.tar") >/dev/null 2>&1; then
  echo "FAIL: tampered bundle accepted"; exit 1
fi
echo "ok: tampered bundle refused"

# Crafted archives: refused without writing anything outside .work/stage.*
# (a traversal, a symlink, a hard link, a duplicate entry, an unsigned extra
# file, a missing signed file, two top-level directories).
python3 - "$SK8S_WORK/sk8s-bundle-test.tar" "$t" <<'PY'
import io, sys, tarfile
src, out = sys.argv[1], sys.argv[2]
good = tarfile.open(src)
members = [(m, good.extractfile(m).read() if m.isreg() else None) for m in good.getmembers()]
def write(name, extra=(), drop=None):
    with tarfile.open(f"{out}/{name}.tar", "w") as t:
        for m, data in members:
            if drop and m.name.endswith(drop):
                continue
            t.addfile(m, io.BytesIO(data) if data is not None else None)
        for info, data in extra:
            t.addfile(info, io.BytesIO(data) if data is not None else None)
def f(name, data=b"x"):
    i = tarfile.TarInfo(name); i.size = len(data); return (i, data)
def link(name, target, kind):
    i = tarfile.TarInfo(name); i.type = kind; i.linkname = target; return (i, None)
write("traversal", [f("sk8s-bundle-test/../../escaped")])
write("absolute", [f("/tmp/sk8s-escaped")])
write("symlink", [link("sk8s-bundle-test/bin/evil", "/etc/passwd", tarfile.SYMTYPE)])
write("hardlink", [link("sk8s-bundle-test/bin/evil", "/etc/passwd", tarfile.LNKTYPE)])
write("duplicate", [f("sk8s-bundle-test/bin/kubeadm", b"evil")])
write("unsigned", [f("sk8s-bundle-test/bin/extra", b"not signed")])
write("missing", drop="bin/kubeadm")
write("twotop", [f("other-dir/file")])
PY
for bad in traversal absolute symlink hardlink duplicate unsigned missing twotop; do
  if (cd "$w" && ./sk8s.sh bundle-import "$t/$bad.tar") >/dev/null 2>&1; then
    echo "FAIL: $bad archive accepted"; exit 1
  fi
  [ ! -e "$t/escaped" ] && [ ! -e /tmp/sk8s-escaped ] || { echo "FAIL: $bad archive wrote outside staging"; exit 1; }
  [ -z "$(find "$w/.work" -maxdepth 1 -name 'stage.*')" ] || { echo "FAIL: $bad left a staging directory"; exit 1; }
  grep -q '^bin$' <(ls "$w/.work/bundle") || { echo "FAIL: $bad import damaged the last good bundle"; exit 1; }
done
echo "ok: traversal, links, duplicates, unsigned/missing files and stray directories refused; last good bundle kept"

# Another key: refused.
openssl genpkey -algorithm EC -pkeyopt ec_paramgen_curve:P-384 -out "$t/other.pem" 2>/dev/null
openssl pkey -in "$t/other.pem" -pubout > "$w/keys/sk8s-builder.pub"
if (cd "$w" && ./sk8s.sh bundle-import "$SK8S_WORK/sk8s-bundle-test.tar") >/dev/null 2>&1; then
  echo "FAIL: bundle signed by another key accepted"; exit 1
fi
echo "ok: foreign signature refused"

# The builder guard (run without this CI job's own RUNNER_ENVIRONMENT, so the
# test means the same on a GitHub-hosted and a self-hosted runner).
guard() { env -u RUNNER_ENVIRONMENT "$@" "$repo/bundle/assert-eu-builder.sh" >/dev/null 2>&1; }
if guard SK8S_BUILD_COUNTRY=US; then echo "FAIL: US builder allowed"; exit 1; fi
if guard RUNNER_ENVIRONMENT=github-hosted SK8S_BUILD_COUNTRY=NL; then echo "FAIL: GitHub-hosted runner allowed"; exit 1; fi
guard SK8S_BUILD_COUNTRY=NL || { echo "FAIL: EU self-hosted builder refused"; exit 1; }
echo "ok: EU builder guard"

# A manifest that names a node-OS file the builder did not sign (or a path
# outside the bundle) is refused, also when the signature itself is good.
openssl pkey -in "$t/key.pem" -pubout > "$w/keys/sk8s-builder.pub"
cp "$SK8S_WORK/bundle/manifest.json" "$t/manifest.good"
for bad in 'e["os_image"]["path"]="node-os/ubuntu-24.04/os/other.img"' 'e["os_image"]["path"]="../../etc/passwd"' 'e["debs"]="node-os/ubuntu-24.04/nothing"' 'n["default"]="ubuntu-99"'; do
  python3 -c 'import json,sys
m=json.load(open(sys.argv[1])); n=m["node_os"]; e=n["available"]["ubuntu-24.04"]
exec(sys.argv[2]); json.dump(m, open(sys.argv[1], "w"))' "$SK8S_WORK/bundle/manifest.json" "$bad"
  SK8S_SIGNING_KEY_FILE="$t/key.pem" "$repo/bundle/build.sh" sign >/dev/null
  "$repo/bundle/build.sh" pack >/dev/null
  if (cd "$w" && ./sk8s.sh bundle-import "$SK8S_WORK/sk8s-bundle-test.tar") >/dev/null 2>&1; then
    echo "FAIL: accepted a manifest with $bad"; exit 1
  fi
  cp "$t/manifest.good" "$SK8S_WORK/bundle/manifest.json"
done
SK8S_SIGNING_KEY_FILE="$t/key.pem" "$repo/bundle/build.sh" sign >/dev/null
"$repo/bundle/build.sh" pack >/dev/null
info=$(cd "$w" && ./sk8s.sh bundle-import "$SK8S_WORK/sk8s-bundle-test.tar" >/dev/null && ./sk8s.sh bundle-info)
grep -q "node OS: debian-13 (default), ubuntu-24.04" <<< "$info" || { echo "FAIL: bundle-info does not list the node operating systems: $info"; exit 1; }
echo "ok: node operating systems: unsigned or outside files refused, listed by bundle-info"

