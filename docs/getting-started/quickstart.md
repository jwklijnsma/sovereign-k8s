# Quick start

## 1. Get a bundle

On the EU builder (once per release; see [Air-gap bundle](../install/bundle.md)):

```bash
SK8S_BUILD_COUNTRY=NL SK8S_SIGNING_KEY_FILE=~/sk8s-builder.key bundle/build.sh all
# -> .work/build/sk8s-bundle-<version>.tar
```

or run **Actions → bundle → Run workflow** on your self-hosted runner.

## 2. Describe the cluster

```bash
git clone https://github.com/jwklijnsma/sovereign-k8s /root/sovereign-k8s
cd /root/sovereign-k8s
$EDITOR inventory/hosts.yml           # your Proxmox host
$EDITOR group_vars/all/cluster.yml    # names, network, sizes - see Configuration
```

`keys/sk8s-builder.pub` must hold your builder's public key.

## 3. Import and deploy

```bash
./sk8s.sh bundle-import /media/usb/sk8s-bundle-2026.12.12-abc1234.tar
./sk8s.sh deploy        # template, VMs, registry, Kubernetes, platform: about 25 minutes
./sk8s.sh status
```

The last task prints how to log in:

```text
Console:     https://console.apps.lab.example.eu  (log in as admin@example.eu)
Password:    .work/state/lab/secrets/admin-password
API:         https://api.lab.example.eu:6443
kubeconfig:  .work/state/lab/kubeconfig  (break-glass admin, keep it safe)
Trust this CA in your browser: .work/state/lab/pki/ca.crt
```

## 4. Next

- Add your LDAP or Keycloak: [Identity](../configuration/identity.md)
- Give teams projects: [Projects and RBAC](../console/rbac.md)
- Tune the worker pool: [Autoscaling](../autoscaling/overview.md)
