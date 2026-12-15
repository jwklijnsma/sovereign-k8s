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
  replace-node NAME    make one control-plane or worker node again from the current template
  replace-nodes WHAT   the same for workers | control-plane | all, one node at a time
  status               nodes, node pools and platform pods
  scale POOL N         set the number of machines of a NodePool
  autoscale POOL MIN MAX | off
  password             print the first admin's password
  kubeconfig           print the path of the break-glass admin kubeconfig
  reencrypt-secrets    rewrite every Secret so it is stored with the current encryption key
  cert-expiry          when the services CA and its certificates expire (registry, router)
  pusher-token         print the token the EU builder uses to push bundles (bundle/push.sh)
  update-agent [run|once|install|remove]
                       run updates asked for in the console (Cluster Settings > Update);
                       install = as a systemd service on this host
  destroy              delete every VM/container of the cluster (asks for the cluster name)

Settings: group_vars/all/cluster.yml   Docs: docs/ or https://jwklijnsma.github.io/sovereign-k8s/
EOF
}

cluster() { sed -nE 's/^cluster_name:[[:space:]]*"?([a-z0-9-]+).*/\1/p' group_vars/all/cluster.yml | head -1; }
state() { echo ".work/state/$(cluster)"; }
kc() { kubectl --kubeconfig "$(state)/kubeconfig" "$@"; }
need() { command -v "$1" >/dev/null || { echo "needs $1" >&2; exit 1; }; }
# kubectl and friends from the imported bundle
[ -d .work/bundle/bin ] && PATH="$PWD/.work/bundle/bin:$PATH"

# --- update agent -------------------------------------------------------
# The cluster cannot update itself: that needs the Proxmox API, the bundle and
# kubeadm on every node, which only the installer host has. So the console's
# Update button only sets ClusterVersion spec.desiredUpdate, and this agent
# (on the installer host) runs ./sk8s.sh deploy for it. It can only install
# the bundle in .work/bundle, which bundle-import verified (signature and
# checksums); the console cannot point it at anything else.
now() { date -u +%Y-%m-%dT%H:%M:%SZ; }
ua_dir() { echo "$(state)/update-agent"; }
ua_get() { cat "$(ua_dir)/$1" 2>/dev/null || true; }
ua_set() { printf '%s' "$2" > "$(ua_dir)/$1"; }
bundle_meta() { # version, kubernetes, sovereign-k8s, country, built at (tab-separated)
  [ -f .work/bundle/manifest.json ] || { printf '\t\t\t\t\n'; return; }
  python3 -c 'import json
m = json.load(open(".work/bundle/manifest.json"))
v, p = m["versions"], m["provenance"]
print("\t".join(str(x) for x in (m["bundle_version"], v.get("kubernetes", ""), v.get("sovereign-k8s", ""), p.get("country", ""), p.get("built_at", ""))))'
}
ua_publish() {
  local bv bk bs bi ba
  IFS=$'\t' read -r bv bk bs bi ba < <(bundle_meta) || true
  kc -n sk8s-system create configmap sk8s-update --dry-run=client -o yaml \
    --from-literal=available="$bv" --from-literal=availableKubernetes="$bk" --from-literal=availableSovereign="$bs" \
    --from-literal=availableBuiltIn="$bi" --from-literal=availableBuiltAt="$ba" \
    --from-literal=state="$(ua_get state)" --from-literal=target="$(ua_get target)" --from-literal=message="$(ua_get message)" \
    --from-literal=startedTime="$(ua_get started)" --from-literal=completionTime="$(ua_get completed)" \
    --from-literal=heartbeat="$(now)" |
    kc apply --server-side --force-conflicts --field-manager=sk8s-update-agent -f - >/dev/null
}
ua_update() { # $1 version, $2 request key
  local log pid
  log="$(ua_dir)/update-$1.log"
  ua_set state Running; ua_set target "$1"; ua_set started "$(now)"; ua_set completed ""; ua_set request "$2"
  ua_set message "Starting ./sk8s.sh deploy"; ua_publish
  echo "updating to $1 (log: $log)"
  "$0" deploy > "$log" 2>&1 &
  pid=$!
  while kill -0 "$pid" 2>/dev/null; do
    sleep "${SK8S_UA_POLL:-15}"
    ua_set message "$(grep -E '^(PLAY|TASK) \[' "$log" | tail -1 | sed -E 's/ \*+$//' | cut -c1-200)"
    ua_publish || true
  done
  if wait "$pid" && "$0" reencrypt-secrets >> "$log" 2>&1; then
    ua_set state Completed; ua_set message "Updated to $1"
  else
    ua_set state Failed
    ua_set message "$(grep -E 'fatal:|FAILED!|ERROR' "$log" | tail -1 | cut -c1-240) - full log on the installer host: $log"
  fi
  ua_set completed "$(now)"; ua_publish
}
ua_step() {
  local cur want req bv key
  cur=$(kc -n sk8s-system get configmap sk8s-release -o jsonpath='{.data.version}')
  want=$(kc get clusterversions.config.sk8s.io version -o jsonpath='{.spec.desiredUpdate.version}')
  req=$(kc get clusterversions.config.sk8s.io version -o jsonpath='{.spec.desiredUpdate.requestedTime}')
  bv=$(bundle_meta | cut -f1)
  key="$want@$req"
  if [ -n "$want" ] && [ "$want" != "$cur" ] && [ "$(ua_get request)" != "$key" ]; then
    if [ "$want" != "$bv" ]; then
      ua_set state Failed; ua_set target "$want"; ua_set request "$key"; ua_set completed "$(now)"
      ua_set message "The installer host has bundle ${bv:-none} imported, not $want. Import that bundle there first (./sk8s.sh bundle-import)."
    else
      ua_update "$want" "$key"
      return
    fi
  fi
  [ -n "$(ua_get state)" ] || ua_set state Idle
  ua_publish
}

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
    # One deploy at a time (also against the update agent).
    mkdir -p .work && exec 9> .work/deploy.lock
    flock -n 9 || { echo "another deploy is running (.work/deploy.lock)" >&2; exit 1; }
    tags=()
    [ -n "${1:-}" ] && tags=(--tags "$1")
    ansible-playbook site.yml "${tags[@]}"
    ;;
  rebuild-template)
    ansible-playbook site.yml --tags template -e sk8s_rebuild_template=true
    ;;
  replace-node|replace-nodes)
    # One node at a time: drain, out of the cluster (and etcd), destroy the
    # machine, make it again from the current template, join, wait until
    # Ready. The next node only starts when this one is back.
    need ansible-playbook
    what="${1:-}"
    [ -n "$what" ] || { echo "usage: ./sk8s.sh replace-node NAME | replace-nodes workers|control-plane|all" >&2; exit 2; }
    mkdir -p .work && exec 9> .work/deploy.lock
    flock -n 9 || { echo "another deploy is running (.work/deploy.lock)" >&2; exit 1; }
    ansible-playbook site.yml --tags replace-plan -e "sk8s_replace=$what" >/dev/null \
      || { ansible-playbook site.yml --tags replace-plan -e "sk8s_replace=$what" 2>&1 | grep -E 'msg|fatal' >&2; exit 1; }
    mapfile -t plan < .work/replace-plan
    echo "Replacing, one at a time: ${plan[*]}"
    echo "Each node is drained, its machine is destroyed and made again from the current template."
    if [ "${SK8S_YES:-}" != 1 ]; then
      read -r -p "Type the cluster name ($(cluster)) to go ahead: " c
      [ "$c" = "$(cluster)" ] || { echo "not confirmed" >&2; exit 1; }
    fi
    for n in "${plan[@]}"; do
      echo "=== $(now) replacing $n"
      ansible-playbook site.yml --tags replace,keepalived,kubernetes -e "sk8s_replace_node=$n" \
        || { echo "replacing $n failed; fix the cause and run: ./sk8s.sh replace-node $n (it starts over for this node)" >&2; exit 1; }
      echo "=== $(now) $n is back and Ready"
    done
    kc get nodes -o wide
    ;;
  status)
    kc get nodes -o wide
    echo
    kc get nodepools.sk8s.io -o wide 2>/dev/null || true
    kc get nodereplacements.sk8s.io 2>/dev/null || true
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
  pusher-token)
    need kubectl
    kc -n sk8s-system get secret sk8s-bundle-pusher-token -o jsonpath='{.data.token}' | base64 -d; echo
    ;;
  update-agent)
    need kubectl; need python3
    [ -f "$(state)/kubeconfig" ] || { echo "no cluster yet: run ./sk8s.sh deploy first" >&2; exit 1; }
    mkdir -p "$(ua_dir)" && chmod 0700 "$(ua_dir)"
    unit=/etc/systemd/system/sk8s-update-agent.service
    case "${1:-run}" in
      once) ua_step ;;
      run)
        # The in-cluster updater (sk8s-updater) replaces this agent.
        if kc -n sk8s-system get deployment sk8s-updater >/dev/null 2>&1; then
          echo "sk8s-updater runs in the cluster; this agent is not needed (./sk8s.sh update-agent remove)"
          exit 0
        fi
        # An update that was running when the agent stopped did not finish.
        if [ "$(ua_get state)" = Running ]; then
          ua_set state Failed; ua_set completed "$(now)"
          ua_set message "The update agent stopped during the update. Click Update again to retry."
        fi
        while true; do ua_step || echo "update agent: step failed, retrying" >&2; sleep 20; done
        ;;
      install)
        printf '%s\n' \
          "[Unit]" \
          "Description=sovereign-k8s update agent ($(cluster)): runs updates asked for in the console" \
          "After=network-online.target" \
          "Wants=network-online.target" \
          "" \
          "[Service]" \
          "WorkingDirectory=$PWD" \
          "Environment=PATH=$PATH" \
          "ExecStart=$PWD/sk8s.sh update-agent run" \
          "Restart=on-failure" \
          "RestartSec=30" \
          "" \
          "[Install]" \
          "WantedBy=multi-user.target" > "$unit"
        systemctl daemon-reload && systemctl enable --now sk8s-update-agent.service
        echo "update agent installed: systemctl status sk8s-update-agent"
        ;;
      remove)
        systemctl disable --now sk8s-update-agent.service 2>/dev/null || true
        rm -f "$unit"; systemctl daemon-reload
        ;;
      *) usage; exit 2 ;;
    esac
    ;;
  destroy)
    read -r -p "Type the cluster name ($(cluster)) to delete all its VMs: " c
    ansible-playbook destroy.yml -e "confirm_destroy=$c"
    ;;
  help|-h|--help) usage ;;
  *) usage; exit 2 ;;
esac
