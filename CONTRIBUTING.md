# Contributing to sovereign-k8s

Thank you for helping. This page is the short version; the details are in the documentation:

| You want to | Read |
|---|---|
| Run the tests, or add one | [Testing](docs/dev/testing.md) |
| Know what CI runs on your pull request | [CI and releases](docs/dev/ci.md) |
| Set up a machine to build and test | [Build dependencies](docs/dev/dependencies.md) |
| Write or change documentation | [Documentation guide](docs/contributing/docs-guide.md) |
| Report a vulnerability | [SECURITY.md](SECURITY.md) - not a public issue |

## Before you open a pull request

1. Make one change per pull request. A fix and an unrelated clean-up are two pull requests.
2. Add or change a test that fails without your change. See [Testing](docs/dev/testing.md) for
   where each kind of test lives.
3. Update the documentation in the same pull request when behaviour, a setting or a command changes.
4. Run the checks that CI runs:

    ```bash
    make lint unit
    ```

5. If you changed `console-ui/`, rebuild the committed build and commit it:

    ```bash
    make console-ui
    ```

## Rules that are specific to this project

These come from what sovereign-k8s promises its users, so a pull request that breaks one is not merged.

- **Standard library only in Go.** No new Go module dependencies
  ([ADR-0004](docs/adr/0004-go-standard-library-only.md)).
- **Nothing is downloaded at install time.** Everything a cluster needs is in the signed bundle
  ([ADR-0001](docs/adr/0001-offline-signed-bundle.md)).
- **Built in the EU from source.** No prebuilt binaries or images from elsewhere
  ([ADR-0002](docs/adr/0002-eu-built-from-source.md)).
- **Original work only.** Do not copy code, text, icons or screenshots from other products. The
  console resembles a familiar layout on purpose; it shares no code or assets with it. See
  [Licences and trademarks](docs/legal.md).
- **Example values in examples.** Use `example.eu`, `192.168.1.x` and names such as `lab` in docs,
  tests and screenshots. Never the addresses or host names of a real site.

## Commits and pull requests

- Write the subject as `area: what changes`, in the imperative and under 72 characters, for example
  `console: serve /.well-known/security.txt`. Areas in use: `console`, `bundle`, `autoscaler`,
  `operator`, `updater`, `ci`, `docs`, `security`, `release`, `tests`.
- Explain why in the body when the subject does not say it.
- Pull requests are squash-merged, so the pull request title becomes the commit on `main`.
- An issue is opened for every pull request and closed with it. You do not create it yourself.
- Merging one of your pull requests starts a patch release. Label the pull request
  `release:minor` or `release:major` for a larger bump, or `no-release` to hold it for the next one.

## Larger changes

Open an issue first when a change adds a component, a setting that users must understand, or a new
kind of dependency. Decisions of that size get a [decision record](docs/adr/README.md).

By contributing you agree that your work is licensed under the [Apache License 2.0](LICENSE).
