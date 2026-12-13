# OperatorHub

*Operators → OperatorHub* in the console works like OpenShift's: pick an operator, choose the
update channel, the namespace and the approval strategy, and install. *Installed Operators* shows
what runs, the APIs each operator adds (with *Create instance*), and its Subscription.

![OperatorHub](../assets/console-operatorhub.png)

## Offline and built in the EU

There is no internet catalog. The catalog comes **in the signed bundle**: `bundle/build.sh`
compiles every operator from source on the EU builder, builds its images like all the others
(FROM scratch or the Debian base from the EU mirror), and writes the operator's manifests with
the images pointing at the cluster registry. `./sk8s.sh deploy` loads the catalog into the
`sk8s-marketplace` namespace.

The bundle has these operators:

| Operator | Source | Images |
|---|---|---|
| **CloudNativePG** (`cloudnative-pg`) | [cloudnative-pg/cloudnative-pg](https://github.com/cloudnative-pg/cloudnative-pg), tag `CNPG_VERSION` | the operator (FROM scratch) and PostgreSQL `POSTGRES_MAJOR` from Debian's packages |

Renovate keeps `CNPG_VERSION` current, like every other component.

![An installed operator](../assets/console-installed-operator.png)

## How it works (OLM-lite)

sk8s-operator has a small Operator Lifecycle Manager, with the same nouns as OLM in the
`operators.sk8s.io/v1` API group:

| Kind | Scope | What |
|---|---|---|
| `CatalogSource` | namespaced | a catalog; its packages are ConfigMaps labelled `operators.sk8s.io/catalog=<name>` |
| `PackageManifest` | cluster | one operator of a catalog (channels, description, icon, provided APIs); what OperatorHub shows |
| `Subscription` | namespaced | "keep package X from catalog Y installed, on channel Z"; `installPlanApproval: Automatic` or `Manual` |
| `ClusterServiceVersion` | namespaced | one installed version: its provided APIs, the objects it was installed with, and `status.phase` |

Installing creates a `Subscription` in the operator's namespace. The operator picks the head of the
channel, creates the CSV and applies the bundle (CRDs first, then RBAC, the deployment and the
webhooks), labelling every object `operators.sk8s.io/owner=<namespace>.<csv>`. The CSV is
`Succeeded` once the operator's deployments are available.

- **Updates:** a newer version in the channel (from a newer bundle) is installed automatically, or
  with `Manual` approval only after *Approve* on the Subscription tab (it sets `spec.approvedCSV`).
  Objects the old version had and the new one doesn't are removed.
- **Uninstall:** deletes the Subscription and the CSV. A finalizer removes the deployments, service
  accounts, roles and webhooks. **CRDs and your instances stay** (like OLM), so uninstalling an
  operator never deletes a database.
- **Who may do what:** everyone who is logged in can browse OperatorHub. Installing needs `admin` in
  the target namespace (Subscriptions aggregate into `admin`); operators that install cluster-wide
  objects need a cluster admin.

```console
$ kubectl get packagemanifests
NAME             CATALOG          PROVIDER                                               DEFAULT
cloudnative-pg   sk8s-operators   CloudNativePG community (built from source in the EU)   stable
$ kubectl -n cnpg-system get sub,csv
NAME                                              PACKAGE          SOURCE           CHANNEL   APPROVAL    INSTALLED                STATE
subscription.operators.sk8s.io/cloudnative-pg   cloudnative-pg   sk8s-operators   stable    Automatic   cloudnative-pg.v1.31.0   AtLatestKnown
```

## Adding an operator to the catalog

1. Add its source and version to `bundle/versions.env` (with a `# renovate:` comment) and build its
   binary and image in `bundle/build.sh` (`step_sources`, `step_binaries`, `step_images`).
2. Add `deploy/catalog/<name>/package.yaml`: display name, description, categories, suggested
   namespace, install modes, channels and examples (see the CloudNativePG one).
3. In `step_catalog`, write `catalog/<name>/package.yaml` and `catalog/<name>/<csv>.yaml` (the
   upstream install manifests with every image rewritten to `SK8S_REGISTRY/...`). The build fails if
   a manifest still points at a public registry.
