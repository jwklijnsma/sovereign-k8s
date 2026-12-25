# Install a cluster

Install sovereign-k8s on Proxmox VE from a signed bundle. At the end you have a running cluster,
the console, and the admin login.

## Prerequisites

- Your site meets the [requirements](requirements.md): Proxmox VE, the addresses, and a machine
  that runs Ansible. This machine is the installer host.
- You have a bundle, `sk8s-bundle-<version>.tar`, built on your EU builder. See
  [Air-gap bundle](../install/bundle.md).
- You have the public key of that builder.

## Procedure

1. On the installer host, get the installer:

    ```bash
    git clone https://github.com/jwklijnsma/sovereign-k8s /root/sovereign-k8s
    cd /root/sovereign-k8s
    ```

    On a site without internet access, copy a checkout of the release instead.

2. Put the public key of your builder in `keys/sk8s-builder.pub`. The installer refuses a bundle
   that this key did not sign.

3. In `inventory/hosts.yml`, set your Proxmox host.

4. In `group_vars/all/cluster.yml`, set the cluster name, the network and the sizes. See
   [cluster.yml](../configuration/cluster.md).

5. Import the bundle:

    ```bash
    ./sk8s.sh bundle-import /media/usb/sk8s-bundle-<version>.tar
    ```

    The signature and every checksum are verified before anything is unpacked.

6. Deploy:

    ```bash
    ./sk8s.sh deploy
    ```

    This builds the template, the machines, the registry, Kubernetes and the platform. The last
    task prints how to log in:

    ```text
    Console:     https://console.apps.lab.example.eu  (log in as admin@example.eu)
    Password:    .work/state/lab/secrets/admin-password
    API:         https://api.lab.example.eu:6443
    kubeconfig:  .work/state/lab/kubeconfig  (break-glass admin, keep it safe)
    Trust this CA in your browser: .work/state/lab/pki/ca.crt
    ```

7. Add `.work/state/<cluster-name>/pki/ca.crt` to the trusted certificate authorities of your
   browser or operating system. Until you do, the browser warns that the certificate of the
   console is not trusted, because the cluster signs its own certificates.

## Verification

1. On the installer host, check the cluster:

    ```bash
    ./sk8s.sh status
    ```

    Every node is `Ready`.

2. Open the console address from the output and log in as the admin user. The **Overview** page
   shows the cluster version, and every cluster operator is available.

## Next steps

- Add your LDAP or Keycloak: [Identity and login](../configuration/identity.md)
- Give teams projects: [Projects and RBAC](../console/rbac.md)
- Tune the worker pool: [Autoscaling](../autoscaling/overview.md)
- If something did not work: [Troubleshooting](../troubleshooting.md)
