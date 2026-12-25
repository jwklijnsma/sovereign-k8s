# Day-2 operations

Tasks on worker pools of a running cluster. How autoscaling decides is in
[How it works](overview.md).

All procedures need a cluster administrator. Commands with `./sk8s.sh` run on the installer host;
`kubectl` commands run anywhere with an admin kubeconfig.

## Scale a pool by hand

- In the console, open **Compute**, **NodePools**, the pool, and use **−** or **+**.
- Or run one of:

    ```bash
    ./sk8s.sh scale workers 3
    kubectl scale nodepool workers --replicas 3
    ```

With autoscaling on, the controller keeps `replicas` between the minimum and the maximum; a
number you set by hand is the new starting point.

## Turn autoscaling on or off

- In the console, open **NodePools**, the pool, **Autoscaling**, **Edit**.
- Or, to turn it on with a minimum of 1 and a maximum of 6 workers:

    ```bash
    ./sk8s.sh autoscale workers 1 6
    ```

- To turn it off:

    ```bash
    ./sk8s.sh autoscale workers off
    ```

## Add a second pool

Use a second pool for workers of another size, or for workers with a taint.

**Prerequisites**

- A block of VMIDs and a range of addresses that no other pool uses.

**Procedure**

1. Create the pool:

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

**Verification**

- The pool is listed:

    ```bash
    kubectl get nodepools -o wide
    ```

## Watch a pool

- See the pools, and the machines, phases and last event of one pool:

    ```bash
    kubectl get nodepools -o wide
    kubectl describe nodepool workers
    ```

- Follow the controller:

    ```bash
    kubectl -n sk8s-system logs -f deploy/sk8s-autoscaler
    ```

The controller serves Prometheus metrics on port 8080:

| Metric | Meaning |
|---|---|
| `sk8s_nodepool_replicas` | machines in the pool |
| `sk8s_nodepool_ready_replicas` | machines that are a `Ready` node |
| `sk8s_nodepool_desired_replicas` | the `replicas` the pool asks for |
| `sk8s_nodepool_scale_ups_total`, `sk8s_nodepool_scale_downs_total` | scale events |
| `sk8s_nodepool_failures_total` | failed operations on a machine; failed node replacements count under the pool name `node-replacement` |

## Use a new template

After you import a new bundle, build the template again:

```bash
./sk8s.sh rebuild-template
```

New machines use the new template. Machines that exist keep running until they are scaled away.
The fixed nodes of `cluster.yml`, control plane and workers, move to the new template with
[`./sk8s.sh replace-nodes`](../reference/replace-nodes.md), or workers from the console
(**Compute**, **Nodes**, **Replace**).
