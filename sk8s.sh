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
  node-os [ID|reset]   show or choose the operating system of the nodes (one the bundle carries);
                       then: rebuild-template and replace-nodes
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
                       carry out what the console asks of this host: updates (without the
                       in-cluster updater), a new node template, replacing control-plane nodes;
                       install = as a systemd service on this host
  state-pull           fetch the installer state the in-cluster updater keeps (before machine work here)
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

# --- node operating system -----------------------------------------------
# The bundle carries one or more (manifest node_os). The choice is, in this
# order: the installer state (./sk8s.sh node-os, the console), node_os in
# cluster.yml, the bundle's default - the same order group_vars/all/derived.yml uses.
node_os_list() { # id<TAB>name per line, the default first; a bundle from before node_os has one, "default"
  [ -f .work/bundle/manifest.json ] || return 0
  python3 -c 'import json
m = json.load(open(".work/bundle/manifest.json"))
n = m.get("node_os") or {"default": "default", "available": {"default": {"name": "the node OS of this bundle"}}}
for k in sorted(n["available"], key=lambda k: (k != n["default"], k)):
    print(k + "\t" + str(n["available"][k].get("name", k)))'
}
node_os_choice() {
  local c=""
  [ -f "$(state)/node-os" ] && c=$(tr -d '[:space:]' < "$(state)/node-os")
  [ -n "$c" ] || c=$(sed -nE 's/^node_os:[[:space:]]*"?([a-z0-9.-]*)"?.*/\1/p' group_vars/all/cluster.yml | head -1)
  [ -n "$c" ] || c=$(node_os_list | head -1 | cut -f1)
  echo "$c"
}
node_os_set() { # only one the imported bundle carries; prints why not
  local id=$1
  if ! grep -qxF -- "$id" < <(node_os_list | cut -f1); then
    echo "The bundle on the installer host does not carry node OS $id (it has: $(node_os_list | cut -f1 | paste -sd' ' -))."
    return 1
  fi
  mkdir -p "$(state)" && (umask 077 && printf '%s\n' "$id" > "$(state)/node-os")
}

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

# --- machine operations asked for in the console -------------------------
# Building the node template and replacing a control-plane node need the
# Proxmox host, the bundle and what a control-plane join is made of. Only the
# installer host has those, also when sk8s-updater does the updates. The
# console only writes the request (ClusterVersion spec.desiredTemplate, a
# NodeReplacement); this agent carries it out with the same commands you
# would type here, and nothing else: the console cannot make it run anything
# but rebuild-template and replace-node for a node of cluster.yml.

# Brings the state directory up to date with the cluster's copy. With the
# in-cluster updater the cluster is where the state is kept current (Secret
# sk8s-installer-state: PKI, generated secrets, never SSH keys). Only plain
# files and directories inside the state directory are written.
state_pull() {
  local data
  data=$(kc -n sk8s-system get secret sk8s-installer-state -o 'jsonpath={.data.state\.tar\.gz}' 2>/dev/null) || return 0
  [ -n "$data" ] || return 0
  printf '%s' "$data" | python3 -c '
import base64, io, os, sys, tarfile
dst = os.path.realpath(sys.argv[1])
raw = base64.b64decode(sys.stdin.read())
n = 0
with tarfile.open(fileobj=io.BytesIO(raw), mode="r:gz") as tf:
    for m in tf:
        name = os.path.normpath(m.name)
        if name in (".", ""):
            continue
        top = name.split(os.sep)[0]
        if os.path.isabs(name) or top == ".." or top in ("ssh", "update-agent", "kubeconfig"):
            sys.exit(f"refusing {m.name!r} from the installer state in the cluster")
        path = os.path.join(dst, name)
        if m.isdir():
            os.makedirs(path, mode=0o700, exist_ok=True)
        elif m.isreg():
            os.makedirs(os.path.dirname(path), mode=0o700, exist_ok=True)
            if os.path.islink(path):
                os.unlink(path)
            tmp = path + ".sk8s-new"
            with open(os.open(tmp, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600), "wb") as f:
                f.write(tf.extractfile(m).read())
            os.replace(tmp, path)
            n += 1
        else:
            sys.exit(f"refusing {m.name!r}: not a plain file or directory")
print(f"installer state: {n} files from the cluster")
' "$(state)"
}

# The installer host has to hold what the cluster runs: a template or a
# control-plane node made from another bundle would not match the cluster.
# Prints why not.
ma_ready() {
  local cur bv
  cur=$(kc -n sk8s-system get configmap sk8s-release -o jsonpath='{.data.version}') || { echo "Could not read the cluster's version."; return 1; }
  bv=$(bundle_meta | cut -f1)
  if [ "$bv" != "$cur" ]; then
    echo "The installer host has bundle ${bv:-none} imported, the cluster runs ${cur:-?}. Import that bundle there first (./sk8s.sh bundle-import)."
    return 1
  fi
  state_pull >/dev/null 2>"$(ua_dir)/state-pull.err" || { echo "Could not fetch the installer state from the cluster: $(tail -1 "$(ua_dir)/state-pull.err" | cut -c1-160)"; return 1; }
}
ma_publish() {
  kc -n sk8s-system create configmap sk8s-installer-agent --dry-run=client -o yaml \
    --from-literal=heartbeat="$(now)" --from-literal=bundle="$(bundle_meta | cut -f1)" \
    --from-literal=templateState="$(ua_get tpl-state)" --from-literal=templateMessage="$(ua_get tpl-message)" \
    --from-literal=templateRequest="$(ua_get tpl-request)" --from-literal=templateBundle="$(ua_get tpl-bundle)" \
    --from-literal=templateStartedTime="$(ua_get tpl-started)" --from-literal=templateCompletionTime="$(ua_get tpl-completed)" \
    --from-literal=templateNodeOS="$(ua_get tpl-os)" --from-literal=nodeOS="$(node_os_choice)" \
    --from-literal=nodeOSAvailable="$(node_os_list | sed 's/\t/=/' | paste -sd';' -)" |
    kc apply --server-side --force-conflicts --field-manager=sk8s-update-agent -f - >/dev/null
}
ma_progress() { grep -E '^(PLAY|TASK) \[' "$1" | tail -1 | sed -E 's/ \*+$//' | cut -c1-200; }
ma_error() {
  local e
  e=$(grep -E 'fatal:|FAILED!|ERROR' "$1" | tail -1 | cut -c1-240)
  [ -n "$e" ] || e=$(tail -1 "$1" | cut -c1-240)
  echo "$e - full log on the installer host: $1"
}

# A new node template from the imported bundle.
ma_template() {
  local req log pid why os
  req=$(kc get clusterversions.config.sk8s.io version -o jsonpath='{.spec.desiredTemplate.requestedTime}')
  [ -n "$req" ] && [ "$req" != "$(ua_get tpl-request)" ] || return 0
  os=$(kc get clusterversions.config.sk8s.io version -o jsonpath='{.spec.desiredTemplate.nodeOS}')
  ua_set tpl-request "$req"; ua_set tpl-started "$(now)"; ua_set tpl-completed ""
  # Another operating system for the nodes: only one this host's bundle carries.
  if ! why=$(ma_ready) || { [ -n "$os" ] && ! why=$(node_os_set "$os"); }; then
    ua_set tpl-state Failed; ua_set tpl-message "$why"; ua_set tpl-completed "$(now)"; ma_publish; return 0
  fi
  log="$(ua_dir)/template-$(date -u +%Y%m%d-%H%M%S).log"
  ua_set tpl-state Running; ua_set tpl-message "Starting ./sk8s.sh rebuild-template"; ma_publish
  echo "building the node template (log: $log)"
  "$0" rebuild-template > "$log" 2>&1 &
  pid=$!
  while kill -0 "$pid" 2>/dev/null; do
    sleep "${SK8S_UA_POLL:-15}"
    ua_set tpl-message "$(ma_progress "$log")"; ma_publish || true
  done
  if wait "$pid"; then
    ua_set tpl-state Completed; ua_set tpl-bundle "$(bundle_meta | cut -f1)"; ua_set tpl-os "$(node_os_choice)"
    ua_set tpl-message "Template built from bundle $(bundle_meta | cut -f1) with $(node_os_choice). Replace the nodes to move them to it."
  else
    ua_set tpl-state Failed; ua_set tpl-message "$(ma_error "$log")"
  fi
  ua_set tpl-completed "$(now)"; ma_publish
}

# NodeReplacements: one queue for the whole cluster, oldest first (creation
# time, then name - the same order sk8s-autoscaler uses). "next" prints
# name<TAB>node when the first unfinished one is this host's to do
# (status.executor installer, set by the autoscaler) and is waiting;
# "interrupted" prints the ones this host was busy with.
ma_pick() {
  kc get nodereplacements.sk8s.io -o json 2>/dev/null | python3 -c '
import json, re, sys
mode = sys.argv[1]
try:
    items = json.load(sys.stdin).get("items", [])
except ValueError:
    items = []
items.sort(key=lambda r: (r["metadata"].get("creationTimestamp", ""), r["metadata"]["name"]))
ok = re.compile(r"^[a-z0-9]([-a-z0-9]*[a-z0-9])?$")
for r in items:
    st = r.get("status") or {}
    phase, mine = st.get("phase", ""), st.get("executor") == "installer"
    name, node = r["metadata"]["name"], (r.get("spec") or {}).get("nodeName", "")
    if mode == "interrupted":
        if mine and phase in ("Draining", "Creating", "Joining"):
            print(name)
        continue
    if phase in ("Done", "Refused"):
        continue
    if mine and phase == "Pending" and ok.match(node) and re.match(r"^[a-z0-9.-]+$", name):
        print(name + "\t" + node)
    break
' "$1"
}
ma_rep_status() { # name, phase, message
  local patch
  patch=$(python3 -c '
import json, sys
phase, msg, now = sys.argv[1:4]
st = {"phase": phase, "message": msg, "executor": "installer"}
if phase == "Draining": st["startedAt"] = now
if phase == "Failed": st["lastAttempt"] = now
if phase in ("Done", "Refused"): st["finishedAt"] = now
print(json.dumps({"status": st}))' "$2" "$3" "$(now)")
  kc patch nodereplacements.sk8s.io "$1" --subresource=status --type=merge -p "$patch" >/dev/null
}
ma_replace() {
  local pick name node log pid why phase
  pick=$(ma_pick next) || return 0
  [ -n "$pick" ] || return 0
  IFS=$'\t' read -r name node <<< "$pick"
  if ! why=$(ma_ready); then
    ma_rep_status "$name" Failed "$why"; return 0
  fi
  log="$(ua_dir)/replace-$node-$(date -u +%Y%m%d-%H%M%S).log"
  ma_rep_status "$name" Draining "Starting ./sk8s.sh replace-node $node"
  echo "replacing $node (log: $log)"
  SK8S_YES=1 "$0" replace-node "$node" > "$log" 2>&1 &
  pid=$!
  while kill -0 "$pid" 2>/dev/null; do
    sleep "${SK8S_UA_POLL:-15}"
    # The plays of the replacement, in order: take out, new machine, join.
    phase=Draining
    grep -q '^PLAY \[Replace a node - destroy' "$log" && phase=Creating
    grep -q '^PLAY \[HA addresses' "$log" && phase=Joining
    ma_rep_status "$name" "$phase" "$(ma_progress "$log")" || true
    ma_publish || true
  done
  if wait "$pid"; then
    ma_rep_status "$name" Done "made again from the current template"
  else
    ma_rep_status "$name" Failed "$(ma_error "$log")"
  fi
}
ma_step() { ma_template; ma_replace; ma_publish; }
# What was running when the agent stopped did not finish: say so, so that it
# can be asked for again (nothing is retried by itself).
ua_recover() {
  local stale
  if [ "$(ua_get state)" = Running ]; then
    ua_set state Failed; ua_set completed "$(now)"
    ua_set message "The update agent stopped during the update. Click Update again to retry."
  fi
  if [ "$(ua_get tpl-state)" = Running ]; then
    ua_set tpl-state Failed; ua_set tpl-completed "$(now)"
    ua_set tpl-message "The agent stopped while the template was being built. Ask for it again."
  fi
  while IFS= read -r stale; do
    [ -z "$stale" ] || ma_rep_status "$stale" Failed "The agent on the installer host stopped during the replacement. Retry it from the console."
  done < <(ma_pick interrupted)
}
# With sk8s-updater in the cluster the updates are its work, not this agent's.
ua_in_cluster() { kc -n sk8s-system get deployment sk8s-updater >/dev/null 2>&1; }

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
n = m.get("node_os")
if n:
    print("  node OS: " + ", ".join(k + (" (default)" if k == n["default"] else "") for k in n["available"]))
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
    need ansible-playbook
    mkdir -p .work && exec 9> .work/deploy.lock
    flock -n 9 || { echo "another deploy is running (.work/deploy.lock)" >&2; exit 1; }
    ansible-playbook site.yml --tags template -e sk8s_rebuild_template=true
    ;;
  node-os)
    need python3
    [ -f .work/bundle/manifest.json ] || { echo "no bundle yet: ./sk8s.sh bundle-import FILE" >&2; exit 1; }
    case "${1:-}" in
      "") ;;
      reset) rm -f "$(state)/node-os" ;;
      *) node_os_set "$1" >&2 || exit 1 ;;
    esac
    cur=$(node_os_choice)
    while IFS=$'\t' read -r id name; do
      [ "$id" = "$cur" ] && mark="*" || mark=" "
      printf '%s %-14s %s\n' "$mark" "$id" "$name"
    done < <(node_os_list)
    grep -qxF -- "$cur" < <(node_os_list | cut -f1) || echo "! the nodes are set to $cur, which this bundle does not carry" >&2
    [ -z "${1:-}" ] || echo "Now: ./sk8s.sh rebuild-template, then ./sk8s.sh replace-nodes all (or Replace nodes in the console)"
    ;;
  state-pull)
    need kubectl; need python3
    [ -f "$(state)/kubeconfig" ] || { echo "no cluster yet: run ./sk8s.sh deploy first" >&2; exit 1; }
    state_pull
    ;;
  replace-node|replace-nodes)
    # One node at a time: drain, out of the cluster (and etcd), destroy the
    # machine, make it again from the current template, join, wait until
    # Ready. The next node only starts when this one is back.
    need ansible-playbook; need python3
    what="${1:-}"
    [ -n "$what" ] || { echo "usage: ./sk8s.sh replace-node NAME | replace-nodes workers|control-plane|all" >&2; exit 2; }
    # With updates from the console the cluster keeps the installer state current.
    if [ -f "$(state)/kubeconfig" ]; then state_pull; fi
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
      once) ua_in_cluster || ua_step; ma_step ;;
      recover) ua_recover ;;
      run)
        ua_in_cluster && echo "sk8s-updater does the updates in the cluster; this agent builds the node template and replaces control-plane nodes when the console asks"
        ua_recover
        while true; do
          ua_in_cluster || ua_step || echo "update agent: step failed, retrying" >&2
          ma_step || echo "update agent: machine step failed, retrying" >&2
          sleep 20
        done
        ;;
      install)
        printf '%s\n' \
          "[Unit]" \
          "Description=sovereign-k8s agent ($(cluster)): updates, node template and control-plane nodes asked for in the console" \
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
