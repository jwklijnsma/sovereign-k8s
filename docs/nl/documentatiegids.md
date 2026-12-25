# Documentatiegids

Hoe de documentatie van sovereign-k8s is ingedeeld en geschreven. De volledige gids is in het
Engels: [Documentation guide](../contributing/docs-guide.md). Deze pagina geeft de hoofdlijnen
en wat er voor Nederlandse pagina's bij komt.

## Drie soorten pagina's

| Soort | Beantwoordt | Titel |
|---|---|---|
| Concept | Wat is het, en waarom werkt het zo? | Een zelfstandig naamwoord: "Air-gap bundle" |
| Procedure | Hoe doe ik één taak? | Begint met een werkwoord: "Een cluster installeren" |
| Referentie | Wat zijn de precieze waarden? | Een zelfstandig naamwoord: "Instellingen in cluster.yml" |

Heeft een onderwerp alle drie nodig, schrijf dan drie pagina's en verwijs ernaar.

## Een procedure schrijven

Een procedure heeft deze delen, in deze volgorde:

1. **Inleiding.** Eén of twee zinnen: wat de lezer aan het eind heeft.
2. **Vereisten.** Wat al waar moet zijn, als feiten.
3. **Procedure.** Genummerde stappen: één handeling per stap, beginnend met het werkwoord, en
   eerst waar, dan wat ("Vul in `cluster.yml` ... in").
4. **Controle.** Hoe de lezer ziet dat het is gelukt.

## Stijl

- Spreek de lezer aan met "je". Gebruik de tegenwoordige tijd en de bedrijvende vorm.
- Korte zinnen, één gedachte per zin.
- Zet namen van instellingen, commando's, bestanden en Kubernetes-objecten tussen backticks,
  precies zoals je ze typt.
- Gebruik overal hetzelfde woord voor hetzelfde ding.
- Schrijf niet "simpelweg", "gewoon" of "makkelijk".

## Nederlandse pagina's

- Nederlandse pagina's staan in `docs/nl/` en zijn geschreven, niet machinaal vertaald.
- Laat commando's, namen van instellingen en labels in de console in het Engels, zoals de lezer
  ze op het scherm ziet. Vaste termen blijven ook Engels: bundle, installer host, node, console,
  node pool, identity provider.
- Verwijs naar de Engelse pagina als de Nederlandse een samenvatting is, en zeg dat erbij.
- Voorbeelden gebruiken dezelfde voorbeeldwaarden als de Engelse pagina's: `example.eu`,
  `192.168.1.0/24`, `lab`.

## Je wijziging controleren

```bash
pip install -r requirements-docs.txt
zensical build --strict
```
