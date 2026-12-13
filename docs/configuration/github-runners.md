# GitHub runners

sovereign-k8s can run self-hosted GitHub Actions runners that come and go with the job queue. It uses
[actions-runner-controller](https://github.com/actions/actions-runner-controller) (ARC) runner scale
sets, one per repository, with a docker-in-docker sidecar. Like everything else, they are compiled from
source on your EU builder.

```mermaid
flowchart LR
  GH[GitHub] -- job queued --> L[listener pod<br/>sk8s-arc]
  L -- scale up --> C[ARC controller]
  C -- runner pod --> P{fits a node?}
  P -- no --> NP[NodePool runners<br/>clones a VM]
  P -- yes --> R[runner + dind<br/>sk8s-runners]
  NP --> R
  R & L & C -- CONNECT --> E[sk8s-egress<br/>allowlist proxy]
  E --> GH
```

1. A **listener** pod per scale set long-polls GitHub for queued jobs. GitHub never calls into the cluster.
2. The **ARC controller** creates one ephemeral runner pod per job (at most `max_runners`). Each pod
   registers just in time and is deleted when its job ends.
3. Runner pods only fit on the **runner VMs** (NodePool `runners`, tainted `sk8s.io/runners`). When
   none is free, the [autoscaler](../autoscaling/overview.md) clones one from the golden template. Idle
   runner VMs are drained and deleted, so the pool goes back to zero.
4. Everything that talks to GitHub goes through **sk8s-egress**. It only lets connections through to
   host names on its allowlist, and it logs every decision.

## What it changes about "offline"

Everything else in sovereign-k8s works without internet access. Runners can't: they must reach GitHub.
So the feature is off by default, and when it is on:

- only the namespaces `sk8s-runners` and `sk8s-arc` may use the proxy (NetworkPolicy), and runner pods
  can reach nothing but DNS and the proxy;
- the proxy only tunnels to allowed **host names**: no IP addresses, only allowed ports (443 by
  default), and it refuses names that resolve to private, loopback or link-local addresses;
- images still come only from the cluster registry: the admission policy covers runner, listener and
  dind pods like every other pod. Images that `docker` pulls *inside* a job's dind sidecar come from
  wherever the job says, through the proxy, so add those registries to `extra_allow` on purpose;
- the nodes themselves need a route out, or a parent proxy (`egress.upstream`).

## Set up

### 1. Create a GitHub App

A GitHub App registers the runners. Use an app rather than a personal access token: it is limited to the
repositories you install it on, its tokens are short-lived, and it has higher API rate limits.

On GitHub: **Settings → Developer settings → GitHub Apps → New GitHub App**

| Setting | Value |
|---|---|
| Homepage URL | your repository or site (required, not used) |
| Webhook | off (the listeners poll; nothing calls into the cluster) |
| Repository permissions | **Administration: Read and write**, Metadata: Read-only |
| Where can this app be installed | Only on this account |

Create it, note the **App ID**, then **Generate a private key** (a `.pem` file downloads). **Install
App** on the repositories that should get runners, then note the **installation ID**: the number at the
end of the URL of the installation's settings page (`.../settings/installations/<id>`).

Put the key next to the cluster's other secrets, on the machine that runs the deploy:

```bash
install -m 0600 ~/Downloads/<app>.*.private-key.pem .work/state/<cluster>/secrets/github-app.pem
```

### 2. cluster.yml

```yaml
github_runners:
  enabled: true
  app_id: "123456"
  installation_id: "78901234"
  owner: your-github-user
  repositories: [sovereign-k8s, infra, website]
  scale_set_name: sk8s          # runs-on: sk8s
  max_runners: 5                # per repository
  egress:
    extra_allow:                # what your jobs download
      - registry-1.docker.io
      - auth.docker.io
      - production.cloudflare.docker.com
      - pypi.org
      - files.pythonhosted.org
      - proxy.golang.org
      - sum.golang.org
      - "*.debian.org"
    ports: [443, 80]            # 80 only for plain-http mirrors such as Debian's
```

All the settings, with their defaults, are in `group_vars/all/cluster.yml`.

### 3. Deploy

The runner images are in bundles built from this version on. Build a new bundle, then:

```bash
./sk8s.sh bundle-import sk8s-bundle-<version>.tar
./sk8s.sh deploy addons      # or the whole deploy the first time a runner VM template is needed
./sk8s.sh runners            # scale sets, listeners, runner pods
```

The runner VMs are cloned from the golden VM template. On an LXC-only cluster without autoscaled workers,
that template doesn't exist yet: run the whole deploy once (`./sk8s.sh deploy`).

### 4. Use them in workflows

```yaml
jobs:
  build:
    runs-on: sk8s
    steps:
      - uses: actions/checkout@v7
      - run: docker build -t example .
```

A scale set answers to its name and to any `labels` you add. GitHub only sends a job to a scale set
when *all* the job's `runs-on` labels match.

## Settings

| Setting | Default | |
|---|---|---|
| `min_runners` / `max_runners` | 0 / 5 | per repository; `min_runners` > 0 keeps runners (and a runner VM) warm |
| `runner.cpu`, `runner.memory`, `runner.memory_limit` | 1, 2Gi, 8Gi | the runner container |
| `dind.enabled` | true | `docker` in jobs. Off: no privileged containers, and the namespace becomes `restricted` |
| `dind.storage_driver`, `dind.mtu` | overlay2, 1450 | keep the MTU below the pod network's |
| `pool.enabled` | true | runner pods on their own VMs; off: they run on the fixed workers (see below) |
| `pool.min` / `pool.max`, `cores`, `memory_mib`, `disk` | 0 / 4, 8, 16384, 100G | size the VMs for `max_runners` pods at once |
| `pool.range_start` / `range_end` | | IP addresses for runner VMs, outside the other ranges |
| `pool.vmid_first` / `vmid_last` | vmid_base +40 .. +49 | |
| `egress.extra_allow` | [] | `host` or `*.domain` (subdomains only) |
| `egress.ports` | [443] | |
| `egress.upstream` | "" | parent proxy `host:port`, chained with CONNECT |

### Why the runners get their own VMs

The docker-in-docker sidecar is a **privileged** container: whatever a job runs can take over the node
it runs on. On a VM that is one disposable runner VM, which the autoscaler deletes when it's idle. On an
LXC node it is the Proxmox host itself. So `pool.enabled: true` (the default) keeps runner pods off every
other node, LXC or VM. Turn it off only on a cluster of VM workers you trust your workflows with.

## Operations

- **Proxy decisions:** `./sk8s.sh runners logs` shows every allowed and denied connection. A job that fails
  on a download usually shows `"msg":"denied","reason":"host not in the allowlist","host":"..."` here:
  add the host to `extra_allow` and run `./sk8s.sh deploy addons`.
- **Metrics:** sk8s-egress serves `/metrics` on port 8080 (`sk8s_egress_requests_total`,
  `sk8s_egress_host_requests_total`, `sk8s_egress_host_bytes_total`, `sk8s_egress_open_tunnels`).
- **Updates:** Renovate keeps ARC, the runner, Docker and buildx current in `bundle/versions.env`.
  GitHub stops sending jobs to runners that are too old, so ship a new bundle at least monthly.
- **Removing a repository:** delete it from `repositories`, then
  `kubectl -n sk8s-runners delete autoscalingrunnerset <name>`. ARC removes the scale set from GitHub.

## What's in the images

| Image | Built from |
|---|---|
| `actions/gha-runner-scale-set-controller` | ARC at `gha-runner-scale-set-<ARC_VERSION>`: `manager` and `ghalistener`, `FROM scratch` |
| `actions/runner` | the runner at `RUNNER_VERSION` (.NET, self-contained; the SDK in its `global.json` is downloaded once and checked against Microsoft's SHA-512), with Node.js (the version in its `externals.sh`) compiled from source, the docker CLI and buildx, on the Debian base |
| `docker/dind` | dockerd and docker-proxy (moby `docker-<DOCKER_VERSION>`, moby's own static build), containerd and runc from the bundle, on the Debian base |
| `sk8s/egress` | `cmd/sk8s-egress` from this repository: Go standard library only |

NuGet packages for the runner and Go modules come from their usual sources, as source for the build
on the EU builder.
