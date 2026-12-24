# ADR-0003: VMs by default, LXC only by explicit choice

**Status:** accepted
**Requirement:** 8.27 secure system architecture

## Context

LXC nodes are much lighter, but privileged containers share the kernel of the Proxmox host.

## Options

- VMs only: strongest separation, more overhead.
- LXC only: light, but a node compromise can reach the host.
- Both, with the safer one as default.

## Decision

VMs are the default. LXC needs an explicit acknowledgement (SK8S-SEC-006). See [VMs or LXC](../configuration/guests.md).

## Consequences

- Small installations can save resources and accept the risk knowingly.
- Two guest types have to be tested.
