# Security policy

## Reporting a vulnerability

Please do not open a public issue. Use GitHub's private vulnerability reporting
(**Security → Report a vulnerability** on this repository). You get an answer within 5 working days. Fixes for
confirmed issues ship in a new signed bundle, and the advisory is published when the fix is out.

## Supported versions

Only the latest release and `main` receive security fixes. A fix reaches a site when its operator builds a new
bundle, imports it and runs `./sk8s.sh deploy`.

## Security documentation

- [Security review](docs/security/review.md): findings, fixes and accepted risks
- [Threat model](docs/security/threat-model.md)
- [ISO 27001 / BIO2 control mapping](docs/security/compliance.md)
- [Runbook](docs/security/runbook.md): key rotation, incidents, backups, live checks
- [Remediation log](docs/security/remediation-log.md)
