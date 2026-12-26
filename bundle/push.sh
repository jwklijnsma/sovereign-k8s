#!/usr/bin/env bash
# push.sh BUNDLE.tar - push a signed bundle from the EU builder to a
# cluster's in-cluster updater (sk8s-updater). The cluster verifies the
# signature itself; the token can upload bundles and nothing else.
#
#   SK8S_UPDATES_URL   https://updates.apps.<cluster>.<domain>
#   SK8S_PUSH_TOKEN    file with the token (./sk8s.sh pusher-token on the
#                      installer host prints it; keep it 0600)
#   SK8S_CA_FILE       the cluster's CA certificate (.work/state/<cluster>/pki/ca.crt)
#   SK8S_RESOLVE       optional host:443:ip when DNS does not know the cluster
#
# After the push the console shows "Update available"; a cluster-admin
# starts the update there.
set -euo pipefail
die() { echo "push.sh: $*" >&2; exit 1; }
[ $# -eq 1 ] && [ -f "$1" ] || die "usage: push.sh sk8s-bundle-<version>.tar"
: "${SK8S_UPDATES_URL:?set SK8S_UPDATES_URL}" "${SK8S_PUSH_TOKEN:?set SK8S_PUSH_TOKEN (a file)}" "${SK8S_CA_FILE:?set SK8S_CA_FILE}"
[ -r "$SK8S_PUSH_TOKEN" ] || die "cannot read $SK8S_PUSH_TOKEN"
args=(--fail-with-body -sS --proto "=https" --tlsv1.2 --cacert "$SK8S_CA_FILE" -T "$1"
      -H "Authorization: Bearer $(tr -d '[:space:]' < "$SK8S_PUSH_TOKEN")" -H "Content-Type: application/x-tar")
[ -n "${SK8S_RESOLVE:-}" ] && args+=(--resolve "$SK8S_RESOLVE")
echo "pushing $(basename "$1") ($(du -h "$1" | cut -f1)) to $SK8S_UPDATES_URL"
curl "${args[@]}" "$SK8S_UPDATES_URL/api/bundle"
echo
