#!/usr/bin/env bash
# Refreshes the vendored PatternFly and js-yaml files of the console from npm.
#   scripts/vendor-web.sh 6.7.0
set -euo pipefail
pf=${1:?PatternFly version}
repo=$(cd "$(dirname "$0")/.." && pwd)
t=$(mktemp -d)
trap 'rm -rf "${t:?}"' EXIT
(cd "$t" && npm init -y >/dev/null && npm i -s "@patternfly/patternfly@$pf" js-yaml@4 >/dev/null)
v="$repo/web/static/vendor"
p="$t/node_modules/@patternfly/patternfly"
rm -rf "${v:?}/patternfly"
mkdir -p "$v/patternfly/assets/images"
cp "$p/patternfly.min.css" "$p/patternfly-addons.css" "$v/patternfly/"
cp -r "$p/assets/fonts" "$p/assets/pficon" "$v/patternfly/assets/"
find "$v/patternfly/assets/fonts" -name '*.woff2' ! -name '*VF*' ! -name 'fa-solid-900.woff2' -delete
for f in Felt-Bkg-Generic-Dark Felt-Bkg-Generic-Light PF-Bkg-Generic-Dark PF-Bkg-Generic-Light; do
  cp "$p/assets/images/$f.svg" "$v/patternfly/assets/images/"
done
cp "$t/node_modules/js-yaml/dist/js-yaml.min.js" "$v/"
cp "$t/node_modules/js-yaml/LICENSE" "$v/js-yaml.LICENSE"
sed -i "s/| PatternFly (\`@patternfly\/patternfly\`) | [0-9.]* |/| PatternFly (\`@patternfly\/patternfly\`) | $pf |/" "$v/README.md"
echo "vendored PatternFly $pf"
