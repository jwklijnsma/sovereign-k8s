# Decision records

Why sovereign-k8s is built the way it is. Each record names the security or sovereignty requirement
it serves (the control numbers are ISO 27001 Annex A, see [compliance](../security/compliance.md)).
Records 1 to 4 were written afterwards, from the existing code and documentation.

| # | Decision | Status |
|---|---|---|
| 1 | [Deploy from one signed, offline bundle](0001-offline-signed-bundle.md) | Accepted |
| 2 | [Compile everything on an EU builder](0002-eu-built-from-source.md) | Accepted |
| 3 | [VMs by default, LXC only by explicit choice](0003-vms-by-default.md) | Accepted |
| 4 | [Own Go services use the standard library only](0004-go-standard-library-only.md) | Accepted |

A new decision gets the next number, from [the template](template.md). A decision that changes gets
a new record that says which one it replaces.
