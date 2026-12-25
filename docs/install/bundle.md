# Air-gap bundle

A bundle is one tar file with everything a site needs:

```text
sk8s-bundle-<version>/
├── manifest.json        versions, image digests, sources, provenance (country, builder, commit)
├── SHA256SUMS           checksum of every file
├── SHA256SUMS.sig       openssl signature (ECDSA P-384) over SHA256SUMS
├── builder.pub          the builder's public key (informational - you pin your own copy)
├── bin/                 kubeadm kubelet kubectl containerd runc crictl registry regctl ...
├── cni/                 CNI plugins
├── sbom/                CycloneDX SBOMs: images/<name>, nodes, sources
├── debs/                node packages and their dependencies (qemu-guest-agent, conntrack, ...)
├── images/              every container image (docker archive), built from source
├── os/                  the VM image of the default node OS (Ubuntu 26.04 cloud image; others in node-os/)
├── lxc/                 the root filesystem for LXC nodes (guest.type: lxc)
└── node-os/<id>/        debs/ os/ lxc/ of every further node operating system (NODE_OS); rpms/ instead of debs/ and no lxc/ for fedora-coreos
```

`debs/`, `os/` and `lxc/` are those of the default node operating system. See
[Replace nodes](../reference/replace-nodes.md#which-operating-system) for more than one.

## SBOM

`sbom/` holds [CycloneDX](https://cyclonedx.org/) files, covered by the bundle signature: one per
container image, one for the node binaries and packages, and one with every upstream source tag and
commit. They are read from what was built (the module list in each Go binary, the Debian package
database of each image), with no third-party tool.

Not listed: JavaScript inside web UIs, C libraries linked into non-Go binaries, and the packages
already inside the OS images.

## Vulnerability report

With the repository variable `SK8S_OSV_SCAN=true`, the **bundle** workflow and a weekly
**bundle-scan** workflow list known vulnerabilities that have a fix, in the run summary. They never
fail a run. It is off by default because component names and versions are sent to
[api.osv.dev](https://osv.dev), which is hosted outside the EU. By hand:

```bash
python3 tools/osv_scan.py sk8s-bundle-<version>.tar
```

## One-time: the signing key

```bash
openssl genpkey -algorithm EC -pkeyopt ec_paramgen_curve:P-384 -out sk8s-builder.key
openssl pkey -in sk8s-builder.key -pubout > keys/sk8s-builder.pub   # commit this
```

Keep `sk8s-builder.key` secret: as the `SK8S_SIGNING_KEY` secret of the repository for the
workflow, or on the builder only.

## Build with the workflow

**Actions → bundle → Run workflow** (or automatically for each release tag). It runs on your
self-hosted runner labelled `projects`, which must have `SK8S_BUILD_COUNTRY` set. The bundle
stays on the runner in `/srv/sk8s-bundles` (`vars.SK8S_BUNDLE_DIR`). Set the repository variable
`SK8S_BUNDLE_PUBLISH=github-release` if you also want it attached to the GitHub release.

## Build by hand

```bash
export SK8S_BUILD_COUNTRY=NL SK8S_SIGNING_KEY_FILE=~/sk8s-builder.key
bundle/build.sh all
# or step by step:
bundle/build.sh toolchain && bundle/build.sh sources && bundle/build.sh binaries
bundle/build.sh base && bundle/build.sh images && bundle/build.sh debs && bundle/build.sh os
bundle/build.sh manifest && bundle/build.sh sbom && bundle/build.sh sign && bundle/build.sh pack
```

Versions are in `bundle/versions.env`; Renovate opens a PR when an upstream project releases.
Kubernetes and etcd minor upgrades are never merged automatically.

### Older Kubernetes lines (1.37 and 1.36)

`bundle/versions.env` is the default line (Kubernetes 1.38). To build a bundle with an older
Kubernetes minor, set `K8S_MINOR`:

```bash
K8S_MINOR=1.37 bundle/build.sh all     # Kubernetes v1.37.x
K8S_MINOR=1.36 bundle/build.sh all     # Kubernetes v1.36.x
```

The pins of a line (Kubernetes, etcd, CoreDNS and cri-tools: the minors kubeadm of that line is
released with) are in `bundle/k8s-lines/<minor>.env`; they are laid over `versions.env`, and the
manifest of the bundle records the result. The bundle is called
`sk8s-bundle-<date>-<commit>-k8s<minor>` so lines never overwrite each other. Renovate only
follows patch releases inside a line (`renovate.json`). In the GitHub workflow **bundle**, fill in
`k8s_minor` when you start it by hand. Everything else (CNI, addons, node OS) is the same for
every line. A new line is one more `bundle/k8s-lines/<minor>.env`.

A cluster moves between lines like between any two bundle versions, one minor at a time and
through `kubeadm upgrade` (see below); importing a bundle of an older line does not downgrade a
running cluster.

## Import on site

```bash
./sk8s.sh bundle-import sk8s-bundle-2026.12.12-abc1234.tar
./sk8s.sh bundle-info
```

The import checks the signature against **your** `keys/sk8s-builder.pub` and every checksum
before it unpacks into `.work/bundle`. The deploy's preflight checks them again, and also that
the bundle was built in an EU/EEA country.

## A new bundle on a running cluster

```bash
./sk8s.sh bundle-import sk8s-bundle-<new>.tar
./sk8s.sh deploy registry          # imports the new images (the registry is read-only otherwise)
./sk8s.sh rebuild-template         # new node software for new and autoscaled workers
./sk8s.sh deploy addons            # new platform versions
./sk8s.sh replace-nodes all        # optional: the existing nodes on the new template, one at a time
```

The last step is how the nodes get a newer operating system; see
[Replace nodes](../reference/replace-nodes.md).

Upgrading Kubernetes itself on existing nodes (`kubeadm upgrade`) is a separate, deliberate step
and not automated yet. The same holds for the console's Update button below: it runs `./sk8s.sh deploy`.

## Update from the console

*Cluster Settings → Details* has **Upload bundle** and **Update**, like OpenShift. Updates run
**inside the cluster** (`sk8s-updater` in `sk8s-system`); nobody needs a shell on a Proxmox
host for them.

```mermaid
flowchart LR
  B[EU builder] -- "bundle/push.sh<br/>(upload-only token)" --> U
  C[Console: Upload bundle] -- "user's token" --> U[sk8s-updater<br/>verifies signature]
  U -- "signed files<br/>(read-only)" --> R[Registry VM<br/>verifies again, imports]
  A[Console: Update] -- "ClusterVersion<br/>spec.desiredUpdate" --> U
  U -- "Ansible via Kubernetes API<br/>(node-shell pods, no SSH)" --> N[Nodes]
```

1. **Get a bundle in.** Either a cluster-admin clicks **Upload bundle** and picks the
   `sk8s-bundle-*.tar`, or the EU builder pushes it after a build:

   ```bash
   SK8S_UPDATES_URL=https://updates.apps.<cluster>.<domain> \
   SK8S_PUSH_TOKEN=~/sk8s-push.token SK8S_CA_FILE=~/sk8s-ca.crt \
     bundle/push.sh .work/build/sk8s-bundle-<version>.tar
   ```

   The token comes from `./sk8s.sh pusher-token` (once, on the installer host). It can upload
   bundles and nothing else (`create bundles.update.sk8s.io`).
2. The updater verifies the bundle like `bundle-import` does (ECDSA P-384 signature of the
   builder key, every checksum, no links or paths outside the bundle) before it keeps it. A
   refused bundle is deleted; the console shows why.
3. The registry VM pulls the signed image archives from the updater every minute, checks the
   signature **with its own copy of the builder key** and every checksum, and imports them with
   the quarantine + digest check. The cluster never gets write access to the registry.
4. A cluster-admin clicks **Update**. The updater runs the installer **from the bundle**
   (`installer.tar`, the code that built it) with `--tags kubernetes,addons`. Ansible reaches
   the nodes through the Kubernetes API: one short-lived privileged pod per node in
   `sk8s-node-shell` (kubectl exec + nsenter). There is no SSH key in the cluster.
5. Then it re-encrypts the Secrets, saves the installer state (PKI, generated secrets; never the
   SSH key) in `sk8s-system/sk8s-installer-state`, and updates itself.

### Automatic updates

Turn on **Update automatically** in *Cluster Settings → Details* (ClusterVersion
`spec.autoUpdate.enabled: true`) and step 4 happens by itself: as soon as the updater has
verified a bundle, it installs it, one node at a time, at any hour.

- Every bundle is tried **once**. If it fails, the console shows why and nothing retries until a
  cluster-admin clicks **Update** (**Try again**).
- A bundle whose build date is **older than the running release** is never installed
  automatically. A version the updater cannot read is not installed either.
- Clicking **Update** yourself always wins over the automatic path.
- Together with the EU builder pushing every new bundle (`bundle/push.sh`, a CI job that you run
  on your own runner), a release goes from merged pull request to running cluster without a
  person. Keep that job and its token with your site configuration, not in this repository.

```bash
kubectl patch clusterversion version --type merge -p '{"spec":{"autoUpdate":{"enabled":true}}}'
```

The updater and the registry VM reach each other by address, not only by name: the updater
pod gets the registry's IP as a host alias, the registry VM gets the apps VIP with
`curl --resolve`. A DNS wildcard for your domain (one record for `*.<domain>` pointing at a
reverse proxy, say) therefore cannot send them elsewhere. For people and the EU builder, give
the cluster names real DNS records (`api.`, `*.apps.` and `registry.<cluster>.<domain>`).

What still needs the installer host (root on Proxmox): the first deploy, new or rebuilt
templates (`./sk8s.sh rebuild-template`), replacing control-plane nodes, Proxmox users and
pools. PKI renewals made in the cluster are in the `sk8s-installer-state` Secret;
`./sk8s.sh state-pull` brings them to the installer host (the agent and `replace-node` do
that themselves). Import the bundle the cluster runs on the installer host as well before
machine work there.

The first `./sk8s.sh deploy` with this release installs the updater and writes its config and
state into the cluster. The host agent (`./sk8s.sh update-agent`) then leaves the updates to
the updater. It is still what builds a new node template and replaces control-plane nodes
when the console asks ([Replace nodes](../reference/replace-nodes.md)); without it those two
are done by hand on the installer host.
