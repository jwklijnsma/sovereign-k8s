# Platform operators

Like OpenShift 4, sovereign-k8s runs its own platform with an operator.
**sk8s-operator** (in `sk8s-system`) is the counterpart of OpenShift's cluster-version operator:

- every platform component has a **ClusterOperator** that reports `Available`, `Progressing`,
  `Degraded` and `Upgradeable`;
- one **ClusterVersion** (`version`) shows the platform version from the signed bundle, the
  update history and whether the cluster is rolling out, done or failing;
- the operator **repairs drift**: it re-applies each managed component the way the installer left it,
  every 30 seconds, when someone changes or deletes a part of it.

![ClusterOperators in the console](../assets/console-clusteroperators.png)

```console
$ kubectl get clusterversion
NAME      VERSION      AVAILABLE   PROGRESSING   STATUS
version   2026.12.13   True        False         Cluster version is 2026.12.13
$ kubectl get clusteroperators
NAME                         VERSION   AVAILABLE   PROGRESSING   DEGRADED   SINCE
authentication               v2.46.1   True        False         False      2d
console                      0.9.0     True        False         False      2d
...
```

## The components

| ClusterOperator | What | Managed by |
|---|---|---|
| `loadbalancer` | MetalLB, with `metallb.enabled` | installer (health only) |
| `gitops` | Flux or Argo CD, with `gitops.provider` | installer (health only) |
| `network` | kube-router, Calico or Cilium | operator (kube-router); installer (Calico and Cilium, health only) |
| `dns` | CoreDNS | kubeadm (health only) |
| `etcd`, `kube-apiserver`, `kube-controller-manager`, `kube-scheduler` | control plane static pods | kubeadm (health only) |
| `image-policy` | admission policies: EU registry only, signed images | operator |
| `metrics-server` | resource metrics | operator |
| `storage` | local-path provisioner | operator |
| `ingress` | Traefik router | operator |
| `authentication` | Dex | operator |
| `cluster-rbac` | OpenShift-style roles | operator |
| `console` | this web console | operator |
| `machine-api` | NodePools and the autoscaler | operator |
| `operator-lifecycle-manager` | sk8s-operator itself and OperatorHub | operator |

NodePool objects are created once by the installer and then belong to the autoscaler, so the operator
never resets their replicas.

## Where the manifests come from

`./sk8s.sh deploy` renders the addons as before and also stores them in the cluster: one ConfigMap
`payload-<component>` per component and `sk8s-release` with the bundle version, all in `sk8s-system`.
The operator applies those with server-side apply (field manager `sk8s-operator`). A new bundle is
rolled out the same way: import it, run `./sk8s.sh deploy`, and watch the ClusterVersion go from
*Working towards* to *Completed*.

## Changing a component by hand

Mark it **Unmanaged** in *Cluster Settings → Configuration*, or in the ClusterVersion:

```yaml
apiVersion: config.sk8s.io/v1
kind: ClusterVersion
metadata:
  name: version
spec:
  overrides:
    - name: console
      unmanaged: true
```

An unmanaged component is no longer repaired (its ClusterOperator shows `Upgradeable=False`,
reason `Unmanaged`). Set it back to managed when you are done; the next `./sk8s.sh deploy` updates
it either way.
