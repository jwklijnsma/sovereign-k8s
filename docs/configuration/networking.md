# Pod network: kube-router, Calico or Cilium

Pick the CNI in `cluster.yml` before the first deploy (`cni.plugin`). Switching a running
cluster from one to another is not supported.

| | kube-router (default) | Calico | Cilium |
|---|---|---|---|
| Pod routing | BGP between nodes, bridge | BGP (BIRD), VXLAN or IPIP, or none | VXLAN or Geneve, or native routing (shared L2 or BGP) |
| NetworkPolicy | Kubernetes | Kubernetes + Calico policies, global policies, tiers, host protection | Kubernetes + Cilium policies (L3/L4, DNS names, clusterwide), host firewall |
| Service proxy | kube-router (IPVS) | kube-proxy (iptables/nftables) or Calico eBPF | Cilium eBPF (default) or kube-proxy |
| Encryption | – | WireGuard | WireGuard |
| LoadBalancer IPs | kube-vip | kube-vip, or Calico LB IPAM + BGP announcements | kube-vip, or Cilium LB IPAM with L2 announcements or BGP |
| Visibility | – | Felix metrics | Hubble (flows per node, relay), metrics |
| Node types | VM, LXC | VM, LXC (not eBPF) | VM only |
| Footprint | one DaemonSet | calico-node, kube-controllers, optional Typha | cilium agent (large image: it carries clang), operator, optional hubble-relay |

All three are built from source on the EU builder like everything else. For Calico that is the BPF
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

## Cilium options

```yaml
cni:
  plugin: cilium
  cilium:
    kube_proxy_replacement: true   # eBPF service proxy, no kube-proxy
    routing: tunnel                # tunnel | native
    tunnel_protocol: vxlan         # vxlan | geneve
```

Cilium is built from source on the EU builder with its own Makefiles: the agent with its tools
and CNI plugin, the generic operator and hubble-relay. The agent compiles its BPF programs on
the node, so its image is a Debian base with the clang version Cilium pins. The bundle also
carries Cilium's Helm chart for the pinned tag and a `helm` binary (built from source too). At
deploy time sovereign-k8s writes a values file from `cluster.yml`, renders the chart on the
first control-plane node with `helm template` (no repository, no cluster access, no Helm
release), checks that every image in the result comes from the cluster registry, applies it
with `kubectl` and then applies your Cilium objects.

| Option | Default | What it does |
|---|---|---|
| `kube_proxy_replacement` | `true` | Cilium's eBPF service proxy (ClusterIP, NodePort, LoadBalancer, externalIPs, hostPort). `false`: kube-proxy in iptables mode next to Cilium. |
| `routing` | `tunnel` | `tunnel`: encapsulation between nodes, works on any network. `native`: no encapsulation; needs one L2 network or routers that know the pod CIDR. |
| `tunnel_protocol` | `vxlan` | `vxlan` or `geneve` (with `routing: tunnel`). |
| `auto_direct_node_routes` | `true` | With `routing: native`: every node gets a route to the pod CIDR of every other node on the shared L2 network. |
| `mtu` | `0` | Pod MTU; `0` detects it from the host interface. |
| `ipam` | `kubernetes` | `kubernetes`: the node's `podCIDR`. `cluster-pool`: Cilium gives every node a block from `kubernetes.pod_cidr`. |
| `cluster_pool_mask_size` | `24` | Block per node with `ipam: cluster-pool`. |
| `masquerade` | `true` | SNAT for traffic leaving the pod network. |
| `bpf_masquerade` | `true` | Do that in eBPF instead of iptables. |
| `encryption` | `none` | `wireguard`: encrypt pod traffic between nodes. |
| `node_encryption` | `false` | Also encrypt host-to-host traffic (with `wireguard`). |
| `hubble.enabled` | `true` | Flow visibility on every node: `kubectl -n kube-system exec ds/cilium -- hubble observe`. |
| `hubble.relay` | `false` | One cluster-wide Hubble API (`hubble-relay`, mTLS to the agents). |
| `hubble.metrics` | `[]` | Hubble metrics on `:9965`, e.g. `[dns, drop, tcp, flow]`. |
| `bgp` | `false` | BGP control plane; peers and advertisements are Cilium objects in `resources`. |
| `l2_announcements` | `false` | Nodes answer ARP for LoadBalancer and external IPs (needs a `CiliumL2AnnouncementPolicy`). |
| `loadbalancer_pools` | `[]` | Address ranges for Services of type LoadBalancer: `name`, `cidrs` or `start`/`stop`, `service_selector`. |
| `host_firewall` | `false` | Cilium policies for the nodes themselves. |
| `policy_enforcement` | `default` | `default` (pods with a policy), `always` (deny without a policy) or `never`. |
| `bandwidth_manager` | `false` | `kubernetes.io/egress-bandwidth` pod annotations. |
| `prometheus_metrics` | `true` | Agent `:9962`, operator `:9963`. |
| `operator_replicas` | `0` | `0`: two with three control-plane nodes, else one. |
| `debug` | `false` | Debug logging. |
| `resources` | `[]` | Cilium objects (`cilium.io` YAML), applied after the install: `CiliumNetworkPolicy`, `CiliumClusterwideNetworkPolicy`, `CiliumBGPClusterConfig`, `CiliumBGPPeerConfig`, `CiliumBGPAdvertisement`, `CiliumL2AnnouncementPolicy`, ... |
| `values` | `{}` | Anything else: merged as-is into the values of Cilium's Helm chart. |

### Example: native routing, WireGuard and LoadBalancer IPs on the node network

```yaml
cni:
  plugin: cilium
  cilium:
    routing: native
    encryption: wireguard
    l2_announcements: true
    loadbalancer_pools:
      - {name: default, cidrs: [192.168.1.192/27]}
    resources:
      - apiVersion: cilium.io/v2alpha1
        kind: CiliumL2AnnouncementPolicy
        metadata: {name: default}
        spec: {loadBalancerIPs: true, externalIPs: true}
```

![Cilium LoadBalancer IP pools in the console](../assets/console-cilium.png)

### Day 2

Change `cluster.yml` and run `./sk8s.sh deploy addons`: the chart is rendered and applied again
and the agents restart when their configuration changed. The Hubble certificates (three years)
are renewed by every such run. The console lists Cilium's policies, LoadBalancer pools, nodes,
BGP configs and L2 policies under **Cilium**; the `network` ClusterOperator shows the health of
the agents, the operator and the relay.

```bash
kubectl -n kube-system exec ds/cilium -- cilium-dbg status
kubectl -n kube-system exec ds/cilium -- hubble observe --last 20
```

### Not included

- **Envoy**: Cilium's L7 proxy is a separate Bazel build and is not in the bundle. L7 rules
  (HTTP, Kafka) in policies, Cilium's Gateway API and ingress controller and L7 load balancing
  are switched off (`l7Proxy: false`). Traefik stays the router.
- Hubble UI, cluster mesh, IPsec, IPv6 / dual stack, SPIRE mutual authentication, the `cilium`
  CLI and the Tetragon agent.
- LXC nodes: Cilium loads eBPF programs into the node's kernel, which LXC nodes share with the
  Proxmox host. The installer refuses the combination (an LXC registry is fine).
