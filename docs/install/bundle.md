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
├── debs/                node packages and their dependencies (qemu-guest-agent, conntrack, ...)
├── images/              every container image (docker archive), built from source
└── os/                  the VM image (Debian genericcloud)
└── lxc/                 the root filesystem for LXC nodes (guest.type: lxc)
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
bundle/build.sh manifest && bundle/build.sh sign && bundle/build.sh pack
```

Versions are in `bundle/versions.env`; Renovate opens a PR when an upstream project releases.
Kubernetes and etcd minor upgrades are never merged automatically.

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
```

Upgrading Kubernetes itself on existing nodes (`kubeadm upgrade`) is a separate, deliberate step
and not automated yet. The same holds for the console's Update button below: it runs `./sk8s.sh deploy`.

## Update from the console

*Cluster Settings → Details* has an **Update** button, like OpenShift. The cluster cannot update
itself: that needs the Proxmox API, the bundle and SSH to the nodes, which only the installer
host has. So the button only sets `spec.desiredUpdate` on the ClusterVersion, and a small agent on
the installer host does the work:

```bash
./sk8s.sh update-agent install      # once, as root on the installer host (systemd service)
./sk8s.sh bundle-import sk8s-bundle-<new>.tar
```

The agent publishes the imported bundle to the cluster (ConfigMap `sk8s-system/sk8s-update`);
the console then shows **Update available**. A cluster-admin clicks **Update**, the agent runs
`./sk8s.sh deploy` and `./sk8s.sh reencrypt-secrets`, and the console shows the Ansible task it is
on. A failed update shows its error and the log path on the installer host; **Try again** retries it.

- Only the bundle in `.work/bundle` can be installed, the one `bundle-import` verified
  (signature and checksums). The console cannot point the agent at anything else.
- Only cluster-admins can patch the ClusterVersion, so only they can start an update.
- `./sk8s.sh deploy` takes a lock, so a manual deploy and the agent never run at the same time.
- `./sk8s.sh update-agent once` runs one check by hand; `update-agent remove` uninstalls it.
