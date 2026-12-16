# Replace nodes (new OS version)

Nodes are never upgraded in place. All node software — the operating system,
containerd, kubelet, kubeadm — comes from the golden template, and the
template is made from the bundle. To move the cluster to a newer operating
system you make a new template and then replace the nodes, one at a time:

```bash
./sk8s.sh rebuild-template          # the template from the current bundle
./sk8s.sh replace-nodes all         # workers first, then the control plane
```

!!! warning "Not yet run on a real cluster"
    The decisions (which node, in which order, who joins through whom), the
    etcd steps, the autoscaler's part (against a simulated Proxmox and
    Kubernetes API) and the agent (against a simulated `kubectl` and
    `ansible-playbook`) are covered by tests. The whole flow — drain, destroy,
    create, join — has not been run on a real cluster yet, from the console or
    from the installer host. Try it on a test cluster or on one worker before
    you trust it with more.

## Which operating system

A bundle carries one or more node operating systems; `./sk8s.sh bundle-info`
lists them. The builder decides which, with `NODE_OS` in
`bundle/versions.env` (the first one is the default):

```bash
NODE_OS="ubuntu-26.04 debian-13"     # the default; known: debian-12 debian-13 ubuntu-24.04 ubuntu-26.04 fedora-coreos
```

Each one brings its own node packages, VM image and LXC root filesystem
(about 0.6 GB per extra one). Debian comes from the Debian mirror in
`versions.env`, Ubuntu from `UBUNTU_MIRROR` (an EU mirror) and Canonical's
cloud images; an Ubuntu node OS needs the `ubuntu-keyring` package on the
builder. Kubernetes, containerd and the other node binaries are the same
EU-built ones on every operating system.

!!! info "Ubuntu 26.04 LTS is the default"
    A bundle built with the default `NODE_OS` carries Ubuntu 26.04 LTS (the
    default) and Debian 13. Ubuntu 24.04 nodes have been built and have run
    on a test cluster, including replacing every node. Ubuntu 26.04 and
    Debian 12 use the same build steps but have not run on a real cluster
    yet: try them on a test cluster first.

!!! note "Alpine LXC"
    Renovate follows the Alpine LXC template (`ALPINE_LXC_RELEASE` in
    `bundle/os-templates.env`) so a new Alpine release shows up as a PR, but Alpine is not a
    node OS: `NODE_OS` knows only Debian and Ubuntu. See [Releases and updates](releases.md).

### Fedora CoreOS (experimental)

`fedora-coreos` adds Fedora CoreOS as a node OS, for VM nodes only: it is an
immutable image and cannot run as an LXC container (the installer refuses it
when a node is an LXC container). It is not the default and not in the default
`NODE_OS`; add it to build a bundle with it:

```bash
NODE_OS="ubuntu-26.04 fedora-coreos" bundle/build.sh all
```

- **Image**: the `proxmoxve` image of Fedora's `stable` stream, pinned to the
  release in the stream metadata and verified with both checksums.
- **Packages**: not `apt`. The few packages the nodes need (keepalived,
  conntrack-tools, ipset, python3, python3-bcrypt, python3-libselinux,
  qemu-guest-agent) are resolved and downloaded by `bundle/fcos-rpms.sh` from
  `FEDORA_MIRROR` (an EU mirror) and layered with `rpm-ostree install -C`,
  offline, when the template is built. The image has no python and no
  guest agent; the installer adds them over SSH before anything else.
- **Users**: Proxmox can only give the first user (`core`) its SSH key; the
  template build creates `sk8s` with the installer key, so every node is
  reached like on any other OS.
- **SELinux** is set to permissive on the nodes, automatic updates
  (`zincati`) are off, and time comes from chrony with your `time.ntp_servers`.
- **Clones**: Ignition runs only once, in the template build VM, and cannot
  run again in a clone. A small unit in the template (`sk8s-cloudinit`) reads
  the address, DNS servers and name Proxmox puts on the clone's cloud-init
  drive and applies them before the network starts. This is what the
  autoscaler and node replacement rely on; the autoscaler needs no change.

!!! warning "Experimental"
    Fedora's packages and image are built by Red Hat/Fedora in the United
    States (the Kubernetes binaries and every container image stay the
    EU-built ones). The path has been tried step by step on a test Proxmox
    cluster; a full cluster on Fedora CoreOS and replacing nodes with it have
    not run yet. Try it on a test cluster first.

Which one the nodes get, in this order:

1. a choice made in the console or with `./sk8s.sh node-os ID` (kept in the
   installer state; `./sk8s.sh node-os reset` drops it),
2. `node_os` in `cluster.yml`,
3. the bundle's default.

| From | To | How |
| --- | --- | --- |
| Debian 12 | Debian 13 | a bundle with `debian-13`, new template, replace the nodes |
| Debian | Ubuntu 26.04 / 24.04 | a bundle with that Ubuntu, choose it, new template, replace the nodes |
| any | the same release, newer packages | a newer bundle, new template, replace the nodes |

```bash
./sk8s.sh node-os                   # what the bundle carries, * = chosen
./sk8s.sh node-os ubuntu-26.04      # choose
./sk8s.sh rebuild-template
./sk8s.sh replace-nodes all
```

A cluster may run mixed for as long as the replacement takes; *Compute →
Nodes* shows the operating system per node. Nothing is ever changed in place.

## Two ways

| | Workers | Control plane |
| --- | --- | --- |
| Console: *Compute → Nodes → Replace* | yes — the autoscaler does it | yes — the agent on the installer host does it |
| Installer host: `./sk8s.sh replace-node(s)` | yes | yes |

A control-plane node joins with certificates, the Secret encryption key and
settings that only the installer renders, and the node template is built on
the Proxmox host from the bundle's OS image. The cluster has none of that
(by design it holds no SSH key), so for those two the console writes the
request and an **agent on the installer host** carries it out with the same
commands you would type there. Workers on VMs join with one command, which
the autoscaler already runs for NodePool machines; it replaces them itself.

## The agent on the installer host

Once, on the installer host:

```bash
./sk8s.sh update-agent install      # a systemd service
```

It only acts on two requests: build the node template
(`rebuild-template`) and replace a node that is in `cluster.yml`
(`replace-node NAME`). The console cannot make it run anything else. Before
either it checks that

- the bundle imported on the installer host is the version the cluster runs
  (with updates from the console the cluster can be ahead: import that bundle
  there first, `./sk8s.sh bundle-import`), and
- its installer state is current: it fetches the copy the in-cluster updater
  keeps (`./sk8s.sh state-pull`; PKI and generated secrets, never SSH keys).

Nothing is retried by itself on the installer host. *Cluster Settings* shows
whether the agent reports, which bundle it has and how the last template
build went. Keep the checkout of this repository on the installer host at
the release the bundle was built from.

## A new template from the console

![Build a new node template](../assets/console-node-template.png)

*Cluster Settings → Node template → Build new template*. The agent builds the
template from its bundle (5 to 15 minutes); running nodes are not touched.
When the bundle on the installer host carries more than one operating
system, the dialog lets you choose; the agent refuses one its bundle does not
have. New NodePool machines use the template at once, existing nodes when
they are replaced.

## Replacing nodes from the console

![Replace nodes in the console](../assets/console-node-replace.png)

*Compute → Nodes* shows the operating system of every node. **Replace nodes**
(all of them) or *Replace node* in a node's menu asks for confirmation and
makes one `NodeReplacement` per node: workers first, then the control plane,
its first node last. They are carried out one at a time, whoever does the
work; the next node starts only when the previous one is `Ready` again.

![Node replacements](../assets/console-node-replacements.png)

*Compute → Node replacements* shows where each one is:

| Status | Meaning |
| --- | --- |
| Pending | waiting for its turn, for another worker to be `Ready`, or for the agent on the installer host |
| Draining | pods are moving off the node |
| Creating | the old machine is gone, the template is being cloned |
| Joining | the new machine joins the cluster |
| Done | the node is back, from the current template |
| Failed | a step failed; nothing behind it starts. A worker is tried again every 5 minutes, a control-plane node only after *Retry* in its menu |
| Refused | not possible (not a node of this cluster, the registry machine); nothing was changed |

What happens per kind of node:

- **Fixed worker** (from `cluster.yml`, on a VM): made again with the same
  name, VMID, Proxmox node, address, CPU, memory and disk size. These are read
  from the old VM and saved in the `NodeReplacement` before the VM is
  destroyed, so a failed step or a restart of the autoscaler continues from
  there.
- **NodePool worker**: removed; its NodePool makes a new machine (new name)
  from the current template.
- **Control-plane node, LXC node**: handed to the agent on the installer
  host (column *By* in `kubectl get nodereplacements`), which runs
  `./sk8s.sh replace-node NAME`: the steps under *What happens to one node*
  below. A control plane of fewer than three nodes is left out.

The drain of a worker is strict: if pods cannot be moved (a
PodDisruptionBudget) the node stays cordoned, nothing is destroyed and the
replacement shows `Failed` with the reason. Deleting a `NodeReplacement` that
is `Pending` cancels it; deleting a `Failed` one stops the retries (an attempt
that is running goes on to its end). If you delete one after its machine was
destroyed, the node is gone until `./sk8s.sh deploy` on the installer host
makes it again.

Who may do this: cluster admins. With `kubectl`:

```yaml
apiVersion: sk8s.io/v1alpha1
kind: NodeReplacement
metadata:
  name: lab-worker-2-1
spec:
  nodeName: lab-worker-2
```

## Commands on the installer host

```bash
./sk8s.sh replace-node lab-worker-2        # one node
./sk8s.sh replace-nodes workers            # every worker
./sk8s.sh replace-nodes control-plane      # every control-plane node
./sk8s.sh replace-nodes all                # workers, then the control plane
```

The command prints the order and asks for the cluster name before it starts
(`SK8S_YES=1` skips the question). `./sk8s.sh status` shows the operating
system of every node afterwards (column *OS-IMAGE*).

## What happens to one node

1. **Checks.** The node is a control-plane or worker node from `cluster.yml`.
   For a control-plane node: there are at least three, the others are `Ready`
   and every other etcd member is healthy.
2. **etcd snapshot** (control-plane node), with the same script as the daily
   backup.
3. **Drain.** Pods move to other nodes; PodDisruptionBudgets are respected.
   A node that is already down (`NotReady`) is only cordoned.
4. **Out of the cluster.** `kubeadm reset` on the node, its etcd member is
   removed, the Node object is deleted.
5. **Destroy.** The Proxmox guest is stopped and destroyed — found by VMID
   *and* name, never by number alone.
6. **Create.** A new guest from the current template, with the same name,
   VMID, address and size.
7. **Join.** Through a control-plane node that stays. The node counts as back
   when it is `Ready` and (control plane) etcd has all its members again.

The next node only starts when the previous one is back. If a step fails, fix
the cause and run `./sk8s.sh replace-node NAME` again. It starts over for that
node: steps that are already done are skipped, and a machine that was made but
did not join is destroyed and made once more.

## Order and safety

- Workers go first, in the order of `cluster.yml`. Then the control plane,
  the first control-plane node last.
- The first control-plane node is the one that once ran `kubeadm init`. When it
  is replaced it **joins** the existing cluster through another control-plane
  node. As a second guard `kubeadm init` refuses to run on a node without a
  cluster when the API address already answers.
- With one control-plane node there is nothing to join; replacing it is
  refused. Workers can still be replaced.
- One node is away at a time. Workloads need room on the other nodes, and
  anything with a single replica and local data (`local-path` volumes) loses
  that data with the machine: the disks of the guest are destroyed.
- The registry machine and NodePool workers are not replaced by
  `./sk8s.sh replace-nodes`. NodePool workers are replaced from the console,
  or by scaling: new ones come from the current template.
- The bundle on the installer host has to be the version the cluster runs;
  the replacement stops before it changes anything when it is not.
