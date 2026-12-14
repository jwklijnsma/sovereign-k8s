# How it works

| Stage (`./sk8s.sh deploy <stage>`) | What happens |
|---|---|
| (always) | Preflight: bundle signature, checksums, EU provenance. SSH key, services CA, certificates, secrets in `.work/state/<cluster>`. |
| `template` | Proxmox user + API token for the autoscaler (role `SK8SAutoscaler`). Golden template: the Debian image boots once at `template_build_ip`; Ansible switches off apt's online sources, installs the bundle's packages, binaries, CNI plugins, containerd/kubelet config, the services CA, `/etc/hosts` names and `sk8s-node-join`; then the VM is generalised and turned into a template. With LXC machines (`guest.type`): kernel modules and settings on the Proxmox nodes that run them, and an LXC template built the same way from the bundle's root filesystem. |
| `vms` | Full clones (VMs or LXC containers) for the registry, control plane and fixed workers through `pvesh` (any node of the Proxmox cluster), with size, address and tags. |
| `registry` | CNCF distribution built from source: a read-only TLS instance on `:5000` and an import instance on `127.0.0.1:5001` that runs only while images are imported (digest checked against the manifest). |
| `kubernetes` | keepalived (or kube-vip) for the API and apps VIPs, `kubeadm init` on the first control-plane node (images from the cluster registry, OIDC via `--authentication-config`), the other control-plane nodes join, workers join with `sk8s-node-join`. |
| `addons` | Admission policies, kube-router (pod network, NetworkPolicy, service proxy), metrics-server, local-path storage, Traefik on the apps VIP, Dex, RBAC, the console, the autoscaler and the `workers` NodePool. |

## Components

| Component | Role | Image |
|---|---|---|
| kube-apiserver, controller-manager, scheduler, etcd, CoreDNS | Kubernetes | from scratch |
| keepalived (`vip.provider: keepalived`) | API VIP + apps VIP (VRRP, health-checked) | Debian package on the nodes |
| kube-vip (`vip.provider: kube-vip`) | API VIP + LoadBalancer IPs (ARP) | from scratch |
| kube-router (`cni.plugin: kube-router`) | pod network, NetworkPolicy, service proxy (IPVS) | own Debian base with iptables/ipset |
| Calico (`cni.plugin: calico`) | pod network, Calico policies, eBPF/nftables/iptables, WireGuard, BGP | `calico`: from scratch; `node`: own Debian base with runit, BIRD, bpftool, BPF programs |
| Cilium (`cni.plugin: cilium`) | pod network, Cilium policies, eBPF service proxy, WireGuard, Hubble, BGP, L2 announcements, LB IPAM | `cilium`: own Debian base with clang and bpftool; `operator-generic`, `hubble-relay`: from scratch |
| kube-proxy | service proxy with Calico iptables/nftables, or Cilium without its kube-proxy replacement | own Debian base |
| metrics-server | `kubectl top`, console usage | from scratch |
| local-path-provisioner | default StorageClass | from scratch (helper: own Debian base) |
| Traefik | router for Ingresses ("Routes"); no update checks, no usage statistics | from scratch |
| Dex | OAuth/OIDC server | from scratch |
| sk8s-console | web console | from scratch |
| sk8s-autoscaler | NodePools, kubelet serving CSRs | from scratch |

The two sovereign-k8s binaries use only the Go standard library — no third-party modules.
