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
    The decisions (which node, in which order, who joins through whom) and the
    etcd steps are covered by tests. The whole flow — drain, destroy, create,
    join — has not been run on a real cluster yet. Try it on a test cluster or
    on one worker (`./sk8s.sh replace-node NAME`) before you trust it with a
    control plane.

## Which operating system

The bundle decides. `bundle/versions.env` on the builder holds the Debian
release (`DEBIAN_SUITE`, `DEBIAN_VERSION`, `OS_IMAGE_URL`): node packages, the
cloud image and the LXC root filesystem are all of that release.

| From | To | How |
| --- | --- | --- |
| Debian 12 | Debian 13 | bundle built with `DEBIAN_SUITE=trixie` (the default), then the two commands above |
| any | the same release, newer packages | a newer bundle, then the two commands above |
| Debian | Ubuntu 24.04 / 26.04 | not possible yet: the bundle only builds Debian nodes |

Replacing the nodes is the part that Ubuntu needs as well; the Ubuntu node
build in the bundle is a separate change.

## Commands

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
- The registry machine and nodes made by the autoscaler are not replaced by
  this command. Autoscaler nodes are replaced by scaling: new ones come from
  the current template.
