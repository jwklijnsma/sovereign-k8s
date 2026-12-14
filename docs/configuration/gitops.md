# GitOps: Flux

Optional. With `gitops.provider: flux` the cluster follows a Git repository: what is in the
repository is applied, what you remove from it is deleted, and drift is put back.

```yaml
gitops:
  provider: flux               # none (default) | flux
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

## What is installed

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
| `provider` | `none` | `flux` installs Flux. |
| `flux.repository.url` | `""` | The repository to follow, `ssh://`, `https://` or `http://`. Empty: Flux is installed and you add sources yourself. |
| `flux.repository.branch` | `main` | Branch to follow. |
| `flux.repository.path` | `./clusters/lab` | Directory in the repository that is applied (plain YAML or a `kustomization.yaml`). |
| `flux.repository.interval` | `5m` | How often Flux looks for new commits. |
| `flux.repository.prune` | `true` | Delete objects that were removed from the repository. |
| `flux.repository.secret_ref` | `""` | Secret in `flux-system` with the credentials. |
| `flux.log_level` | `info` | `info`, `debug` or `error`, for all four controllers. |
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

## Credentials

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

## Day 2

```bash
kubectl -n flux-system get gitrepositories,kustomizations,helmreleases
kubectl -n flux-system describe kustomization cluster            # what was applied, or why not
kubectl -n flux-system annotate gitrepository cluster reconcile.fluxcd.io/requestedAt="$(date +%s)" --overwrite   # look now
kubectl -n flux-system patch kustomization cluster --type merge -p '{"spec":{"suspend":true}}'                    # pause
```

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
