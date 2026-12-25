# sovereign-k8s — offline Kubernetes on Proxmox VE, built in Europe

[![Lint](https://github.com/jwklijnsma/sovereign-k8s/actions/workflows/lint.yml/badge.svg)](https://github.com/jwklijnsma/sovereign-k8s/actions/workflows/lint.yml)
[![Docs](https://github.com/jwklijnsma/sovereign-k8s/actions/workflows/docs.yml/badge.svg)](https://jwklijnsma.github.io/sovereign-k8s/)
[![Release](https://img.shields.io/github/v/release/jwklijnsma/sovereign-k8s?sort=semver)](https://github.com/jwklijnsma/sovereign-k8s/releases)

Deploys **Kubernetes** on **Proxmox VE** with **no internet access**, runs **only software
compiled on your own EU builder**, and gives you an **OpenShift-style web console with projects
and RBAC** and **workers that scale themselves** — like [Shiftmox](https://github.com/jwklijnsma/shift-mox),
without OpenShift.

> sovereign-k8s is an independent project, not affiliated with or endorsed by Red Hat, Inc. "Red Hat" and "OpenShift" are trademarks of their owner and are used only to describe what the console resembles. See [NOTICE](NOTICE) and the [legal page](docs/legal.md).

📖 **Documentation: <https://jwklijnsma.github.io/sovereign-k8s/>** · 🇳🇱 [Nederlandse README](README.nl.md)

```text
EU builder (self-hosted runner, SK8S_BUILD_COUNTRY=NL)
  upstream tags ─► compile from source ─► images FROM scratch / own Debian base
                ─► manifest + SHA256SUMS + signature ─► sk8s-bundle-<version>.tar
                                                              │  (USB, internal network)
air-gapped site                                               ▼
  sk8s.sh bundle-import (signature, checksums, EU provenance) ─► Ansible ─► Proxmox VE
     registry VM (read-only) · control plane ×3 (kube-vip) · workers · NodePools (autoscaled)
     console + Dex SSO ─► Kubernetes RBAC         admission: images only from the cluster registry
```

![The console](docs/assets/console-overview.png)

## Features

- **Fully offline** — OS image, OS packages (Ubuntu 26.04 LTS by default, Debian 13 optional), Kubernetes, every container image and the
  deploy code come in one signed bundle. Only `ansible.builtin` is used; nothing is downloaded on site.
- **SBOM** — CycloneDX files for every image, the node software and the sources, signed with the
  bundle. [SBOM](docs/install/bundle.md#sbom)
- **EU-built only** — the bundle build refuses to run on GitHub-hosted runners or on a builder
  that doesn't declare an EU/EEA country; every binary and image is compiled from pinned
  upstream tags (images `FROM scratch` or from a Debian base made from an EU mirror, built with
  `--network=none`). On site the signature, checksums, provenance and every image digest are
  checked; the registry is read-only; containerd can't reach any other registry; an admission
  policy rejects images from anywhere else. [Details and limits](docs/concepts/sovereignty.md)
- **OpenShift-style console** — Administrator and Developer perspectives, projects with
  self-service requests and a project template (quota, limits, network isolation), users/groups
  and role bindings, logs, YAML editing, "+Add" deploy with a route, NodePools with − / + and
  autoscaling settings. Works with the user's own token: it never grants more than RBAC does.
- **Single sign-on** — Dex as the cluster's OAuth server (local users, LDAP, your Keycloak);
  the API server checks the ID tokens itself.
- **HA addresses like OpenShift** — keepalived (VRRP with health checks) holds the API VIP on
  the control plane and the apps VIP on the router nodes; kube-vip is the alternative.
  [HA addresses](docs/configuration/ha.md)
- **LoadBalancer addresses** — optional **MetalLB**, built from source: address pools announced
  with layer 2 (ARP), BGP to your routers, or both. [MetalLB](docs/configuration/loadbalancer.md)
- **security.txt** — optional [RFC 9116](docs/console/overview.md#securitytxt) contact file for your
  installation, served by the console.
- **Router protection** — rate and open-request limits per client address and HSTS on everything
  under `*.apps`, on by default. [Router protection](docs/configuration/router.md)
- **Choice of pod network** — kube-router (small, default), **Calico** with every option
  (eBPF, nftables or iptables dataplane, BGP to your routers, VXLAN/IPIP, WireGuard encryption,
  Typha, LoadBalancer IPAM, host protection, global policies and tiers) or **Cilium** (eBPF
  kube-proxy replacement, VXLAN/Geneve or native routing, WireGuard, Hubble, BGP, L2
  announcements, LoadBalancer IPAM, host firewall).
  [Pod network](docs/configuration/networking.md)
- **GitOps** — optional **Flux** (source, kustomize, helm and notification controllers) or
  **Argo CD** (web UI behind the cluster's single sign-on, Applications and ApplicationSets),
  built from source: the cluster follows a Git repository on your own network.
  [GitOps](docs/configuration/gitops.md)
- **Safe or light: VMs or LXC containers** — every node a QEMU/KVM VM with its own kernel
  (default), or a privileged LXC container that shares the Proxmox kernel for a fraction of the
  overhead; per role if you like (e.g. a container registry next to VM nodes).
  [VMs or LXC containers](docs/configuration/guests.md)
- **Choose and replace the node OS** — Ubuntu 26.04 LTS (default), Ubuntu 24.04 LTS, Debian 13,
  Debian 12 or Fedora CoreOS (experimental, VM nodes only), chosen in the console or with `./sk8s.sh node-os`. Nodes are never changed in place:
  build a new template and replace workers and control planes one at a time (etcd checked at
  every step). Renovate also watches new Alpine (LXC template), Ubuntu and Debian releases.
  [Replace nodes](docs/reference/replace-nodes.md)
- **Autoscaling workers** — `NodePool` = MachineSet + ClusterAutoscaler: pending pods clone a
  worker VM from the golden template and join it through the QEMU guest agent (no SSH, no state
  file); idle workers are drained and deleted.
- **Same toolchain as Shiftmox** — Zensical docs on GitHub Pages, lint / docs / release /
  auto-release / automerge / renovate / reviewdog workflows, plus `bundle` (EU builder).
- **Small and auditable** — the console and the autoscaler are two Go binaries using only the
  standard library.

## Quick start

```bash
# on the EU builder (or: Actions → bundle → Run workflow on your self-hosted runner)
SK8S_BUILD_COUNTRY=NL SK8S_SIGNING_KEY_FILE=~/sk8s-builder.key bundle/build.sh all
# an older Kubernetes line instead of the default 1.38: K8S_MINOR=1.37 (or 1.36) bundle/build.sh all

# on site
git clone https://github.com/jwklijnsma/sovereign-k8s && cd sovereign-k8s
$EDITOR inventory/hosts.yml group_vars/all/cluster.yml
./sk8s.sh bundle-import sk8s-bundle-<version>.tar
./sk8s.sh deploy
./sk8s.sh status
./sk8s.sh node-os ubuntu-26.04     # optional: the default of a new bundle
./sk8s.sh replace-nodes all        # later: every node again from a newer template (new OS version)
```

Requirements in short: Proxmox VE 8/9, a subnet with two VIPs and an address range for
autoscaled workers, DNS for `api.`, `*.apps.` and `registry.<cluster>.<domain>` (or let
sovereign-k8s write `/etc/hosts`), and an EU builder with Docker and `mmdebstrap`.

## What runs in the cluster

| Component | Version (bundle/versions.env) |
|---|---|
| Kubernetes (kubeadm, no kube-proxy) | v1.38.0<!-- renovate: datasource=github-tags depName=kubernetes/kubernetes --> |
| etcd / CoreDNS | v3.7.5<!-- renovate: datasource=github-tags depName=etcd-io/etcd --> / v1.15.0<!-- renovate: datasource=github-tags depName=coredns/coredns --> |
| containerd / runc / CNI plugins | v2.4.4<!-- renovate: datasource=github-tags depName=containerd/containerd --> / v1.6.1<!-- renovate: datasource=github-tags depName=opencontainers/runc --> / v1.10.0<!-- renovate: datasource=github-tags depName=containernetworking/plugins --> |
| kube-router (network, NetworkPolicy, service proxy) — default CNI | v2.12.1<!-- renovate: datasource=github-tags depName=cloudnativelabs/kube-router --> |
| Calico (optional CNI: eBPF/nftables/iptables, BGP, VXLAN/IPIP, WireGuard, LB IPAM) | v3.33.1<!-- renovate: datasource=github-tags depName=projectcalico/calico --> |
| Cilium (optional CNI: eBPF, kube-proxy replacement, WireGuard, Hubble, BGP, L2, LB IPAM) | v1.20.6<!-- renovate: datasource=github-tags depName=cilium/cilium --> |
| Flux (optional GitOps: source, kustomize, helm, notification controllers) | v2.10.2<!-- renovate: datasource=github-tags depName=fluxcd/flux2 --> |
| MetalLB (optional LoadBalancer addresses: layer 2 and BGP, native mode) | v0.16.2<!-- renovate: datasource=github-tags depName=metallb/metallb --> |
| Argo CD (optional GitOps: server with UI, repo-server, controllers; Valkey from Debian) | v3.6.7<!-- renovate: datasource=github-tags depName=argoproj/argo-cd --> |
| keepalived (API and apps VIPs, default) | Debian 13 package |
| kube-vip (alternative VIP provider, LoadBalancer) | v1.3.3<!-- renovate: datasource=github-tags depName=kube-vip/kube-vip --> |
| Traefik (routes) | v3.8.3<!-- renovate: datasource=github-tags depName=traefik/traefik --> |
| Dex (SSO) | v2.46.1<!-- renovate: datasource=github-tags depName=dexidp/dex --> |
| metrics-server / local-path-provisioner | v0.9.2<!-- renovate: datasource=github-tags depName=kubernetes-sigs/metrics-server --> / v0.0.39<!-- renovate: datasource=github-tags depName=rancher/local-path-provisioner --> |
| registry (CNCF distribution) / regctl | v3.1.5<!-- renovate: datasource=github-tags depName=distribution/distribution --> / v0.12.0<!-- renovate: datasource=github-tags depName=regclient/regclient --> |

The versions in this table follow `bundle/versions.env`: when Renovate bumps a component it
changes both in one PR (`tests/check_renovate.py` fails if they drift apart).

## Development

```bash
make test lint render bundle-test   # Go tests, linters, template rendering, signature round trip
make unit                           # unit tests: Go (coverage floors), console UI (Vitest), Python (pytest)
zensical serve                      # docs preview (pip install -r requirements-docs.txt)
```

Want to contribute? Start with [CONTRIBUTING.md](CONTRIBUTING.md): how to test, what CI runs, and
how the documentation is written.

License: Apache-2.0
