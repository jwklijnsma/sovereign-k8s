# VMs or LXC containers (safe or light)

Every machine of the cluster — the registry, the control plane and the fixed workers — is either a
**QEMU/KVM virtual machine** or a **privileged LXC container** on Proxmox VE. You choose per
cluster, and per role if you like, with `guest` in `group_vars/all/cluster.yml`:

```yaml
guest:
  type: vm          # vm (safe, the default) or lxc (light)
  roles: {}         # per role: registry, control_plane, workers
  accept_shared_kernel: false   # must be true before any lxc node is allowed
```

!!! danger "LXC is a shared-kernel trust domain"
    With LXC nodes, every pod shares the kernel of the Proxmox host. That is not a security boundary
    between workloads you don't trust, or between them and the host. Preflight refuses LXC nodes until
    you set `guest.accept_shared_kernel: true`, and then prints a warning on every deploy. Use VMs for
    production (ISO 27001 A.8.27, see [Security](../security/compliance.md)).

## Which one?

| | `vm` — safe | `lxc` — light |
|---|---|---|
| Isolation | Own kernel per node. A pod that escapes its container is still inside the VM. | Shares the Proxmox host's kernel, runs **without AppArmor and with every capability**. A pod that escapes its container is root on the Proxmox host. |
| Proxmox host | Not touched. | Kernel modules loaded and a few global kernel settings changed (see below). |
| Overhead | A kernel, firmware and page cache per node: plan ≈ 1 GiB RAM and some CPU per node on top of the workloads. | Close to nothing: memory and CPU go to the pods. A 3 + 2 cluster fits in a fraction of the RAM. |
| Start time | Tens of seconds per node. | A few seconds per node. |
| Disk | Debian cloud image per node. | Minimal Debian root filesystem per node (a few hundred MB). |
| Pod network | kube-router, Calico with every dataplane, Cilium. | kube-router, Calico with `iptables` or `nftables`. **Not Calico eBPF and not Cilium** (their programs go into the shared kernel). |
| Live migration | Yes (shared storage). | No: containers move with a restart. |
| Autoscaled workers | VMs. | VMs too — see below. |
| Good for | Production, anything shared, anything that runs code you don't fully trust. | Labs, CI, a homelab, small hosts; clusters where everyone with access to the pods is also trusted with the Proxmox host. |

If you're unsure, keep `vm`. `lxc` is a deliberate trade: less isolation for much less overhead.

## Mixing

`guest.roles` overrides `guest.type` for one role. Some useful combinations:

```yaml
# VM nodes, light registry: the registry is a plain service, it doesn't need a kernel of its own.
guest:
  type: vm
  roles: {registry: lxc}

# Light everything, except the control plane (etcd and the API server keep their own kernel).
guest:
  type: lxc
  roles: {control_plane: vm}
```

The registry container is a plain privileged container. Only Kubernetes nodes (control plane and
workers) get the extra rights listed below.

## Autoscaled workers are VMs

NodePool workers are cloned by the in-cluster autoscaler through the Proxmox API and joined through
the QEMU guest agent. Proxmox has no API to run a command inside a container, so autoscaled workers
are always VMs, whatever `guest.type` says. With `autoscale.enabled: true` the VM template is built
as well; with only LXC machines and `autoscale.enabled: false` only the LXC template is built.

## What `lxc` does

**On the EU builder.** `bundle/build.sh lxc` (part of `all`) makes a minimal Debian root filesystem
from the same EU mirror as everything else (`LXC_PACKAGES` in `bundle/versions.env`), with a
first-boot unit that gives every clone its own SSH host keys. It goes into the bundle as
`lxc/debian-<suite>-sk8s-lxc-amd64.tar.zst` and into `manifest.json` as `lxc_image`, signed and
checksummed like the rest. Bundles made before this option have no LXC image; deploy refuses
`lxc` with them and tells you so.

**On the Proxmox nodes that run LXC nodes** (role `proxmox_lxc_host`, reached from the first
Proxmox host over the cluster's root SSH trust):

- `/etc/modules-load.d/sk8s-lxc.conf` — `overlay br_netfilter ip_vs ip_vs_rr ip_vs_wrr ip_vs_sh nf_conntrack ipip vxlan wireguard xt_set`, loaded now and at boot.
- `/etc/sysctl.d/90-sk8s-lxc.conf` — the global settings kubelet checks at start
  (`vm.overcommit_memory = 1`, `vm.panic_on_oom = 0`, `kernel.panic = 10`, `kernel.panic_on_oops = 1`,
  `kernel.keys.root_maxkeys`, `kernel.keys.root_maxbytes`), `fs.inotify` limits and
  `net.netfilter.nf_conntrack_max`.

These apply to the whole Proxmox node, also to its other VMs and containers. The one to be aware
of: `kernel.panic = 10` reboots the host 10 seconds after a kernel panic.

Bridge netfilter (`net.bridge.bridge-nf-call-ip(6)tables`) is **not** switched on for the host: it
is a per-network-namespace setting, so each LXC node switches it on for itself. The host's bridges
and its other guests keep their traffic out of the host firewall, also where the host's `FORWARD`
policy is `DROP` (for example because Docker runs on it).
To undo after destroying the cluster:

```bash
rm /etc/modules-load.d/sk8s-lxc.conf /etc/sysctl.d/90-sk8s-lxc.conf   # then reboot
```

**The LXC template** (VMID `proxmox.vmid_base + 2`): a privileged container with `nesting=1` built
from the bundle's root filesystem at `template_build_ip`, the same node software as the VM template
(`roles/node_base`, minus cloud-init and the guest agent; containerd with `disable_apparmor`), then
turned into a template.

**Kubernetes nodes in containers** get these raw LXC keys in `/etc/pve/nodes/<node>/lxc/<vmid>.conf`:

```text
lxc.apparmor.profile: unconfined
lxc.cap.drop:
lxc.cgroup2.devices.allow: a
lxc.mount.auto: proc:rw sys:rw
lxc.mount.entry: /dev/kmsg dev/kmsg none defaults,bind,create=file
lxc.mount.entry: /lib/modules usr/lib/modules none bind,ro,create=dir
lxc.mount.entry: /boot boot none bind,ro,create=dir
```

Swap is off (`--swap 0`), and kube-proxy (Calico `iptables`/`nftables`) leaves the conntrack table
size to the host.

## Storage

Containerd uses the `overlayfs` snapshotter inside the container. That works on LVM-thin, directory
and Ceph RBD storage, and on ZFS from OpenZFS 2.2 (Proxmox VE 8.1 and newer). The root filesystem is Debian 13: use
Proxmox VE 9, or a Proxmox VE 8 that is new enough to set up Debian 13 containers.

## Changing your mind

`guest.type` is chosen at install time. Deploy refuses to turn an existing VM into a container or the
other way round; destroy the cluster (`./sk8s.sh destroy`) and deploy again. Adding a role override
for machines that don't exist yet (for example more workers) is fine.
