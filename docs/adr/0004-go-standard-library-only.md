# ADR-0004: Own Go services use the standard library only

**Status:** accepted
**Requirement:** 8.28 secure coding

## Context

The console, autoscaler, operator and updater hold powerful credentials.

## Options

- Use client-go and controller libraries: less code of our own, many third-party modules.
- Standard library only: a small own API client, nothing else to trust.

## Decision

No third-party Go modules.

## Consequences

- No Go module supply chain to follow; only the toolchain.
- The Kubernetes client code is ours to write and test.
- This covers the Go services, not the console UI, which uses npm packages.
