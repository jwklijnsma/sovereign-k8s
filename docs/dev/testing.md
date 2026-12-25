# Testing

What the tests cover, where they live and how to run them. Read this before you add a test.

## The kinds of test

| Kind | Lives in | Run with | Needs |
|---|---|---|---|
| Go unit tests | `internal/<package>/*_test.go`, next to the code | `make unit-go` | Go |
| Go fuzz tests | `Fuzz*` functions in the same files | `make fuzz` | Go |
| Console UI unit tests | `console-ui/src/*.test.ts(x)` | `make unit-ui` | Node.js |
| Python unit tests | `tests/unit/test_*.py` | `make unit-py` | Python, pytest, ruff |
| Template rendering | `tests/render-*.yml`, `tests/check_rendered.py` | `make render` | Ansible |
| Security baseline | `tests/check_security.py` | `make lint` | Ansible |
| Script and logic tests | `tests/*.sh`, `tests/*-logic.yml` | `make bundle-test` | Bash, Ansible, OpenSSL |
| Accessibility | `tests/a11y.py` | see [Console overview](../console/overview.md#accessibility) | Playwright |

No test needs a Proxmox VE host, a Kubernetes cluster or network access. Tests that talk to an
API talk to a fake one that the test starts itself. This is what lets every test run on a pull
request, and it is a rule: a test that needs real infrastructure is not a unit test and does not
go in these directories.

## Run the tests

- Everything CI runs for unit tests:

    ```bash
    make unit
    ```

- One Go package, as CI runs it:

    ```bash
    go test -race -shuffle=on -count=1 ./internal/console/
    ```

- One Go test, with its log output:

    ```bash
    go test -race -count=1 -v -run 'TestSingleSignOnFlow' ./internal/console/
    ```

- A failure that only shows up in CI is often an ordering problem. CI prints the seed
  (`-test.shuffle <number>`); pass it to reproduce the order:

    ```bash
    go test -race -shuffle=<number> -count=1 ./internal/autoscaler/
    ```

Reports are written to `reports/`: a JUnit file and the Go coverage profile.

## Coverage floors

`tests/go_coverage.py` holds a floor per Go package, in percent of statements, and
`make unit-go` fails when a package drops below its floor. The `main` packages under `cmd/` are
exempt: they only wire things together.

When you add tests, raise the floor of that package to a little under the new value, in the same
pull request. A floor is never lowered to make a pull request pass.

## Write a Go test

Follow the tests that are already there.

- **Standard library only.** No assertion or mocking libraries, the same rule as for the code.
  Compare with `if got != want { t.Errorf(...) }`.
- **Fake the other side over HTTP.** Start an `httptest.Server` that answers like the
  Kubernetes API, the Proxmox VE API or an identity provider, and point the real client at it.
  The fakes are in the `*_test.go` files: `fakeAPI` and `fakeIDP` in `internal/console`,
  `fakePVE` in `internal/pve`, and `fake_test.go` in `internal/autoscaler` and `internal/operator`.
- **Use a table for cases that differ in input only.** A `map[string]struct{...}` with
  `t.Run(name, ...)` gives every case a name in the output.
- **Name the test after the behaviour**, not after the function: `TestDestroy` is fine for one
  function, `TestLoginNeverRedirectsOffSite` says what would break.
- **Test the refusals.** For every check that protects something, add the case that it must
  refuse, and assert that nothing happened afterwards: no API call, no file left behind, no
  session cookie.
- **Make the failure message say what was expected.** Someone reads it in a CI log without the
  source next to it.
- **Tests must pass in any order and in parallel with other packages.** No fixed ports, no
  shared files outside `t.TempDir()`, no `time.Sleep` to wait for something: poll for the
  condition with a deadline.
- **Use example values**: `lab`, `pve1`, `192.168.1.x`, `alice@example.eu`.

After you write a test, break the code it protects and check that the test fails. A test that
cannot fail protects nothing.

## Write a Python test

Python tests cover the helper scripts in `bundle/`, `tests/` and `tools/`. They import the script
as a module (see `tests/unit/conftest.py`) and call its functions; a script must therefore keep
its work in functions and only start it under `if __name__ == "__main__":`. Calls to an outside
service are replaced by a fake, as in `tests/unit/test_osv_scan.py`.

## Write a console UI test

UI tests use Vitest with jsdom and live next to the source file they test. Test the logic
(`util.ts`, `api.ts`, hooks, the router) rather than the markup of a page; the accessibility check
covers the rendered pages.

## What is not tested here

A full install on Proxmox VE, a bundle build and an update of a running cluster need real
machines. They are not part of CI in this repository. Before a release that changes one of
them, run it on a test cluster and say in the pull request what you ran.
