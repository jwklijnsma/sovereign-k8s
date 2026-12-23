# ISO 27001 and BIO2

!!! warning "What a platform can and cannot do"
    ISO/IEC 27001 certifies an organisation's **information security management system** (ISMS):
    scope, risk assessment, Statement of Applicability, policies, people, audits and improvement.
    BIO2 is the Dutch government baseline built on that standard. No software is "ISO 27001
    certified" or "BIO2 compliant" by itself. What sovereign-k8s does is provide the **technical
    controls** an organisation needs, secure by default, with evidence (configuration, tests, logs)
    that an auditor can check. This page maps those controls so they can go straight into your
    Statement of Applicability.

**Frameworks:**

- **ISO/IEC 27001:2022 Annex A.** Its controls are the same as ISO/IEC 27002:2022, and the NEN-EN version dates from 2023.
- **BIO2 v1.3** (Stcrt. 2026, 7416). BIO2 follows the structure of NEN-EN-ISO/IEC 27002:2022. Its *overheidsmaatregelen*
  (government measures) are numbered under the same control (for example 8.15.xx). Where this page names a control,
  the BIO2 government measures under that number apply as well. Check them against the BIO2 text for your
  organisation: they are not repeated here.

Legend:

- **Provided:** the platform implements the control by default, with a test.
- **Supports:** the platform gives what the control needs, and your organisation runs the process.
- **Organisation:** outside the platform.

## Technological controls (Annex A.8)

| Control | Status | How sovereign-k8s meets it | Evidence |
|---|---|---|---|
| 8.2 Privileged access rights | Provided | Cluster-admin only through IdP groups you choose. Break-glass kubeconfig kept apart and audited. Autoscaler token scoped to the cluster's Proxmox pool with privilege separation | `45-rbac.yaml.j2`, `roles/proxmox_access`, review SEC-005 |
| 8.3 Information access restriction | Provided | Kubernetes RBAC per project. The console always uses the user's own token | `internal/console`, `docs/console/rbac.md` |
| 8.4 Access to source code | Supports | Public repository, signed bundles, CODEOWNERS/branch protection are up to you | GitHub settings |
| 8.5 Secure authentication | Provided | OIDC via Dex (your IdP, MFA there). API server requires `email_verified`. Console cookies `HttpOnly`, `Secure`, `SameSite`, and a CSRF header | `authn.yaml.j2`, `internal/console/session.go` |
| 8.7 Protection against malware | Provided | Only images from signed, EU-built bundles can run: fail-closed admission (including `kubectl debug`) and containerd redirects every registry to the cluster registry | `05-image-policy.yaml.j2`, `hosts-default.toml.j2`, SEC-003 |
| 8.8 Management of technical vulnerabilities | Supports | Renovate for every component, govulncheck and npm audit in CI, and govulncheck every day on `main`. Patching means a new bundle and `./sk8s.sh deploy` | `renovate.json`, `lint.yml` |
| 8.9 Configuration management | Provided | Everything as code (Ansible, templates), rendered and tested in CI. Template render checks and the security baseline test | `tests/check_security.py` |
| 8.12 Data leakage prevention | Supports | Air gap: no internet egress by design. Projects isolate ingress (egress inside the cluster is open, SEC-015) | project template |
| 8.13 Information backup | Provided (on-node) / Supports (off-site) | Daily etcd snapshots with checksums on every control plane (14 days). Off-site copies, the encrypted state directory backup and restore tests are yours | `roles/kubeadm/tasks/backup.yml`, [runbook](runbook.md) |
| 8.14 Redundancy | Provided | 3 control planes, keepalived or kube-vip VIPs, 2 console replicas, autoscaled workers | `docs/configuration/ha.md` |
| 8.15 Logging | Provided | Kubernetes API audit log (who, what, when, from where), JSON, 180 days by default, Secret contents never logged | `audit-policy.yaml.j2`, SEC-009 |
| 8.16 Monitoring activities | Supports | Audit log, ClusterOperators and ClusterVersion (health of every platform component), Prometheus metrics endpoints. Shipping to a SIEM and alerting are up to you | runbook |
| 8.17 Clock synchronisation | Provided | `time.ntp_servers` for the nodes (systemd-timesyncd). Preflight warns when none is set | `node_base`, `cluster.yml` |
| 8.19 Installation of software on operational systems | Provided | Nodes install only packages and binaries from the verified bundle. apt sources and automatic updates are off | `node_base` |
| 8.20 Networks security | Provided | TLS everywhere (API, registry, router, Proxmox API verified), host keys verified for SSH | SEC-004, SEC-007 |
| 8.21 Security of network services | Provided | Registry read-only with TLS 1.2+. Importer loopback-only and time-limited. API and kubelet with TLS 1.2+ | SEC-002, SEC-022 |
| 8.22 Segregation of networks | Supports | Projects isolated by NetworkPolicy. Pod network apart from the node network. Segregating management and node networks is up to your network design | threat model T12, T13 |
| 8.23 Web filtering | Organisation | — | — |
| 8.24 Use of cryptography | Provided | ECDSA P-384 bundle signatures, P-384 services CA, Secrets encrypted in etcd (secretbox), TLS 1.2+. Key rotation procedures | SEC-008, [runbook](runbook.md) |
| 8.25 Secure development life cycle | Provided | PR-based changes, CI (tests, lint, renders, security baseline, vuln and secret scans), actions pinned to commit SHAs | `.github/workflows` |
| 8.26 Application security requirements | Provided | Threat model and finding register | [threat model](threat-model.md), [review](review.md) |
| 8.27 Secure system architecture | Provided | VMs by default, LXC (shared kernel) only by explicit choice. Least privilege for the autoscaler. Air gap | SEC-005, SEC-006 |
| 8.28 Secure coding | Provided | Go standard library only (no third-party modules), race-tested, `go vet` | `go.mod`, CI |
| 8.29 Security testing | Provided | Negative tests: crafted bundles, untrusted TLS, admission coverage, unpinned actions, SSH bypasses | `tests/` |
| 8.31 Separation of environments | Supports | One cluster per `cluster_name`, own VMID range, own Proxmox pool, own state | `cluster.yml` |
| 8.32 Change management | Supports | Every change is a PR with CI. Bundles are versioned and signed. Approval steps are yours | — |

## Organisational controls (Annex A.5)

| Control | Status | How sovereign-k8s helps |
|---|---|---|
| 5.9 Inventory of information and assets | Supports | The bundle manifest lists every component, source commit and image digest. The [threat model](threat-model.md) lists the assets |
| 5.14 Information transfer | Provided | Bundles move offline and are signed, and every file is checked before use (SEC-001) |
| 5.15 / 5.18 Access control and access rights | Supports | Project roles admin/edit/view, groups from your IdP. Access reviews are yours (Users & Groups page, RoleBindings) |
| 5.16 / 5.17 Identity management, authentication information | Supports | Users live in your IdP. Generated credentials are kept 0600 and rotation is documented |
| 5.19–5.22 Suppliers, ICT supply chain | Provided | Everything is built from pinned source on an EU builder you control, never pulled from a public registry. Renovate PRs need review |
| 5.23 Cloud services | Supports | Fully on-premises (Proxmox); no external cloud dependency at runtime |
| 5.24–5.28 Incident management, evidence | Supports | [Runbook](runbook.md) with first steps per incident type. The audit log is the evidence |
| 5.29 / 5.30 Continuity, ICT readiness | Supports | HA control plane, backup and restore procedure, rebuild from bundle |
| 5.31 Legal requirements | Organisation | NIS2 (Cyberbeveiligingswet) and AVG/GDPR obligations stay with the entity |
| 5.37 Documented operating procedures | Provided | Docs site, runbook, `./sk8s.sh` commands |

People (A.6) and physical (A.7) controls are outside the platform.

## Evidence for an audit

| Ask | Where |
|---|---|
| Configuration baseline | `group_vars/all/cluster.yml`, rendered templates (`ansible-playbook tests/render-templates.yml`) |
| Proof the baseline holds | CI run of `tests/check_security.py` and `tests/bundle-roundtrip.sh` on the release commit |
| Who did what in the cluster | `/var/log/kubernetes/audit/audit.log` on the control planes |
| What software runs | `./sk8s.sh bundle-info`, the bundle `manifest.json` (versions, source commits, digests) |
| Known risks and decisions | [Security review](review.md) (accepted risks), [threat model](threat-model.md) |
| Key and credential procedures | [Runbook](runbook.md) |

## What your organisation still has to do

1. Put the platform in your ISMS scope. Use this page for the Statement of Applicability and your own risk
   assessment (BIO2 is risk-based).
2. Decide on the accepted risks in the [review](review.md) (SEC-010, 015, 016, 019, 023), or change them.
3. Do the open items: signing key in a protected GitHub Environment (SEC-018), SBOM (SEC-020), metrics-server CA (SEC-017).
4. Ship the audit logs to a central log store or SIEM and set up alerting (8.15, 8.16).
5. Set `time.ntp_servers`. Use VMs in production. Segregate the management and node networks.
6. Run the [live checks](runbook.md#verify-on-a-cluster) after every deploy, and keep the results as evidence.
