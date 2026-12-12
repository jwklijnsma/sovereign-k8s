# sovereign-k8s

**Kubernetes on Proxmox VE that runs fully offline and only runs software built in Europe.**
It comes with an OpenShift-style web console with projects and RBAC, and workers that scale
themselves like in [Shiftmox](https://jwklijnsma.github.io/shift-mox/).

```mermaid
flowchart LR
  subgraph EU["EU builder (your self-hosted runner, e.g. NL)"]
    S[Pinned upstream sources] --> B[build.sh: compile everything]
    B --> T[(signed bundle .tar)]
  end
  T -- USB / sneakernet / internal network --> I[sk8s.sh bundle-import<br/>verify signature + checksums]
  subgraph Site["Air-gapped site"]
    I --> A[Ansible] --> P[Proxmox VE]
    P --> R[Registry VM<br/>read-only]
    P --> C[Control plane x3]
    P --> W[Workers]
    AS[sk8s-autoscaler] -- Proxmox API --> P
    U((Users)) --> CO[Console + Dex] --> C
  end
```

## What you get

- **No internet needed after the bundle arrives.** OS image, Debian packages, Kubernetes
  binaries, every container image and the Ansible code are in one signed tar file.
- **Built in the EU, from source.** Every binary and image is compiled on your EU builder from
  the upstream tags pinned in `bundle/versions.env`. No pre-built release, no public image
  registry. The build refuses to run on GitHub-hosted runners or on a builder that doesn't
  declare an EU/EEA country. [How this is enforced](concepts/sovereignty.md)
- **OpenShift-like console.** Administrator and Developer perspectives, projects with
  self-service requests, a project template (quota, limits, network isolation), role bindings,
  pod logs, YAML editing, "+Add" image deployment with a route. [Console](console/overview.md)
- **Single sign-on and RBAC.** Dex as the cluster's OAuth server (local users, LDAP, your own
  Keycloak); the API server checks ID tokens itself. [Identity](configuration/identity.md)
- **Workers that come and go.** NodePools work like OpenShift MachineSets with the cluster
  autoscaler built in: scale from the console, or let pending pods add VMs and idle VMs go away.
  [Autoscaling](autoscaling/overview.md)

## In short

```bash
git clone https://github.com/jwklijnsma/sovereign-k8s && cd sovereign-k8s
$EDITOR group_vars/all/cluster.yml inventory/hosts.yml
./sk8s.sh bundle-import /media/usb/sk8s-bundle-2026.12.12-abc1234.tar
./sk8s.sh deploy
```

Start with [Requirements](getting-started/requirements.md).
