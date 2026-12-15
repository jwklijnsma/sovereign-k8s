# LoadBalancer addresses: MetalLB

A Service of type `LoadBalancer` needs something that gives it an address from your network and
tells the network where that address lives. With `metallb.enabled: true` that is
[MetalLB](https://metallb.io): it hands out addresses from pools you define and announces them
with **layer 2** (ARP on the node network), with **BGP** to your routers (layer 3), or both.

```yaml
metallb:
  enabled: true
  pools:
    - name: default
      addresses: [192.168.1.192/27]
      protocols: [layer2]
```

Run `./sk8s.sh deploy addons` after changing it.

![MetalLB address pools in the console](../assets/console-metallb.png)

## Which LoadBalancer implementation

Only one may serve Services of type LoadBalancer; the installer refuses a second one.

| | Addresses from | Announced with | Use it when |
|---|---|---|---|
| **MetalLB** | pools in `metallb.pools` | ARP (layer 2), BGP, or both per pool | you run kube-router or Calico and want LoadBalancer Services, or want one way that works with every pod network |
| kube-vip (`vip.provider: kube-vip`) | per Service | ARP | you already use kube-vip for the API and apps addresses |
| Calico (`cni.calico.loadbalancer_pool`) | one pool | Calico's BGP | Calico already peers with your routers |
| Cilium (`cni.cilium.loadbalancer_pools`) | pools | Cilium L2 announcements or BGP | the pod network is Cilium |

With `vip.provider: keepalived` (the default) and kube-router there is no LoadBalancer
implementation at all until you switch MetalLB on. The API and apps addresses stay with
keepalived either way; MetalLB only serves your Services.

## What is installed

MetalLB's own manifest for the pinned release, in the namespace `metallb-system`: the
`controller` (hands out addresses, checks the configuration with a webhook) and a `speaker` on
every node (answers ARP, speaks BGP). Both are compiled from source on the EU builder as static
binaries in images from scratch. sovereign-k8s runs MetalLB's **native** mode: ARP and BGP are
implemented in the speaker itself.

Not included: the FRR modes (`frr`, `frr-k8s`). They need an FRR image and bring BFD, VRFs and
IPv6 BGP sessions over IPv4; native mode has none of those.

## Options

| Option | Default | What it does |
|---|---|---|
| `enabled` | `false` | Installs MetalLB. |
| `pools[].name` | | Name of the pool; Services ask for one with the annotation `metallb.io/address-pool`. |
| `pools[].addresses` | | CIDRs (`192.168.1.192/27`) or ranges (`192.168.1.200-192.168.1.220`). |
| `pools[].protocols` | | How the pool is announced: `[layer2]`, `[bgp]` or `[layer2, bgp]`. |
| `pools[].auto_assign` | `true` | `false`: only Services that ask for this pool get an address from it. |
| `pools[].avoid_buggy_ips` | `false` | Skip addresses ending in `.0` and `.255`. |
| `layer2.interfaces` | `[]` | Answer ARP only on these interfaces; empty means all. |
| `layer2.node_selector` | `{}` | Only nodes with these labels announce layer 2 pools. |
| `bgp.my_asn` | `64512` | The AS number of the cluster. |
| `bgp.peers[]` | `[]` | Your routers: `name`, `address`, `asn`, and optionally `port`, `hold_time`, `keepalive_time`, `ebgp_multihop`, `password_secret`, `source_address`, `node_selector`, `my_asn`. |
| `bgp.communities` | `{}` | Names for BGP communities, e.g. `{no-export: "65535:65281"}`. |
| `bgp.advertisement.aggregation_length` | `32` | Prefix length that is announced: `32` is one route per address. |
| `bgp.advertisement.local_pref` | `0` | LOCAL_PREF; `0` leaves it out. Only when every peer is iBGP. |
| `bgp.advertisement.communities` | `[]` | Communities on the announced routes (names from `bgp.communities`, or values). |
| `log_level` | `info` | `all`, `debug`, `info`, `warn`, `error` or `none`. |
| `resources` | `[]` | More MetalLB objects (`metallb.io` YAML), applied as-is. |

From this the installer writes one `IPAddressPool` per pool, one `L2Advertisement`
(`sk8s-layer2`) for the layer 2 pools, one `BGPAdvertisement` (`sk8s-bgp`) for the BGP pools, a
`BGPPeer` per router and a `Community` object. Use `resources` when pools need different
settings, for example an extra advertisement that aggregates one pool to a `/24`.

## Layer 2

One node answers ARP for each address; when that node fails, another takes over in a few
seconds. All traffic for an address enters through that one node, so layer 2 gives failover,
not load spreading. The pool has to be in the subnet of the node network.

```yaml
metallb:
  enabled: true
  pools:
    - {name: default, addresses: [192.168.1.192/27], protocols: [layer2]}
  layer2:
    node_selector: {sk8s.io/ingress: ""}
```

## BGP (layer 3)

Every speaker opens a BGP session to each router and announces the addresses of the Services
it can serve. The router spreads traffic over the nodes (ECMP) and stops using a node as soon
as its session drops. Pools can be any range your routers will carry; they do not have to be in
the node network.

```yaml
metallb:
  enabled: true
  pools:
    - {name: public, addresses: [192.168.50.0/24], protocols: [bgp]}
  bgp:
    my_asn: 64512
    peers:
      - {name: router1, address: 192.168.1.1, asn: 64512, password_secret: bgp-router1}
      - {name: router2, address: 192.168.1.2, asn: 64512, password_secret: bgp-router2}
    communities: {no-export: "65535:65281"}
    advertisement:
      communities: [no-export]
```

A BGP password never goes into `cluster.yml`. Create a Secret and name it in `password_secret`:

```bash
kubectl -n metallb-system create secret generic bgp-router1 \
  --type=kubernetes.io/basic-auth --from-literal=password="$BGP_PASSWORD"
```

!!! warning "A second BGP speaker on the nodes"
    kube-router and Calico (with BGP) already speak BGP from every node's address. Most routers
    accept only one session per neighbour address, so peering MetalLB and the pod network with
    the same router from the same node fails or flaps. Either announce the pools with layer 2,
    let the pod network announce LoadBalancer addresses itself (Calico's `loadbalancer_pool`),
    or give MetalLB routers that the pod network does not peer with. The installer prints a
    reminder when a pool uses BGP with such a pod network.

## Using it

```yaml
apiVersion: v1
kind: Service
metadata:
  name: web
  annotations:
    metallb.io/address-pool: public           # optional: pick a pool
    metallb.io/loadBalancerIPs: 192.168.50.10 # optional: pick the address
spec:
  type: LoadBalancer
  selector: {app: web}
  ports: [{port: 443, targetPort: 8443}]
```

```bash
kubectl get svc web                                  # EXTERNAL-IP
kubectl -n metallb-system get ipaddresspools,l2advertisements,bgppeers,bgpadvertisements
kubectl -n metallb-system logs ds/speaker | tail -50 # ARP announcements, BGP session state
```

The console lists the pools, advertisements and peers under **MetalLB**; the `loadbalancer`
ClusterOperator shows the health of the controller and the speakers.

## Notes

- **Project network policies** still apply: a LoadBalancer address only brings traffic to the
  node; the Service's pods must accept it.
- **LXC nodes** work for layer 2 and BGP (the speaker needs `NET_RAW` on the host network,
  nothing in the kernel).
- **Switching off:** set `enabled: false` and delete the namespace
  (`kubectl delete namespace metallb-system`); Services lose their external addresses.
