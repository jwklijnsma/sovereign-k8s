# Repository layout

```text
sk8s.sh                     day-to-day commands
site.yml / destroy.yml      the playbooks
group_vars/all/cluster.yml  your cluster
inventory/hosts.yml         your Proxmox host
roles/                      preflight pki proxmox_access proxmox_template node_base proxmox_vms registry kubeadm addons
templates/vms.json.j2       VM list from cluster.yml
deploy/crds/                NodePool CRD
bundle/                     the EU builder: build.sh, versions.env, manifest.py, assert-eu-builder.sh
keys/                       your builder's public key
cmd/ internal/ web/         Go: sk8s-console, sk8s-autoscaler (standard library only)
tests/                      template rendering, bundle signature round trip (Go tests live next to the code)
docs/ zensical.toml         this site
.github/workflows/          lint, docs, bundle (EU builder), deploy, release, renovate, automerge, reviewdog
```
