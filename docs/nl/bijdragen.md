# Bijdragen

De korte versie voor wie sovereign-k8s zelf wil veranderen. De details staan op de pagina's
hieronder.

| Je wilt | Lees |
|---|---|
| De tests draaien of een test toevoegen | [Testen](testen.md) |
| Weten wat CI op je pull request draait | [CI en releases](ci.md) |
| Documentatie schrijven of aanpassen | [Documentatiegids](documentatiegids.md) |
| Een machine inrichten om te bouwen en te testen | [Build dependencies](../dev/dependencies.md) (Engels) |
| Een kwetsbaarheid melden | `SECURITY.md` in de repository, niet via een openbare issue |

## Voordat je een pull request opent

1. Eén wijziging per pull request.
2. Voeg een test toe, of pas er een aan, die zonder jouw wijziging faalt.
3. Werk de documentatie bij in dezelfde pull request als gedrag, een instelling of een commando
   verandert.
4. Draai de controles die CI ook draait:

    ```bash
    make lint unit
    ```

5. Heb je `console-ui/` gewijzigd, bouw dan de meegeleverde build opnieuw en commit die:

    ```bash
    make console-ui
    ```

## Regels van dit project

Deze regels volgen uit wat sovereign-k8s zijn gebruikers belooft. Een pull request die er één
breekt, wordt niet gemerged.

- **Alleen de standaardbibliotheek in Go.** Geen nieuwe Go-modules
  ([ADR-0004](../adr/0004-go-standard-library-only.md)).
- **Niets wordt gedownload tijdens de installatie.** Alles wat een cluster nodig heeft, zit in de
  ondertekende bundle ([ADR-0001](../adr/0001-offline-signed-bundle.md)).
- **Gebouwd in de EU, vanaf broncode.** Geen kant-en-klare binaries of images van elders
  ([ADR-0002](../adr/0002-eu-built-from-source.md)).
- **Alleen eigen werk.** Kopieer geen code, tekst, iconen of screenshots uit andere producten.
  Zie [Juridisch](legal.md).
- **Voorbeeldwaarden in voorbeelden.** Gebruik `example.eu`, `192.168.1.x` en namen als `lab` in
  docs, tests en screenshots. Nooit de adressen of hostnamen van een echte locatie.

## Commits en pull requests

- Schrijf het onderwerp als `gebied: wat er verandert`, in de gebiedende wijs en korter dan 72
  tekens, in het Engels. Bijvoorbeeld `console: serve /.well-known/security.txt`.
- Pull requests worden gesquasht: de titel van de pull request wordt de commit op `main`.
- Voor elke pull request wordt automatisch een issue geopend en weer gesloten.
- Het mergen van een pull request start een patch-release. Geef de pull request het label
  `release:minor` of `release:major` voor een grotere sprong, of `no-release` om te wachten tot
  de volgende.
