# Requirements

## On site (air-gapped)

| What | Needed |
|------|--------|
| Proxmox VE | 8 or 9, one node or a cluster; shared storage (Ceph RBD, NFS) to spread VMs over several nodes |
| Machine running Ansible | the Proxmox host itself, or any Linux box that can SSH to it as root; `ansible-core` ≥ 2.16, `openssl`, `python3` |
| Addresses | one subnet with: API VIP, apps VIP, registry IP, one IP per control-plane node and fixed worker, a range for autoscaled workers, one short-lived address for building the template |
| DNS (recommended) | `api.<cluster>.<domain>` → API VIP, `*.apps.<cluster>.<domain>` → apps VIP, `registry.<cluster>.<domain>` → registry IP. Without DNS, sovereign-k8s writes these names into `/etc/hosts` on every node; your own machine needs them too |
| Resources (3 CP + 2 workers) | ≈ 22 vCPU, 46 GiB RAM, 360 GB disk, plus the autoscaled workers. With `guest.type: lxc` the nodes have no kernel of their own and need much less; see [VMs or LXC containers](../configuration/guests.md) |

No collection, pip package or container image is downloaded on site: only `ansible.builtin` is used.

## The EU builder

One Linux machine **in the EU/EEA** with internet access. A self-hosted GitHub runner works
well (the `bundle` workflow uses one). It needs:

```bash
apt install git make gcc g++ libc6-dev libseccomp-dev docker.io mmdebstrap zstd openssl curl python3 \
  clang llvm libelf-dev zlib1g-dev libpcap-dev libssl-dev autoconf automake bison flex libcap-dev pkg-config
apt install -t trixie-backports clang-21 llvm-21   # the LLVM version Calico pins
```

and declares where it is, in its environment (for a GitHub runner: the runner's `.env`):

```bash
SK8S_BUILD_COUNTRY=NL
SK8S_BUILDER_NAME=node02-runner
```

A full build takes 30–60 minutes on 16 cores and about 25 GB of disk; the GitHub runner images
(Node.js and the runner are compiled too) add about 20 minutes and 10 GB. Besides GitHub and the Go
module proxy, the builder downloads the .NET SDK the runner pins once from `builds.dotnet.microsoft.com`
(checked against Microsoft's SHA-512) and the runner's NuGet packages.
