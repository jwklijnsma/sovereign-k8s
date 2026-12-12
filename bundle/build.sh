#!/usr/bin/env bash
# bundle/build.sh - builds a sovereign-k8s air-gap bundle from source.
#
# Runs ONLY on an EU builder (see assert-eu-builder.sh). Every binary and
# every container image is compiled here from the upstream sources pinned in
# versions.env; nothing is copied from a pre-built release or a public image
# registry. The result is one tar file with a manifest, SHA256SUMS and an
# openssl signature over SHA256SUMS:
#
#   SK8S_BUILD_COUNTRY=NL SK8S_SIGNING_KEY_FILE=~/sk8s-builder.key bundle/build.sh all
#
# Steps (run one with: bundle/build.sh <step>): toolchain sources binaries
# base images debs os manifest sign pack.  Needs: git make gcc (with static
# libc and libseccomp-dev) docker mmdebstrap openssl python3 curl.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
repo=$(cd "$here/.." && pwd)
# shellcheck source=bundle/versions.env
. "$here/versions.env"

W=${SK8S_WORK:-$repo/.work/build}
OUT=$W/bundle
SRC=$W/src
GOROOT_DIR=$W/go
BUNDLE_VERSION=${SK8S_BUNDLE_VERSION:-$(date -u +%Y.%m.%d)-$(git -C "$repo" rev-parse --short HEAD 2>/dev/null || echo local)}
SK8S_VERSION=${SK8S_VERSION:-$(git -C "$repo" describe --tags --always 2>/dev/null || echo dev)}
IMG_PREFIX=sk8s-build
BASE_TAG="$DEBIAN_SUITE-$(date -u +%Y%m%d)"
export CGO_ENABLED=0 GOFLAGS=-trimpath GOTOOLCHAIN=local GOPATH=$W/gopath GOCACHE=$W/gocache
SOURCE_DATE_EPOCH=${SOURCE_DATE_EPOCH:-$(git -C "$repo" log -1 --format=%ct 2>/dev/null || date +%s)}
export SOURCE_DATE_EPOCH

log() { printf '\n\033[1;34m== %s\033[0m\n' "$*"; }
die() { echo "error: $*" >&2; exit 1; }

step_toolchain() {
  "$here/assert-eu-builder.sh"
  if [ -x "$GOROOT_DIR/bin/go" ] && "$GOROOT_DIR/bin/go" version | grep -q "go$GO_VERSION "; then
    echo "Go $GO_VERSION present"; return
  fi
  log "Go $GO_VERSION (checksum from go.dev's release list)"
  local f="go$GO_VERSION.linux-amd64.tar.gz" sum
  sum=$(curl -fsSL 'https://go.dev/dl/?mode=json&include=all' \
        | python3 -c "import json,sys; print(next(f['sha256'] for r in json.load(sys.stdin) for f in r['files'] if f['filename']=='$f'))")
  curl -fsSL -o "$W/$f" "https://go.dev/dl/$f"
  echo "$sum  $W/$f" | sha256sum -c -
  rm -rf "${GOROOT_DIR:?}"
  mkdir -p "$GOROOT_DIR"
  tar -C "$GOROOT_DIR" --strip-components=1 -xzf "$W/$f"
}

gobin() { echo "$GOROOT_DIR/bin"; }

fetch() { # fetch NAME REPO TAG - shallow clone of one tag
  local name=$1 url=$2 tag=$3 d="$SRC/$1"
  if [ -d "$d/.git" ] && [ "$(git -C "$d" describe --tags --exact-match 2>/dev/null)" = "$tag" ]; then
    echo "$name $tag $(git -C "$d" rev-parse HEAD)" >> "$W/sources.txt"
    return
  fi
  rm -rf "${SRC:?}/${name:?}"
  git -c advice.detachedHead=false clone -q --depth 1 --branch "$tag" "$url" "$d"
  echo "$name $tag $(git -C "$d" rev-parse HEAD)" >> "$W/sources.txt"
}

step_sources() {
  log "Sources (pinned tags)"
  mkdir -p "$SRC"; : > "$W/sources.txt"
  fetch kubernetes https://github.com/kubernetes/kubernetes "$KUBERNETES_VERSION"
  fetch etcd https://github.com/etcd-io/etcd "$ETCD_VERSION"
  fetch coredns https://github.com/coredns/coredns "$COREDNS_VERSION"
  fetch containerd https://github.com/containerd/containerd "$CONTAINERD_VERSION"
  fetch runc https://github.com/opencontainers/runc "$RUNC_VERSION"
  fetch cni-plugins https://github.com/containernetworking/plugins "$CNI_PLUGINS_VERSION"
  fetch cri-tools https://github.com/kubernetes-sigs/cri-tools "$CRI_TOOLS_VERSION"
  fetch kube-router https://github.com/cloudnativelabs/kube-router "$KUBE_ROUTER_VERSION"
  fetch metrics-server https://github.com/kubernetes-sigs/metrics-server "$METRICS_SERVER_VERSION"
  fetch traefik https://github.com/traefik/traefik "$TRAEFIK_VERSION"
  fetch dex https://github.com/dexidp/dex "$DEX_VERSION"
  fetch kube-vip https://github.com/kube-vip/kube-vip "$KUBE_VIP_VERSION"
  fetch distribution https://github.com/distribution/distribution "$DISTRIBUTION_VERSION"
  fetch regclient https://github.com/regclient/regclient "$REGCLIENT_VERSION"
  fetch local-path https://github.com/rancher/local-path-provisioner "$LOCAL_PATH_VERSION"
}

step_binaries() {
  log "Binaries"
  PATH="$(gobin):$PATH"
  export PATH
  local B="$W/bin"; mkdir -p "$B" "$OUT/bin" "$OUT/cni"
  local ld="-s -w -buildid="

  (cd "$SRC/kubernetes" && make -s WHAT="cmd/kubeadm cmd/kubelet cmd/kubectl cmd/kube-apiserver cmd/kube-controller-manager cmd/kube-scheduler" \
     KUBE_BUILD_PLATFORMS=linux/amd64 && cp _output/local/bin/linux/amd64/kube* "$B/")
  CGO_ENABLED=1 gcc -Os -static -DVERSION="v$PAUSE_VERSION-sk8s" -o "$B/pause" "$SRC/kubernetes/build/pause/linux/pause.c"
  (cd "$SRC/etcd/server" && go build -ldflags "$ld" -o "$B/etcd" .)
  (cd "$SRC/etcd/etcdctl" && go build -ldflags "$ld" -o "$B/etcdctl" .)
  (cd "$SRC/coredns" && go build -ldflags "$ld -X github.com/coredns/coredns/coremain.GitCommit=$(git rev-parse --short HEAD)" -o "$B/coredns" .)
  (cd "$SRC/containerd" && make -s STATIC=1 BUILDTAGS="no_btrfs no_devmapper no_zfs" VERSION="$CONTAINERD_VERSION" \
     bin/containerd bin/containerd-shim-runc-v2 bin/ctr && cp bin/containerd bin/containerd-shim-runc-v2 bin/ctr "$B/")
  (cd "$SRC/runc" && CGO_ENABLED=1 make -s static VERSION="${RUNC_VERSION#v}" && cp runc "$B/")
  (cd "$SRC/cni-plugins" && ./build_linux.sh -ldflags "$ld" >/dev/null && cp bin/* "$OUT/cni/")
  (cd "$SRC/cri-tools" && go build -ldflags "$ld -X sigs.k8s.io/cri-tools/pkg/version.Version=$CRI_TOOLS_VERSION" -o "$B/crictl" ./cmd/crictl)
  (cd "$SRC/kube-router" && go build -ldflags "$ld -X github.com/cloudnativelabs/kube-router/v2/pkg/version.Version=$KUBE_ROUTER_VERSION" \
     -o "$B/kube-router" ./cmd/kube-router)
  (cd "$SRC/metrics-server" && go build -ldflags "$ld -X sigs.k8s.io/metrics-server/pkg/version.gitVersion=$METRICS_SERVER_VERSION" \
     -o "$B/metrics-server" ./cmd/metrics-server)
  # Traefik's dashboard is switched off, so its web UI (a Node.js build) is
  # replaced by a placeholder page.
  (cd "$SRC/traefik" && mkdir -p webui/static && echo '<!doctype html><title>dashboard disabled</title>' > webui/static/index.html)
  (cd "$SRC/traefik" && go build -ldflags "$ld -X github.com/traefik/traefik/v3/pkg/version.Version=$TRAEFIK_VERSION" -o "$B/traefik" ./cmd/traefik)
  (cd "$SRC/dex" && go build -ldflags "$ld -X github.com/dexidp/dex/version.Version=$DEX_VERSION" -o "$B/dex" ./cmd/dex)
  (cd "$SRC/kube-vip" && go build -ldflags "$ld -X main.Version=$KUBE_VIP_VERSION" -o "$B/kube-vip" .)
  (cd "$SRC/distribution" && go build -ldflags "$ld -X github.com/distribution/distribution/v3/version.version=$DISTRIBUTION_VERSION" -o "$B/registry" ./cmd/registry)
  (cd "$SRC/regclient" && go build -ldflags "$ld" -o "$B/regctl" ./cmd/regctl)
  (cd "$SRC/local-path" && go build -ldflags "$ld -X main.VERSION=$LOCAL_PATH_VERSION" -o "$B/local-path-provisioner" .)
  (cd "$repo" && for c in sk8s-console sk8s-autoscaler; do go build -ldflags "$ld -X main.version=$SK8S_VERSION" -o "$B/$c" "./cmd/$c"; done)

  for f in kubeadm kubelet kubectl containerd containerd-shim-runc-v2 ctr runc crictl registry regctl; do cp "$B/$f" "$OUT/bin/"; done
}

rootfs() { # rootfs OUT.tar PACKAGES - a minimal Debian from the EU mirror
  sudo mmdebstrap --variant=minbase --include="$2" --mode=unshare \
    --aptopt='Acquire::Retries "3"' --customize-hook='rm -rf "$1"/var/lib/apt/lists/* "$1"/var/cache/apt/archives/*.deb' \
    "$DEBIAN_SUITE" "$1" "$DEBIAN_MIRROR" "deb $DEBIAN_SECURITY_MIRROR $DEBIAN_SUITE-security main"
}

step_base() {
  log "Base images from the Debian mirror ($DEBIAN_MIRROR)"
  mkdir -p "$W/base"
  rootfs "$W/base/base.tar" "ca-certificates,tzdata"
  rootfs "$W/base/base-net.tar" "ca-certificates,tzdata,iptables,ipset,conntrack,iproute2,nftables,kmod"
  local env='ENV PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin'
  docker import -c "$env" "$W/base/base.tar" "$IMG_PREFIX/base:$BASE_TAG" >/dev/null
  docker import -c "$env" "$W/base/base-net.tar" "$IMG_PREFIX/base-net:$BASE_TAG" >/dev/null
  echo "$BASE_TAG" > "$W/base/tag"
}

# image KEY REPO TAG FROM USER ENTRYPOINT FILE...
# One image FROM scratch (or a sovereign-k8s Debian base) with the given
# files; FILE is "src" (goes to /usr/local/bin) or "src:dst".
image() {
  local key=$1 repo=$2 tag=$3 from=$4 user=$5 entry=$6; shift 6
  local ctx="$W/ctx/$key"
  rm -rf "${W:?}/ctx/${key:?}"
  mkdir -p "$ctx/files"
  local copies="" f src dst
  for f in "$@"; do
    src=${f%%:*}; dst=/usr/local/bin/$(basename "$src"); [[ $f == *:* ]] && dst=${f#*:}
    cp -a "$src" "$ctx/files/"
    copies+="COPY files/$(basename "$src") $dst"$'\n'
  done
  local basetag; basetag=$(cat "$W/base/tag")
  {
    echo "FROM $IMG_PREFIX/base:$basetag AS certs"
    if [ "$from" = scratch ]; then
      echo "FROM scratch"
      echo "COPY --from=certs /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt"
      echo "COPY --from=certs /usr/share/zoneinfo /usr/share/zoneinfo"
      echo "ENV PATH=/usr/local/bin:/"
    else
      echo "FROM $IMG_PREFIX/$from:$basetag"
    fi
    printf '%s' "$copies"
    echo "LABEL org.opencontainers.image.version=\"$tag\" org.opencontainers.image.vendor=\"sovereign-k8s\" \\"
    echo "      eu.sovereign-k8s.build-country=\"$SK8S_BUILD_COUNTRY\" eu.sovereign-k8s.builder=\"${SK8S_BUILDER_NAME:-$(hostname)}\" \\"
    echo "      eu.sovereign-k8s.bundle=\"$BUNDLE_VERSION\""
    echo "USER $user"
    if [ -n "$entry" ]; then echo "ENTRYPOINT [\"$entry\"]"; fi
  } > "$ctx/Dockerfile"
  docker build -q --pull=false --network=none -t "$IMG_PREFIX/$repo:$tag" "$ctx" >/dev/null
  docker save -o "$OUT/images/$key.tar" "$IMG_PREFIX/$repo:$tag"
  echo "$key $repo $tag" >> "$W/images.txt"
  echo "  $repo:$tag"
}

step_images() {
  log "Images (FROM scratch or the Debian base; nothing is pulled)"
  "$here/assert-eu-builder.sh"
  mkdir -p "$OUT/images"; : > "$W/images.txt"
  local B="$W/bin" k
  for k in kube-apiserver kube-controller-manager kube-scheduler; do
    image "$k" "k8s/$k" "$KUBERNETES_VERSION" scratch 0 "" "$B/$k"
  done
  image etcd k8s/etcd "$ETCD_VERSION" scratch 0 "" "$B/etcd" "$B/etcdctl"
  image coredns k8s/coredns "$COREDNS_VERSION" scratch 0 /coredns "$B/coredns:/coredns"
  image pause k8s/pause "$PAUSE_VERSION" scratch 65535 /pause "$B/pause:/pause"
  image kube-vip kube-vip/kube-vip "$KUBE_VIP_VERSION" scratch 0 /kube-vip "$B/kube-vip:/kube-vip"
  image kube-router kube-router/kube-router "$KUBE_ROUTER_VERSION" base-net 0 /usr/local/bin/kube-router "$B/kube-router"
  image metrics-server metrics-server/metrics-server "$METRICS_SERVER_VERSION" scratch 65534 /metrics-server "$B/metrics-server:/metrics-server"
  image traefik traefik/traefik "$TRAEFIK_VERSION" scratch 65532 /traefik "$B/traefik:/traefik"
  image dex dex/dex "$DEX_VERSION" scratch 1001 /usr/local/bin/dex "$B/dex" "$SRC/dex/web:/srv/dex/web"
  image local-path-provisioner local-path/local-path-provisioner "$LOCAL_PATH_VERSION" scratch 65534 "" "$B/local-path-provisioner"
  image base sk8s/base "$(cat "$W/base/tag")" base 0 "" "$repo/LICENSE:/usr/share/doc/sovereign-k8s/LICENSE"
  image sk8s-console sk8s/console "$SK8S_VERSION" scratch 65532 /usr/local/bin/sk8s-console "$B/sk8s-console"
  image sk8s-autoscaler sk8s/autoscaler "$SK8S_VERSION" scratch 65532 /usr/local/bin/sk8s-autoscaler "$B/sk8s-autoscaler"
}

step_debs() {
  log "Node packages from the Debian mirror: $NODE_PACKAGES"
  mkdir -p "$OUT/debs"
  sudo mmdebstrap --variant=minbase --mode=unshare --skip=cleanup/apt/cache \
    --customize-hook="chroot \"\$1\" apt-get install -y --download-only $NODE_PACKAGES" \
    --customize-hook="sync-out /var/cache/apt/archives $OUT/debs" \
    "$DEBIAN_SUITE" /dev/null "$DEBIAN_MIRROR" "deb $DEBIAN_SECURITY_MIRROR $DEBIAN_SUITE-security main" >/dev/null
  sudo chown -R "$(id -u):$(id -g)" "$OUT/debs"
  rm -rf "${OUT:?}/debs/partial"
  rm -f "${OUT:?}/debs/lock"
  echo "  $(find "$OUT/debs" -name '*.deb' | wc -l) packages"
}

step_os() {
  log "VM image"
  mkdir -p "$OUT/os"
  local f; f=$(basename "$OS_IMAGE_URL")
  curl -fsSL -o "$OUT/os/$f" "$OS_IMAGE_URL"
  curl -fsSL "$OS_IMAGE_SUMS_URL" | grep " $f\$" | sed "s#  .*#  $OUT/os/$f#" | sha512sum -c -
}

step_manifest() {
  log "Manifest and image digests"
  # The digest each image gets when it is imported into a registry: pushed
  # into a throwaway local registry here, checked again at import on site.
  local reg="$W/digest-registry"
  rm -rf "${W:?}/digest-registry"
  mkdir -p "$reg"
  printf 'version: 0.1\nstorage: {filesystem: {rootdirectory: %s/data}}\nhttp: {addr: 127.0.0.1:5999}\n' "$reg" > "$reg/config.yml"
  "$W/bin/registry" serve "$reg/config.yml" >/dev/null 2>&1 &
  local pid=$!
  # shellcheck disable=SC2064  # expand pid now
  trap "kill $pid 2>/dev/null || true" RETURN
  sleep 2
  "$W/bin/regctl" registry set 127.0.0.1:5999 --tls disabled >/dev/null
  : > "$W/digests.txt"
  local key repo tag
  while read -r key repo tag; do
    "$W/bin/regctl" image import "127.0.0.1:5999/$repo:$tag" "$OUT/images/$key.tar"
    echo "$key $("$W/bin/regctl" image digest "127.0.0.1:5999/$repo:$tag")" >> "$W/digests.txt"
  done < "$W/images.txt"
  python3 "$here/manifest.py" --versions "$here/versions.env" --images "$W/images.txt" --digests "$W/digests.txt" \
    --sources "$W/sources.txt" --out "$OUT" --bundle-version "$BUNDLE_VERSION" --sk8s-version "$SK8S_VERSION" \
    --source-commit "$(git -C "$repo" rev-parse HEAD 2>/dev/null || echo unknown)"
}

step_sign() {
  log "SHA256SUMS and signature"
  local key=${SK8S_SIGNING_KEY_FILE:?set SK8S_SIGNING_KEY_FILE to the builder private key (openssl EC P-384)}
  openssl pkey -in "$key" -pubout > "$OUT/builder.pub"
  rm -f "${OUT:?}/SHA256SUMS" "${OUT:?}/SHA256SUMS.sig"
  (cd "$OUT" && find . -type f -printf '%P\n' | LC_ALL=C sort | xargs -d '\n' sha256sum) > "$W/SHA256SUMS.tmp"
  mv "$W/SHA256SUMS.tmp" "$OUT/SHA256SUMS"
  openssl dgst -sha384 -sign "$key" -out "$OUT/SHA256SUMS.sig" "$OUT/SHA256SUMS"
  openssl dgst -sha384 -verify "$OUT/builder.pub" -signature "$OUT/SHA256SUMS.sig" "$OUT/SHA256SUMS"
}

step_pack() {
  log "Pack"
  local name="sk8s-bundle-$BUNDLE_VERSION"
  tar -C "$W" --transform "s#^bundle#$name#" -cf "$W/$name.tar" bundle
  sha256sum "$W/$name.tar" | tee "$W/$name.tar.sha256"
  echo "bundle: $W/$name.tar"
}

mkdir -p "$W"
case "${1:-all}" in
  all) for s in toolchain sources binaries base images debs os manifest sign pack; do "step_$s"; done ;;
  toolchain|sources|binaries|base|images|debs|os|manifest|sign|pack) "step_$1" ;;
  *) die "unknown step $1" ;;
esac
