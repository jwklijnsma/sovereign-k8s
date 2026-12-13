# Repository layout

```text
sk8s.sh                     day-to-day commands
site.yml / destroy.yml      the playbooks
group_vars/all/cluster.yml  your cluster
inventory/hosts.yml         your Proxmox host
roles/                      preflight pki proxmox_access proxmox_template proxmox_lxc_host node_base proxmox_vms registry kubeadm addons
templates/vms.json.j2       machine list (VM or LXC each) from cluster.yml
deploy/crds/                NodePool CRD
bundle/                     the EU builder: build.sh, versions.env, manifest.py, assert-eu-builder.sh
keys/                       your builder's public key
cmd/ internal/ web/         Go: sk8s-console, sk8s-autoscaler, sk8s-egress (standard library only)
tests/                      template rendering (default, Calico, LXC), bundle signature round trip (Go tests live next to the code)
docs/ zensical.toml         this site
.github/workflows/          lint, docs, bundle (EU builder), deploy, release, renovate, automerge, reviewdog
```
