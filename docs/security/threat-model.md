# Threat model

## Assets

| Asset | Where | Why it matters |
|---|---|---|
| Builder signing key | EU builder (`SK8S_SIGNING_KEY`) | Whoever holds it decides what runs on every site |
| Signed bundle | transport media, `.work/bundle` | Every binary and image a cluster runs |
| State directory `.work/state/<cluster>` | deployment machine | Services CA key, admin kubeconfig, Proxmox token secret, generated passwords, etcd encryption key |
| Proxmox autoscaler token | Secret `sk8s-system/sk8s-proxmox` | Creates, configures and runs commands in the cluster's VMs |
| Kubernetes API, etcd | control-plane nodes | Every workload and Secret |
| Cluster registry | registry VM/LXC | The only image source of the cluster |
| Identity (Dex, upstream IdP) | `sk8s-auth` | Who is cluster-admin |
| Tenant workloads and data | projects | Customer and business data |

## Trust boundaries

```mermaid
flowchart LR
  subgraph EU builder
    S[pinned sources] --> B[build + sign]
  end
  B -- "signed bundle (offline transfer)" --> W[deployment machine<br/>verify-import.py]
  W -- "SSH, host keys pinned" --> P[Proxmox VE]
  W -- "SSH" --> N[nodes]
  W -- "registry import (loopback, quarantine)" --> R[registry]
  N -- "TLS, OIDC, RBAC, admission" --> K[Kubernetes API]
  K --> E[(etcd, Secrets encrypted)]
  A[autoscaler] -- "TLS verified, token scoped to the pool" --> P
  U[users] -- "HTTPS + SSO" --> C[console] -- "user's own token" --> K
```

## Threats and mitigations

| # | Threat actor and path | Mitigations | Residual risk |
|---|---|---|---|
| T1 | Malicious upstream change or dependency | Pinned tags and commits, Go module checksums, Debian signatures, Renovate PRs with human review for Kubernetes minor versions, govulncheck, npm audit, Renovate waits 7 days before proposing a new release | A compromised upstream release that is reviewed and accepted |
| T2 | Malicious pull request reaching the signing key | Signing only on tags or by hand, never for forks; actions pinned to commit SHAs; `pull_request_target` checks out `main` only | The repository secret is not environment-protected (SEC-018) |
| T3 | Compromised builder or stolen signing key | Key on the builder only; [rotation and revocation runbook](runbook.md#bundle-signing-key-compromise) | Bundles signed before detection; mitigated by re-keying and rebuilding |
| T4 | Crafted or tampered bundle on transport media | Verify before extract (SEC-001), signed checksums of every file, manifest schema, image digests checked on import, quarantine tag (SEC-002) | None known |
| T5 | Network attacker between cluster and Proxmox | TLS verified against the Proxmox CA (SEC-004) | An attacker who controls the Proxmox CA |
| T6 | Stolen autoscaler token (for example a pod escape on a control-plane node) | Privilege-separated token, rights on the cluster pool only (SEC-005); Secret only in `sk8s-system` | Full control of the cluster's own VMs, including guest-agent exec |
| T7 | Pod escape on an LXC node | Only with `guest.accept_shared_kernel` (SEC-006); VMs are the default | Proxmox host compromise when LXC is accepted |
| T8 | Unauthorised image (other registry, `kubectl debug`) | Fail-closed admission on all pod-producing resources including ephemeral containers (SEC-003); containerd mirrors only the cluster registry | An image that is legitimately in the registry but vulnerable |
| T9 | Stolen etcd snapshot or disk | Secrets encrypted with secretbox (SEC-008); key only in the state directory and on control planes | Other objects in etcd (ConfigMaps) are not encrypted |
| T10 | Insider or compromised user account | OIDC with verified e-mail, RBAC per project, audit log (SEC-009), Pod Security `restricted` in projects | Detection depends on someone reviewing the audit log (ship it to a SIEM) |
| T11 | Stolen admin kubeconfig | Break-glass only, mode 0600 in the state directory; [rotation runbook](runbook.md#break-glass-admin-kubeconfig) | Valid until its certificate is rotated |
| T12 | Attacker on the node network spoofing VRRP | Unicast VRRP between known node addresses, 8-character PASS auth | VRRP has no cryptographic authentication (SEC-010): keep the node network segregated |
| T13 | Lateral movement between projects | Ingress default-deny per project, quota, Pod Security `restricted` | Egress is open inside the cluster (SEC-015) |
| T14 | SSH man-in-the-middle during deploy | Host keys checked, trust on first use, changed key stops the run (SEC-007) | The first connection to a new host is trusted |

## Assumptions

- The deployment machine and the state directory are protected like a privileged admin workstation: disk
  encryption, backups, no shared accounts.
- The Proxmox management network and the node network are segregated from user networks.
- The builder is operated in the EU/EEA by people you trust; its location is an organisational control, not a
  cryptographic one (SEC-019).
