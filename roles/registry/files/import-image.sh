#!/usr/bin/env bash
# import-image.sh ARCHIVE REPO TAG [DIGEST]
# Pushes one image archive into the local import instance and checks that
# the result has the digest the bundle manifest promises.
set -euo pipefail
archive=$1 repo=$2 tag=$3 want=${4:-}
export HOME=${SK8S_REGCTL_HOME:-/root}
regctl registry set 127.0.0.1:5001 --tls disabled >/dev/null
ref="127.0.0.1:5001/$repo:$tag"
if have=$(regctl image digest "$ref" 2>/dev/null) && { [ -z "$want" ] || [ "$have" = "$want" ]; }; then
  echo "present $ref $have"; exit 0
fi
# Import under a quarantine tag first: the real tag only ever points at an
# image whose digest matches the signed manifest.
q="127.0.0.1:5001/$repo:sk8s-quarantine"
regctl image import "$q" "$archive"
have=$(regctl image digest "$q")
if [ -n "$want" ] && [ "$have" != "$want" ]; then
  echo "digest mismatch for $repo:$tag: manifest says $want, archive gives $have" >&2
  regctl tag delete "$q" || echo "could not delete the quarantine tag $q" >&2
  exit 1
fi
if [ -z "$want" ]; then
  echo "refusing $repo:$tag: the manifest gives no digest" >&2
  regctl tag delete "$q" || true
  exit 1
fi
regctl image copy "$q" "$ref"
regctl tag delete "$q"
echo "imported $ref $have"
