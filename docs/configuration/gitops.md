# GitOps: Flux or Argo CD

Optional. With `gitops.provider` the cluster follows a Git repository: what is in the repository
is applied, what you remove from it is deleted, and drift is put back. Pick one:

| | Flux | Argo CD |
|---|---|---|
| Works through | Kubernetes objects only (`GitRepository`, `Kustomization`, `HelmRelease`) | Web UI, CLI and objects (`Application`, `ApplicationSet`, `AppProject`) |
| Login | Kubernetes RBAC | The cluster's single sign-on (Dex), Argo CD roles |
| Sources | Git, Helm repositories, OCI, buckets | Git, Helm repositories, OCI |
| Renders | Kustomize, Helm (in-cluster releases) | Plain YAML, Kustomize, Helm (templated) |
| Footprint | four small controllers | server, repo-server, application controller, ApplicationSet and notifications controllers, Valkey |
| Builder | Go only | Go, plus Node.js for the web UI |

Both live in their own namespace (`flux-system`, `argocd`), both are watched by the `gitops`
ClusterOperator, and the console lists their objects under **GitOps**. This page first covers
Flux; [Argo CD](#argo-cd) follows.

```yaml
gitops:
  provider: flux               # none (default) | flux | argocd
  flux:
    repository:
      url: ssh://git@git.example.eu/platform/cluster.git
      branch: main
      path: ./clusters/lab
      interval: 5m
      prune: true
      secret_ref: cluster-git
    log_level: info
    resources: []
```

Run `./sk8s.sh deploy addons` after changing it.

## Flux: what is installed

Flux's source, kustomize, helm and notification controllers in the namespace `flux-system`,
with Flux's own RBAC and network policies. Like everything else they are compiled from source
on the EU builder: each controller at the version the pinned Flux release names, as a static
binary in an image from scratch (the kustomize-controller on the Debian base, with git, ssh
and gnupg). The install manifests are built from the controllers' own sources with kustomize;
at deploy time sovereign-k8s points the images at the cluster registry and applies them.

Not included: the image reflector and image automation controllers, source-watcher and the
`flux` CLI. `kubectl` and the console are enough to work with Flux's objects.

| Option | Default | What it does |
|---|---|---|
| `provider` | `none` | `flux` installs Flux, `argocd` Argo CD. |
| `flux.repository.url` | `""` | The repository to follow, `ssh://`, `https://` or `http://`. Empty: Flux is installed and you add sources yourself. |
| `flux.repository.branch` | `main` | Branch to follow. |
| `flux.repository.path` | `./clusters/lab` | Directory in the repository that is applied (plain YAML or a `kustomization.yaml`). |
| `flux.repository.interval` | `5m` | How often Flux looks for new commits. |
| `flux.repository.prune` | `true` | Delete objects that were removed from the repository. |
| `flux.repository.secret_ref` | `""` | Secret in `flux-system` with the credentials. |
| `flux.log_level` | `info` | `info`, `debug` or `error`, for all four controllers. |
| `flux.cross_namespace_refs` | `false` | `false`: a Kustomization, HelmRelease or Alert may only use sources of its own namespace, so one project cannot use another project's repository or credentials. `true` allows it. |
| `flux.remote_bases` | `false` | `false`: kustomize never fetches a base from a URL; everything comes from the sources you declared. |
| `flux.resources` | `[]` | More Flux objects, applied as-is: `GitRepository`, `Kustomization`, `HelmRepository`, `HelmRelease`, `Provider`, `Alert`, `Receiver`. |

With a `url`, sovereign-k8s creates a `GitRepository` and a `Kustomization`, both named
`cluster`, in `flux-system`.

## Air-gapped sites

The Git server (and any Helm repository) has to be reachable from the cluster network; Flux
does not need the internet. Two things to keep in mind:

- **Images**: the admission policy only admits images from the cluster registry. Manifests in
  your repository must use `registry.<cluster>.<domain>:5000/...` images, i.e. images that are
  in a bundle or that you pushed to the cluster registry yourself.
- **Your own CA**: put the CA of your Git server in the credentials Secret as `ca.crt`.

## Flux: credentials

Create the Secret yourself; it is not part of `cluster.yml`, so it stays out of Git:

```bash
# ssh: a deploy key and the server's host key
kubectl -n flux-system create secret generic cluster-git \
  --from-file=identity=./deploy-key --from-file=identity.pub=./deploy-key.pub \
  --from-file=known_hosts=./known_hosts

# https: a user and a token (and your CA)
kubectl -n flux-system create secret generic cluster-git \
  --from-literal=username=flux --from-literal=password="$TOKEN" --from-file=ca.crt=./ca.crt
```

The Secret can be made before the first deploy with Flux: the namespace is created by the
deploy, so run the deploy once, create the Secret, and Flux picks it up on its next try.

## Flux: day 2

```bash
kubectl -n flux-system get gitrepositories,kustomizations,helmreleases
kubectl -n flux-system describe kustomization cluster            # what was applied, or why not
kubectl -n flux-system annotate gitrepository cluster reconcile.fluxcd.io/requestedAt="$(date +%s)" --overwrite   # look now
kubectl -n flux-system patch kustomization cluster --type merge -p '{"spec":{"suspend":true}}'                    # pause
```

![Flux Kustomizations in the console](../assets/console-gitops.png)

The console lists Git repositories, Kustomizations, Helm repositories and Helm releases under
**GitOps**, each with its Ready state. The `gitops` ClusterOperator shows the health of the
four controllers.

!!! warning "What Flux may change"
    The `cluster` Kustomization runs as Flux's kustomize-controller, which is cluster-admin:
    whoever can push to the repository path can change anything in the cluster, including the
    platform itself. Protect the branch, and keep platform components (`sk8s-*` namespaces,
    `kube-system`) out of the repository: the installer and sk8s-operator own those and put
    their own version back.

Switching GitOps off again: set `provider: none` and delete the namespace
(`kubectl delete namespace flux-system`). Objects Flux applied stay as they are.

## Argo CD

```yaml
gitops:
  provider: argocd
  argocd:
    repository:
      url: https://git.example.eu/platform/cluster.git
      revision: main
      path: clusters/lab
      prune: true
      self_heal: true
    admins: []
    default_role: ""
    local_admin: false
    resources: []
```

After `./sk8s.sh deploy addons` the UI is at `https://argocd.apps.<cluster>.<domain>`.

### What is installed

Argo CD's own install manifest for the pinned tag, in the namespace `argocd`: the server (UI and
API), the repo-server, the application controller, the ApplicationSet and notifications
controllers and a cache. sovereign-k8s changes four things with a kustomize overlay:

- **Images** come from the cluster registry. Argo CD is one Go binary with the web UI embedded,
  built on the EU builder, on a Debian base with git, ssh and gpg. Its repo-server gets
  `kustomize` (built from source at the version Argo CD names) and the bundle's own `helm`. The
  cache is **Valkey** from Debian's packages instead of the Redis image.
- **Login** goes through the cluster's Dex, the same single sign-on as the console. Argo CD's
  own Dex stays switched off (its Deployment is scaled to zero).
- **TLS** ends at the router, with the cluster's wildcard certificate.
- **The route** `argocd.apps.<cluster>.<domain>`.

Not included: the HA manifests (several repo-servers, Redis HA), git-lfs, config management
plugins and the standalone `argocd` CLI download page (the CLI is the same binary as in the
image: `kubectl -n argocd exec deploy/argocd-server -- argocd ...`).

| Option | Default | What it does |
|---|---|---|
| `argocd.repository.url` | `""` | The repository to follow, `ssh://`, `https://` or `http://`. Empty: Argo CD is installed and you add Applications yourself. |
| `argocd.repository.revision` | `main` | Branch, tag or commit. |
| `argocd.repository.path` | `clusters/lab` | Directory in the repository: plain YAML, a `kustomization.yaml` or a Helm chart. |
| `argocd.repository.prune` | `true` | Delete objects that were removed from the repository. |
| `argocd.repository.self_heal` | `true` | Put back what was changed in the cluster. |
| `argocd.admins` | `[]` | E-mail addresses (or groups from your Dex connectors) with Argo CD's `admin` role. `identity.admin_email` always has it. |
| `argocd.default_role` | `""` | What everyone else who can log in gets: `""` for no access, or `readonly` to see every Application with its manifests. |
| `argocd.local_admin` | `false` | Argo CD's own `admin` user as a break-glass account; its password is in the Secret `argocd-initial-admin-secret`. |
| `argocd.resources` | `[]` | More Argo CD objects, applied as-is: `Application`, `ApplicationSet`, `AppProject`. |

With a `url`, sovereign-k8s creates an `Application` named `cluster` in the `default` project
with automated sync.

### Building it

Argo CD's web UI is a JavaScript build: the EU builder needs Node.js and corepack, and the build
downloads the UI's npm packages (pinned, with checksums, by Argo CD's lock file). That is the
one part of a bundle that is not compiled from a Git tag alone. Build with `SK8S_ARGOCD_UI=0`
to leave the UI out: Argo CD then works through its API, CLI and Kubernetes objects only, and
the console still lists Applications with their sync and health state.

### Credentials

A private repository needs a Secret in `argocd` with the label
`argocd.argoproj.io/secret-type: repository`. Create it yourself, so it stays out of Git:

```bash
kubectl -n argocd create secret generic cluster-git \
  --from-literal=type=git --from-literal=url=https://git.example.eu/platform/cluster.git \
  --from-literal=username=argocd --from-literal=password="$TOKEN"
kubectl -n argocd label secret cluster-git argocd.argoproj.io/secret-type=repository
```

For ssh use `sshPrivateKey` instead of `username`/`password` and add the server's host key to
the ConfigMap `argocd-ssh-known-hosts-cm`. The CA of your own Git server goes into
`argocd-tls-certs-cm` (key: the server's host name).

### Day 2

```bash
kubectl -n argocd get applications,applicationsets,appprojects
kubectl -n argocd describe application cluster        # sync status, health and the last error
kubectl -n argocd patch application cluster --type merge -p '{"operation":{"sync":{}}}'   # sync now
```

The air-gap notes for Flux hold here too: images in your manifests must come from the cluster
registry, and the Git server has to be reachable from the cluster.

!!! warning "What Argo CD may change"
    The application controller is cluster-admin, and the `default` project allows every
    repository and every namespace. Give teams their own `AppProject` with the repositories and
    namespaces they may use, keep `default_role` at `""`, and keep platform
    components (`sk8s-*` namespaces, `kube-system`, `argocd` itself) out of the repositories.

Switching from one provider to the other: set `provider`, run `./sk8s.sh deploy addons`, move
your sources over, then delete the old namespace (`flux-system` or `argocd`). The installer
never removes a provider by itself.
