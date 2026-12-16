# What "built in Europe" means here

sovereign-k8s promises one thing: **every piece of software that runs in the cluster was
compiled on a builder you declared to be in the EU/EEA, from source code you can point to,
and nothing else can run.** This page shows how each link of that chain is enforced.

```mermaid
flowchart LR
  subgraph build["On the EU builder"]
    direction TB
    V[bundle/versions.env<br/>upstream tags] --> G{assert-eu-builder.sh}
    G -- "EU/EEA country,<br/>not GitHub-hosted" --> B[compile binaries<br/>images FROM scratch /<br/>own Debian base]
    G -- otherwise --> X[stop]
    B --> M[manifest.json<br/>provenance, digests]
    M --> S[SHA256SUMS +<br/>openssl signature]
  end
  subgraph cluster["In the air-gapped cluster"]
    direction TB
    I[bundle-import / preflight:<br/>signature, checksums, country] --> R[registry import:<br/>digest must match manifest]
    R --> RO[registry serves read-only]
    RO --> N[containerd: every registry<br/>→ cluster registry]
    N --> P[admission policy: images<br/>only from cluster registry]
  end
  build -- "signed bundle" --> cluster
```

| Link | How it is enforced |
|------|--------------------|
| Where it is built | `bundle/assert-eu-builder.sh` refuses to run unless `SK8S_BUILD_COUNTRY` is an EU/EEA code, and always refuses GitHub-hosted runners. The bundle workflow only runs on your self-hosted runner and never for forks. |
| From what | Every component is cloned at a pinned tag; the exact commits go into `manifest.json` (`sources`). |
| How | Binaries are compiled with a checksum-verified Go toolchain (`GOTOOLCHAIN=local`, `-trimpath`). Images are `FROM scratch`, or from a Debian base made with `mmdebstrap` from an EU Debian mirror. `docker build --pull=false --network=none`: nothing is pulled. |
| Integrity | `SHA256SUMS` over every file, signed with your builder's key (openssl, ECDSA P-384, offline - no transparency log hosted elsewhere). |
| On import | The archive is checked before anything of it is unpacked: no links or stray paths, signature over `SHA256SUMS`, every file against its checksum (`bundle/verify-import.py`). Then `provenance.country` is checked, and each image must get the digest the manifest promises. |
| In the cluster | The registry is read-only; only the import instance on `127.0.0.1` can write. containerd sends every registry name to the cluster registry. A ValidatingAdmissionPolicy rejects images from anywhere else. |

## What is *not* covered

Be precise when you explain this to others:

- **Source code** comes from upstream projects (most hosted on GitHub). sovereign-k8s builds
  it in the EU; it does not rewrite it.
- **Build tools** — the Go toolchain (from go.dev, checksum-verified), `gcc`, Docker on the
  builder — are not themselves rebuilt.
- **The VM image** is Canonical's official Ubuntu 26.04 LTS cloud image by default (`NODE_OS`); Debian's `genericcloud` image is the other choice.
  Point it at an image you build yourself if you need that link covered too.
- **Debian packages** (Debian nodes) come signed from an EU Debian mirror; they are built by Debian.
- **Fedora CoreOS nodes** (optional, experimental): the image and the few layered RPMs come from Fedora's
  mirrors and are built by Fedora/Red Hat (United States); the packages are signature-checked
  by `dnf` when the bundle is built.
- **Ubuntu nodes** (the default, `NODE_OS`): the packages come signed from an EU Ubuntu mirror
  and the VM image from Canonical's cloud images; both are built by Canonical (United Kingdom).
  The Kubernetes binaries and every container image are the EU-built ones on any node OS.

!!! note "What the country field proves"
    `provenance.country` is what the builder declares (`SK8S_BUILD_COUNTRY`), and the signature proves
    that your builder key signed it. It does not prove where the machine physically was: that rests on
    where you run the builder and who holds its key (see [Security review](../security/review.md), SK8S-SEC-019).
