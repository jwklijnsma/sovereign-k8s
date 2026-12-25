# Repository layout

```text
sk8s.sh                     day-to-day commands
site.yml / destroy.yml      the playbooks
group_vars/all/cluster.yml  your cluster
inventory/hosts.yml         your Proxmox host
roles/                      preflight pki proxmox_access proxmox_template proxmox_lxc_host node_base proxmox_vms node_replace registry kubeadm addons
templates/vms.json.j2       machine list (VM or LXC each) from cluster.yml
deploy/crds/                CRDs: NodePool, ClusterVersion, ClusterOperator, CatalogSource, PackageManifest, Subscription, ClusterServiceVersion
deploy/catalog/              OperatorHub packages (filled in by bundle/build.sh)
bundle/                     the EU builder: build.sh, versions.env, os-templates.env (Renovate only), manifest.py, assert-eu-builder.sh
keys/                       your builder's public key
cmd/ internal/ web/         Go: sk8s-console, sk8s-autoscaler, sk8s-operator (standard library only)
console-ui/                 the console UI (React + PatternFly), built into web/static
tests/                      template rendering (default, Calico, Cilium, Flux, Argo CD, MetalLB, LXC), bundle signature round trip (Go tests live next to the code)
docs/ zensical.toml         this site (docs/dev and docs/contributing: for people who change sovereign-k8s)
CONTRIBUTING.md             how to contribute
tools/screenshots/          mock console backend and script for the screenshots in these docs
.github/workflows/          lint, unit-tests, docs, bundle (EU builder), release, renovate, automerge, reviewdog, govulncheck
```
