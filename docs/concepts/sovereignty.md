# What "built in Europe" means here

sovereign-k8s promises one thing: **every piece of software that runs in the cluster was
compiled on a builder you declared to be in the EU/EEA, from source code you can point to,
and nothing else can run.** This page shows how each link of that chain is enforced.

```mermaid
flowchart TB
  V[bundle/versions.env<br/>upstream tags] --> G{assert-eu-builder.sh}
  G -- "SK8S_BUILD_COUNTRY in EU/EEA<br/>and not a GitHub-hosted runner" --> B[compile binaries<br/>build images FROM scratch / own Debian base]
  G -- otherwise --> X[stop]
  B --> M[manifest.json<br/>provenance, versions, image digests]
  M --> S[SHA256SUMS + openssl signature]
  S --> I[bundle-import / preflight:<br/>signature, checksums, provenance.country]
  I --> R[registry import:<br/>digest must match manifest]
  R --> RO[registry serves read-only]
  RO --> N[containerd: every registry → cluster registry]
  N --> P[admission policy: images only from cluster registry]
```

| Link | How it is enforced |
|------|--------------------|
| Where it is built | `bundle/assert-eu-builder.sh` refuses to run unless `SK8S_BUILD_COUNTRY` is an EU/EEA code, and always refuses GitHub-hosted runners. The bundle workflow only runs on your self-hosted runner and never for forks. |
| From what | Every component is cloned at a pinned tag; the exact commits go into `manifest.json` (`sources`). |
| How | Binaries are compiled with a checksum-verified Go toolchain (`GOTOOLCHAIN=local`, `-trimpath`). Images are `FROM scratch`, or from a Debian base made with `mmdebstrap` from an EU Debian mirror. `docker build --pull=false --network=none`: nothing is pulled. |
| Integrity | `SHA256SUMS` over every file, signed with your builder's key (openssl, ECDSA P-384, offline - no transparency log hosted elsewhere). |
| On import | Signature, checksums and `provenance.country` are checked before anything is used. Each image must get the digest the manifest promises. |
| In the cluster | The registry is read-only; only the import instance on `127.0.0.1` can write. containerd sends every registry name to the cluster registry. A ValidatingAdmissionPolicy rejects images from anywhere else. |

## What is *not* covered

Be precise when you explain this to others:

- **Source code** comes from upstream projects (most hosted on GitHub). sovereign-k8s builds
  it in the EU; it does not rewrite it.
- **Build tools** — the Go toolchain (from go.dev, checksum-verified), `gcc`, Docker on the
  builder — are not themselves rebuilt.
- **The VM image** is Debian's official `genericcloud` image by default (`OS_IMAGE_URL`).
  Point it at an image you build yourself if you need that link covered too.
- **Debian packages** come signed from an EU Debian mirror; they are built by Debian.
