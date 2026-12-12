#!/usr/bin/env bash
# import-image.sh ARCHIVE REPO TAG [DIGEST]
# Pushes one image archive into the local import instance and checks that
# the result has the digest the bundle manifest promises.
set -euo pipefail
archive=$1 repo=$2 tag=$3 want=${4:-}
export HOME=/root
regctl registry set 127.0.0.1:5001 --tls disabled >/dev/null
ref="127.0.0.1:5001/$repo:$tag"
if have=$(regctl image digest "$ref" 2>/dev/null) && { [ -z "$want" ] || [ "$have" = "$want" ]; }; then
  echo "present $ref $have"; exit 0
fi
regctl image import "$ref" "$archive"
have=$(regctl image digest "$ref")
if [ -n "$want" ] && [ "$have" != "$want" ]; then
  echo "digest mismatch for $repo:$tag: manifest says $want, archive gives $have" >&2
  regctl tag delete "$ref" || true
  exit 1
fi
echo "imported $ref $have"
