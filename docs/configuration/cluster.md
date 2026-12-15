# cluster.yml

Everything about a cluster is in `group_vars/all/cluster.yml`; the Proxmox host Ansible
talks to is in `inventory/hosts.yml`.

| Setting | Meaning |
|---------|---------|
| `cluster_name`, `base_domain` | Names: `api.<cluster>.<domain>`, `*.apps.<cluster>.<domain>`, `registry.<cluster>.<domain>` |
| `proxmox.template_node` | Node that holds the golden template |
| `proxmox.nodes` | Nodes to spread VMs over (round-robin); several nodes need shared storage |
| `proxmox.storage`, `bridge`, `vlan`, `pool` | Where disks go, which bridge/VLAN, optional resource pool |
| `proxmox.api_url`, `api_ca_file`, `api_insecure` | Proxmox API for the in-cluster autoscaler; its certificate is verified against the Proxmox cluster CA (`api_insecure` only with `allow_insecure_tls`, labs) |
| `proxmox.pool` | Proxmox pool for every guest of the cluster (default `sk8s-<cluster_name>`); the autoscaler's token only has rights there |
| `proxmox.vmid_base` | VM template = base, registry = base+1, LXC template = base+2, control plane = base+10…, workers = base+20… |
| `guest.type`, `guest.roles` | Machines as VMs (`vm`, safe, default) or LXC containers (`lxc`, light), per role if you like; see [VMs or LXC containers](guests.md) |
| `network.*` | Subnet, gateway, DNS servers, search domain, `manage_etc_hosts` |
| `api_vip`, `apps_vip` | HA addresses for the API and the router (Traefik) |
| `vip.*` | Who holds them: `keepalived` (VRRP, like OpenShift) or `kube-vip`; see [HA addresses](ha.md) |
| `template_build_ip` | Short-lived address while a template (VM or LXC) is built |
| `registry`, `control_plane`, `workers` | Sizes; `control_plane.count` is 1 or 3 |
| `autoscale.*` | The `workers` NodePool: min/max, VM size, address range |
| `kubernetes.*` | Pod and service CIDRs, DNS domain |
| `metallb.*` | Optional MetalLB: address pools for Services of type LoadBalancer, layer 2 and BGP; see [MetalLB](loadbalancer.md) |
| `router.protection.*` | Limits per client address and security headers at the router; see [Router protection](router.md) |
| `gitops.*` | Optional GitOps with Flux or Argo CD: the repository the cluster follows; see [GitOps](gitops.md) |
| `cni.*` | Pod network: `kube-router`, `calico` or `cilium` with all their options; see [Pod network](networking.md) |
| `identity.*` | First admin, self-service projects, extra Dex connectors; see [Identity](identity.md) |
| `rollout_timeout` | How long the deploy waits for each platform service to roll out (default `20m`; raise it on a busy host) |
| `bundle_dir`, `bundle_public_key`, `state_dir` | Where the bundle, the trusted key and generated state live |

## Generated state

`.work/state/<cluster>/` (keep it, back it up, keep it private):

```text
ssh/id_ed25519            key for the VMs and containers (user sk8s)
pki/ca.{crt,key}          services CA: registry, *.apps wildcard, Dex
secrets/admin-password    the first admin's password
secrets/...               console session key, OIDC client secret, kubeadm certificate key, Proxmox token
kubeconfig                break-glass cluster-admin
```
