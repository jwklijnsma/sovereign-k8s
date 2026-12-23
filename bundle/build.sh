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
# Steps (run some with: bundle/build.sh <step>...): toolchain sources binaries
# base images catalog debs os lxc installer manifest sbom sign pack.  Needs: git make gcc (with static
# libc and libseccomp-dev) docker mmdebstrap zstd openssl python3 curl.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
repo=$(cd "$here/.." && pwd)
# shellcheck source=bundle/versions.env
. "$here/versions.env"

W=${SK8S_WORK:-$repo/.work/build}
OUT=$W/bundle
SRC=$W/src
GOROOT_DIR=$W/go
# K8S_MINOR=1.36 (or 1.37) builds that Kubernetes line instead of the default
# one in versions.env; its pins are in k8s-lines/<minor>.env.
K8S_MINOR=${K8S_MINOR:-}
[ -z "$K8S_MINOR" ] || [[ "$KUBERNETES_VERSION" != "v$K8S_MINOR."* ]] || K8S_MINOR=   # the default line itself: nothing to override
BUNDLE_VERSION=${SK8S_BUNDLE_VERSION:-$(date -u +%Y.%m.%d)-$(git -C "$repo" rev-parse --short HEAD 2>/dev/null || echo local)${K8S_MINOR:+-k8s$K8S_MINOR}}
SK8S_VERSION=${SK8S_VERSION:-$(git -C "$repo" describe --tags --always 2>/dev/null || echo dev)}
IMG_PREFIX=sk8s-build
BASE_TAG="$DEBIAN_SUITE-$(date -u +%Y%m%d)"
export CGO_ENABLED=0 GOFLAGS=-trimpath GOTOOLCHAIN=local GOPATH=$W/gopath GOCACHE=$W/gocache
SOURCE_DATE_EPOCH=${SOURCE_DATE_EPOCH:-$(git -C "$repo" log -1 --format=%ct 2>/dev/null || date +%s)}
export SOURCE_DATE_EPOCH

log() { printf '\n\033[1;34m== %s\033[0m\n' "$*"; }
die() { echo "error: $*" >&2; exit 1; }

# The pins that make the chosen line: versions.env, then the line's own file
# on top (KUBERNETES_VERSION, ETCD_VERSION, COREDNS_VERSION, CRI_TOOLS_VERSION).
VERSIONS_FILE=$here/versions.env
if [ -n "$K8S_MINOR" ]; then
  [[ "$K8S_MINOR" =~ ^1\.[0-9]+$ ]] || die "K8S_MINOR=$K8S_MINOR: write it like 1.37"
  line=$here/k8s-lines/$K8S_MINOR.env
  if [ ! -f "$line" ]; then
    known=
    for f in "$here"/k8s-lines/*.env; do f=${f##*/}; known="$known ${f%.env}"; done
    die "no Kubernetes $K8S_MINOR line: $line is missing (known:$known)"
  fi
  # shellcheck source=bundle/k8s-lines/1.37.env
  . "$line"
  mkdir -p "$W"
  VERSIONS_FILE=$W/versions.effective.env
  cat "$here/versions.env" "$line" > "$VERSIONS_FILE"
  [[ "$KUBERNETES_VERSION" == "v$K8S_MINOR."* ]] || die "$line: KUBERNETES_VERSION=$KUBERNETES_VERSION is not in the $K8S_MINOR line"
fi

step_toolchain() {
  "$here/assert-eu-builder.sh"
  if [ -x "$GOROOT_DIR/bin/go" ] && grep -q "go$GO_VERSION " < <("$GOROOT_DIR/bin/go" version); then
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

fetch_commit() { # fetch_commit NAME REPO COMMIT - one commit (for versions given as git describe)
  local name=$1 url=$2 commit=$3 d="$SRC/$1"
  if [ -d "$d/.git" ] && grep -q "^$commit" < <(git -C "$d" rev-parse HEAD); then
    echo "$name $commit $(git -C "$d" rev-parse HEAD)" >> "$W/sources.txt"
    return
  fi
  rm -rf "${SRC:?}/${name:?}"
  git clone -q --filter=blob:none "$url" "$d"
  git -C "$d" -c advice.detachedHead=false checkout -q "$commit"
  echo "$name $commit $(git -C "$d" rev-parse HEAD)" >> "$W/sources.txt"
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
  fetch calico https://github.com/projectcalico/calico "$CALICO_VERSION"
  fetch cloudnative-pg https://github.com/cloudnative-pg/cloudnative-pg "$CNPG_VERSION"
  fetch cilium https://github.com/cilium/cilium "$CILIUM_VERSION"
  fetch helm https://github.com/helm/helm "$HELM_VERSION"
  fetch flux2 https://github.com/fluxcd/flux2 "$FLUX_VERSION"
  fetch argo-cd https://github.com/argoproj/argo-cd "$ARGOCD_VERSION"
  fetch metallb https://github.com/metallb/metallb "$METALLB_VERSION"
  local kz
  kz=$(sed -nE 's/^KUSTOMIZE_VERSION=([0-9.]+)$/\1/p' "$SRC/argo-cd/hack/tool-versions.sh")
  [ -n "$kz" ] || die "cannot read KUSTOMIZE_VERSION from argo-cd/hack/tool-versions.sh"
  fetch kustomize https://github.com/kubernetes-sigs/kustomize "kustomize/v$kz"
  local c v
  for c in $FLUX_CONTROLLERS; do
    v=$(flux_controller_version "$c")
    [ -n "$v" ] || die "cannot read the $c version from flux2/manifests/bases/$c/kustomization.yaml"
    fetch "flux-$c" "https://github.com/fluxcd/$c" "$v"
  done
  # BIRD and libbpf: exactly the versions this Calico release was tested with.
  local bird libbpf
  bird=$(sed -nE 's/^BIRD_VERSION=.*-g([0-9a-f]+)$/\1/p' "$SRC/calico/metadata.mk")
  libbpf=$(sed -nE 's/^LIBBPF_VERSION=(.*)$/\1/p' "$SRC/calico/metadata.mk")
  [ -n "$bird" ] && [ -n "$libbpf" ] || die "cannot read BIRD_VERSION/LIBBPF_VERSION from calico/metadata.mk"
  fetch_commit bird https://github.com/projectcalico/bird "$bird"
  fetch libbpf https://github.com/libbpf/libbpf "$libbpf"
  if [ ! -d "$SRC/bpftool/libbpf/src" ]; then
    rm -rf "${SRC:?}/bpftool"
    git -c advice.detachedHead=false clone -q --depth 1 --recurse-submodules --shallow-submodules \
      --branch "$BPFTOOL_VERSION" https://github.com/libbpf/bpftool "$SRC/bpftool"
  fi
  echo "bpftool $BPFTOOL_VERSION $(git -C "$SRC/bpftool" rev-parse HEAD)" >> "$W/sources.txt"
}

# Calico: the BPF programs (clang), libbpf, BIRD, bpftool, the combined
# calico binary (static, and with cgo+libbpf for calico-node's eBPF
# dataplane), mountns and the CNI plugin installer. Same steps as Calico's
# Makefiles, run natively instead of in Calico's build containers.
build_calico() {
  local B=$1 C="$SRC/calico" F="$SRC/calico/felix" CB="$W/calico"
  mkdir -p "$CB/bpf" "$CB/usr-bin"
  # libbpf (static, -fPIC) where Calico's Makefiles expect it
  rm -rf "${F:?}/bpf-gpl/libbpf"
  cp -a "$SRC/libbpf" "$F/bpf-gpl/libbpf"
  touch "$F/bpf-gpl/.libbpf-$(git -C "$SRC/libbpf" describe --tags --exact-match 2>/dev/null || echo pinned)"
  make -s -j"$(nproc)" -C "$F/bpf-gpl/libbpf/src" BUILD_STATIC_ONLY=1 OBJDIR=amd64 EXTRA_CFLAGS=-fPIC
  # libbpf's headers as <bpf/...>, like in Calico's build image (private dir, not /usr)
  make -s -C "$F/bpf-gpl/libbpf/src" install_headers DESTDIR="$CB/libbpf-headers" PREFIX=/ INCLUDEDIR=/include >/dev/null
  # BPF programs. clang -target bpf doesn't search the multiarch include
  # dir, where Debian keeps asm/types.h; Calico's build image links it.
  local multiarch; multiarch=$(gcc -dumpmachine)
  local bpf_cpath="$CB/libbpf-headers/include:/usr/include/$multiarch"
  # The LLVM major version Calico pins (metadata.mk): its BPF code and llc
  # flags depend on it. Debian 13 has it in trixie-backports (clang-21, llvm-21).
  local llvm; llvm=$(sed -nE 's/^LLVM_VERSION=([0-9]+)\..*/\1/p' "$C/metadata.mk")
  local llvm_bin="/usr/lib/llvm-$llvm/bin"
  if [ ! -x "$llvm_bin/clang" ] || [ ! -x "$llvm_bin/llc" ]; then
    die "Calico needs LLVM $llvm: apt install -t trixie-backports clang-$llvm llvm-$llvm"
  fi
  # clang and llc of that version first in PATH for both BPF builds
  PATH="$llvm_bin:$PATH" CPATH="$bpf_cpath" make -s -j"$(nproc)" -C "$F/bpf-apache" ARCH=amd64 all
  PATH="$llvm_bin:$PATH" CPATH="$bpf_cpath" make -s -j"$(nproc)" -C "$F/bpf-gpl" ARCH=amd64 all map-objs
  cp "$F"/bpf-gpl/bin/*.o "$F"/bpf-apache/bin/*.o "$CB/bpf/"
  # Go binaries
  local cl="-s -w -buildid= -X github.com/projectcalico/calico/pkg/buildinfo.Version=$CALICO_VERSION"
  cl+=" -X github.com/projectcalico/calico/pkg/buildinfo.GitRevision=$(git -C "$C" rev-parse --short=12 HEAD)"
  local cgo_c="-I$F/bpf-gpl/libbpf/src -I$F/bpf-gpl" cgo_l="-L$F/bpf-gpl/libbpf/src/amd64 -lbpf -lelf -lz"
  (cd "$C" && CGO_ENABLED=0 go build -ldflags "$cl" -o "$CB/calico" ./cmd/calico)
  (cd "$C" && CGO_ENABLED=1 CGO_CFLAGS="$cgo_c" CGO_LDFLAGS="$cgo_l" go build -ldflags "$cl" -o "$CB/calico-node" ./cmd/calico)
  (cd "$C" && CGO_ENABLED=1 CGO_CFLAGS="$cgo_c" CGO_LDFLAGS="$cgo_l" go build -ldflags "$cl" -o "$CB/mountns" ./node/cmd/mountns)
  (cd "$C" && go build -ldflags "-s -w -buildid=" -o "$CB/install-cni-plugins" ./third_party/cni-plugins/cmd/install)
  # The calico image runs calicoctl and calico-ipam as symlinks of calico.
  cp "$CB/calico" "$CB/usr-bin/calico"
  ln -sf calico "$CB/usr-bin/calicoctl"
  ln -sf calico "$CB/usr-bin/calico-ipam"
  cp "$CB/calico" "$B/calicoctl"   # for the nodes (argv[0] = calicoctl)
  # BIRD, built like Calico's create_binaries.sh
  (cd "$SRC/bird" && autoreconf -fi >/dev/null 2>&1 && mkdir -p obj && cd obj \
     && ../configure -q --with-protocols="bfd bgp pipe static" --enable-ipv6=yes --enable-client=no \
          --enable-pthreads=yes --with-sysconfig=linux-v6 --runstatedir=/var/run/calico >/dev/null \
     && make -s -j"$(nproc)" >/dev/null && cp bird "$CB/bird" && cp birdcl "$CB/birdcl" 2>/dev/null; true)
  [ -x "$CB/bird" ] || die "BIRD did not build"
  (cd "$SRC/bird/obj" && ln -sf bird "$CB/bird6")
  # bpftool
  make -s -j"$(nproc)" -C "$SRC/bpftool/src" >/dev/null || die "bpftool did not build (libssl-dev, libelf-dev, libcap-dev?)"
  cp "$SRC/bpftool/src/bpftool" "$CB/bpftool"
  # Calico's own manifest for this tag (with Typha); sovereign-k8s layers its
  # settings on top with kustomize at deploy time.
  mkdir -p "$OUT/manifests/calico"
  cp "$C/manifests/calico-typha.yaml" "$OUT/manifests/calico/calico.yaml"
  cp "$C/LICENSE.md" "$CB/LICENSE"
}

# Flux: the controllers sovereign-k8s ships, and the version of each that
# this Flux release pins (its manifests name the controller's release).
FLUX_CONTROLLERS="source-controller kustomize-controller helm-controller notification-controller"
flux_controller_version() {
  sed -nE "s#.*fluxcd/$1/releases/download/(v[0-9][^/]*)/.*#\\1#p" "$SRC/flux2/manifests/bases/$1/kustomization.yaml" | head -1
}

# Flux: every controller is one static Go binary. Its install manifests are
# put together like Flux's own release does it, but from the sources: the
# CRDs and the Deployment of each controller come from its config/ directory
# (Flux's bases download exactly those files from the controller's release
# page), then Flux's install overlay (RBAC, network policies, labels) is
# built with kustomize. The controllers sovereign-k8s doesn't ship (image
# automation, source-watcher) are left out.
build_flux() {
  local B=$1 FB="$W/flux" c v
  rm -rf "${FB:?}"
  mkdir -p "$FB/bin" "$OUT/manifests/flux"
  cp -R "$SRC/flux2/manifests" "$FB/manifests"
  for c in $FLUX_CONTROLLERS; do
    v=$(flux_controller_version "$c")
    (cd "$SRC/flux-$c" && go build -ldflags "-s -w -buildid=" -o "$FB/bin/$c" main.go)
    "$B/kubectl" kustomize "$SRC/flux-$c/config/crd" > "$FB/manifests/bases/$c/$c.crds.yaml"
    "$B/kubectl" kustomize "$SRC/flux-$c/config/manager" > "$FB/manifests/bases/$c/$c.deployment.yaml"
    sed -i -E "s#https://github.com/fluxcd/$c/releases/download/[^/]+/##" "$FB/manifests/bases/$c/kustomization.yaml"
    grep -q "newTag: $v" "$SRC/flux-$c/config/manager/kustomization.yaml" || die "$c $v: its manifests carry another image tag"
  done
  sed -i -E '/image-reflector-controller|image-automation-controller|source-watcher/d' "$FB/manifests/install/kustomization.yaml"
  # Only the shipped controllers count: the bases of the ones left out
  # (image automation and reflector) still name their release pages.
  local kz=("$FB/manifests/install/kustomization.yaml")
  for c in $FLUX_CONTROLLERS; do kz+=("$FB/manifests/bases/$c/kustomization.yaml"); done
  if grep -n 'https\?://' "${kz[@]}"; then
    die "Flux's manifests would still be fetched from the network (see above)"
  fi
  "$B/kubectl" kustomize "$FB/manifests/install" > "$OUT/manifests/flux/flux.yaml"
  # Exactly the four controllers, each from ghcr.io/fluxcd (the installer
  # points these names at the cluster registry).
  local want got
  want=$(for c in $FLUX_CONTROLLERS; do echo "ghcr.io/fluxcd/$c:$(flux_controller_version "$c")"; done | sort)
  got=$(sed -nE 's/^\s*-?\s*image:\s*"?([^"]+)"?\s*$/\1/p' "$OUT/manifests/flux/flux.yaml" | sort -u)
  [ "$want" = "$got" ] || die "Flux manifests: images are [$got], expected [$want]"
  cp "$SRC/flux2/LICENSE" "$FB/LICENSE"
}

# MetalLB: controller and speaker, two static Go binaries, with MetalLB's own
# "native" manifest (layer 2 with ARP/NDP and BGP in Go; the FRR variants need
# an FRR image and are not built).
build_metallb() {
  local M="$SRC/metallb" MB="$W/metallb" v=go.universe.tf/metallb/internal/version c
  rm -rf "${MB:?}"
  mkdir -p "$MB" "$OUT/manifests/metallb"
  local l commit
  commit=$(git -C "$M" rev-parse HEAD)
  l="-s -w -buildid= -X $v.gitCommit=$commit -X $v.gitBranch=$METALLB_VERSION"
  for c in controller speaker; do
    (cd "$M" && CGO_ENABLED=0 go build -ldflags "$l" -o "$MB/$c" "./$c")
  done
  cp "$M/LICENSE" "$MB/LICENSE"
  cp "$M/config/manifests/metallb-native.yaml" "$OUT/manifests/metallb/metallb-native.yaml"
  local got
  got=$(sed -nE 's/^\s*-?\s*image:\s*"?([^"]+)"?\s*$/\1/p' "$OUT/manifests/metallb/metallb-native.yaml" | sort -u | tr '\n' ' ')
  [ "$got" = "quay.io/metallb/controller:$METALLB_VERSION quay.io/metallb/speaker:$METALLB_VERSION " ] \
    || die "MetalLB $METALLB_VERSION uses other images than the installer replaces: $got"
}

# Argo CD: one Go binary for every component (argocd-server, repo-server,
# application-controller, ... are links to it) with the web UI embedded.
# The UI is a JavaScript build (pnpm, with the lock file's checksums): it
# needs Node.js and corepack on the builder and the npm registry.
# SK8S_ARGOCD_UI=0 skips it: Argo CD then has its API, CLI and kubectl, but
# no web pages. kustomize for the repo-server is built from source too; Helm
# is the bundle's own; git-lfs is left out.
build_argocd() {
  local B=$1 C="$SRC/argo-cd" AB="$W/argocd" pkg=github.com/argoproj/argo-cd/v3/common
  rm -rf "${AB:?}"
  mkdir -p "$AB/bin" "$OUT/manifests/argocd"
  if [ "${SK8S_ARGOCD_UI:-1}" = 1 ]; then
    if ! command -v node >/dev/null || ! command -v corepack >/dev/null; then
      die "Argo CD's web UI needs Node.js and corepack on the builder (apt install nodejs npm && npm install -g corepack), or build without it: SK8S_ARGOCD_UI=0"
    fi
    (cd "$C/ui" && COREPACK_ENABLE_DOWNLOAD_PROMPT=0 corepack pnpm install --frozen-lockfile >/dev/null \
       && NODE_ENV=production NODE_ONLINE_ENV=online NODE_OPTIONS=--max_old_space_size=8192 ARGO_VERSION="$ARGOCD_VERSION" \
            COREPACK_ENABLE_DOWNLOAD_PROMPT=0 corepack pnpm build >/dev/null) \
      || die "Argo CD's web UI did not build (see $C/ui; SK8S_ARGOCD_UI=0 builds without it)"
    [ -f "$C/ui/dist/app/index.html" ] || die "Argo CD's web UI build left no ui/dist/app/index.html"
  else
    echo "  Argo CD without its web UI (SK8S_ARGOCD_UI=0)"
  fi
  local l="-s -w -buildid= -X $pkg.version=${ARGOCD_VERSION#v} -X $pkg.gitTag=$ARGOCD_VERSION -X $pkg.gitTreeState=clean"
  l+=" -X $pkg.gitCommit=$(git -C "$C" rev-parse HEAD) -X $pkg.buildDate=$(date -u -d "@$SOURCE_DATE_EPOCH" +%Y-%m-%dT%H:%M:%SZ)"
  (cd "$C" && CGO_ENABLED=0 go build -ldflags "$l" -o "$AB/bin/argocd" ./cmd)
  local n
  for n in argocd-server argocd-repo-server argocd-cmp-server argocd-application-controller argocd-dex argocd-notifications \
           argocd-applicationset-controller argocd-k8s-auth argocd-commit-server; do
    ln -sf argocd "$AB/bin/$n"
  done
  (cd "$SRC/kustomize/kustomize" && go build -ldflags "-s -w -buildid=" -o "$AB/bin/kustomize" .)
  cp "$B/helm" "$AB/bin/helm"
  cp "$C/entrypoint.sh" "$C/hack/gpg-wrapper.sh" "$C/hack/git-verify-wrapper.sh" "$AB/bin/"
  chmod 0755 "$AB/bin"/*.sh
  ln -sf entrypoint.sh "$AB/bin/uid_entrypoint.sh"
  cp "$C/LICENSE" "$AB/LICENSE"
  # Argo CD's own install manifest for this tag; the installer layers the
  # namespace, the images and its settings on top with kustomize.
  cp "$C/manifests/install.yaml" "$OUT/manifests/argocd/install.yaml"
  local got
  got=$(sed -nE 's/^\s*-?\s*image:\s*"?([^":]+(:[0-9]+\/[^":]+)?):[^"]+"?\s*$/\1/p' "$OUT/manifests/argocd/install.yaml" | sort -u | tr '\n' ' ')
  [ "$got" = "ghcr.io/dexidp/dex public.ecr.aws/docker/library/redis quay.io/argoproj/argocd " ] \
    || die "Argo CD $ARGOCD_VERSION uses other images than the installer replaces: $got"
}

# The LLVM major version this Cilium release compiles its BPF programs with
# (Cilium's runtime image pins it); the agent image gets Debian's clang of
# that version.
cilium_llvm() {
  local v
  v=$(sed -nE 's/^ARG CILIUM_LLVM_IMAGE=.*cilium-llvm:([0-9]+)\..*/\1/p' "$SRC/cilium/images/runtime/Dockerfile")
  [ -n "$v" ] || die "cannot read the LLVM version from cilium/images/runtime/Dockerfile"
  echo "$v"
}

# Cilium: the agent with its tools (cilium-dbg, cilium-health, bugtool,
# hubble, cilium-mount, cilium-sysctlfix, the CNI plugin) and the BPF sources
# it compiles on the node, the generic operator and hubble-relay. Built with
# Cilium's own Makefiles (vendored modules, nothing is downloaded), run
# natively instead of in Cilium's build containers. Envoy (L7 policy, Gateway
# API, ingress) is a separate Bazel build and is not included.
build_cilium() {
  local B=$1 C="$SRC/cilium" CB="$W/cilium"
  rm -rf "${CB:?}"
  mkdir -p "$CB/agent/cni" "$CB/agent/home/cilium" "$CB/operator" "$CB/relay"
  local mk=(make -s -C "$C" GOARCH=amd64 PKG_BUILD=1)
  "${mk[@]}" build-container
  "${mk[@]}" DESTDIR="$CB/agent" install-container-binary
  "${mk[@]}" build-container-operator-generic
  "${mk[@]}" DESTDIR="$CB/operator" install-container-binary-operator-generic
  "${mk[@]}" build-container-hubble-relay
  make -s -C "$C/hubble-relay" GOARCH=amd64 DESTDIR="$CB/relay" install-binary
  local f
  for f in "$CB/agent/usr/bin/cilium-agent" "$CB/agent/usr/bin/cilium-dbg" "$CB/agent/opt/cni/bin/cilium-cni" \
           "$CB/agent/var/lib/cilium/bpf" "$CB/operator/usr/bin/cilium-operator-generic" "$CB/relay/usr/bin/hubble-relay"; do
    [ -e "$f" ] || die "Cilium $CILIUM_VERSION did not produce ${f#"$CB"/}"
  done
  # What Cilium's Dockerfile adds next to the binaries.
  cp "$C/images/cilium/init-container.sh" "$C/plugins/cilium-cni/install-plugin.sh" "$C/plugins/cilium-cni/cni-uninstall.sh" "$CB/agent/"
  chmod 0755 "$CB/agent"/*.sh
  cp "$OUT/cni/loopback" "$CB/agent/cni/loopback"
  cp "$C/LICENSE" "$CB/agent/LICENSE.all"
  cp "$C/LICENSE" "$CB/LICENSE"
  # Helm, and Cilium's chart for this tag: rendered on site with "helm
  # template" (no cluster access, no repository), images from the cluster
  # registry. Render it once here, so a chart that no longer accepts the
  # values sovereign-k8s sets fails the build, not the deploy.
  (cd "$SRC/helm" && go build -ldflags "-s -w -buildid= -X helm.sh/helm/v4/internal/version.version=$HELM_VERSION" -o "$B/helm" ./cmd/helm)
  rm -rf "${OUT:?}/manifests/cilium"
  mkdir -p "$OUT/manifests/cilium"
  cp -RL "$C/install/kubernetes/cilium" "$OUT/manifests/cilium/chart"
  HELM_CACHE_HOME="$W/helm/cache" HELM_CONFIG_HOME="$W/helm/config" HELM_DATA_HOME="$W/helm/data" \
    "$B/helm" template cilium "$OUT/manifests/cilium/chart" --namespace kube-system --kube-version "$KUBERNETES_VERSION" \
      --values "$here/cilium-values-check.yaml" > "$CB/rendered.yaml" \
    || die "Cilium's chart $CILIUM_VERSION does not render with bundle/cilium-values-check.yaml"
  if grep -E '^\s*-?\s*image:' "$CB/rendered.yaml" | grep -v 'registry.sk8s.invalid:5000/'; then
    die "the rendered Cilium chart still points at a public registry (see above)"
  fi
}

step_binaries() {
  log "Binaries"
  PATH="$(gobin):$PATH"
  export PATH
  local B="$W/bin"; mkdir -p "$B" "$OUT/bin" "$OUT/cni"
  local ld="-s -w -buildid="

  (cd "$SRC/kubernetes" && make -s WHAT="cmd/kubeadm cmd/kubelet cmd/kubectl cmd/kube-apiserver cmd/kube-controller-manager cmd/kube-scheduler cmd/kube-proxy" \
     KUBE_BUILD_PLATFORMS=linux/amd64 && cp _output/local/bin/linux/amd64/kube* "$B/")
  # kubeadm pulls the pause tag it was built with; a different tag in the
  # bundle makes "kubeadm init" fail its preflight on an air-gapped node.
  local want
  want="$("$B/kubeadm" config images list --kubernetes-version "$KUBERNETES_VERSION" 2>/dev/null | sed -n 's|.*/pause:||p')"
  [ "$want" = "$PAUSE_VERSION" ] || die "kubeadm $KUBERNETES_VERSION wants pause $want; set PAUSE_VERSION=$want in versions.env"
  CGO_ENABLED=1 gcc -Os -static -DVERSION="v$PAUSE_VERSION-sk8s" -o "$B/pause" "$SRC/kubernetes/build/pause/linux/pause.c"
  (cd "$SRC/etcd/server" && go build -ldflags "$ld" -o "$B/etcd" .)
  (cd "$SRC/etcd/etcdctl" && go build -ldflags "$ld" -o "$B/etcdctl" .)
  (cd "$SRC/coredns" && go build -ldflags "$ld -X github.com/coredns/coredns/coremain.GitCommit=$(git rev-parse --short HEAD)" -o "$B/coredns" .)
  (cd "$SRC/containerd" && make -s STATIC=1 BUILDTAGS="no_btrfs no_devmapper no_zfs" VERSION="$CONTAINERD_VERSION" \
     bin/containerd bin/containerd-shim-runc-v2 bin/ctr && cp bin/containerd bin/containerd-shim-runc-v2 bin/ctr "$B/")
  (cd "$SRC/runc" && CGO_ENABLED=1 make -s static RUNC_BUILDTAGS=-libpathrs VERSION="${RUNC_VERSION#v}" && cp runc "$B/")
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
  build_calico "$B"
  build_cilium "$B"
  build_flux "$B"
  build_argocd "$B"
  build_metallb "$B"
  (cd "$SRC/cloudnative-pg" && CGO_ENABLED=0 go build -ldflags "$ld -X github.com/cloudnative-pg/cloudnative-pg/pkg/versions.buildVersion=${CNPG_VERSION#v} -X github.com/cloudnative-pg/cloudnative-pg/pkg/versions.buildCommit=$(git rev-parse --short HEAD)" \
     -o "$B/cnpg-manager" ./cmd/manager)
  (cd "$repo" && for c in sk8s-console sk8s-autoscaler sk8s-operator sk8s-updater; do go build -ldflags "$ld -X main.version=$SK8S_VERSION" -o "$B/$c" "./cmd/$c"; done)

  for f in kubeadm kubelet kubectl containerd containerd-shim-runc-v2 ctr runc crictl registry regctl calicoctl helm; do cp "$B/$f" "$OUT/bin/"; done
}

rootfs() { # rootfs OUT.tar PACKAGES [HOOK] - a minimal Debian from the EU mirror
  sudo mmdebstrap --variant=minbase --include="$2" --mode=unshare \
    --aptopt='Acquire::Retries "3"' --customize-hook='rm -rf "$1"/var/lib/apt/lists/* "$1"/var/cache/apt/archives/*.deb' \
    --customize-hook="${3:-true}" \
    "$DEBIAN_SUITE" "$1" "$DEBIAN_MIRROR" "deb $DEBIAN_SECURITY_MIRROR $DEBIAN_SUITE-security main"
}

step_base() {
  log "Base images from the Debian mirror ($DEBIAN_MIRROR)"
  mkdir -p "$W/base"
  rootfs "$W/base/base.tar" "ca-certificates,tzdata"
  rootfs "$W/base/base-net.tar" "ca-certificates,tzdata,iptables,ipset,conntrack,iproute2,nftables,kmod"
  # calico-node: runit supervises felix, BIRD and confd, like upstream.
  # Debian's runit makes /etc/service a symlink; Calico ships it as a directory.
  # shellcheck disable=SC2016  # $1 is expanded by mmdebstrap's hook, not here
  rootfs "$W/base/base-calico.tar" "ca-certificates,tzdata,iptables,ipset,conntrack,iproute2,nftables,kmod,runit,procps,iputils-ping,net-tools,findutils,debianutils,gzip,libelf1,zlib1g,libcap2,libpcap0.8t64" \
    'rm -f "$1/etc/service"'
  # Argo CD: git, ssh and gpg for the repo-server, the argocd user (999) and
  # the directories its ConfigMaps are mounted on, like upstream's image.
  # shellcheck disable=SC2016  # $1 is expanded by mmdebstrap's hook, not here
  rootfs "$W/base/base-argocd.tar" "ca-certificates,tzdata,git,tini,gpg,gpg-agent,connect-proxy,openssh-client" \
    'chroot "$1" sh -c "groupadd -g 999 argocd && useradd -r -u 999 -g argocd -d /home/argocd argocd && mkdir -p /home/argocd /app/config/ssh /app/config/tls /app/config/gpg/source /app/config/gpg/keys && chown argocd:0 /home/argocd && chmod g=u /home/argocd && touch /app/config/ssh/ssh_known_hosts && ln -sf /app/config/ssh/ssh_known_hosts /etc/ssh/ssh_known_hosts && chown argocd /app/config/gpg/keys && chmod 0700 /app/config/gpg/keys"'
  # Argo CD's cache: Valkey (Redis protocol) from Debian's own packages. The
  # version becomes an image tag, so a "+" in it (8.1.1+dfsg1) turns into "_".
  rootfs "$W/base/base-valkey.tar" "ca-certificates,tzdata,valkey-server"
  tar -xOf "$W/base/base-valkey.tar" ./var/lib/dpkg/status \
    | awk '$1=="Package:"{x=($2=="valkey-server")} x&&$1=="Version:"{split($2,v,"-");sub(/^[0-9]+:/,"",v[1]);gsub(/[^A-Za-z0-9_.]/,"_",v[1]);print v[1];exit}' > "$W/base/valkey-version"
  [ -s "$W/base/valkey-version" ] || die "cannot read the valkey-server version from the rootfs"
  # Flux's kustomize-controller: git and ssh for remote bases, gnupg for SOPS, tini as init.
  rootfs "$W/base/base-flux.tar" "ca-certificates,tzdata,git,openssh-client,gnupg,tini"
  # cilium-agent: iproute2, iptables and kmod like upstream's runtime image,
  # plus clang/llc (it compiles its BPF programs on the node) and bpftool.
  local llvm; llvm=$(cilium_llvm)
  # shellcheck disable=SC2016  # $1 is expanded by mmdebstrap's hook, not here
  rootfs "$W/base/base-cilium.tar" "ca-certificates,tzdata,bash,iproute2,iptables,ipset,kmod,libatomic1,procps,bpftool,clang-$llvm,llvm-$llvm" \
    'for t in clang llc; do ln -sf "/usr/lib/llvm-'"$llvm"'/bin/$t" "$1/usr/local/bin/$t"; done' \
    || die "no Debian base for cilium-agent: Cilium $CILIUM_VERSION wants LLVM $llvm (clang-$llvm, llvm-$llvm in $DEBIAN_SUITE or its backports)"
  local env='ENV PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin'
  # PostgreSQL for CloudNativePG: postgres runs as uid/gid 26 (the CNPG default).
  # shellcheck disable=SC2016  # $1 is expanded by mmdebstrap's hook, not here
  rootfs "$W/base/base-postgres.tar" "ca-certificates,tzdata,locales-all,postgresql-$POSTGRES_MAJOR,postgresql-contrib,procps" \
    'chroot "$1" sh -c "groupdel tape 2>/dev/null; groupmod -g 26 postgres && usermod -u 26 -g 26 postgres && chown -R 26:26 /var/lib/postgresql /var/run/postgresql"'
  tar -xOf "$W/base/base-postgres.tar" ./var/lib/dpkg/status \
    | awk -v p="postgresql-$POSTGRES_MAJOR" '$1=="Package:"{x=($2==p)} x&&$1=="Version:"{split($2,v,"-");print v[1];exit}' > "$W/base/postgres-version"
  [ -s "$W/base/postgres-version" ] || die "cannot read the postgresql-$POSTGRES_MAJOR version from the rootfs"
  docker import -c "$env" "$W/base/base.tar" "$IMG_PREFIX/base:$BASE_TAG" >/dev/null
  docker import -c "$env" "$W/base/base-net.tar" "$IMG_PREFIX/base-net:$BASE_TAG" >/dev/null
  docker import -c "$env" "$W/base/base-calico.tar" "$IMG_PREFIX/base-calico:$BASE_TAG" >/dev/null
  docker import -c "$env" "$W/base/base-postgres.tar" "$IMG_PREFIX/base-postgres:$BASE_TAG" >/dev/null
  docker import -c "$env" "$W/base/base-cilium.tar" "$IMG_PREFIX/base-cilium:$BASE_TAG" >/dev/null
  docker import -c "$env" "$W/base/base-flux.tar" "$IMG_PREFIX/base-flux:$BASE_TAG" >/dev/null
  docker import -c "$env" "$W/base/base-argocd.tar" "$IMG_PREFIX/base-argocd:$BASE_TAG" >/dev/null
  docker import -c "$env" "$W/base/base-valkey.tar" "$IMG_PREFIX/base-valkey:$BASE_TAG" >/dev/null
  # sk8s-updater: runs the installer (Ansible) inside the cluster; its pods
  # also serve as the node shells (nsenter from util-linux).
  rootfs "$W/base/base-updater.tar" "ca-certificates,tzdata,ansible-core,python3,openssl,util-linux,coreutils,tar,gzip,procps"
  docker import -c "$env" "$W/base/base-updater.tar" "$IMG_PREFIX/base-updater:$BASE_TAG" >/dev/null
  echo "$BASE_TAG" > "$W/base/tag"
}

# image KEY REPO TAG FROM USER ENTRYPOINT FILE...
# One image FROM scratch (or a sovereign-k8s Debian base) with the given
# files; FILE is "src" (goes to /usr/local/bin) or "src:dst". ENTRYPOINT
# "cmd:X" sets CMD instead; IMAGE_EXTRA adds Dockerfile lines (ENV ...).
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
    if [ -n "${IMAGE_EXTRA:-}" ]; then printf '%s\n' "$IMAGE_EXTRA"; fi
    echo "USER $user"
    case "$entry" in
      "") ;;
      cmd:*) echo "CMD [\"${entry#cmd:}\"]" ;;
      *) echo "ENTRYPOINT [\"$entry\"]" ;;
    esac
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
  image kube-proxy k8s/kube-proxy "$KUBERNETES_VERSION" base-net 0 "" "$B/kube-proxy"
  # Calico (same layout as upstream's images)
  local CB="$W/calico" CS="$SRC/calico"
  : > "$W/in-the-container"
  image calico calico/calico "$CALICO_VERSION" scratch 10001 /usr/bin/calico \
    "$CB/usr-bin:/usr/bin" "$CS/docker/calico/typha.cfg:/etc/calico/typha.cfg" "$CB/LICENSE:/licenses/LICENSE"
  IMAGE_EXTRA="ENV SVDIR=/etc/service/enabled" \
  image calico-node calico/node "$CALICO_VERSION" base-calico 0 cmd:start_runit \
    "$CS/node/filesystem/etc:/etc" "$CS/node/filesystem/sbin:/usr/sbin" \
    "$CB/bpf:/usr/lib/calico/bpf" "$CB/calico-node:/usr/bin/calico" "$CB/mountns:/bin/mountns" \
    "$CB/bird:/bin/bird" "$CB/bird6:/bin/bird6" "$CB/bpftool:/bin/bpftool" \
    "$W/in-the-container:/in-the-container" "$CB/LICENSE:/licenses/LICENSE"
  image calico-cni-plugins calico/third-party-cni-plugins "$CALICO_VERSION" scratch 0 /usr/local/bin/install-cni-plugins \
    "$OUT/cni/host-local:/plugins/host-local" "$OUT/cni/portmap:/plugins/portmap" "$OUT/cni/loopback:/plugins/loopback" \
    "$OUT/cni/tuning:/plugins/tuning" "$OUT/cni/bandwidth:/plugins/bandwidth" "$CB/install-cni-plugins"
  # Cilium (same layout as upstream's images; the agent on a Debian base with clang)
  local LB="$W/cilium"
  IMAGE_EXTRA=$'ENV HUBBLE_SERVER=unix:///var/run/cilium/hubble.sock INITSYSTEM=SYSTEMD\nWORKDIR /home/cilium' \
  image cilium cilium/cilium "$CILIUM_VERSION" base-cilium 0 cmd:/usr/bin/cilium-dbg "$LB/agent:/"
  # The chart starts both by name: /usr/bin has to be in PATH.
  IMAGE_EXTRA='ENV PATH=/usr/bin:/usr/local/bin' \
  image cilium-operator cilium/operator-generic "$CILIUM_VERSION" scratch 0 "" \
    "$LB/operator/usr/bin/cilium-operator-generic:/usr/bin/cilium-operator-generic" "$LB/LICENSE:/LICENSE.all"
  IMAGE_EXTRA=$'ENV PATH=/usr/bin:/usr/local/bin GOPS_CONFIG_DIR=/tmp\nWORKDIR /tmp\nCMD ["serve"]' \
  image hubble-relay cilium/hubble-relay "$CILIUM_VERSION" scratch 65532:65532 /usr/bin/hubble-relay \
    "$LB/relay/usr/bin/hubble-relay:/usr/bin/hubble-relay" "$LB/LICENSE:/LICENSE.all"
  # Flux (the Deployments start the controllers by their image entrypoint)
  local FB="$W/flux" c
  for c in source-controller helm-controller notification-controller; do
    image "flux-$c" "fluxcd/$c" "$(flux_controller_version "$c")" scratch 65534:65534 "/usr/local/bin/$c" "$FB/bin/$c" "$FB/LICENSE:/licenses/LICENSE"
  done
  IMAGE_EXTRA='ENTRYPOINT ["/usr/bin/tini", "--", "kustomize-controller"]' \
  image flux-kustomize-controller fluxcd/kustomize-controller "$(flux_controller_version kustomize-controller)" base-flux 65534:65534 "" \
    "$FB/bin/kustomize-controller" "$FB/LICENSE:/licenses/LICENSE"
  # MetalLB (the manifest starts both by their image entrypoint; the speaker runs as root with NET_RAW only)
  local MB="$W/metallb"
  image metallb-controller metallb/controller "$METALLB_VERSION" scratch 65534:65534 /usr/local/bin/controller "$MB/controller" "$MB/LICENSE:/LICENSE"
  image metallb-speaker metallb/speaker "$METALLB_VERSION" scratch 0 /usr/local/bin/speaker "$MB/speaker" "$MB/LICENSE:/LICENSE"
  # Argo CD (same layout as upstream's image) and its cache
  local AB="$W/argocd"
  IMAGE_EXTRA=$'ENV USER=argocd HOME=/home/argocd GRPC_ENABLE_TXT_SERVICE_CONFIG=false\nWORKDIR /home/argocd\nENTRYPOINT ["/usr/bin/tini", "--"]' \
  image argocd argoproj/argocd "$ARGOCD_VERSION" base-argocd 999 "" "$AB/bin:/usr/local/bin" "$AB/LICENSE:/licenses/LICENSE"
  IMAGE_EXTRA='WORKDIR /tmp' \
  image argocd-valkey argoproj/valkey "$(cat "$W/base/valkey-version")-system-$DEBIAN_SUITE" base-valkey 999 /usr/bin/valkey-server \
    "$repo/LICENSE:/usr/share/doc/sovereign-k8s/LICENSE"
  image sk8s-console sk8s/console "$SK8S_VERSION" scratch 65532 /usr/local/bin/sk8s-console "$B/sk8s-console"
  image sk8s-autoscaler sk8s/autoscaler "$SK8S_VERSION" scratch 65532 /usr/local/bin/sk8s-autoscaler "$B/sk8s-autoscaler"
  image sk8s-operator sk8s/operator "$SK8S_VERSION" scratch 65532 /usr/local/bin/sk8s-operator "$B/sk8s-operator"
  image sk8s-updater sk8s/updater "$SK8S_VERSION" base-updater 65532 /usr/local/bin/sk8s-updater "$B/sk8s-updater" "$B/kubectl"
  # OperatorHub: CloudNativePG (the operator copies /manager into every
  # PostgreSQL pod) and the PostgreSQL image it runs.
  image cnpg cloudnative-pg/cloudnative-pg "${CNPG_VERSION#v}" scratch 65532 /manager \
    "$B/cnpg-manager:/manager" "$SRC/cloudnative-pg/LICENSE:/licenses/LICENSE"
  IMAGE_EXTRA="ENV PATH=/usr/lib/postgresql/$POSTGRES_MAJOR/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin" \
  image postgresql cloudnative-pg/postgresql "$(cat "$W/base/postgres-version")-system-$DEBIAN_SUITE" base-postgres 26 "" \
    "$repo/LICENSE:/usr/share/doc/sovereign-k8s/LICENSE"
}

# The OperatorHub catalog: for every package in deploy/catalog, the
# package.yaml and the manifests of its version, with the images pointing
# at the cluster registry (SK8S_REGISTRY is replaced at deploy time).
step_catalog() {
  log "Operator catalog"
  rm -rf "${OUT:?}/catalog"
  local d="$OUT/catalog/cloudnative-pg" v=${CNPG_VERSION#v}
  local pg; pg="$(cat "$W/base/postgres-version")-system-$DEBIAN_SUITE"
  mkdir -p "$d"
  [ -f "$SRC/cloudnative-pg/releases/cnpg-$v.yaml" ] || die "cloudnative-pg $CNPG_VERSION has no releases/cnpg-$v.yaml"
  sed -e "s/@VERSION@/$v/g" -e "s/@PG_TAG@/$pg/g" "$repo/deploy/catalog/cloudnative-pg/package.yaml" > "$d/package.yaml"
  {
    sed -e "s|ghcr.io/cloudnative-pg/cloudnative-pg:$v|SK8S_REGISTRY/cloudnative-pg/cloudnative-pg:$v|g" \
        -e 's|imagePullPolicy: Always|imagePullPolicy: IfNotPresent|g' "$SRC/cloudnative-pg/releases/cnpg-$v.yaml"
    sed -e "s/@VERSION@/$v/g" -e "s/@PG_TAG@/$pg/g" "$repo/deploy/catalog/cloudnative-pg/extra.yaml"
  } > "$d/cloudnative-pg.v$v.yaml"
  if grep -nE 'image: *"?(ghcr\.io|docker\.io|quay\.io|registry\.k8s\.io)' "$d/cloudnative-pg.v$v.yaml"; then
    die "the CloudNativePG manifests still point at a public registry"
  fi
  echo "  cloudnative-pg $v (PostgreSQL $pg)"
}

# ---- node operating systems ------------------------------------------------
# NODE_OS (versions.env) lists what the bundle carries; the first is the
# default and keeps the bundle's old layout (debs/, os/, lxc/), the others go
# to node-os/<id>/. One place knows where each comes from:
node_os_conf() { # sets os_suite, os_mirror, os_extra (more apt sources), os_mmopts, os_image_url, os_sums_url, os_sums (algorithm)
  os_mmopts=() os_extra=()
  case "$1" in
    debian-12|debian-13)
      [ "$1" = debian-12 ] && os_suite=bookworm || os_suite=trixie
      os_mirror=$DEBIAN_MIRROR
      os_extra=("deb $DEBIAN_SECURITY_MIRROR $os_suite-security main")
      os_image_url="https://cloud.debian.org/images/cloud/$os_suite/latest/debian-${1#debian-}-genericcloud-amd64.qcow2"
      os_sums_url="https://cloud.debian.org/images/cloud/$os_suite/latest/SHA512SUMS"
      os_sums=sha512
      # The default node OS on the builder's own suite keeps the pinned image URL.
      if [ "$os_suite" = "$DEBIAN_SUITE" ]; then os_image_url=$OS_IMAGE_URL os_sums_url=$OS_IMAGE_SUMS_URL; fi
      ;;
    ubuntu-24.04|ubuntu-26.04)
      [ "$1" = ubuntu-24.04 ] && os_suite=noble || os_suite=resolute
      os_mirror=$UBUNTU_MIRROR
      os_extra=("deb $UBUNTU_MIRROR $os_suite-updates main universe" "deb $UBUNTU_MIRROR $os_suite-security main universe")
      [ -f /usr/share/keyrings/ubuntu-archive-keyring.gpg ] || die "$1 needs the ubuntu-keyring package on the builder"
      os_mmopts=("--components=main,universe" --keyring=/usr/share/keyrings/ubuntu-archive-keyring.gpg)
      os_image_url="$UBUNTU_IMAGES/$os_suite/release/ubuntu-${1#ubuntu-}-server-cloudimg-amd64.img"
      os_sums_url="$UBUNTU_IMAGES/$os_suite/release/SHA256SUMS"
      os_sums=sha256
      ;;
    fedora-coreos)
      # Not apt: an immutable image plus layered RPMs (see fcos_* below).
      os_suite=fedora-coreos os_mirror=$FEDORA_MIRROR
      ;;
    *) die "unknown node OS $1 (known: debian-12 debian-13 ubuntu-24.04 ubuntu-26.04 fedora-coreos)" ;;
  esac
}
node_os_dir() { # where OS $1 keeps its files of kind $2 (debs|os|lxc)
  if [ "$1" = "${NODE_OS%% *}" ]; then echo "$OUT/$2"; else echo "$OUT/node-os/$1/$2"; fi
}

# Fedora CoreOS: the stable release the image and the RPM set are pinned to.
fcos_stream() { # prints "<release> <url> <sha256 of the xz> <sha256 of the qcow2>"
  curl -fsSL "https://builds.coreos.fedoraproject.org/streams/${FCOS_STREAM:-stable}.json" | python3 -c '
import json, sys
a = json.load(sys.stdin)["architectures"]["x86_64"]["artifacts"]["proxmoxve"]
d = a["formats"]["qcow2.xz"]["disk"]
print(a["release"], d["location"], d["sha256"], d["uncompressed-sha256"])'
}

step_debs() {
  local id d os_suite os_mirror os_extra os_mmopts os_image_url os_sums_url os_sums rel
  for id in $NODE_OS; do
    node_os_conf "$id"
    if [ "$id" = fedora-coreos ]; then
      d=$(node_os_dir "$id" rpms)
      rel=$(fcos_stream | cut -d' ' -f1)
      log "Node packages for $id (release $rel) from $os_mirror: $NODE_PACKAGES_FCOS"
      rm -rf "${d:?}"; mkdir -p "$d"
      FCOS_RELEASE=$rel FEDORA_MIRROR=$os_mirror "$here/fcos-rpms.sh" "$d" "$NODE_PACKAGES_FCOS"
      continue
    fi
    d=$(node_os_dir "$id" debs)
    log "Node packages for $id from $os_mirror: $NODE_PACKAGES"
    rm -rf "${d:?}"; mkdir -p "$d"
    sudo mmdebstrap --variant=minbase --mode=unshare --skip=cleanup/apt/cache "${os_mmopts[@]}" \
      --customize-hook="chroot \"\$1\" apt-get install -y --download-only $NODE_PACKAGES" \
      --customize-hook="sync-out /var/cache/apt/archives $d" \
      "$os_suite" /dev/null "$os_mirror" "${os_extra[@]}" >/dev/null
    sudo chown -R "$(id -u):$(id -g)" "$d"
    rm -rf "${d:?}/partial"
    rm -f "${d:?}/lock"
    echo "  $(find "$d" -name '*.deb' | wc -l) packages"
  done
}

step_os() {
  local id d f os_suite os_mirror os_extra os_mmopts os_image_url os_sums_url os_sums rel url xsum qsum
  for id in $NODE_OS; do
    node_os_conf "$id"
    d=$(node_os_dir "$id" os)
    log "VM image for $id"
    rm -rf "${d:?}"; mkdir -p "$d"
    if [ "$id" = fedora-coreos ]; then
      read -r rel url xsum qsum < <(fcos_stream)
      f=$(basename "$url")
      curl -fsSL -o "$d/$f" "$url"
      echo "$xsum  $d/$f" | sha256sum -c -
      xz -d "$d/$f"
      echo "$qsum  $d/${f%.xz}" | sha256sum -c -
      continue
    fi
    f=$(basename "$os_image_url")
    curl -fsSL -o "$d/$f" "$os_image_url"
    # The publisher's checksum list names the file with or without a "*".
    curl -fsSL "$os_sums_url" | grep -E " \*?$f\$" | sed -E "s#  ?\*?.*#  $d/$f#" | "${os_sums}sum" -c -
  done
}

step_lxc() {
  "$here/assert-eu-builder.sh"
  mkdir -p "$W/lxc"
  # Clones of the LXC template get fresh SSH host keys on their first boot
  # (the VM image does this with cloud-init).
  cat > "$W/lxc/sk8s-ssh-hostkeys.service" <<'UNIT'
[Unit]
Description=sovereign-k8s: SSH host keys for this clone
Before=ssh.service
ConditionPathExists=!/etc/ssh/ssh_host_ed25519_key

[Service]
Type=oneshot
ExecStart=/usr/bin/ssh-keygen -A

[Install]
WantedBy=multi-user.target
UNIT
  local id d f pkgs os_suite os_mirror os_extra os_mmopts os_image_url os_sums_url os_sums
  for id in $NODE_OS; do
    [ "$id" = fedora-coreos ] && continue  # an immutable VM image: no container nodes
    node_os_conf "$id"
    d=$(node_os_dir "$id" lxc)
    log "LXC image ($id root filesystem for container nodes)"
    rm -rf "${d:?}"; mkdir -p "$d"
    f="$d/${id%%-*}-$os_suite-sk8s-lxc-amd64.tar.zst"
    # Proxmox configures the network (ifupdown2 on Debian, netplan on Ubuntu,
    # which has no ifupdown2 package), hostname, DNS and the root SSH key of
    # the container; Ansible needs python3 and sudo.
    pkgs=$LXC_PACKAGES
    case "$id" in ubuntu-*) pkgs=${pkgs//ifupdown2/netplan.io,systemd-resolved} ;; esac
    sudo mmdebstrap --variant=minbase --mode=unshare --include="$pkgs" "${os_mmopts[@]}" \
      --aptopt='Acquire::Retries "3"' \
      --customize-hook="copy-in $W/lxc/sk8s-ssh-hostkeys.service /etc/systemd/system" \
      --customize-hook='chroot "$1" systemctl enable sk8s-ssh-hostkeys.service' \
      --customize-hook='rm -rf "$1"/var/lib/apt/lists/* "$1"/var/cache/apt/archives/*.deb "$1"/etc/ssh/ssh_host_*' \
      --customize-hook=': > "$1"/etc/machine-id' \
      "$os_suite" "$f" "$os_mirror" "${os_extra[@]}"
    sudo chown "$(id -u):$(id -g)" "$f"
    echo "  $(basename "$f") ($(du -h "$f" | cut -f1))"
  done
}

# The installer itself (playbooks, roles, sk8s.sh) at the bundle's commit, so
# the in-cluster updater runs exactly the code that built this bundle.
step_installer() {
  log "Installer (git archive of $(git -C "$repo" rev-parse --short HEAD))"
  git -C "$repo" archive --format=tar -o "$OUT/installer.tar" HEAD
  echo "  installer.tar ($(du -h "$OUT/installer.tar" | cut -f1))"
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
  NODE_OS="$NODE_OS" python3 "$here/manifest.py" --versions "$VERSIONS_FILE" --images "$W/images.txt" --digests "$W/digests.txt" \
    --sources "$W/sources.txt" --out "$OUT" --bundle-version "$BUNDLE_VERSION" --sk8s-version "$SK8S_VERSION" \
    --source-commit "$(git -C "$repo" rev-parse HEAD 2>/dev/null || echo unknown)"
}

step_sbom() {
  log "SBOM (CycloneDX)"
  rm -rf "${OUT:?}/sbom"
  local default_os
  default_os=$(python3 -c 'import json,sys; m=json.load(open(sys.argv[1])); print(m.get("node_os", {}).get("default", "debian"))' "$OUT/manifest.json")
  python3 "$here/sbom.py" --out "$OUT" --go "$GOROOT_DIR/bin/go" --sources "$W/sources.txt" \
    --version "$BUNDLE_VERSION" --node-os "$default_os"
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
  # Plain files only: bundle-import refuses links of any kind.
  tar -C "$W" --hard-dereference --transform "s#^bundle#$name#" -cf "$W/$name.tar" bundle
  sha256sum "$W/$name.tar" | tee "$W/$name.tar.sha256"
  echo "bundle: $W/$name.tar"
}

mkdir -p "$W"
[ $# -gt 0 ] || set -- all
[ "$*" = all ] && set -- toolchain sources binaries base images catalog debs os lxc installer manifest sbom sign pack
for step in "$@"; do
  case "$step" in
    toolchain|sources|binaries|base|images|catalog|debs|os|lxc|installer|manifest|sbom|sign|pack) "step_$step" ;;
    *) die "unknown step $step" ;;
  esac
done
