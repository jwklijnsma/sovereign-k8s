# Pod network: kube-router or Calico

Pick the CNI in `cluster.yml` before the first deploy (`cni.plugin`). Switching a running
cluster from one to the other is not supported.

| | kube-router (default) | Calico |
|---|---|---|
| Pod routing | BGP between nodes, bridge | BGP (BIRD), VXLAN or IPIP, or none |
| NetworkPolicy | Kubernetes | Kubernetes + Calico policies, global policies, tiers, host protection |
| Service proxy | kube-router (IPVS) | kube-proxy (iptables/nftables) or Calico eBPF |
| Encryption | – | WireGuard |
| LoadBalancer IPs | kube-vip | kube-vip, or Calico LB IPAM + BGP announcements |
| Footprint | one DaemonSet | calico-node, kube-controllers, optional Typha |

Both are built from source on the EU builder like everything else. For Calico that is the BPF
programs (clang), libbpf, BIRD, bpftool and the combined `calico` binary; the bundle also
carries Calico's own manifest for the pinned tag. At deploy time sovereign-k8s applies that
manifest with `kubectl apply -k` (images from the cluster registry, settings as patches) and
then the Calico resources (pools, Felix, BGP, peers, policies) with `calicoctl`.

![Calico in the console](../assets/console-calico.png)

## Calico options

```yaml
cni:
  plugin: calico
  calico:
    dataplane: iptables        # iptables | nftables | bpf
    backend: bird              # bird (BGP) | vxlan | none
    encapsulation: IPIPCrossSubnet   # IPIP | IPIPCrossSubnet | VXLAN | VXLANCrossSubnet | None
```

| Option | Default | What it does |
|---|---|---|
| `dataplane` | `iptables` | `bpf` = eBPF dataplane; Calico replaces kube-proxy. `iptables`/`nftables` = kube-proxy runs in the same mode. |
| `backend` | `bird` | `bird`: BGP between nodes (and to your routers). `vxlan`: no BGP, VXLAN only. `none`: policy only. |
| `encapsulation` | `IPIPCrossSubnet` | Tunnel mode of the default pool. `*CrossSubnet` tunnels only between subnets. `None` needs routable pod IPs (BGP to your routers). |
| `mtu` | `0` | Pod MTU; `0` detects it from the host interface. |
| `block_size` | `26` | IPAM block given to a node (/26 = 64 pod IPs). |
| `nat_outgoing` | `true` | SNAT for traffic leaving the pod network. |
| `ipam` | `calico` | `calico` (blocks, any size) or `host-local` (the node's `podCIDR`). |
| `ip_autodetection` | `cidr=<network.cidr>` | How calico-node picks the node address: `cidr=`, `interface=`, `can-reach=`, `first-found`, `kubernetes-internal-ip`. |
| `wireguard` | `false` | Encrypt pod traffic between nodes. |
| `wireguard_host_encryption` | `false` | Also encrypt host-to-host traffic. |
| `typha_replicas` | `0` | Typha fan-out (recommended from ~50 nodes; 3 for HA). |
| `bpf.external_service_mode` | `Tunnel` | eBPF: `Tunnel` or `DSR` (direct server return). |
| `bpf.connect_time_lb` | `TCP` | eBPF connect-time load balancing: `TCP`, `Enabled`, `Disabled`. |
| `bpf.log_level` | `Off` | eBPF program logging: `Off`, `Info`, `Debug`. |
| `bpf.kube_proxy_iptables_cleanup` | `true` | Remove kube-proxy's leftover rules. |
| `bpf.xdp` | `true` | XDP acceleration for deny rules on host endpoints. |
| `bgp.as_number` | `64512` | Cluster AS number. |
| `bgp.node_to_node_mesh` | `true` | Full mesh between nodes; switch off when all nodes peer with routers. |
| `bgp.listen_port` | `179` | BGP port. |
| `bgp.advertise_cluster_ips` | `false` | Announce the service CIDR. |
| `bgp.external_ips` | `[]` | Announce these Service external-IP ranges. |
| `bgp.advertise_loadbalancer_ips` | `false` | Announce LoadBalancer IPs (the apps VIP and `loadbalancer_pool`). |
| `bgp.communities` | `[]` | BGP communities. |
| `bgp.peers` | `[]` | Routers to peer with: `name`, `peer_ip`, `as_number`, `node_selector`, `extra` (any other BGPPeer field). |
| `loadbalancer_pool` | `""` | Address range for Calico LoadBalancer IPAM. |
| `loadbalancer_assign` | `RequestedServicesOnly` | `RequestedServicesOnly` (annotation `projectcalico.org/ipv4pools`) or `AllServices`. |
| `log_severity` | `Info` | Felix, BGP and kube-controllers log level. |
| `prometheus_metrics` | `true` | Felix `:9091`, kube-controllers `:9094`. |
| `floating_ips` | `Disabled` | Floating IPs for workloads. |
| `default_endpoint_to_host_action` | `Accept` | What happens to traffic from pods to their own host. |
| `auto_host_endpoints` | `false` | A HostEndpoint per node, for host protection with GlobalNetworkPolicies. |
| `extra_ip_pools` | `[]` | More pools: `name`, `cidr`, `encapsulation`, `node_selector`, `block_size`, `nat_outgoing`, `allowed_uses`. |
| `global_network_policies`, `global_network_sets`, `tiers` | `[]` | Calico objects (`projectcalico.org/v3` YAML), applied as-is. |
| `felix_extra`, `bgp_extra`, `kube_controllers_extra` | `{}` | Any other field of FelixConfiguration, BGPConfiguration, KubeControllersConfiguration. |

### Example: eBPF, WireGuard and BGP to two top-of-rack routers

```yaml
cni:
  plugin: calico
  calico:
    dataplane: bpf
    backend: bird
    encapsulation: None
    wireguard: true
    bpf: {external_service_mode: DSR, connect_time_lb: TCP, log_level: "Off", kube_proxy_iptables_cleanup: true, xdp: true}
    bgp:
      as_number: 64512
      node_to_node_mesh: false
      advertise_loadbalancer_ips: true
      peers:
        - {name: tor-a, peer_ip: 192.168.1.2, as_number: 64500}
        - {name: tor-b, peer_ip: 192.168.1.3, as_number: 64500}
```

### Day 2

Change `cluster.yml` and run `./sk8s.sh deploy addons`: pools, Felix, BGP, peers and policies
are re-applied with `calicoctl`. The dataplane and the backend are install-time choices.
`calicoctl` is installed on every node:

```bash
sudo DATASTORE_TYPE=kubernetes KUBECONFIG=/etc/kubernetes/admin.conf calicoctl node status
sudo DATASTORE_TYPE=kubernetes KUBECONFIG=/etc/kubernetes/admin.conf calicoctl get ippools -o wide
```

### Not included

IPv6 / dual stack, the Calico API server (`projectcalico.org/v3` through kubectl; use
`calicoctl`), Whisker/Goldmane flow logs, Istio/application-layer policy and the Tigera
operator. sovereign-k8s installs Calico from its plain manifest.
