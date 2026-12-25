# Build dependencies

What you need on a machine to build sovereign-k8s and run its tests. To install a cluster you
need less: see [Requirements](../getting-started/requirements.md).

## Tools

| Tool | Version | Needed for |
|---|---|---|
| Go | the `toolchain` line in `go.mod` | the four binaries, Go tests |
| Node.js | `console-ui/.nvmrc` | the console UI and its tests |
| Python | 3.13 or newer | helper scripts, Python tests, Ansible |
| Ansible (`ansible-core`), `ansible-lint` | current | deploying, template rendering tests |
| `ruff`, `pytest`, `pyyaml` | current | Python lint and tests |
| `shellcheck` | current | shell lint |
| OpenSSL | 3 | bundle signature tests |
| Zensical | `requirements-docs.txt` | the documentation site |
| Playwright | `requirements-a11y.txt` | the accessibility check only |

The Go code uses the standard library only, so `go build` needs no network access and there is no
`go.sum` to keep up to date. The console UI is the one part with third-party packages at build
time; its build is committed in `web/static`, so building the binaries does not need Node.js.

## Set up

1. Install Go and Node.js in the versions above.
2. Install the Python tools:

    ```bash
    python3 -m venv .venv && . .venv/bin/activate
    pip install ansible-core ansible-lint pyyaml ruff pytest shellcheck-py
    pip install -r requirements-docs.txt
    ```

3. Build the binaries:

    ```bash
    make build
    ```

## Verification

- Run the linters and the unit tests:

    ```bash
    make lint unit
    ```

    Both end without an error on a clean checkout of `main`.

## Building a bundle

A bundle is built on a dedicated EU builder, not on a development machine. The builder needs a
C toolchain and more; the list is in the header of `.github/workflows/bundle.yml` and the steps
are in [Air-gap bundle](../install/bundle.md).
