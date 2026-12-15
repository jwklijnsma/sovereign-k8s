# Autoscaling: how it works

A **NodePool** (`nodepools.sk8s.io`) is a group of worker VMs cloned from the golden template.
It works like an OpenShift **MachineSet** with the **ClusterAutoscaler's** min/max built in:

```yaml
apiVersion: sk8s.io/v1alpha1
kind: NodePool
metadata:
  name: workers
spec:
  replicas: 2                 # machines you want now (console − / +, kubectl scale)
  autoscaling:                # optional: let the controller change replicas
    enabled: true
    minReplicas: 0
    maxReplicas: 5
    scaleDownUnneededMinutes: 10
    scaleDownUtilizationPercent: 50
  template:
    templateVMID: 4100
    templateNode: pve1
    placement: [pve1, pve2, pve3]   # round-robin; needs shared storage
    vmidRange: {first: 4150, last: 4199}  # empty = Proxmox's next free VMID
    cores: 4
    memoryMiB: 8192
    diskSize: 60G
    network: {cidr: 192.168.1.0/24, gateway: 192.168.1.1, rangeStart: 192.168.1.100, rangeEnd: 192.168.1.119}
```

The console lists the pools under **Compute → NodePools**:

![NodePools in the console](../assets/console-nodepool.png)

```mermaid
sequenceDiagram
  participant S as Scheduler
  participant A as sk8s-autoscaler
  participant P as Proxmox API
  participant V as new VM
  S->>S: pod Unschedulable
  A->>A: bin-pack pending pods onto the pool's VM size
  A->>A: spec.replicas = current + needed (≤ max)
  A->>P: clone template, set CPU/RAM/IP (cloud-init), tags, start
  A->>P: guest agent ping until it answers
  A->>A: bootstrap token (30 min) + CA hash
  A->>P: guest agent exec: sk8s-node-join --endpoint --token --ca-hash
  V->>S: node Ready
  A->>A: label node-role worker, delete token
```

**No SSH and no network path** from the controller to the VMs: the join command runs through
the QEMU guest agent, over the Proxmox API. **No state file**: Proxmox is the source of truth;
every pool VM carries the tags `sk8s;sk8s-pool-<pool>` and its creation time in the description.

## Scale up

Every 20 seconds the controller lists pods that the scheduler marked **Unschedulable**. A pod
counts for a pool when it would fit an empty worker of that pool: CPU and memory requests,
`nodeSelector` against the pool's labels, tolerations against the pool's taints. Those pods are
bin-packed onto the pool's VM size, machines still provisioning are subtracted, and
`spec.replicas` goes up (never above `maxReplicas`, at most once per cooldown). With several
pools, the one with the highest `spec.priority` gets the pods first.

## Scale down

A worker of the pool is **unneeded** when the requests of its pods (DaemonSets and mirror pods
not counted) are below `scaleDownUtilizationPercent` of its allocatable CPU and memory, and all
its pods could move: they belong to a controller, use no `emptyDir`/`hostPath` (unless annotated
`sk8s.io/safe-to-evict: "true"`). After `scaleDownUnneededMinutes` without a break the node is
marked `sk8s.io/delete-machine=true` and `spec.replicas` goes down by one. The controller then
cordons and drains it (evictions respect PodDisruptionBudgets; after 10 minutes it goes ahead anyway), deletes the Node
and destroys the VM.

Keep a node: `kubectl annotate node <n> sk8s.io/scale-down-disabled=true`.

## Safety

- Only VMs with the pool's tag and their own nodes are ever touched.
- A VM that does not become a Ready node within 20 minutes is deleted and replaced.
- A failed join is rolled back at once (VM destroyed, Node removed).
- At most 3 creates/deletes run per pool at a time.
- The controller runs on the control plane, so it never removes its own node.
- The Proxmox token has only VM and datastore rights (role `SK8SAutoscaler`).
