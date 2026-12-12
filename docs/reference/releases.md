# Releases and updates

Same flow as Shiftmox and kubemox:

- Merging a PR into `main` starts **auto-release**: patch release by default; label PRs
  `release:minor` / `release:major`, or `no-release`.
- **release** tags the commit (only if Lint passes), writes notes and starts **bundle** for the tag.
- **bundle** builds the air-gap bundle on the EU builder and keeps it in `/srv/sk8s-bundles`
  (or attaches it to the release with `SK8S_BUNDLE_PUBLISH=github-release`).
- **renovate** watches `bundle/versions.env`, GitHub Actions and the docs dependency;
  **automerge** merges patch/minor updates once every check is green. Kubernetes and etcd
  minor versions always wait for a person.

No container image of sovereign-k8s is pushed to a public registry: images only exist inside
bundles.
