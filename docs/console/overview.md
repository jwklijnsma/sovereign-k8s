# The console

`https://console.apps.<cluster>.<domain>` - an OpenShift-style web console for plain Kubernetes.
It is one small Go binary with its web files built in (React and PatternFly, the design system of the OpenShift console; no CDN, no telemetry).

![console overview](../assets/console-overview.png)

## How it talks to the cluster

The browser only talks to the console. The console forwards every Kubernetes call to the API
server **with the logged-in user's own token**, so a user sees and changes exactly what RBAC
allows them. The console's own service account is used for only two things: asking "may this
user do X?" (SubjectAccessReview), and creating requested projects.

Sessions are encrypted cookies (AES-256-GCM); the console keeps no state and runs with two replicas.

## Perspectives

**Administrator** — Overview, Projects, Events; Workloads (Pods, Deployments, StatefulSets,
DaemonSets, Jobs, CronJobs, ConfigMaps, Secrets); Networking (Services, Routes = Ingresses,
NetworkPolicies); Storage; Compute (Nodes, **NodePools**, Node replacements); User Management (users and groups,
RoleBindings, ClusterRoleBindings, Roles, ServiceAccounts); Administration (cluster settings,
quotas, limit ranges, CRDs).

**Developer** — +Add (deploy an image from the cluster registry with a service and a route),
Topology, Project, Project access.

Every object has Details, **YAML** (edit and save), Events, and for pods **Logs**.
Nodes can be cordoned and [replaced](../reference/replace-nodes.md) from the current template, and a new node template asked for in Cluster Settings; Deployments, StatefulSets and NodePools can be scaled with − / +.

## Logging in

- **Single sign-on** through Dex (local users, LDAP, Keycloak, ...).
- **Token** (for service accounts or break-glass), when `SK8S_ALLOW_TOKEN_LOGIN=true`.

## Changing the console

The UI lives in `console-ui/` (React, TypeScript and [PatternFly](https://www.patternfly.org/) React,
built with Vite). The build output goes to `web/static/` and is committed, so the Go binary and the
offline bundle build without Node.js.

```sh
make console-ui                                    # npm ci + type check + build into web/static
cd console-ui && SK8S_CONSOLE_URL=https://console.apps.<cluster>.<domain> npm run dev   # live reload against a running console
```

CI rebuilds the console and fails when `web/static` does not match the source.

## Light and dark

The console follows your operating system's light or dark setting. The sun/moon button in the
top bar switches between the two with one click; the user menu also has **System default** to
follow the operating system again. The choice is kept in your browser.

![The console in the dark theme](../assets/console-overview-dark.png)

## Accessibility

CI checks the console with [axe-core](https://github.com/dequelabs/axe-core) against the WCAG 2.2
level A and AA rules, in the light and the dark theme. Automated rules only find part of the
problems, so this prevents regressions; it is not a conformance statement.

```bash
python3 tools/screenshots/mock_server.py web/static &
python3 tests/a11y.py
```

## security.txt

Set `security_txt` in `cluster.yml` and the console serves
[RFC 9116](https://www.rfc-editor.org/rfc/rfc9116) `/.well-known/security.txt`, so whoever finds a
vulnerability in your installation knows where to report it. It needs no login.

```yaml
security_txt:
  contacts: ["mailto:security@example.eu"]
  expires: "2027-12-31T00:00:00Z"
```

After `expires` the file answers 404 until you set a new date and deploy again.

## Screenshots in these docs

The screenshots are taken from the real console with a small mock backend that serves example
data (cluster `lab`, `192.168.1.x`, `example.eu`), so no real cluster is shown:

```bash
python3 tools/screenshots/mock_server.py web/static &
CHROME=/usr/bin/google-chrome python3 tools/screenshots/take.py docs/assets
```

Run it again after a change to the console's layout or navigation. The two OperatorHub
screenshots are not part of this script yet.
