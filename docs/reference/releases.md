# Releases and updates

Same flow as Shiftmox and kubemox:

- Merging a PR into `main` starts **auto-release**: patch release by default; label PRs
  `release:minor` / `release:major`, or `no-release`.
- **release** tags the commit (only if Lint passes), writes notes and starts **bundle** for the tag.
- **bundle** builds the air-gap bundle on the EU builder and keeps it in `/srv/sk8s-bundles`
  (or attaches it to the release with `SK8S_BUNDLE_PUBLISH=github-release`).
- **renovate** watches `bundle/versions.env`, `bundle/os-templates.env`, GitHub Actions and the
  docs dependency; **automerge** merges patch/minor updates once every check is green.
  Kubernetes and etcd minor versions, and every OS template, always wait for a person.

## Waiting period for new releases

Renovate only proposes a version that is at least **7 days old** (`minimumReleaseAge` in
`renovate.json`). A compromised or broken upstream release is usually noticed and withdrawn within
that time, so it is not automerged, released and built into a bundle first. Updates that fix a known
vulnerability (GitHub security alerts) do not wait.

## What Renovate keeps current

| What | Where | Renovate PR |
| --- | --- | --- |
| Kubernetes and every other component | `bundle/versions.env` **and** the version table in `README.md` | one PR changes both; patch updates automerge, Kubernetes/etcd minors wait for a person |
| Alpine LXC template, Ubuntu and Debian release lines | `bundle/os-templates.env` | a heads-up PR (label `os-template`), never automerged |
| GitHub Actions, console UI, docs dependency | workflows, `console-ui/package.json`, `requirements-docs.txt` | grouped as in `renovate.json` |

`tests/check_renovate.py` (part of Lint) fails when a `# renovate:` comment is not paired with
its own variable, or when a version in the README table differs from `bundle/versions.env`.

**OS templates.** `bundle/os-templates.env` holds the release lines of the operating systems
nodes are built from, and of the Alpine LXC template Proxmox offers (`pveam`, `alpine-<release>-default`).
A new line only tells a person that it exists: a new node OS also needs `bundle/build.sh`
(`node_os_conf`), tests and docs, see [Replace nodes](replace-nodes.md). Ubuntu follows the LTS lines
only (`xx.04`). **Alpine is tracked, it is not a node OS yet**: nodes run Debian or Ubuntu
(OpenRC and musl instead of systemd and glibc is a bigger change than a template).

No container image of sovereign-k8s is pushed to a public registry: images only exist inside
bundles.
