# HA addresses: keepalived or kube-vip

A cluster has two addresses that must survive the loss of a node:

| Address | Serves | DNS |
|---|---|---|
| `api_vip` | Kubernetes API (6443) | `api.<cluster>.<domain>` |
| `apps_vip` | the router, Traefik (80/443) | `*.apps.<cluster>.<domain>` |

## keepalived (default, like OpenShift on-prem)

```yaml
vip:
  provider: keepalived
  keepalived:
    router_id_api: 51      # VRRP virtual router IDs: unique on this network
    router_id_apps: 52
    unicast: true          # VRRP by unicast between the nodes (no multicast)
    advert_int: 1
```

This is how OpenShift's on-prem platforms keep their API and ingress VIPs:

- **API VIP**: a VRRP instance on every control-plane node. Health check: the local API server
  answers `https://127.0.0.1:6443/readyz`.
- **Apps VIP**: a VRRP instance on every fixed worker (on the control plane when
  `workers.count` is 0). Health check: Traefik answers its ping through the node's service
  proxy (NodePort 30082). Traffic to the VIP goes to Traefik as a Service `externalIP`, so it
  works with kube-router, kube-proxy and Calico eBPF alike.
- A failing check lowers the node's priority by 50, so a healthy node takes the address within
  a few seconds. A node that is alone keeps it (the API is still starting during `kubeadm init`).
- VRRP runs by unicast between the known node addresses, with a generated password
  (`.work/state/<cluster>/secrets/vrrp-password`). Autoscaled workers don't take part.
- keepalived is a Debian package from the bundle (an EU mirror), run by systemd on the nodes.

Pick `router_id_api`/`router_id_apps` values no other VRRP user on the network has (routers,
firewalls, other clusters).

## kube-vip

```yaml
vip:
  provider: kube-vip
```

kube-vip static pods on the control plane hold both addresses by ARP, and also give addresses
to other Services of type `LoadBalancer`. With keepalived, use Calico's LoadBalancer IPAM
(`cni.calico.loadbalancer_pool`) for those instead.

## Check who holds the VIPs

```bash
ip -br addr | grep -e 192.168.1.50 -e 192.168.1.51      # on a node
sudo journalctl -u keepalived --since -10min
```
