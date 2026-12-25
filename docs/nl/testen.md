# Testen

Wat de tests dekken, waar ze staan en hoe je ze draait. Lees dit voordat je een test toevoegt.

## De soorten tests

| Soort | Staat in | Draaien met | Nodig |
|---|---|---|---|
| Go-unittests | `internal/<package>/*_test.go`, naast de code | `make unit-go` | Go |
| Go-fuzztests | `Fuzz*`-functies in dezelfde bestanden | `make fuzz` | Go |
| Unittests van de console-UI | `console-ui/src/*.test.ts(x)` | `make unit-ui` | Node.js |
| Python-unittests | `tests/unit/test_*.py` | `make unit-py` | Python, pytest, ruff |
| Templates renderen | `tests/render-*.yml`, `tests/check_rendered.py` | `make render` | Ansible |
| Beveiligingsbasis | `tests/check_security.py` | `make lint` | Ansible |
| Script- en logicatests | `tests/*.sh`, `tests/*-logic.yml` | `make bundle-test` | Bash, Ansible, OpenSSL |
| Toegankelijkheid | `tests/a11y.py` | zie [Console](../console/overview.md#accessibility) | Playwright |

Geen enkele test heeft een Proxmox VE-host, een Kubernetes-cluster of netwerktoegang nodig. Een
test die met een API praat, praat met een nagemaakte API die de test zelf start. Daardoor kan elke
test op een pull request draaien, en het is een regel: een test die echte infrastructuur nodig
heeft, hoort niet in deze mappen.

## De tests draaien

- Alles wat CI aan unittests draait:

    ```bash
    make unit
    ```

- Eén Go-package, zoals CI het draait:

    ```bash
    go test -race -shuffle=on -count=1 ./internal/console/
    ```

- Een fout die alleen in CI optreedt, komt vaak door de volgorde. CI toont de seed
  (`-test.shuffle <getal>`); geef die mee om dezelfde volgorde te krijgen:

    ```bash
    go test -race -shuffle=<getal> -count=1 ./internal/autoscaler/
    ```

## Dekkingsgrenzen

`tests/go_coverage.py` bevat per Go-package een ondergrens, in procenten van de statements.
`make unit-go` faalt als een package onder zijn grens komt. De `main`-packages onder `cmd/` zijn
uitgezonderd.

Voeg je tests toe, verhoog dan in dezelfde pull request de grens van dat package tot iets onder
de nieuwe waarde. Een grens gaat nooit omlaag om een pull request te laten slagen.

## Een Go-test schrijven

- **Alleen de standaardbibliotheek.** Geen bibliotheken voor asserties of mocks.
- **Maak de andere kant na over HTTP.** Start een `httptest.Server` die antwoordt als de
  Kubernetes-API, de Proxmox VE-API of een identity provider, en laat de echte client ermee
  praten. De nagemaakte servers staan in de `*_test.go`-bestanden.
- **Gebruik een tabel** voor gevallen die alleen in invoer verschillen, met `t.Run(naam, ...)`.
- **Noem de test naar het gedrag**, niet naar de functie.
- **Test de weigeringen.** Voeg voor elke controle die iets beschermt het geval toe dat geweigerd
  moet worden, en controleer dat er daarna niets is gebeurd: geen API-aanroep, geen bestand, geen
  sessiecookie.
- **Tests slagen in elke volgorde.** Geen vaste poorten, geen gedeelde bestanden buiten
  `t.TempDir()`, geen `time.Sleep` om op iets te wachten.
- **Gebruik voorbeeldwaarden**: `lab`, `pve1`, `192.168.1.x`, `alice@example.eu`.

Maak na het schrijven van een test de code die hij beschermt stuk, en controleer dat de test
faalt. Een test die niet kan falen, beschermt niets.

## Wat hier niet wordt getest

Een volledige installatie op Proxmox VE, het bouwen van een bundle en het updaten van een draaiend
cluster hebben echte machines nodig. Dat zit niet in de CI van deze repository. Draai het op een
testcluster voordat je iets uitbrengt dat daaraan raakt, en zeg in de pull request wat je hebt
gedraaid.

De volledige pagina (Engels): [Testing](../dev/testing.md).
