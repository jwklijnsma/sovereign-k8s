#!/usr/bin/env bash
# sk8s-registry-pull.sh - run by sk8s-registry-pull.timer on the registry VM.
#
# Bundles uploaded to the in-cluster updater (sk8s-updater) reach the
# registry this way, so the cluster never gets write access to it: this VM
# pulls the signed files from the updater, checks the builder's signature
# and every checksum ITSELF (with its own copy of the builder key), and only
# then imports the images through the localhost-only import instance, with
# the quarantine + digest check of import-image.sh.
#
# Config: /etc/sk8s-registry/pull.env (SK8S_UPDATES_URL, SK8S_APPS_VIP).
set -euo pipefail
etc=${SK8S_PULL_ETC:-/etc/sk8s-registry}     # (overridable for tests)
state=${SK8S_PULL_STATE:-/var/lib/sk8s/pull}
import=${SK8S_IMPORT_IMAGE:-/usr/local/lib/sk8s/import-image.sh}
import_url=${SK8S_IMPORT_URL-http://127.0.0.1:5001/v2/}
# shellcheck source=/dev/null
. "$etc/pull.env"
key=$etc/sk8s-builder.pub
ca=$etc/ca.crt
mkdir -p "$state"
hostport=${SK8S_UPDATES_URL#https://}; hostport=${hostport%%/*}
host=${hostport%%:*}; port=443
[ "$host" != "$hostport" ] && port=${hostport##*:}
get() { # get PATH OUT
  curl -fsS --proto =https --tlsv1.2 --cacert "$ca" --resolve "$host:$port:$SK8S_APPS_VIP" \
    --retry 3 --max-time 3600 -o "$2" "$SK8S_UPDATES_URL/bundle/$1"
}

d=$(mktemp -d "$state/pull.XXXXXX")
started=""
cleanup() {
  # Only stop the import instance if this run started it: the installer
  # (./sk8s.sh deploy) uses the same instance for its own import.
  [ -n "$started" ] && systemctl stop sk8s-registry-import.service 2>/dev/null
  rm -rf "${d:?}"
}
trap cleanup EXIT

if ! get current "$d/current" 2>/dev/null; then
  exit 0 # no bundle uploaded (or the updater is not reachable): nothing to do
fi
version=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["version"])' "$d/current")
[[ $version =~ ^[A-Za-z0-9._+-]{1,80}$ ]] || { echo "refusing version string $version" >&2; exit 1; }
if [ "$(cat "$state/imported" 2>/dev/null)" = "$version" ]; then
  exit 0
fi
echo "bundle $version: verifying and importing"
get files/SHA256SUMS "$d/SHA256SUMS"
get files/SHA256SUMS.sig "$d/SHA256SUMS.sig"
openssl dgst -sha384 -verify "$key" -signature "$d/SHA256SUMS.sig" "$d/SHA256SUMS" >/dev/null \
  || { echo "bundle $version: the signature does not verify with this registry's builder key" >&2; exit 1; }
get files/manifest.json "$d/manifest.json"
(cd "$d" && grep -E '  manifest\.json$' SHA256SUMS | sha256sum --quiet --strict -c -) \
  || { echo "bundle $version: manifest.json does not match the signed checksums" >&2; exit 1; }

# file repo tag digest, one image per line, from the (now verified) manifest
python3 - "$d/manifest.json" > "$d/images" <<'PY'
import json, re, sys
m = json.load(open(sys.argv[1]))
for k, v in m["images"].items():
    f, repo, tag, dig = v["file"], v["repo"], v["tag"], v["digest"]
    for x in (f, repo, tag):
        if not re.fullmatch(r"[A-Za-z0-9._/+-]{1,200}", x) or ".." in x:
            sys.exit(f"refusing image entry {k!r}")
    if not re.fullmatch(r"sha256:[0-9a-f]{64}", dig):
        sys.exit(f"refusing digest of {k!r}")
    print(f, repo, tag, dig)
PY

if systemctl is-active --quiet sk8s-registry-import.service; then
  echo "bundle $version: another import is running (the installer?); trying again next round"
  exit 0
fi
started=1
systemctl start sk8s-registry-import.service
for _ in $(seq 60); do
  [ -z "$import_url" ] && break
  curl -fsS -o /dev/null "$import_url" && break
  sleep 1
done
while read -r file repo tag digest; do
  get "files/images/$file" "$d/$file"
  (cd "$d" && grep -E "  images/${file//./\\.}\$" SHA256SUMS | sed "s#  images/#  #" | sha256sum --quiet --strict -c -) \
    || { echo "bundle $version: images/$file does not match the signed checksums" >&2; exit 1; }
  "$import" "$d/$file" "$repo" "$tag" "$digest"
  rm -f "${d:?}/$file"
done < "$d/images"
echo "$version" > "$state/imported"
echo "bundle $version: all images imported"
