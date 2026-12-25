# Security review

**Scope:** the whole repository at the start of this review: branch `secops-review-plan`, commit
`d674562`, which is `main` at `7b2df3b` plus `plan.md`. That covers the bundle builder and import,
the Ansible roles and templates, the Go services (console, autoscaler), the console UI, the CRDs
and the GitHub workflows.
**Method:** a source review against `plan.md` (OBS-01 to OBS-13), checked file by file, with every
fix covered by an automated test. No live Proxmox or Kubernetes was scanned or changed.
**Not in scope:** the operator work of PR #35, which was not merged at the time. It is on `main` now,
as is the in-cluster updater; neither has been reviewed here (see SK8S-SEC-021).

Severity: **P0** critical, **P1** high, **P2** medium, **P3** low (definitions in `plan.md`).
Status: **Fixed** (in this change, with a test), **Accepted** (residual risk, documented),
**Open** (recommended, not done here).

## Summary

| ID | Finding | Sev | Status |
|---|---|---|---|
| SK8S-SEC-001 | Bundle archive extracted before its signature was checked | P1 | Fixed |
| SK8S-SEC-002 | Writable registry importer could stay running after a failed deploy; a wrong-digest image could keep its tag | P1 | Fixed |
| SK8S-SEC-003 | `kubectl debug` (pods/ephemeralcontainers) not covered by the registry-only admission policy | P2 | Fixed |
| SK8S-SEC-004 | Autoscaler skipped TLS verification of the Proxmox API by default | P1 | Fixed |
| SK8S-SEC-005 | Autoscaler token without privilege separation, with VM rights on `/` (the whole Proxmox cluster) | P1 | Fixed |
| SK8S-SEC-006 | Privileged LXC nodes selectable without an explicit acknowledgement | P1 | Fixed |
| SK8S-SEC-007 | SSH host key checking switched off globally and for template builders | P1 | Fixed |
| SK8S-SEC-008 | Kubernetes Secrets stored unencrypted in etcd | P1 | Fixed |
| SK8S-SEC-009 | No Kubernetes API audit log | P1 | Fixed |
| SK8S-SEC-010 | VRRP password is 8 characters | P3 | Accepted |
| SK8S-SEC-011 | Services CA (10 years) has no rotation procedure | P2 | Fixed (runbook) |
| SK8S-SEC-012 | Workload security contexts not regression-tested | P3 | Fixed (test) |
| SK8S-SEC-013 | GitHub Actions referenced by mutable tags | P2 | Fixed |
| SK8S-SEC-014 | No dependency vulnerability or secret scanning in CI | P2 | Fixed |
| SK8S-SEC-015 | Project namespaces allow all egress | P2 | Accepted (documented) |
| SK8S-SEC-016 | Controller manager and scheduler bind to 0.0.0.0 | P3 | Accepted |
| SK8S-SEC-017 | metrics-server APIService uses `insecureSkipTLSVerify` | P3 | Open |
| SK8S-SEC-018 | Bundle signing key is a repository secret without environment protection | P2 | Open (operator action) |
| SK8S-SEC-019 | Build country is a signed claim, not independent proof | P3 | Accepted (documented) |
| SK8S-SEC-020 | No SBOM in the bundle | P2 | Fixed |
| SK8S-SEC-021 | sk8s-operator and sk8s-updater are bound to cluster-admin | P2 | Open |
| SK8S-SEC-022 | Kubelet hardening relied on kubeadm defaults | P3 | Fixed |
| SK8S-SEC-023 | Join tokens are passed as command-line arguments on nodes | P3 | Accepted |
| SK8S-SEC-026 | Template VM/LXC created outside the cluster pool: with the pool-scoped token the autoscaler could not clone it on a fresh install | P1 (functional) | Fixed |
| SK8S-SEC-027 | Pool migration missed autoscaled VMs in a custom VMID range (`autoscale.vmid_first/last`) | P2 | Fixed |
| SK8S-SEC-028 | `bundle/build.sh pack` could store hard links, which the new import refuses | P2 | Fixed |
| SK8S-SEC-029 | No etcd backups at all | P1 | Fixed |
| SK8S-SEC-025 | Console used js-yaml 4.1.0 (prototype pollution and DoS in merge keys, GHSA-mh29-5h37-fv8m) | P2 | Fixed |
| SK8S-SEC-024 | CI tested and released with the Go 1.24 standard library (31 known vulnerabilities); the bundle ships Go 1.27.5 | P2 | Fixed |

## Findings

### SK8S-SEC-001: Bundle extracted before verification (OBS-07, OBS-11)

- **Evidence:** `sk8s.sh` `bundle-import` ran `tar -xf "$f" -C "$tmp"` and verified `SHA256SUMS.sig` only afterwards.
- **Attack path:** someone who can hand the operator a crafted `.tar` (transport media, a mirror) gets tar to write links,
  traversal paths or a large tree before any trust check.
- **Impact:** integrity of the deployment workstation. The trust root of the whole supply chain sits here.
- **Fix:** `bundle/verify-import.py` lists the archive without extracting it. It refuses absolute paths, `..`,
  links, devices, duplicate names and stray top-level directories. It then verifies the signature over
  `SHA256SUMS` from memory, streams every member into a fresh 0700 staging directory while hashing it,
  and refuses unsigned, missing or modified files. Last, it checks the schema of `manifest.json` and that
  every image file it names is signed. The new bundle replaces the old one only if every check passes, and
  the previous bundle is kept as `.work/bundle.prev`.
- **Tests:** `tests/bundle-roundtrip.sh` checks traversal, an absolute path, a symlink, a hard link, a duplicate
  entry, an unsigned extra file, a missing signed file, two top-level directories, a tampered file and a
  foreign key. All are refused, nothing is written outside staging, and the last good bundle stays.
- **Compatibility:** same command and same bundle format.
- **Rollback:** revert the commit.

### SK8S-SEC-002: Registry import path (OBS-08, OBS-12)

- **Evidence:** `roles/registry/tasks/main.yml` started `sk8s-registry-import` and stopped it in a later task. If
  any step failed in between, the writable instance kept running. `files/import-image.sh` tagged the image
  first and checked its digest afterwards, and `regctl tag delete ... || true` could leave a wrong image
  tagged.
- **Fix:**
  - **Always stopped:** the import runs in a `block` whose `always:` section stops the instance.
  - **Sandboxed unit:** `RuntimeMaxSec` (default 2 h), `IPAddressAllow=localhost`, `IPAddressDeny=any`,
    `ProtectSystem=strict` and `NoNewPrivileges`.
  - **Quarantine:** images are imported under a quarantine tag. The real tag is only set after the digest
    matches the signed manifest. An image with no digest is refused.
- **Tests:** `tests/check_security.py` checks the unit, the loopback bind, the order of the `always:` section,
  and that the serving instance is read-only with TLS.

### SK8S-SEC-003: Ephemeral containers bypassed the registry policy (OBS-09, OBS-13)

- **Evidence:** `roles/addons/templates/05-image-policy.yaml.j2` matched the resource `pods` only. `kubectl debug`
  writes to the subresource `pods/ephemeralcontainers`.
- **Attack path:** anyone allowed to debug pods (project `edit`/`admin`) could name an image from another registry
  without admission noticing. The impact is limited because containerd on every node sends *every* registry to
  the cluster registry (`hosts-default.toml`), so the pull still only finds images from signed bundles. That
  is why this is P2 rather than P1. The admission layer is still meant to hold on its own.
- **Fix:** `pods/ephemeralcontainers` is now matched. The CEL rule already checks `ephemeralContainers`.
  The policies stay fail-closed with `validationActions: [Deny]`. Matching is on the exact prefix
  `<registry>/`, so lookalike hosts, other ports and different case are all refused.
- **Tests:** `tests/check_security.py`. A live test (`kubectl debug --image=docker.io/busybox` must be denied) is in
  [the runbook](runbook.md#verify-on-a-cluster).

### SK8S-SEC-004: Proxmox API TLS not verified (OBS-02)

- **Evidence:** `group_vars/all/cluster.yml` had `api_insecure: true`. It reached the autoscaler as `PVE_INSECURE`,
  and `kube.Transport` then set `InsecureSkipVerify`.
- **Attack path:** anyone on the path between the cluster and Proxmox reads the autoscaler's API token, then has its
  Proxmox rights (see SEC-005).
- **Fix:**
  - **Trust from the cluster CA:** the installer fetches the Proxmox cluster CA (`/etc/pve/pve-root-ca.pem`) or
    takes `proxmox.api_ca_file`, and mounts it into the autoscaler. `pve.Transport` trusts the system roots
    plus that CA.
  - **Secure default:** `api_insecure` is now `false`. Preflight refuses `true` unless
    `proxmox.allow_insecure_tls: true` is set as well, and it prints a warning.
- **Tests:** `internal/pve/tls_test.go` (untrusted certificate refused, CA accepted, empty CA file refused) and
  `tests/check_security.py`.
- **Compatibility / migration:** `api_url` must use a name or IP that is in the Proxmox node certificate (the
  default Proxmox certificate includes the node's hostname and IPs).

### SK8S-SEC-005: Autoscaler token rights on `/` (OBS-03)

- **Evidence:** `roles/proxmox_access/tasks/main.yml` created the token with `--privsep 0` and granted
  `SK8SAutoscaler` on `/`. That role includes VM.Config.*, VM.PowerMgmt and, on PVE 9,
  `VM.GuestAgent.Unrestricted`, which means command execution in every VM of the Proxmox cluster.
- **Fix:**
  - **One pool:** every guest of the cluster now lives in a Proxmox pool (`proxmox.pool`, default
    `sk8s-<cluster>`), and existing guests in the cluster's VMID range are added to it.
  - **Two roles:** `SK8SAutoscaler` (VM rights) is granted only on `/pool/<pool>`. `SK8SAutoscalerInfra`
    (Datastore.AllocateSpace/Audit, SDN.Use, Sys.Audit) is granted only on the VM storage, the bridge and `/nodes`.
  - **Separate token:** the token is privilege-separated (`--privsep 1`; existing tokens are switched over) and
    has its own copies of those ACLs. The old grant on `/` is removed.
- **Residual:** `VM.GuestAgent.Unrestricted` is still needed to run `kubeadm join` in a new VM. It now applies to the
  cluster's own guests only. Accepted.
- **Tests:** `tests/check_security.py` (no grant on `/`, privsep 1, NodePools carry the pool). The live check is in the runbook.

### SK8S-SEC-006: LXC nodes without an explicit decision (OBS-01)

- **Evidence:** privileged, unconfined containers with all capabilities (`roles/proxmox_template/tasks/lxc_config.yml`),
  as documented in `docs/configuration/guests.md`. Any `guest.type: lxc` was accepted silently.
- **Fix:** preflight refuses LXC nodes unless `guest.accept_shared_kernel: true` is set, and prints a warning when
  it is. VM stays the default. The isolation itself is unchanged and is documented as a shared-kernel trust domain.
- **Residual:** an escape from a pod on an LXC node compromises the Proxmox host. Accepted only by setting that flag.
- **Migration:** existing LXC clusters (for example a home lab) must add `guest.accept_shared_kernel: true`.

### SK8S-SEC-007: SSH host keys not verified (OBS-04)

- **Evidence:** `ansible.cfg` had `host_key_checking = False`, and the template builders used
  `StrictHostKeyChecking=no` with `UserKnownHostsFile=/dev/null`.
- **Fix:** host key checking is on, with `StrictHostKeyChecking=accept-new` (trust on first use; a changed key
  stops the run). Template builders get their own known-hosts file, which is cleared only at the start of each
  template build.
- **Tests:** `tests/check_security.py` (no bypass anywhere in roles or `site.yml`).

### SK8S-SEC-008: Secrets not encrypted at rest

- **Evidence:** no `--encryption-provider-config` in `roles/kubeadm/templates/kubeadm-init.yaml.j2`.
- **Fix:**
  - **Encryption:** Secrets are encrypted with `secretbox`, using a 32-byte key generated in preflight
    (`secrets/etcd-encryption-key`). `identity` stays as the second provider so older data can still be read.
  - **Existing clusters:** each API server is regenerated one at a time (`roles/kubeadm/tasks/harden.yml`, `throttle: 1`).
  - **Old Secrets:** `./sk8s.sh reencrypt-secrets` rewrites Secrets that were stored before.
- **Tests:** `tests/check_security.py` (provider order, key length, API server flag).
- **Approval:** applying this to a running cluster restarts each API server once.

### SK8S-SEC-009: No API audit trail

- **Fix:** an audit policy (`roles/kubeadm/templates/audit-policy.yaml.j2`):
  - **Never contents:** Secrets, ConfigMaps and tokens are logged at Metadata level only.
  - **Full request:** changes to RBAC, admission, CRDs, certificates, namespaces, exec/attach/port-forward/debug and nodes.
  - **Metadata:** everything else.
  - **Storage:** JSON logs in `/var/log/kubernetes/audit`, kept 180 days by default (`kubernetes.audit.*`).
- **Tests:** `tests/check_security.py` (flags, retention of at least 90 days, Secret contents never logged).

### SK8S-SEC-010: VRRP password length (OBS-05). Accepted

keepalived's `auth_type PASS` uses at most 8 characters, and VRRP authentication is not cryptographic in any
case. The control that matters is that VRRP runs by unicast between the known node addresses
(`vip.keepalived.unicast: true`, the default), on the cluster network. Documented in the threat model.

### SK8S-SEC-011: Services CA lifecycle (OBS-06)

The 10-year EC P-384 CA key stays in the state directory on the deployment machine (mode 0600). It is never
copied to nodes or into the bundle. Expiry monitoring and a step-by-step rotation are in the
[runbook](runbook.md#services-ca-and-leaf-certificates).

### SK8S-SEC-012: Workload security contexts

Console, autoscaler and Dex run as non-root, with `allowPrivilegeEscalation: false` and all capabilities
dropped. `tests/check_security.py` now fails if that changes. New projects get Pod Security `restricted`,
a quota, limits and ingress isolation (`internal/console/projects.go`, `roles/addons/vars/main.yml`).

### SK8S-SEC-013: Mutable action tags

Every action is now pinned to a full commit SHA, with the tag in a comment. Renovate keeps the pins current
(`helpers:pinGitHubActionDigests`), and `tests/check_security.py` fails on an unpinned action. The bundle signing
job only runs on tags or by hand, never on pull requests. `auto-release.yml` uses `pull_request_target` but checks
out `main` only.

### SK8S-SEC-014: No vulnerability or secret scanning

A new `security` job in `lint.yml` runs govulncheck (pinned to v1.11.0), `npm audit` (high and critical) and
gitleaks (pinned; `.gitleaks.toml` exempts the test fixtures).

### SK8S-SEC-015: Open egress in projects. Accepted

Project namespaces isolate ingress (same project and the router). Egress is open within the cluster network:
the cluster has no internet egress by design (air gap), and a default-deny egress would break most apps.
Teams that need egress isolation add a NetworkPolicy per project. Documented in the threat model.

### SK8S-SEC-016: Control-plane metrics bind addresses. Accepted

The controller manager and scheduler listen on 0.0.0.0:10257 and 10259 for metrics. Those ports need
authentication and authorization (kubeadm defaults), and profiling is off.

### SK8S-SEC-017: metrics-server APIService. Open

`insecureSkipTLSVerify: true` is the upstream default. The fix is a serving certificate from the services CA
and a `caBundle` on the APIService. It is low impact (the API server talks to a service on the pod network)
and left for a follow-up.

### SK8S-SEC-018: Signing key custody. Open, operator action

`SK8S_SIGNING_KEY` is a repository secret. Move it to a GitHub Environment `bundle-signing` with required
reviewers, and ideally to a hardware token on the builder. See the [runbook](runbook.md#bundle-signing-key-compromise).

### SK8S-SEC-019: Build country

`SK8S_BUILD_COUNTRY` is declared by the builder and then signed. It proves who signed the bundle, not where it
was built. This is stated in [the sovereignty docs](../concepts/sovereignty.md) and in the threat model.

### SK8S-SEC-020: SBOM. Fixed

`bundle/build.sh sbom` (`bundle/sbom.py`) writes CycloneDX files into `sbom/`: per image, for the node
binaries and packages, and for the upstream sources. They are signed with the rest of the bundle.
JavaScript in web UIs and packages inside the OS images are not listed yet. Test: `tests/unit/test_sbom.py`.

### SK8S-SEC-021: operator and updater are cluster-admin. Open

- **Evidence:** `roles/addons/templates/55-operator.yaml.j2` and `57-updater.yaml.j2` each bind their
  ServiceAccount in `sk8s-system` to the `cluster-admin` ClusterRole. Both are deployed by default.
- **Why:** like OpenShift's CVO and OLM, the operator applies arbitrary platform and operator manifests,
  including their ClusterRoles. The updater runs the installer from a signed bundle.
- **Impact:** whoever takes over either pod, or can create pods with its ServiceAccount in `sk8s-system`,
  controls the cluster.
- **Recommendation:** review both. For the operator, consider a narrower ClusterRole plus `escalate`/`bind`
  on the roles it creates. The updater can be switched off with `sk8s_updater: false`.

### SK8S-SEC-022: Kubelet configuration

The kubeadm defaults are now written down explicitly: anonymous auth off, Webhook authorization, read-only port 0,
TLS 1.2 minimum. Tested.

### SK8S-SEC-023: Join tokens on command lines. Accepted

`kubeadm token create --ttl 30m` tokens appear briefly in the process list of the joining node. They are
short-lived, single-purpose, and `no_log` keeps them out of Ansible output.

### SK8S-SEC-024: CI used another Go than the bundle

- **Evidence:** `go.mod` says `go 1.24`, and `setup-go` with `go-version-file` installed Go 1.24.13. govulncheck
  found 31 standard-library vulnerabilities that the code reaches. The bundle builds with `GO_VERSION=1.27.5`,
  so the shipped binaries were not affected, but CI was testing a different standard library from the one that ships.
- **Fix:**
  - **Same toolchain:** `go.mod` gets `toolchain go1.27.5`, and govulncheck runs with the bundle's `GO_VERSION`.
  - **Moving together:** Renovate updates both in one PR, and `tests/check_security.py` fails if they differ.

### SK8S-SEC-025: js-yaml in the console

- **Evidence:** found by the new `npm audit` step. js-yaml 4.0.0–4.3.1 has prototype pollution through merge keys
  (`<<`) and quadratic CPU use (GHSA-mh29-5h37-fv8m and four related advisories). The console parses YAML that
  users paste (Import YAML, the YAML tab).
- **Impact:** limited. Parsing happens in the user's own browser, on YAML the user pastes. A crafted manifest shared
  with an admin could still pollute prototypes in the console page.
- **Fix:** js-yaml 4.3.3, and `web/static` rebuilt. `npm audit --audit-level=high` in CI keeps it that way.

## Second review (self-review of this PR)

A second pass over the changes above found four more problems, now fixed and tested in `tests/check_security.py`:

- **SEC-026:** `qm create` / `pct create` of the templates did not pass `--pool`. On a fresh install the template sat
  outside the pool, the token had no `VM.Clone` on it, and autoscaling would have broken. Both templates are now
  created in the pool.
- **SEC-027:** existing autoscaled VMs are only moved into the pool if they fall in the fixed VMID block. Clusters
  with their own `autoscale.vmid_first/last` (such as a home cluster on 4300–4399) would have left them outside,
  where the autoscaler could no longer see or delete them. The autoscale range is now included.
- **SEC-028:** `tar` stores files that share an inode as hard links. The pack step now uses `--hard-dereference`.
- **SEC-029:** there was no etcd backup anywhere (A.8.13). A systemd timer on every control plane now takes a
  daily `etcdctl snapshot` inside the etcd pod, with a SHA-256 file and 14 days kept in `/var/backups/sk8s-etcd`
  (0700) (`backup.*` in `cluster.yml`). Copying the snapshots off the nodes remains your backup tooling's job.

## Third review: Cilium, Flux, Argo CD

A review of what was added after the reviews above: Cilium as a pod network, and Flux and Argo CD as GitOps
providers. It covers their installer tasks, templates and bundle build steps; the rest of the platform was not
reviewed again.

### SK8S-SEC-032: Flux could use sources across namespaces and fetch remote bases

Flux was installed with its upstream defaults: a `Kustomization` or `HelmRelease` in one project could name a
`GitRepository` (and so its credentials) of another, and kustomize could fetch a base straight from a URL, past the
sources that were declared (A.8.3, A.5.21). **Fixed:** the kustomize, helm and notification controllers run with
`--no-cross-namespace-refs=true` and the kustomize-controller with `--no-remote-bases=true`, unless
`gitops.flux.cross_namespace_refs` or `gitops.flux.remote_bases` say otherwise.

### SK8S-SEC-033: Argo CD gave every user read access

`gitops.argocd.default_role` was `readonly`: everyone who can log in through single sign-on could read every
Application with its manifests, which often hold configuration that is not meant for all (A.8.2, A.8.3).
**Fixed:** the default is `""` (no access); admins come from `gitops.argocd.admins`, everyone else needs a role.
The baseline also holds the rest of the Argo CD setup in place: login only through the cluster's Dex over TLS with
the cluster CA, the client secret by reference, Argo CD's own Dex off, no web terminal, images from the cluster
registry.

### SK8S-SEC-034: No baseline for the new components

`tests/check_security.py` did not look at Cilium, Flux or Argo CD, so a later change could weaken them unnoticed.
**Fixed:** rules for each, applied to every render that has the component: images from the cluster registry;
Hubble relay only with TLS and no Hubble listener on the node network without it; no Envoy or Hubble UI (there is
no EU-built image for them).

### SK8S-SEC-035: GitOps controllers are cluster-admin. Accepted

Flux's kustomize and helm controllers and Argo CD's application controller are cluster-admin, as upstream ships
them: whoever can push to a followed repository path can change anything in the cluster, the platform included.
Narrowing this means a service account per tenant, which depends on how you split projects. The docs say what to
protect (branch protection, own `AppProject` per team, platform namespaces out of the repositories); sk8s-operator
puts its own components back when they are changed.

### SK8S-SEC-036: Metrics of the pod network on node addresses. Accepted

Cilium (`:9962`, `:9963`, `:9965`) and Calico (`:9091`) serve metrics without authentication on the node network,
like the control-plane metrics of SEC-016. Keep the node network a management network, or switch them off
(`prometheus_metrics: false`).

### SK8S-SEC-037: Argo CD's web UI is built from npm packages. Accepted

The UI build downloads the packages Argo CD's lock file pins (with checksums) from the npm registry: the one part
of a bundle that is not compiled from a Git tag alone. `SK8S_ARGOCD_UI=0` builds Argo CD without it.

### SK8S-SEC-038: Hubble certificates are renewed only by a deploy. Open

With `hubble.relay`, the certificates between relay and agents are made when the chart is rendered and are valid
for three years; nothing renews them in between. Run `./sk8s.sh deploy addons` at least once in that time (any
update does). A certificate check for them in `./sk8s.sh cert-expiry` is still to be added.

## Tests run

| Check | Result |
|---|---|
| `gofmt`, `go vet ./...`, `go test -race -count=1 ./...` | pass |
| `ansible-playbook site.yml destroy.yml --syntax-check`, `ansible-lint --offline` (production profile) | pass |
| Template renders: default, Calico, Cilium, Flux, Argo CD, LXC | pass |
| `tests/check_security.py` on every render | pass |
| `tests/bundle-roundtrip.sh` (including the 8 crafted archives) | pass |
| `tests/check_renovate.py`, shellcheck | pass |

Live checks that need a cluster are listed in the [runbook](runbook.md#verify-on-a-cluster). They need explicit
approval before they are run.
