# Security runbook

Procedures for keys, credentials and incidents (ISO 27001 A.5.24–A.5.28, A.8.13, A.8.24; BIO2 under the
same control numbers). Every step runs from the repository on the deployment machine. Steps that change a
live cluster need the approval of the system owner, recorded in your change process.

## Where the secrets are

| Secret | File (state directory `.work/state/<cluster>/`) | Used by | Rotation |
|---|---|---|---|
| Services CA key | `pki/ca.key` (0600) | signs registry, router and Dex certificates | [below](#services-ca-and-leaf-certificates) |
| Registry and router certificates | `pki/registry.*`, `pki/apps.*` | registry, Traefik | renewed by `./sk8s.sh deploy` within 30 days of expiry |
| Break-glass admin kubeconfig | `kubeconfig` (0600) | emergencies only | [below](#break-glass-admin-kubeconfig) |
| First admin's password | `secrets/admin-password` (+ `.bcrypt`) | Dex local login | [below](#generated-passwords-and-keys) |
| Console OIDC client secret, session key | `secrets/console-client-secret`, `secrets/console-session-key` | console, Dex | [below](#generated-passwords-and-keys) |
| Proxmox autoscaler token | `secrets/proxmox-token-secret` | autoscaler | [below](#proxmox-autoscaler-token) |
| Secret encryption key | `secrets/etcd-encryption-key` | API servers | [below](#secret-encryption-key) |
| kubeadm certificate key | `secrets/kubeadm-certificate-key` | control-plane joins (2 h upload) | regenerated on the next join |
| VRRP password | `secrets/vrrp-password` | keepalived | delete the file, `./sk8s.sh deploy kubernetes` |
| Bundle signing key | builder only (`SK8S_SIGNING_KEY`) | `bundle/build.sh sign` | [below](#bundle-signing-key-compromise) |

**Backup:** every control-plane node takes a daily etcd snapshot (`sk8s-etcd-backup.timer`, kept 14 days in
`/var/backups/sk8s-etcd`, run one now with `systemctl start sk8s-etcd-backup`). Copy those snapshots off the
nodes, and back up the state directory encrypted (for example `tar | age -r <recipient>`). Without the state directory you cannot add nodes or decrypt the Secrets
in a restored etcd snapshot (the encryption key lives there). Test a restore at least once a year (A.8.13).

## Secret encryption key

New clusters encrypt Secrets from the start. On clusters installed earlier, `./sk8s.sh deploy kubernetes`
restarts each API server once (one node at a time), and then:

```sh
./sk8s.sh reencrypt-secrets      # rewrites every Secret with the active key
```

**Rotate** (yearly, or when a control-plane disk or the state directory may have leaked):

1. Add the new key *second* in `roles/kubeadm/templates/encryption-config.yaml.j2` (as `key2`), then deploy:
   every API server can now read both keys.
2. Move `key2` to the first position (`sk8s_encryption_key_name: key2`, new file `secrets/etcd-encryption-key`) and deploy.
3. `./sk8s.sh reencrypt-secrets`.
4. Remove `key1` and deploy.

The API servers reload the file by themselves (`--encryption-provider-config-automatic-reload`).

## Proxmox autoscaler token

```sh
rm .work/state/<cluster>/secrets/proxmox-token-secret
./sk8s.sh deploy addons        # removes the old token, creates a new one, updates the Secret
```

**Verify the scope** on a Proxmox node: `pveum user permissions sk8s-<cluster>@pve!autoscaler`. It must list
`/pool/sk8s-<cluster>`, `/storage/<storage>`, `/sdn/zones/localnetwork/<bridge>` and `/nodes`, and nothing on `/`.
With the token itself, `pvesh get /cluster/resources` must return only the cluster's own guests.

## Break-glass admin kubeconfig

Use it only when SSO is down. Every use shows up in the audit log as user `kubernetes-admin`. To rotate it,
on each control-plane node:

```sh
kubeadm certs renew admin.conf super-admin.conf
```

Then fetch it again with `./sk8s.sh deploy kubernetes`, and destroy old copies.

## Generated passwords and keys

Delete the file in `secrets/` and run `./sk8s.sh deploy addons`. A new value is generated and rolled out. For the
first admin's password, delete both `admin-password` and `admin-password.bcrypt`. Users are logged out of the
console when the session key changes.

## Services CA and leaf certificates

- `./sk8s.sh cert-expiry` shows when they expire. Leaf certificates (825 days) are renewed by `./sk8s.sh deploy`
  within 30 days of expiry.
- The CA is valid for 10 years. To replace it: make a new CA next to the old one, deploy the **two** CA
  certificates in the nodes' trust bundles, reissue the leaf certificates, deploy, and only then remove the old CA.
- Kubernetes' own certificates: `kubeadm certs check-expiration` on a control-plane node. kubeadm renews them on
  every upgrade, or run `kubeadm certs renew all` once a year.

## Bundle signing key compromise

1. Stop: do not import any bundle signed after the suspected moment.
2. On the builder: make a new key (`openssl genpkey -algorithm EC -pkeyopt ec_paramgen_curve:P-384`) and put it in
   the `SK8S_SIGNING_KEY` secret. Recommended: a GitHub Environment `bundle-signing` with required reviewers.
3. Commit the new `keys/sk8s-builder.pub` and remove the old one. Every site must update its `keys/` copy through
   a channel you trust (not the bundle itself).
4. Rebuild and sign a bundle, import it, and run `./sk8s.sh deploy`. Then compare the image digests in the registry
   with the new manifest.
5. Report the incident (BIO2: your CISO; NIS2 entities: within the legal deadlines).

## Incident: compromised node, workload or credential

| What | First steps |
|---|---|
| Suspicious pod or image | `kubectl cordon <node>`; save the pod's YAML and logs; check the audit log (`/var/log/kubernetes/audit/audit.log` on the control planes) for who created it; delete the pod; check the image digest against the bundle manifest |
| Compromised node | Cordon and drain it, then stop the VM in Proxmox (keep the disk for forensics). Remove it from the cluster, rotate the Proxmox token and the Secret encryption key (it is on control-plane nodes), and redeploy the node from the template |
| Proxmox host compromise | Treat the whole cluster as compromised: rebuild from a known-good bundle and an etcd backup from before the incident; rotate everything in the table above |
| Leaked user account | Disable it in the identity provider. Console sessions end when their token expires; for an immediate stop, rotate the console session key |

## Verify on a cluster

These checks need a running cluster. Run them only after approval.

```sh
# SEC-003: a debug container from another registry is denied
kubectl debug -n <project> <pod> --image=docker.io/library/busybox -- true   # expect: denied by sk8s-eu-registry-only-pods
# SEC-008: a Secret is encrypted in etcd (on a control-plane node)
ETCDCTL_API=3 etcdctl --cacert /etc/kubernetes/pki/etcd/ca.crt --cert /etc/kubernetes/pki/etcd/server.crt \
  --key /etc/kubernetes/pki/etcd/server.key get /registry/secrets/default/<name> | hexdump -C | head   # expect k8s:enc:secretbox:v1:key1
# SEC-009: audit log is written
sudo tail -1 /var/log/kubernetes/audit/audit.log | python3 -m json.tool
# SEC-002: the import instance is not running after a deploy
systemctl is-active sk8s-registry-import   # expect: inactive
# SEC-005: token scope (on a Proxmox node)
pveum user permissions 'sk8s-<cluster>@pve!autoscaler'
```
