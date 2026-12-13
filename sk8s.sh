#!/usr/bin/env bash
# sk8s.sh - day-to-day commands for sovereign-k8s. Run it on the machine
# that has the bundle and can reach the Proxmox host (often the Proxmox host
# itself). Everything works without internet access.
set -euo pipefail
cd "$(dirname "$0")"

usage() {
  cat <<'EOF'
Usage: ./sk8s.sh <command> [args]

  bundle-import FILE   unpack and verify a bundle (sk8s-bundle-*.tar) into .work/bundle
  bundle-info          show what is in the unpacked bundle
  deploy [STAGE]       install or update the cluster; STAGE = template|vms|registry|kubernetes|addons
  rebuild-template     build the golden template(s) again (after a new bundle)
  status               nodes, node pools and platform pods
  scale POOL N         set the number of machines of a NodePool
  autoscale POOL MIN MAX | off
  password             print the first admin's password
  kubeconfig           print the path of the break-glass admin kubeconfig
  reencrypt-secrets    rewrite every Secret so it is stored with the current encryption key
  cert-expiry          when the services CA and its certificates expire (registry, router)
  destroy              delete every VM/container of the cluster (asks for the cluster name)

Settings: group_vars/all/cluster.yml   Docs: docs/ or https://jwklijnsma.github.io/sovereign-k8s/
EOF
}

cluster() { sed -nE 's/^cluster_name:[[:space:]]*"?([a-z0-9-]+).*/\1/p' group_vars/all/cluster.yml | head -1; }
state() { echo ".work/state/$(cluster)"; }
kc() { kubectl --kubeconfig "$(state)/kubeconfig" "$@"; }
need() { command -v "$1" >/dev/null || { echo "needs $1" >&2; exit 1; }; }

cmd=${1:-help}; shift || true
case "$cmd" in
  bundle-import)
    # Nothing of the archive is trusted or unpacked outside a private staging
    # directory until the signature and every checksum have been verified
    # (bundle/verify-import.py). The previous bundle stays until then.
    f=${1:?bundle file}
    need openssl; need python3
    key="$PWD/keys/sk8s-builder.pub"
    [ -f "$key" ] || { echo "put the EU builder's public key in keys/sk8s-builder.pub first" >&2; exit 1; }
    mkdir -p .work && chmod 0700 .work
    dir=$(python3 bundle/verify-import.py "$f" "$key" .work) || exit 1
    stage=$(dirname "$dir")
    rm -rf .work/bundle.prev
    [ -d .work/bundle ] && mv .work/bundle .work/bundle.prev
    mv "$dir" .work/bundle && rmdir "$stage"
    echo "Bundle verified and unpacked in .work/bundle (the previous one is in .work/bundle.prev)"
    "$0" bundle-info
    ;;
  bundle-info)
    need python3
    python3 - <<'EOF'
import json
m = json.load(open(".work/bundle/manifest.json"))
p = m["provenance"]
print(f"bundle {m['bundle_version']}  built {p['built_at']} in {p['country']} by {p['builder']} (commit {p.get('source_commit','?')[:12]})")
for k, v in sorted(m["versions"].items()):
    print(f"  {k:26} {v}")
print(f"  {len(m['images'])} images, OS image {m['os_image']['file']}" + (f", LXC image {m['lxc_image']['file']}" if "lxc_image" in m else ", no LXC image"))
EOF
    ;;
  deploy)
    need ansible-playbook
    tags=()
    [ -n "${1:-}" ] && tags=(--tags "$1")
    ansible-playbook site.yml "${tags[@]}"
    ;;
  rebuild-template)
    ansible-playbook site.yml --tags template -e sk8s_rebuild_template=true
    ;;
  status)
    kc get nodes -o wide
    echo
    kc get nodepools.sk8s.io -o wide 2>/dev/null || true
    echo
    kc get pods -A -o wide | awk 'NR==1 || $1 ~ /^(kube-system|sk8s-)/'
    ;;
  scale)
    kc scale nodepool.sk8s.io "${1:?pool}" --replicas "${2:?count}"
    ;;
  autoscale)
    pool=${1:?pool}
    if [ "${2:-}" = off ]; then
      kc patch nodepool.sk8s.io "$pool" --type merge -p '{"spec":{"autoscaling":{"enabled":false}}}'
    else
      kc patch nodepool.sk8s.io "$pool" --type merge \
        -p "{\"spec\":{\"autoscaling\":{\"enabled\":true,\"minReplicas\":${2:?min},\"maxReplicas\":${3:?max}}}}"
    fi
    ;;
  password)
    cat "$(state)/secrets/admin-password"; echo
    ;;
  kubeconfig)
    echo "$(state)/kubeconfig"
    ;;
  cert-expiry)
    need openssl
    for c in "$(state)"/pki/*.crt; do
      [ -f "$c" ] || continue
      printf '%-28s %s\n' "$(basename "$c")" "$(openssl x509 -enddate -noout -in "$c" | cut -d= -f2)"
    done
    echo "Kubernetes certificates: ssh to a control-plane node and run 'kubeadm certs check-expiration'"
    ;;
  reencrypt-secrets)
    # After switching encryption on or adding a new key: every Secret is read
    # and written back, so etcd holds it encrypted with the first key.
    need kubectl
    n=0
    while read -r ns name; do
      kc -n "$ns" get secret "$name" -o json | kc replace -f - >/dev/null && n=$((n + 1))
    done < <(kc get secrets -A -o jsonpath='{range .items[*]}{.metadata.namespace}{" "}{.metadata.name}{"\n"}{end}')
    echo "re-encrypted $n secrets"
    ;;
  destroy)
    read -r -p "Type the cluster name ($(cluster)) to delete all its VMs: " c
    ansible-playbook destroy.yml -e "confirm_destroy=$c"
    ;;
  help|-h|--help) usage ;;
  *) usage; exit 2 ;;
esac
