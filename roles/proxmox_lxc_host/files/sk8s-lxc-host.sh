#!/usr/bin/env bash
# Prepares a Proxmox VE node for sovereign-k8s LXC nodes. Containers share
# this node's kernel, so the kernel modules Kubernetes and the pod network
# use are loaded here, and the global kernel settings kubelet insists on are
# set here once (kubelet refuses to start when it would have to change them
# from inside a container). Safe to run again; undo with:
#   rm /etc/modules-load.d/sk8s-lxc.conf /etc/sysctl.d/90-sk8s-lxc.conf
set -euo pipefail
mods="overlay br_netfilter ip_vs ip_vs_rr ip_vs_wrr ip_vs_sh nf_conntrack ipip vxlan wireguard xt_set"
# shellcheck disable=SC2086  # one module per line
printf '%s\n' "# sovereign-k8s LXC nodes" $mods > /etc/modules-load.d/sk8s-lxc.conf
for m in $mods; do
  modprobe "$m" || echo "warning: kernel module $m is not available on $(hostname -s)" >&2
done
cat > /etc/sysctl.d/90-sk8s-lxc.conf <<'CONF'
# sovereign-k8s LXC nodes (roles/proxmox_lxc_host)
# Global settings kubelet checks at start (same values it sets in a VM).
vm.overcommit_memory = 1
vm.panic_on_oom = 0
kernel.panic = 10
kernel.panic_on_oops = 1
kernel.keys.root_maxkeys = 1000000
kernel.keys.root_maxbytes = 25000000
# Many pods watching files.
fs.inotify.max_user_instances = 8192
fs.inotify.max_user_watches = 524288
# Bridge netfilter is NOT set here: it is per network namespace, and each LXC
# node switches it on for itself (roles/node_base). On the host it would send
# every guest's bridged traffic through the host firewall, which cuts guests
# off where the FORWARD policy is DROP (Docker on the host).
# Connection tracking table: global, kube-proxy can't size it from a container.
net.netfilter.nf_conntrack_max = 1048576
CONF
sysctl -q -p /etc/sysctl.d/90-sk8s-lxc.conf
echo "prepared $(hostname -s) for sovereign-k8s LXC nodes"
