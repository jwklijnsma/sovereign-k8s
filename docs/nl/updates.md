# Automatisch updaten

Zet in *Cluster Settings → Details* **Update automatically** aan (ClusterVersion
`spec.autoUpdate.enabled: true`). Zodra de updater in het cluster een bundle heeft gecontroleerd,
installeert hij die zelf, één node tegelijk en op elk uur.

- Elke bundle wordt **één keer** geprobeerd. Mislukt het, dan toont de console waarom en probeert
  niets het opnieuw tot een cluster-admin op **Update** klikt (**Try again**).
- Een bundle met een **oudere bouwdatum dan de draaiende release** wordt nooit automatisch
  geïnstalleerd, en een versie die niet te lezen is ook niet.
- Zelf op **Update** klikken gaat altijd voor.
- Laat de EU-builder elke nieuwe bundle pushen (`bundle/push.sh`, een CI-job op je eigen runner)
  en een release gaat zonder tussenkomst van gemerged pull request naar draaiend cluster. Zet die
  job en het token bij je eigen sitegegevens, niet in deze repository.

```bash
kubectl patch clusterversion version --type merge -p '{"spec":{"autoUpdate":{"enabled":true}}}'
```

Volledige uitleg (Engels): [Air-gap bundle](../install/bundle.md).
