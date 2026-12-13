# SecOps Review & Remediation Plan — sovereign-k8s

**Repository:** https://github.com/jwklijnsma/sovereign-k8s  
**Review type:** source-based security review and AI-executable remediation backlog  
**Prepared:** 2026-12-13  
**Status:** Initial static review; findings below are evidence-backed observations, not a penetration-test result.

## Mission for the coding agent

Act as a senior Kubernetes, Linux, Proxmox VE, and software-supply-chain security engineer. Review this repository end-to-end, validate every finding against the current code and supported upstream documentation, then implement safe fixes in small, reviewable commits.

The objective is a secure-by-default, maintainable, auditable Kubernetes platform on Proxmox VE that preserves the project's air-gap and EU-build goals.

**Do not blindly apply generic Kubernetes hardening.** This project deliberately supports privileged LXC guests, offline deployments, custom authentication, multiple CNIs, and Proxmox autoscaling. Understand the architecture and compatibility constraints before changing behavior.

## Operating rules — mandatory

1. Work on a dedicated branch, never directly on `main`.
2. Start with read-only inspection. Do not connect to, scan, or modify a live Proxmox host or Kubernetes cluster.
3. Do not run destructive commands, deploy manifests, rotate live credentials, revoke certificates, delete resources, or change firewall/network settings.
4. Never print, copy into logs, commit, or expose secrets, private keys, kubeconfigs, tokens, passwords, or real inventory values.
5. Never weaken a security control to make a test pass. Do not add `|| true`, `no_log: false`, `validate_certs: false`, privileged exceptions, or broad RBAC grants as workarounds.
6. Keep VM mode as the secure default. LXC must remain an explicit, clearly documented lower-isolation opt-in; do not silently make LXC more privileged or imply it is equivalent to VM isolation.
7. Preserve offline operation: all on-site runtime artifacts must come from the verified bundle. Do not add runtime downloads or dependencies that need internet access.
8. Preserve EU build/provenance semantics, but distinguish a declared builder country from independently verified geographic provenance. Do not claim that a country environment variable proves physical location.
9. Make changes idempotent and compatible with the supported Proxmox VE 8/9, Kubernetes version, Debian base, VM/LXC, kube-router/Calico modes.
10. Add tests for every security fix. Run the existing test/lint/render/bundle checks after each logical phase.
11. If a fix changes cluster behavior, networking, authentication, certificates, etcd, Proxmox permissions, or upgrade/destroy semantics, document migration and rollback and request human approval before implementation or rollout.
12. If evidence is insufficient, record the question and the exact files/tests needed. Do not invent a vulnerability.

## Initial architecture and scope

The README describes an air-gapped Kubernetes platform on Proxmox VE, built from pinned upstream source on a self-hosted EU/EEA builder. The bundle contains binaries, images, manifest, checksums and an OpenSSL signature. On-site deployment uses Ansible, a private registry, kubeadm, a console, Dex, RBAC, an admission policy and optional autoscaled VMs.

Review at least:

- `bundle/`, `.github/workflows/`, `keys/`, `tests/`, `go.mod`, Renovate configuration and release automation.
- `sk8s.sh`, `site.yml`, `destroy.yml`, `ansible.cfg`, `inventory/`, `group_vars/`.
- All Ansible roles, templates, handlers, defaults and vars.
- `cmd/`, console source and committed web assets, API handlers, auth middleware, session/cookie handling and autoscaler.
- `deploy/`, CRDs, RBAC, admission policies, namespaces, quotas, NetworkPolicies and workload security contexts.
- Documentation, examples and generated manifests.
- The full dependency graph and all GitHub Actions actions.

## Evidence-backed initial observations

These are review leads from the source inspected so far. Re-check the current branch and surrounding implementation before deciding severity or changing code.

### OBS-01 — Privileged LXC materially weakens the host security boundary

**Evidence:** `docs/configuration/guests.md`, `group_vars/all/cluster.yml`, `roles/proxmox_lxc_host/tasks/main.yml`, and `roles/node_base/templates/containerd-config.toml.j2`.

The LXC mode is documented as privileged, unconfined, with all capabilities, broad device access, host kernel/module sharing and AppArmor disabled for containerd. This means a container escape can become a Proxmox host compromise. The docs already call this out and VM mode is the default.

**Required action:** verify the implementation exactly matches the documentation; add explicit production warnings and preflight guardrails; ensure examples and generated docs do not recommend LXC for untrusted workloads. Evaluate whether LXC can be further constrained without breaking Kubernetes, but do not claim a safe isolation boundary unless demonstrated. Add tests that VM remains the default and unsafe combinations are rejected.

**Initial priority:** P1 (architectural risk; P0 only if a deployment silently selects LXC or misrepresents its isolation).

### OBS-02 — Proxmox API TLS verification is disabled in the example cluster configuration

**Evidence:** `group_vars/all/cluster.yml` sets `proxmox.api_insecure: true` with a comment referring to a self-signed certificate.

**Required action:** trace every Proxmox API client, confirm how `api_insecure` is consumed, and implement secure CA/trust configuration as the default. Support an explicit CA certificate or system trust. If an insecure override must remain for labs, make it opt-in, noisy, and clearly unsupported for production. Add tests for certificate validation and rejection of an untrusted endpoint.

**Initial priority:** P1 if this value is the effective default; verify before final rating.

### OBS-03 — Proxmox autoscaler token uses privilege separation disabled and ACL on root

**Evidence:** `roles/proxmox_access/tasks/main.yml` creates the API token with `--privsep 0` and grants the associated user the `SK8SAutoscaler` role at `/`. The role includes VM lifecycle/configuration rights and, on PVE 9, `VM.GuestAgent.Unrestricted`.

**Required action:** model the exact Proxmox API calls the autoscaler requires. Determine whether token privilege separation can be enabled and permissions scoped to a dedicated pool/resource set rather than `/`. Review `VM.GuestAgent.Unrestricted` necessity and alternatives. Add an automated permission regression test or documented privilege matrix. Preserve functionality for clone, configure, start, stop, delete and guest-agent join. Do not remove permissions without validating every code path.

**Initial priority:** P1; potentially P0 if an exposed token permits broad control over unrelated guests.

### OBS-04 — SSH host-key checking is disabled globally in Ansible configuration

**Evidence:** `ansible.cfg` sets `host_key_checking = False`. The dynamically added Kubernetes hosts separately use `StrictHostKeyChecking=accept-new` and a state-local known_hosts file; Proxmox LXC host preparation uses Proxmox-managed known_hosts.

**Required action:** map all SSH connection paths, including inventory hosts, dynamic hosts, Proxmox nodes and template builders. Remove the global bypass if safe, use pinned/verified host keys or a controlled trust-on-first-use bootstrap with explicit change detection, and test host-key mismatch failure. Avoid breaking first-boot provisioning.

**Initial priority:** P1.

### OBS-05 — VRRP authentication secret is generated with only eight characters

**Evidence:** `roles/preflight/tasks/main.yml` generates `vrrp-password` with length 8.

**Required action:** check keepalived's supported authentication mode and actual security properties. VRRP authentication is not a substitute for network segmentation or cryptographic peer authentication. Prefer restricting VRRP to the required node interfaces/peers and document its limitations. If changing the secret format, verify keepalived compatibility and provide a safe migration/rotation procedure.

**Initial priority:** P2, depending on L2 threat model.

### OBS-06 — Long-lived cluster services CA and private-key lifecycle need a documented rotation design

**Evidence:** `roles/pki/tasks/main.yml` creates an EC P-384 services CA with a 3650-day lifetime and stores the CA key under the state PKI directory. Registry and wildcard certificates are generated by `mkcert.sh`.

**Required action:** inspect `mkcert.sh`, certificate SANs, key permissions, backup/restore, renewal and rotation behavior. Verify CA private key is never copied to nodes or bundle and that generated leaf keys are protected. Define expiry monitoring, renewal, rotation and rollback. Do not rotate existing cluster trust in-place without a migration plan.

**Initial priority:** P1/P2 based on actual key custody and renewal support.

### OBS-07 — Bundle provenance enforcement is split across import and Ansible preflight

**Evidence (correction from second review):** `sk8s.sh bundle-import` currently runs `tar -xf "$f" -C "$tmp"` before checking the OpenSSL signature and `SHA256SUMS`. Verification is therefore post-extraction, not pre-extraction. `roles/preflight/tasks/main.yml` verifies the extracted bundle again. `bundle/assert-eu-builder.sh` checks a declared environment variable and rejects GitHub-hosted runners.

**Required action:** redesign import so untrusted archive contents are never extracted into a filesystem location before a safe verification flow. First validate archive structure and member paths/types without writing files; reject absolute paths, `..`, symlinks, hardlinks, devices, FIFOs, duplicate paths and unexpected top-level layouts. Verify the detached signature over the checksum manifest using the trusted key, then verify every archive member against that signed manifest, then extract with safe path handling into a fresh private staging directory. Do not rely on `tar -xf` defaults as the security boundary. Validate manifest schema, provenance fields and artifact paths before promotion. Promote atomically and preserve the previously verified bundle if import fails; use cleanup for staging directories. Add malicious archive tests and prove no file outside staging changes. Treat the country field as a signed builder assertion, not independent proof of physical build location.

**Initial priority:** P1 (supply-chain trust root).

### OBS-08 — Registry import service is a privileged write path and needs lifecycle verification

**Evidence:** `roles/registry/templates/serve.yml.j2` binds the read-only registry to `0.0.0.0:5000`; `import.yml.j2` binds a writable import instance to `127.0.0.1:5001`. `roles/registry/tasks/main.yml` starts the importer, performs a wait and image-import loop, and only then stops it in a later task. There is no enclosing `block` with an `always` cleanup section.

**Required action:** inspect systemd units, registry auth/TLS, filesystem permissions, process user, socket exposure and restart behavior. Put importer startup and import work in an Ansible `block` with unconditional `always` shutdown (and a safe handler for controller interruption where feasible). Ensure a failed wait, archive copy or import cannot leave the writable service running. Verify only loopback can reach the importer and registry deletion is disabled on the serving instance. Add tests for importer shutdown on success and every failure point.

**Initial priority:** P1.

### OBS-09 — Image admission policy is a key supply-chain enforcement point

**Evidence:** `roles/addons/templates/05-image-policy.yaml.j2` creates ValidatingAdmissionPolicies for Pods, Deployments, StatefulSets, DaemonSets, ReplicaSets, Jobs and CronJobs, checking container, initContainer and ephemeralContainer image prefixes.

**Required action:** verify all pod-producing API resources and subresources are covered, policy bindings are active, policy is fail-closed, and bootstrap/system workloads are compatible. Specifically test `pods/ephemeralcontainers`: the current resource rule lists only `pods`, even though the CEL expression references `ephemeralContainers`, so the subresource update path may not be evaluated by this policy. Add an explicit subresource rule/policy if required by supported Kubernetes versions and prove an unauthorized ephemeral-container image is denied. Test create/update paths, init containers and direct Pod creation. Confirm registry prefix matching cannot be bypassed with lookalike names, alternate ports, case tricks or malformed image references. Confirm the policy does not mistake registry path prefixes for trusted image provenance; digest pinning/signature verification is a separate control.

**Initial priority:** P1.

### OBS-10 — Break-glass credentials and generated secrets require lifecycle controls

**Evidence:** `roles/preflight/tasks/main.yml` generates an admin password, console client secret, session key, kubeadm certificate key and VRRP password under the local state directory. `roles/kubeadm/tasks/init.yml` fetches `admin.conf` into that state directory. The console admin password hash and generated manifests are written with restrictive modes.

**Required action:** trace every secret from generation to use, storage, backup, logging and deletion. Confirm `no_log` on all sensitive tasks and no secret-bearing command-line arguments. Review kubeconfig file permissions and user-facing output, state directory backup guidance, secret rotation, token TTL and the break-glass admin RBAC. Add tests that secrets never appear in Ansible output, CI logs or committed artifacts.

**Initial priority:** P1.

### OBS-11 — Untrusted bundle is extracted before authenticity verification

**Evidence:** `sk8s.sh`, the `bundle-import` command, currently creates a temporary directory and runs `tar -xf "$f" -C "$tmp"` before checking the signature and checksums inside the extracted directory. The import path then finds the first `manifest.json` and promotes that directory after verification.

**Impact:** archive parsing and filesystem writes happen while the archive is still unauthenticated. A crafted archive can exercise tar extraction behavior, symlink/hardlink handling, duplicate paths and unexpected layouts before trust is established. The earlier plan wording that signature/checksum verification precedes extraction was incorrect.

**Required action:** treat this as a confirmed high-priority design flaw. Replace extract-then-verify with a safe staged verification design: inspect archive entries without extracting, reject unsafe entry types/paths and duplicate names, verify signed checksum metadata and member digests, then extract into a private staging directory using safe path handling. Promote only after full validation; preserve the last known-good bundle on failure. Add regression tests proving traversal, links, duplicate paths, malformed manifests and tampering are rejected without writes outside staging.

**Initial priority:** P1; raise to P0 only if a realistic path to privileged code execution or compromise of the deployment host is demonstrated.

### OBS-12 — Writable registry importer is not guaranteed to stop on task failure

**Evidence:** `roles/registry/tasks/main.yml` starts `sk8s-registry-import`, runs a wait and import loop, and stops the service only in a subsequent task. A failure before that stop task skips normal cleanup.

**Impact:** the local write endpoint can remain active after a failed deployment/import until manually stopped or the host/service is otherwise restarted. Loopback binding limits remote reachability but does not remove the risk from local processes or compromised workloads with host access.

**Required action:** use an Ansible `block`/`always` cleanup pattern and test failures at each step. Consider a systemd runtime timeout/watchdog as defense in depth. Verify service state after both successful and failed playbook runs.

**Initial priority:** P1.

### OBS-13 — Ephemeral-container admission path may bypass registry-only policy

**Evidence:** `roles/addons/templates/05-image-policy.yaml.j2` matches resource `pods` for CREATE/UPDATE, while its CEL expression also inspects `ephemeralContainers`. Kubernetes submits ephemeral-container changes through the `pods/ephemeralcontainers` subresource; matching `pods` alone does not demonstrate that this request is covered.

**Impact:** if the subresource is not matched, a principal with permission to update ephemeral containers may be able to inject an image that does not come from the trusted registry, bypassing the intended registry-only admission rule.

**Required action:** explicitly match and test the ephemeralcontainers subresource for every supported Kubernetes version. If the policy cannot safely inspect that request shape, add a separate policy or deny the subresource to all but tightly controlled break-glass principals. Add a negative integration test that attempts to inject an untrusted image and expects admission denial.

**Initial priority:** P1, subject to confirming exact admission behavior on supported Kubernetes versions.

## Remediation programme

### Phase 0 — Establish a trustworthy baseline

- [ ] Record reviewed commit SHA, default branch, supported versions and repository tree.
- [ ] Map trust boundaries: builder, GitHub Actions, signing key, transport media, deployment workstation, Proxmox API, guest nodes, registry, API server, Dex, console, autoscaler and workloads.
- [ ] Build a threat model covering malicious PR/dependency, compromised builder, stolen signing key, malicious bundle, compromised Proxmox token, pod escape, stolen kubeconfig, identity-provider compromise and network attacker.
- [ ] Run existing checks: `make test lint render bundle-test`, Go tests, `go vet`, Ansible syntax/lint, shellcheck, template rendering, UI checks and workflow validation.
- [ ] Establish a finding register with severity, exploitability, affected files, prerequisites, impact, fix, tests and residual risk.
- [ ] Do not treat passing CI as proof of runtime security.

**Exit criteria:** reproducible baseline and a threat model; no code changes yet.

### Phase 1 — Critical trust and supply-chain controls

- [ ] Audit bundle archive extraction and verification ordering; reject traversal, symlinks/hardlinks, unexpected paths, duplicate entries and malformed manifests.
- [ ] Verify signature algorithm/key type, signed content, key identity, key rotation/revocation process and checksum coverage.
- [ ] Ensure all bundle consumption paths enforce signature + checksums + schema + provenance before extraction or execution.
- [ ] Validate that manifest image digests match imported OCI/Docker archives and that the registry cannot serve unmanifested images.
- [ ] Review source pinning: immutable tags/commit SHAs, Go module checksums, toolchain integrity, Debian package signature validation, Docker build inputs and reproducibility.
- [ ] Pin every GitHub Action to a full commit SHA; audit permissions, event triggers, fork behavior, self-hosted runner isolation, artifact handling and secret exposure.
- [ ] Separate untrusted PR validation from privileged release/bundle signing. Never expose signing credentials to PR/fork code.
- [ ] Add SBOM generation (SPDX or CycloneDX), vulnerability scanning and provenance attestations that work offline at deployment time.
- [ ] Evaluate image signature verification at admission/runtime, not only registry-prefix validation. Preserve the air-gap trust model with bundle-carried public keys and signatures.
- [ ] Document signing-key backup, rotation, revocation and compromise recovery.

**Exit criteria:** tampered, unsigned, malformed, untrusted-origin and digest-mismatched bundles/images are rejected in automated tests; signing secrets are unavailable to untrusted workflows.

### Phase 2 — Proxmox and host isolation

- [ ] Make Proxmox API TLS verification secure by default; add explicit CA configuration and negative tests.
- [ ] Scope autoscaler API permissions to a dedicated Proxmox pool or equivalent smallest supported resource scope.
- [ ] Enable token privilege separation where supported; document and test the minimum user/token ACLs.
- [ ] Review all permissions, especially `VM.GuestAgent.Unrestricted`, disk/configuration, power management and delete rights.
- [ ] Ensure token secret is generated once, stored mode 0600, never logged, and rotated/revoked safely.
- [ ] Remove global SSH host-key-check bypass and test key mismatch behavior across every connection path.
- [ ] Review Proxmox root SSH trust assumptions and ensure LXC host prep only reaches intended cluster nodes.
- [ ] Keep VM mode as default and add explicit production preflight warning/confirmation for privileged LXC.
- [ ] Review LXC device access, capabilities, AppArmor, nesting, mounts, host modules, sysctls and impact on other Proxmox guests.
- [ ] Add documentation explaining that LXC is a shared-kernel trust domain, not a production security boundary for mutually untrusted tenants.
- [ ] Review host firewall and management-plane exposure; define required ports and source ranges for Proxmox API, SSH, Kubernetes API, VRRP, registry and ingress.
- [ ] Check that the installer does not silently change unrelated Proxmox host sysctls/modules without reporting exact impact and rollback.

**Exit criteria:** least-privilege token matrix and tests; TLS validation enabled by default; SSH trust verified; LXC risk explicit and gated.

### Phase 3 — Kubernetes control plane and etcd

- [ ] Inspect kubeadm init/join configuration, API server flags, controller-manager, scheduler, kubelet and etcd manifests.
- [ ] Confirm authentication and authorization are explicit; no anonymous access or unintended authorization modes.
- [ ] Validate Dex OIDC issuer, audience, signature, expiry, groups, verified email and username/group claim handling.
- [ ] Verify break-glass access is documented, restricted, monitored and recoverable.
- [ ] Review API server secure port, bind addresses, TLS SANs, cipher suites, audit policy and request/connection limits.
- [ ] Review etcd client/peer TLS, listen/advertise addresses, peer membership, filesystem permissions and backup protection.
- [ ] Determine whether etcd encryption at rest is supported and enabled. If not, document the gap and implement a supported encryption provider with key rotation and backup/recovery. Do not claim Ceph disk encryption equals Kubernetes secret encryption.
- [ ] Check that Kubernetes Secrets are not exposed through overly broad RBAC and are encrypted at rest where supported.
- [ ] Review certificate lifetimes, kubeadm certificate renewal, CA trust and safe control-plane rotation.
- [ ] Review kubelet authentication/authorization, read-only port disabled, anonymous auth disabled, webhook authorization and TLS bootstrap.
- [ ] Review static pod manifests and host filesystem permissions.
- [ ] Validate control-plane HA, API VIP health checks, keepalived VRRP exposure and kube-vip configuration.
- [ ] Add automated tests/assertions for security-relevant kubeadm configuration.

**Exit criteria:** documented secure control-plane baseline, tested API authn/authz, etcd protection decision and auditable certificate lifecycle.

### Phase 4 — RBAC, tenants and admission

- [ ] Enumerate all ClusterRoles, Roles, bindings, service accounts and impersonation permissions.
- [ ] Flag wildcard verbs/resources, cluster-admin grants, secret reads, token creation, CSR approval, nodes/proxy, pods/exec, privileged workloads and escalation paths.
- [ ] Review Dex local admin and group mappings; prevent untrusted external groups from gaining privileged roles.
- [ ] Check project self-provisioning default and project template: quota, LimitRange, default-deny network policy and tenant isolation.
- [ ] Check Pod Security Admission labels and supported workload exceptions. Use restricted profile where feasible; document infrastructure exceptions.
- [ ] Check service account token automount defaults and per-workload need.
- [ ] Check securityContext: runAsNonRoot, seccomp RuntimeDefault, allowPrivilegeEscalation false, drop ALL capabilities, readOnlyRootFilesystem and resource requests/limits.
- [ ] Review hostPath, hostNetwork, hostPID, hostIPC, privileged, device mounts and dangerous capabilities.
- [ ] Validate ValidatingAdmissionPolicy coverage for all workload controllers and Pods, failure policy, binding and bypass resistance.
- [ ] Consider policies for privileged containers, host namespaces, hostPath, image digest requirements, allowed registries, capabilities and resource limits.
- [ ] Test policy behavior with positive and negative manifests and all supported Kubernetes versions.

**Exit criteria:** RBAC report with no unexplained critical wildcard/admin grants; admission policies demonstrably reject prohibited workloads.

### Phase 5 — Network and ingress

- [ ] Map management, control-plane, node, pod, service, registry, ingress, identity and Proxmox networks.
- [ ] Check default-deny ingress/egress for tenant namespaces and explicit DNS/API/identity/ingress exceptions.
- [ ] Review kube-router and Calico policy behavior independently; ensure equivalent isolation guarantees are documented.
- [ ] Review Calico host endpoints and GlobalNetworkPolicy defaults; do not enable host protection without tested allow rules that preserve cluster operations.
- [ ] Review WireGuard configuration and key lifecycle for pod/host traffic.
- [ ] Review BGP peer authentication, prefix filters, route advertisement scope, communities and failure behavior.
- [ ] Review Traefik dashboard/API exposure, host networking, forwarded headers, TLS defaults, middleware, rate limiting and access logs.
- [ ] Ensure the registry is reachable only from required nodes and management clients; importer stays loopback-only and stops on all exit paths.
- [ ] Review DNS, VIP, VRRP and management port exposure; document firewall rules.
- [ ] Add network policy and rendered-manifest tests for kube-router and Calico.

**Exit criteria:** traffic-flow matrix and automated tests showing tenant isolation and only required management/data-plane exposure.

### Phase 6 — Console, Dex, Go services and autoscaler

- [ ] Threat-model console and API handlers: authentication, authorization on every action, object-level access, CSRF, CORS, origin checks, input validation and error handling.
- [ ] Review cookie flags (Secure, HttpOnly, SameSite), session expiry/rotation, session key storage and logout invalidation.
- [ ] Verify console uses the caller's Kubernetes identity and never silently elevates privileges.
- [ ] Review project creation, YAML editing, logs, exec-like features, NodePool changes and any proxying to Kubernetes API.
- [ ] Review Dex local user password storage, brute-force protections, redirect URI validation, connector TLS and secret handling.
- [ ] Review autoscaler Proxmox API authorization, input validation, VMID/name boundaries, race conditions, retries, rate limits and deletion safety.
- [ ] Fuzz parsers and API inputs; run Go race tests and static analysis.
- [ ] Review dependency vulnerabilities and supply-chain provenance for all Go modules and frontend packages.
- [ ] Add security tests for unauthenticated, unauthorized, cross-project and expired-session requests.

**Exit criteria:** no authorization bypass or cross-tenant access in tests; autoscaler cannot operate outside its intended guest scope.

### Phase 7 — Secrets, certificates, backup and operations

- [ ] Build a secret inventory with owner, location, permissions, consumers, lifetime, backup policy and rotation procedure.
- [ ] Ensure private CA keys, signing keys, Proxmox tokens, admin passwords, session secrets and kubeconfigs are excluded from Git, bundles, CI artifacts and logs.
- [ ] Verify file modes and parent-directory permissions on builder, deployment workstation and nodes.
- [ ] Define CA and leaf certificate rotation, expiry alerts and recovery without cluster outage.
- [ ] Define encrypted backups for etcd, PKI, required state and bundle signing public-key trust anchors.
- [ ] Document recovery from lost state directory, compromised admin kubeconfig, compromised Proxmox token and signing-key compromise.
- [ ] Ensure destroy removes only intended resources and does not erase recovery material without explicit confirmation.
- [ ] Review audit logging, retention, integrity, time synchronization and offline export.
- [ ] Define incident response steps for stolen credentials, malicious image, node compromise and Proxmox host compromise.

**Exit criteria:** tested recovery/rotation runbooks and no secrets in repository or CI output.

### Phase 8 — Continuous security assurance

- [ ] Add secret scanning and history checks; do not print discovered secret values.
- [ ] Add SAST for Go, shell, Python and frontend code.
- [ ] Add dependency and container SBOM/vulnerability scanning with documented offline policy.
- [ ] Add IaC/Ansible/Kubernetes manifest scanning and Kubernetes benchmark checks where compatible.
- [ ] Validate GitHub Actions permissions and pin actions to immutable commit SHAs.
- [ ] Add policy tests for RBAC, Pod Security, network policy, image admission and Proxmox permission scope.
- [ ] Add scheduled dependency updates with human review for security-sensitive components.
- [ ] Publish a security support matrix, vulnerability reporting process and patch/release SLA.
- [ ] Make CI fail on newly introduced critical/high findings, with documented exception process and expiry dates.

**Exit criteria:** repeatable CI security gates, SBOM/artifact evidence, exception register and documented response SLA.

## Severity and execution order

Use this scale:

- **P0 — Critical:** practical unauthenticated/remote compromise, signing trust bypass, arbitrary Proxmox host/cluster takeover, or secret exposure with immediate broad impact. Stop and request human review.
- **P1 — High:** privilege escalation, broken isolation, authentication/authorization bypass, untrusted artifact acceptance, or major management-plane exposure.
- **P2 — Medium:** exploitable weakness requiring narrower prerequisites, weak defense-in-depth, or missing rotation/audit controls.
- **P3 — Low:** hardening/documentation/low-impact issues.

Order of execution:

1. Validate P0/P1 findings and contain unsafe defaults.
2. Fix trust chain, Proxmox permissions/TLS/SSH and LXC guardrails.
3. Fix control-plane, etcd, RBAC and admission controls.
4. Fix network, registry, identity, console and autoscaler.
5. Implement rotation, backup, logging and operational runbooks.
6. Add continuous assurance and close documentation gaps.

Do not assign severity based only on a scanner's score. Include exploit prerequisites and real impact.

## Required output from the AI agent

Create and maintain:

- `SECURITY_REVIEW.md` — final findings, evidence (file + line), severity, impact, exploit prerequisites, remediation and residual risk.
- `SECURITY_THREAT_MODEL.md` — assets, trust boundaries, threat actors, attack paths and mitigations.
- `SECURITY_REMEDIATION_LOG.md` — changes, commits, tests, remaining risks and approvals.
- `SECURITY_RUNBOOK.md` — credential/key rotation, bundle compromise, node/host compromise, backup and recovery.
- Updated tests and docs alongside each implementation change.

For every finding use:

| Field | Required content |
|---|---|
| ID | Stable ID, e.g. SK8S-SEC-001 |
| Severity | P0/P1/P2/P3 + rationale |
| Status | Confirmed / Needs validation / Fixed / Accepted risk |
| Evidence | Exact file and line(s), relevant code path |
| Attack path | Preconditions and attacker capability |
| Impact | Confidentiality, integrity, availability and blast radius |
| Fix | Minimal secure change |
| Tests | Positive, negative and regression tests |
| Compatibility | PVE/Kubernetes/CNI/VM/LXC impact |
| Rollback | Safe reversal steps |
| Approval | Required human decision, if any |

## Testing and acceptance gates

Before declaring a phase complete:

- [ ] `make test lint render bundle-test` passes.
- [ ] Go: `gofmt`, `go vet ./...`, `go test -race -count=1 ./...`.
- [ ] Ansible syntax check, ansible-lint, all template render variants (default, Calico, LXC).
- [ ] ShellCheck for scripts and tests.
- [ ] Bundle round-trip tests include tampering, malformed archive, wrong key, missing files, duplicate entries and traversal attempts.
- [ ] Admission/RBAC/network policy tests include explicit allowed and denied cases.
- [ ] No secrets are emitted in test output, generated artifacts or Git diffs.
- [ ] No unexpected changes to generated assets or offline runtime dependencies.
- [ ] Documentation accurately reflects tested behavior and residual risks.

Run only repository-local tests in this task. Any integration test requiring a live Proxmox or Kubernetes environment must be separately described and await explicit operator approval.

## Human approval required

The coding agent must stop and ask before:

- changing Proxmox ACLs/tokens or revoking existing credentials;
- changing guest type or LXC isolation behavior;
- changing API/etcd encryption, certificates, CAs or authentication;
- changing cluster CIDRs, routing, firewall rules, VIP/BGP/VRRP;
- changing default tenant policy in a way that can block existing workloads;
- deleting resources, rotating live secrets, or running deploy/destroy against a real environment.

## Final definition of done

The project is not “secure” merely because the checklist is complete. Report:

1. Confirmed findings fixed and their commits.
2. Findings not fixed, with severity and explicit residual risk.
3. Tests run and exact results.
4. Compatibility coverage for PVE 8/9, Kubernetes, VM/LXC, kube-router and Calico.
5. Any required operator actions and approvals.
6. A concise security posture summary with evidence and limitations.

**First task:** complete Phase 0 and validate OBS-01 through OBS-10 against the entire current source tree. Do not start broad refactors before producing the evidence-backed finding register.
