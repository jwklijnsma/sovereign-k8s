# ADR-0002: Compile everything on an EU builder

**Status:** accepted
**Requirement:** 5.19 to 5.22 supplier and ICT supply chain

## Context

The project promises that no image built outside Europe runs in the cluster.

## Options

- Use upstream release images: fast, but built elsewhere.
- Use images from an EU-hosted registry: hosting place says nothing about where they were built.
- Compile from pinned source tags on a builder the operator declares to be in the EU/EEA.

## Decision

Compile from source on that builder. See [what "built in Europe" means](../concepts/sovereignty.md).

## Consequences

- The builder has to follow every upstream build recipe, and a full build takes hours.
- The country is a signed claim, not independent proof (SK8S-SEC-019).
- Source code, build tools and OS packages still come from upstream projects.
