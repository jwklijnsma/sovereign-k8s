#!/usr/bin/env bash
# The RPMs a Fedora CoreOS node needs on top of its image: the packages of
# NODE_PACKAGES_FCOS and everything they need that the image does not have.
#
#   FCOS_RELEASE=45.20261118.3.1 FEDORA_MIRROR=https://ftp.nluug.nl/pub/os/Linux/distr/fedora/linux \
#     bundle/fcos-rpms.sh OUTDIR "keepalived conntrack-tools ..."
#
# How: the list of what the image already has comes from the build's own
# metadata (commitmeta.json of that exact release); the closure of the wanted
# packages is resolved in an empty root with dnf, in a Fedora container of the
# same release, from the EU mirror; what the image has is taken out again.
# The node installs the result with rpm-ostree, offline.
set -euo pipefail

out=${1:?usage: fcos-rpms.sh OUTDIR "packages"}
pkgs=${2:?usage: fcos-rpms.sh OUTDIR "packages"}
release=${FCOS_RELEASE:?FCOS_RELEASE is not set}
stream=${FCOS_STREAM:-stable}
mirror=${FEDORA_MIRROR:?FEDORA_MIRROR is not set}
fver=${release%%.*}                                   # 45.2026... -> 45
image=${FEDORA_CONTAINER:-registry.fedoraproject.org/fedora}:$fver

mkdir -p "$out"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# 1. What the image has.
curl -fsSL --retry 3 \
  "https://builds.coreos.fedoraproject.org/prod/streams/$stream/builds/$release/x86_64/commitmeta.json" \
  -o "$work/commitmeta.json"
python3 - "$work/commitmeta.json" > "$work/base.txt" <<'PY'
import json, sys
for n, e, v, r, a in json.load(open(sys.argv[1]))["rpmostree.rpmdb.pkglist"]:
    print(n)
PY
[ "$(wc -l < "$work/base.txt")" -gt 100 ] || { echo "fcos-rpms: the package list of $release is too short" >&2; exit 1; }

# 2. The closure of the wanted packages, from the mirror, in an empty root.
cat > "$work/fedora.repo" <<EOF
[fedora]
name=Fedora $fver
baseurl=$mirror/releases/$fver/Everything/x86_64/os/
enabled=1
gpgcheck=1
gpgkey=file:///etc/pki/rpm-gpg/RPM-GPG-KEY-fedora-$fver-x86_64
[updates]
name=Fedora $fver updates
baseurl=$mirror/updates/$fver/Everything/x86_64/
enabled=1
gpgcheck=1
gpgkey=file:///etc/pki/rpm-gpg/RPM-GPG-KEY-fedora-$fver-x86_64
EOF
rm -rf "$out"/*.rpm
# Inside the container (it has rpm): resolve, download, drop what the image has.
# shellcheck disable=SC2086  # $pkgs is a list on purpose
docker run --rm -v "$work/fedora.repo:/repo/fedora.repo:ro" -v "$work/base.txt:/base.txt:ro" -v "$out:/out" "$image" bash -c "
  set -e
  mkdir -p /tmp/root
  dnf --installroot=/tmp/root --releasever=$fver --setopt=reposdir=/repo --setopt=install_weak_deps=False \
      -y download --resolve --alldeps --destdir=/out $pkgs
  cd /out
  for f in *.rpm; do
    case \"\$f\" in *.i686.rpm|fedora-release*|fedora-repos*|fedora-gpg-keys*) rm -f \"\$f\"; continue;; esac
    n=\$(rpm -qp --qf '%{NAME}' \"\$f\")
    grep -qxF -- \"\$n\" /base.txt && rm -f \"\$f\"
  done
  true
"
find "$out" -name "*.rpm" | grep -q .
( cd "$out" && sha256sum ./*.rpm > SHA256SUMS )
echo "fcos-rpms: $(find "$out" -name "*.rpm" | wc -l) packages for $release"
