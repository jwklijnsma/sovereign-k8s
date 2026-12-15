#!/usr/bin/env bash
# etcd membership for ./sk8s.sh replace-node, run on a control-plane node
# that stays (through its own etcd container, like sk8s-etcd-backup):
#   health-except NAME   every member but NAME answers and is healthy
#   remove NAME          take NAME out of the cluster ("removed" or "absent")
#   started              number of started members
set -euo pipefail
cid=$(crictl ps --name '^etcd$' --state running -q | head -1)
[ -n "$cid" ] || { echo "no running etcd container on this node" >&2; exit 1; }
ctl() {
  crictl exec "$cid" etcdctl --endpoints="${EP:-https://127.0.0.1:2379}" \
    --cacert=/etc/kubernetes/pki/etcd/ca.crt --cert=/etc/kubernetes/pki/etcd/server.crt \
    --key=/etc/kubernetes/pki/etcd/server.key "$@"
}
# member list: ID, status, name, peer URLs, client URLs, is learner
case "${1:-}" in
  health-except)
    members=$(ctl member list)
    while IFS= read -r ep; do
      [ -n "$ep" ] || continue   # a member that was added but never started has no client URL
      EP="$ep" ctl endpoint health >/dev/null || { echo "the etcd member at $ep is not healthy" >&2; exit 1; }
    done < <(awk -F', ' -v skip="${2:?name}" '$3 != skip {print $5}' <<<"$members")
    echo healthy
    ;;
  remove)
    id=$(ctl member list | awk -F', ' -v n="${2:?name}" '$3 == n {print $1}')
    if [ -n "$id" ]; then
      ctl member remove "$id" >/dev/null
      echo removed
    else
      echo absent
    fi
    ;;
  started)
    ctl member list | grep -c ', started, ' || true
    ;;
  *)
    echo "usage: $0 health-except NAME | remove NAME | started" >&2
    exit 2
    ;;
esac
