# Remediation log

| Date | Finding | Change | Tests | Approval / notes |
|---|---|---|---|---|
| 2026-12-13 | SEC-001 | `bundle/verify-import.py`, `sk8s.sh bundle-import`: verify before extract, atomic promote, `.work/bundle.prev` | `tests/bundle-roundtrip.sh` (8 crafted archives, tamper, foreign key) | — |
| 2026-12-13 | SEC-002 | registry import in `block`/`always`, sandboxed unit with `RuntimeMaxSec`, quarantine tag until the digest matches | `tests/check_security.py` | — |
| 2026-12-13 | SEC-003 | `pods/ephemeralcontainers` in the registry-only admission policy | `tests/check_security.py` | live check in the runbook |
| 2026-12-13 | SEC-004 | Proxmox API TLS verified against the Proxmox cluster CA; `api_insecure` off by default and gated | `internal/pve/tls_test.go`, `tests/check_security.py` | `api_url` must match the node certificate |
| 2026-12-13 | SEC-005 | Proxmox pool per cluster; token privsep 1; roles scoped to the pool, storage, bridge and `/nodes`; grant on `/` removed | `tests/check_security.py` | **changes Proxmox ACLs on the next deploy** |
| 2026-12-13 | SEC-006 | preflight requires `guest.accept_shared_kernel` for LXC nodes | render with LXC, `tests/check_security.py` | existing LXC clusters must set it |
| 2026-12-13 | SEC-007 | `host_key_checking = True` with `accept-new`; per-build known hosts for template builders | `tests/check_security.py` | — |
| 2026-12-13 | SEC-008 | Secrets encrypted with secretbox; existing control planes regenerated one at a time; `./sk8s.sh reencrypt-secrets` | `tests/check_security.py` | **restarts each API server once** |
| 2026-12-13 | SEC-009 | API audit policy and log (180 days) | `tests/check_security.py` | — |
| 2026-12-13 | SEC-011 | leaf certificates renewed 30 days before expiry; `./sk8s.sh cert-expiry`; CA rotation runbook | shellcheck | — |
| 2026-12-13 | SEC-012, SEC-022 | security-context regression test; explicit kubelet hardening | `tests/check_security.py` | — |
| 2026-12-13 | SEC-013, SEC-014 | actions pinned to commit SHAs (Renovate keeps them); govulncheck, npm audit, gitleaks in CI | `tests/check_security.py`, CI `security` job | — |
| 2026-12-13 | SEC-024 | `toolchain go1.27.5` in go.mod; govulncheck on the bundle's Go; Renovate groups both | `tests/check_security.py` | — |
| 2026-12-13 | SEC-025 | js-yaml 4.1.0 → 4.3.3 in the console; `web/static` rebuilt | `npm audit`, Vitest, type check | found by the new CI scan |
| 2026-12-13 | SEC-026–028 | templates in the pool; pool migration covers the autoscale VMID range; `tar --hard-dereference` | `tests/check_security.py` | found in the self-review |
| 2026-12-13 | SEC-029 | daily etcd snapshots per control plane (systemd timer) | `tests/check_security.py` (`bash -n` on the rendered script) | — |
| 2026-12-13 | A.8.17 | `time.ntp_servers` for nodes; preflight warning | ansible-lint, renders | new package `systemd-timesyncd` in the next bundle |
| 2026-12-15 | SEC-032 | Flux: no cross-namespace references, no remote kustomize bases (options to allow them) | `tests/check_security.py` on the Flux render | a HelmRelease that uses a source of another namespace needs `cross_namespace_refs: true` or its own source |
| 2026-12-15 | SEC-033 | Argo CD: `default_role` is `""` (no access) instead of `readonly` | `tests/check_security.py` on the Argo CD render | set `default_role: readonly` to keep the old behaviour |
| 2026-12-15 | SEC-034 | security baseline rules for Cilium, Flux and Argo CD | `tests/check_security.py` on every render | — |

## Rolling this out to an existing cluster

1. Import a bundle built from this commit (it adds `systemd-timesyncd`).
2. In `cluster.yml`:
   - `proxmox.api_insecure: false`, and check that `api_url` uses a name or IP from the Proxmox node certificate;
   - for LXC nodes, `guest.accept_shared_kernel: true`;
   - set `time.ntp_servers` (it reaches the nodes with the next template: `./sk8s.sh rebuild-template`, then new nodes).
3. `./sk8s.sh deploy`:
   - moves the cluster's guests into the pool and narrows the autoscaler's Proxmox rights;
   - restarts each API server once (encryption and audit log);
   - stops the registry importer reliably.
4. `./sk8s.sh reencrypt-secrets`, then run the [live checks](runbook.md#verify-on-a-cluster).

**Rollback:** revert the commit and deploy again. Secrets written since then stay readable only while the
encryption config is in place, so keep `encryption-config.yaml` until you have run `reencrypt-secrets` with an
`identity`-first configuration.
