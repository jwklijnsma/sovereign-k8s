# CI and releases

What runs on a pull request, what runs after a merge, and how a release is made. The workflow
files in `.github/workflows/` are the source of truth; this page is the map.

## Workflows

| Workflow | Starts on | Does |
|---|---|---|
| `Lint` | every push and pull request | gofmt, `go vet`, Go tests and build; third-party content check; console UI build is up to date; Ansible syntax, ansible-lint and template rendering; security checks (govulncheck, `npm audit`, gitleaks, security baseline); accessibility |
| `Unit tests` | every push and pull request | Go tests with the race detector, in shuffled order, with coverage floors, on the Go version of `go.mod` and on the newest Go; a short fuzz run; console UI tests; Python tests on two Python versions |
| `reviewdog` | pull requests, pushes to `main` | actionlint, shellcheck, ruff, yamllint and ansible-lint, as comments on the changed lines |
| `Docs` | changes under `docs/` | builds the site with `--strict`; on `main` it also publishes it |
| CodeQL | pull requests, pushes to `main` | code scanning; findings appear under **Security**, **Code scanning** |
| `govulncheck` | daily | known vulnerabilities in the Go code and standard library of `main` |
| `bundle-scan` | weekly | report of fixable vulnerabilities in the newest bundle; off unless enabled, see [Air-gap bundle](../install/bundle.md) |
| `pr-issue` | pull request opened or closed | opens an issue for the pull request and closes it with the pull request |
| `automerge` | dependency pull requests | merges patch and minor updates from Renovate once every other check has passed |
| `auto-release` | a merged pull request, and weekly | starts `release` when `main` has commits since the last tag |
| `release` | `auto-release`, or by hand | runs `Lint` and `Unit tests` on the commit, tags it and publishes the release notes |
| `bundle` | a new tag, or by hand | builds and signs the bundle, on a self-hosted EU builder only |

## What a pull request must pass

Every check must be green before a pull request is merged, including the checks that run on the
push to the branch. Skipped checks (`Docs / deploy`, `automerge`) are expected.

When a check fails:

1. Open the failed job and read the first error, not the last line.
2. Reproduce it locally with the matching `make` target from [Testing](testing.md).
3. If the failure has nothing to do with your change and passes on a re-run, it is a flaky
   test. Re-run the job, and open an issue with the test name and the shuffle seed from the log
   so that it gets fixed.

## Labels

| Label | Effect |
|---|---|
| `release:minor`, `release:major` | The release after this merge bumps the minor or major version instead of the patch version |
| `no-release` | Merging does not start a release; the change goes out with the next one |
| `no-automerge` | A dependency pull request waits for a person |

## How a release is made

1. A pull request is merged into `main`.
2. `auto-release` works out the next version from the labels of the pull requests merged since
   the last tag, and starts `release`. Merges of dependency updates do not start one; they go out
   with the weekly run.
3. `release` runs `Lint` and `Unit tests` on that exact commit. Only when both pass does it
   create the tag `v<major>.<minor>.<patch>` and a GitHub release with notes generated from the
   merged pull requests.
4. `bundle` builds the air-gap bundle for the tag. It runs only when the repository variable
   `SK8S_RUNNER` names a self-hosted runner that declares an EU or EEA country; without it the job
   is skipped, because a bundle is never built on a GitHub-hosted runner. See
   [Air-gap bundle](../install/bundle.md).

A release in this repository is the tag and its notes. A cluster is updated from a bundle, so a
tag without a bundle changes nothing on a cluster. See [Releases and updates](../reference/releases.md).

To make a release by hand, or to try one without tagging: **Actions**, **release**,
**Run workflow**, and choose the bump or tick **Dry run**.

## Dependency updates

Renovate opens a pull request for every new version it tracks; what it tracks is listed in
[Releases and updates](../reference/releases.md). Patch and minor updates merge on their own when
CI is green. Major updates, and anything labelled `no-automerge`, wait for a person.

## Self-hosted runners

The repository variable `SK8S_RUNNER` holds the runner labels as a JSON list, for example
`["self-hosted","eu-builder"]`. When it is set, the workflows of this repository run there instead
of on GitHub-hosted runners; pull requests from forks always run on GitHub-hosted runners. Which
machine that is belongs to the site, not to this repository: keep host names, addresses and
credentials out of the workflows.
