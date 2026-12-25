# Nederlandse documentatie

sovereign-k8s zet **Kubernetes** op **Proxmox VE** neer zonder internettoegang. Alle software
wordt op je eigen EU-builder uit broncode gecompileerd en komt in één ondertekende bundle. De
console werkt zoals die van OpenShift (projecten, RBAC, single sign-on) en workers schalen
zichzelf.

Deze Nederlandse pagina's vatten de belangrijkste onderdelen samen. De volledige referentie
staat in het Engels in de rest van deze site.

- [Nodes vervangen en het node-OS kiezen](nodes-vervangen.md) — Ubuntu 26.04 LTS (standaard),
  Ubuntu 24.04 LTS, Debian 13, Debian 12, Fedora CoreOS (experimenteel).
- [Automatisch updaten](updates.md) — nieuwe bundles zonder klik installeren.
- [Een cluster installeren](installeren.md) — van bundle tot draaiend cluster; de
  [eisen](../getting-started/requirements.md) staan in het Engels.
- [Bijdragen](bijdragen.md), [Testen](testen.md), [CI en releases](ci.md) en de
  [Documentatiegids](documentatiegids.md) — voor wie sovereign-k8s zelf wil veranderen.
- Overzicht in de [Nederlandse README](https://github.com/jwklijnsma/sovereign-k8s/blob/main/README.nl.md).
