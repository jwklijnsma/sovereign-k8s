# ADR-0001: Deploy from one signed, offline bundle

**Status:** accepted
**Requirement:** 5.14 information transfer, 8.19 installation of software

## Context

Sites may have no internet access, and what gets installed has to be checkable before it runs.

## Options

- Pull from public registries during the deploy: simple, but needs internet and trusts each source.
- Mirror the registries on site: works offline after filling, with no single thing to verify.
- One signed archive with everything: verifiable as a whole, but large.

## Decision

One archive with a signed `SHA256SUMS`, checked before anything is unpacked. See [the bundle](../install/bundle.md).

## Consequences

- A site needs no network path to the outside.
- Every fix means building, moving and importing a new bundle.
- The signing key is the root of trust (SK8S-SEC-018).
