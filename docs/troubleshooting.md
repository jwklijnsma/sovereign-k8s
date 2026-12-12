# Troubleshooting

Start with `./sk8s.sh status`. It shows the nodes, the node pools and the platform pods.
For anything inside the cluster, the break-glass kubeconfig is at `./sk8s.sh kubeconfig`.

## Bundle import fails

`openssl` says **Verification Failure**, or `sha256sum` reports **FAILED**.

Check:

- `keys/sk8s-builder.pub` is the public key of the builder that made this bundle.
- The tar file was not changed or cut short on the way. Compare it with the `.tar.sha256` next to it.

```bash
sha256sum sk8s-bundle-*.tar
cat sk8s-bundle-*.tar.sha256
```

## Preflight says the bundle was built outside the EU

The `provenance.country` in the bundle's `manifest.json` is not an EU/EEA country.
Build the bundle again on your EU builder; see [Air-gap bundle](install/bundle.md).

```bash
python3 -c 'import json; print(json.load(open(".work/bundle/manifest.json"))["provenance"])'
```

## Pods stuck in ImagePullBackOff or "not found"

The image is not in the cluster registry. Only images from the bundle exist in the cluster.
There is no fallback to Docker Hub, Quay or any other registry; that is on purpose.

Check:

- The image name and tag exist in the bundle (`./sk8s.sh bundle-info`).
- The node can reach the registry and trusts its certificate.

```bash
kubectl describe pod <pod>            # the pull error
# on the node:
sudo crictl pull registry.<cluster>.<domain>:5000/<repo>:<tag>
sudo journalctl -u containerd --since -10min
cat /etc/containerd/certs.d/_default/hosts.toml   # every registry goes to the cluster registry
# on the registry VM:
systemctl status sk8s-registry
journalctl -u sk8s-registry --since -10min
```

## Pod rejected: "images must come from the cluster registry"

A ValidatingAdmissionPolicy (`sk8s-eu-registry-only-*`) stopped the workload.
Use image names that start with `registry.<cluster>.<domain>:5000/`.

```bash
kubectl get validatingadmissionpolicies
```

## Calico: pods have no network, or nodes don't peer

```bash
kubectl -n kube-system get pods -l k8s-app=calico-node -o wide
kubectl -n kube-system logs ds/calico-node -c calico-node | tail -50
# on a node:
sudo DATASTORE_TYPE=kubernetes KUBECONFIG=/etc/kubernetes/admin.conf calicoctl node status
sudo DATASTORE_TYPE=kubernetes KUBECONFIG=/etc/kubernetes/admin.conf calicoctl get ippools -o wide
```

Check:

- `ip_autodetection` picks the node's real address (default `cidr=<network.cidr>`).
- With `encapsulation: None` your routers must know the pod routes (`bgp.peers`).
- VXLAN needs UDP 4789 between nodes, BGP TCP 179, IPIP protocol 4, WireGuard UDP 51820.
- eBPF needs `kubernetes-services-endpoint` in `kube-system` pointing at the API VIP.

## The autoscaler does not add workers

Check:

- The pending pods are really **Unschedulable** (not waiting for a volume or an image).
- One pod's requests fit one worker of the pool (`cores`, `memoryMiB`).
- `spec.autoscaling.enabled` is true and `maxReplicas` is not reached.
- The Proxmox token works (secret `sk8s-proxmox` in `sk8s-system`).
- There are free addresses between `rangeStart` and `rangeEnd`.
- The template has the QEMU guest agent: `qm agent <vmid> ping` on Proxmox.

```bash
kubectl get pods -A --field-selector=status.phase=Pending
kubectl describe nodepool workers
kubectl -n sk8s-system logs deploy/sk8s-autoscaler
```

## A machine stays Provisioning, then Failed

`kubeadm join` failed, or the node was not Ready within 20 minutes.
The controller deletes that VM and makes a new one. The reason is in `status.machines[].message`
and in `status.message`.

```bash
kubectl describe nodepool workers
kubectl -n sk8s-system logs deploy/sk8s-autoscaler | grep -i -e error -e rolling
```

## Console login loops, or "identity provider unreachable"

Check:

- DNS for `*.apps.<cluster>.<domain>` points at `apps_vip` (or `/etc/hosts` on your machine).
- Your browser trusts the cluster CA: `.work/state/<cluster>/pki/ca.crt`.
- Dex and the console are running.

```bash
openssl s_client -connect oauth.apps.<cluster>.<domain>:443 -servername oauth.apps.<cluster>.<domain> </dev/null
kubectl -n sk8s-auth logs deploy/dex
kubectl -n sk8s-console logs deploy/sk8s-console
kubectl -n sk8s-ingress logs deploy/traefik
```

## `kubectl logs` or `exec` fails with an x509 error for a node

The node's kubelet serving certificate is not approved yet. sk8s-autoscaler approves
those requests for known nodes within a minute.

```bash
kubectl get csr
kubectl -n sk8s-system logs deploy/sk8s-autoscaler | grep -i csr
```
