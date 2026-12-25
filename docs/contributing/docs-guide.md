# Documentation guide

How the sovereign-k8s documentation is organised and written. Follow it for new pages; bring an
old page in line when you change it anyway.

## Three kinds of page

Every page is one of three kinds. A page that mixes them is hard to scan: the reader who wants the
steps has to read the background, and the reader who wants the background has to skip the steps.

| Kind | Answers | Title form | Template |
|---|---|---|---|
| Concept | What is it, and why does it work this way? | A noun phrase: "Air-gap bundle" | [Concept](templates/concept.md) |
| Procedure | How do I do one task? | Starts with a verb: "Replace a node" | [Procedure](templates/procedure.md) |
| Reference | What are the exact values? | A noun phrase: "cluster.yml settings" | [Reference](templates/reference.md) |

When a subject needs all three, write three pages and link them. A short procedure may open with
two or three sentences of context; anything longer belongs in a concept page.

## Where pages go

| Directory | Holds |
|---|---|
| `docs/getting-started/` | The first install, start to finish |
| `docs/concepts/` | Concepts that span more than one component |
| `docs/configuration/` | One page per area of `cluster.yml` |
| `docs/install/`, `docs/autoscaling/`, `docs/console/`, `docs/operators/` | Concept and procedure pages for that component |
| `docs/reference/` | Reference pages, and how the parts fit together |
| `docs/security/` | The security review, threat model, runbook and compliance mapping |
| `docs/adr/` | Decision records |
| `docs/dev/` | For people who change sovereign-k8s itself |
| `docs/contributing/` | This guide and the page templates |
| `docs/nl/` | Dutch pages |

File names are lower case with hyphens: `replace-nodes.md`. Add every new page to `nav` in
`zensical.toml`; the docs build is strict and fails on a broken link.

## Writing a procedure

A procedure has these parts, in this order. Leave out a part that has nothing to say, but do not
reorder them.

1. **Introduction.** One or two sentences: what the reader will have at the end, and when to do this.
2. **Prerequisites.** What must already be true, as a list. State them as facts
   ("You are logged in as a cluster administrator"), not as steps.
3. **Procedure.** Numbered steps.
4. **Verification.** How the reader can tell that it worked.
5. **Troubleshooting** or **Next steps**, when useful.

Rules for steps:

- One action per step. Start with the verb: "Open", "Run", "Set".
- Say where before what: "On the installer host, run:" and "In `cluster.yml`, set:".
- Put every command and every file fragment in a code block of its own, with the language set.
- Show the output only when the reader has to compare it with something. Mark it as example output.
- Put the result of a step in the same step, after the command, not in a step of its own.
- A procedure with more than about ten steps is two procedures.

## Style

- Write to the reader as "you". Use the present tense and the active voice: "The updater verifies
  the signature", not "The signature will be verified".
- Use short sentences and one idea per sentence. Many readers are not native speakers of English.
- Write the name of a setting, command, file or Kubernetes object in backticks, exactly as typed:
  `node_os`, `./sk8s.sh deploy`, `NodePool`.
- Use the same word for the same thing everywhere. The words below are fixed.
- Put placeholders in angle brackets and say what they stand for: `<cluster-name>`.
- Use sentence case for headings: "Replace a node", not "Replace A Node".
- Do not write "simply", "just" or "easy", and do not promise how long something takes.
- Use admonitions sparingly: `!!! note` for something helpful, `!!! warning` for something that
  loses data or access. Not more than one or two on a page.

### Fixed words

| Write | Not |
|---|---|
| bundle | package, release tarball |
| installer host | deploy host, bastion |
| control-plane node, worker node | master, minion |
| console | dashboard, web UI |
| project | namespace, when you mean a namespace made through the console |
| node pool | machine set, worker group |
| identity provider | IdP, SSO server |

### Example values

Examples must work as written on a test cluster and must not point at a real site.

| For | Use |
|---|---|
| Domains | `example.eu` |
| Addresses | `192.168.1.0/24` |
| Cluster name | `lab` |
| Proxmox nodes | `pve1`, `pve2`, `pve3` |
| Users | `alice@example.eu` |

## Screenshots

Take screenshots with `tools/screenshots/`, which runs the real console against a mock backend
with example data. Do not take them from a live cluster. Add the light and the dark theme when the
page shows both.

## Dutch pages

The Dutch pages in `docs/nl/` are written, not machine-translated; their own rules are in
[Documentatiegids](../nl/documentatiegids.md). Translate a page when you can
check the result; otherwise leave it and say so in the pull request. Keep commands, setting names
and console labels in English, as the reader sees them on screen.

## Check your change

```bash
pip install -r requirements-docs.txt
zensical build --strict
```

`zensical serve` shows a preview on `http://localhost:8000` that reloads when you save.
