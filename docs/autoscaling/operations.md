# Day-2 operations

## Scale by hand

Console: **Compute → NodePools → workers → − / +**. Or:

```bash
./sk8s.sh scale workers 3
kubectl scale nodepool workers --replicas 3
```

With autoscaling on, the controller keeps `replicas` between min and max; set by hand it is
the new starting point.

## Autoscaling on / off

Console: **NodePools → workers → Autoscaling → Edit**, or:

```bash
./sk8s.sh autoscale workers 1 6
./sk8s.sh autoscale workers off
```

## A second pool (for example large workers, or with a taint)

```bash
kubectl apply -f - <<'YAML'
apiVersion: sk8s.io/v1alpha1
kind: NodePool
metadata: {name: large}
spec:
  replicas: 0
  priority: 10
  autoscaling: {enabled: true, minReplicas: 0, maxReplicas: 2}
  template:
    templateVMID: 4100
    templateNode: pve1
    vmidRange: {first: 4140, last: 4149}  # its own block, apart from the default pool
    cores: 16
    memoryMiB: 65536
    diskSize: 100G
    labels: {node.sk8s.io/size: large}
    taints: [{key: dedicated, value: large, effect: NoSchedule}]
    network: {cidr: 192.168.1.0/24, gateway: 192.168.1.1, rangeStart: 192.168.1.120, rangeEnd: 192.168.1.129}
YAML
```

Give each pool its own address range.

## Watch it

```bash
kubectl get nodepools -o wide
kubectl describe nodepool workers          # machines, phases, last event
kubectl -n sk8s-system logs -f deploy/sk8s-autoscaler
```

Prometheus metrics on port 8080 of the controller: `sk8s_nodepool_replicas`,
`sk8s_nodepool_ready_replicas`, `sk8s_nodepool_desired_replicas`,
`sk8s_nodepool_scale_ups_total`, `sk8s_nodepool_scale_downs_total`, `sk8s_nodepool_failures_total`.

## New template

After a new bundle, `./sk8s.sh rebuild-template`. New machines use the new template; existing
ones keep running until they are scaled away. The fixed nodes of `cluster.yml` (control plane
and workers) move to the new template with
[`./sk8s.sh replace-nodes`](../reference/replace-nodes.md), or workers from the console
(*Compute → Nodes → Replace*).
