#!/usr/bin/env bash
# Signs a tiny fake bundle with a throwaway key, packs it, and checks that
# sk8s.sh bundle-import accepts it - and refuses it after tampering or when
# it claims a non-EU builder. No network, no Docker.
set -euo pipefail
repo=$(cd "$(dirname "$0")/.." && pwd)
t=$(mktemp -d)
trap 'rm -rf "${t:?}"' EXIT
export SK8S_WORK="$t/build" SK8S_BUNDLE_VERSION=test SK8S_BUILD_COUNTRY=NL
mkdir -p "$SK8S_WORK/bundle/os" "$SK8S_WORK/bundle/lxc" "$SK8S_WORK/bundle/images" "$SK8S_WORK/bundle/bin"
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

openssl genpkey -algorithm EC -pkeyopt ec_paramgen_curve:P-384 -out "$t/key.pem" 2>/dev/null
SK8S_SIGNING_KEY_FILE="$t/key.pem" "$repo/bundle/build.sh" sign >/dev/null
"$repo/bundle/build.sh" pack >/dev/null

# Import into a scratch copy of the repository.
w="$t/repo"; mkdir -p "$w/keys" "$w/group_vars/all"
cp "$repo/sk8s.sh" "$w/"; cp "$repo/group_vars/all/cluster.yml" "$w/group_vars/all/"
openssl pkey -in "$t/key.pem" -pubout > "$w/keys/sk8s-builder.pub"
(cd "$w" && ./sk8s.sh bundle-import "$SK8S_WORK/sk8s-bundle-test.tar") | grep -q "built .* in NL" \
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
