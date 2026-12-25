# CI en releases

Wat er op een pull request draait, wat er na een merge draait en hoe een release tot stand komt.
De workflowbestanden in `.github/workflows/` zijn leidend; deze pagina is de kaart.

## Workflows

| Workflow | Start bij | Doet |
|---|---|---|
| `Lint` | elke push en pull request | gofmt, `go vet`, Go-tests en build; controle op materiaal van derden; de build van de console-UI is actueel; Ansible-syntax, ansible-lint en templates renderen; beveiligingscontroles; toegankelijkheid |
| `Unit tests` | elke push en pull request | Go-tests met de race detector, in willekeurige volgorde, met dekkingsgrenzen; een korte fuzz-run; tests van de console-UI; Python-tests |
| `reviewdog` | pull requests, pushes naar `main` | actionlint, shellcheck, ruff, yamllint en ansible-lint als opmerkingen bij de gewijzigde regels |
| `Docs` | wijzigingen onder `docs/` | bouwt de site met `--strict`; op `main` publiceert hij die ook |
| CodeQL | pull requests, pushes naar `main` | code scanning; bevindingen staan onder **Security**, **Code scanning** |
| `govulncheck` | dagelijks | bekende kwetsbaarheden in de Go-code van `main` |
| `bundle-scan` | wekelijks | rapport van kwetsbaarheden in de nieuwste bundle waarvoor een fix bestaat; staat uit tot je het aanzet |
| `pr-issue` | pull request geopend of gesloten | opent een issue voor de pull request en sluit die weer |
| `automerge` | pull requests voor afhankelijkheden | merget patch- en minor-updates van Renovate zodra alle andere controles zijn geslaagd |
| `auto-release` | een gemergede pull request, en wekelijks | start `release` als `main` commits heeft sinds de laatste tag |
| `release` | `auto-release`, of met de hand | draait `Lint` en `Unit tests` op de commit, zet de tag en publiceert de release notes |
| `bundle` | een nieuwe tag, of met de hand | bouwt en ondertekent de bundle, alleen op een eigen EU-builder |

## Waar een pull request aan moet voldoen

Elke controle moet groen zijn voordat een pull request wordt gemerged. Overgeslagen controles
(`Docs / deploy`, `automerge`) zijn normaal.

Als een controle faalt:

1. Open de gefaalde job en lees de eerste fout, niet de laatste regel.
2. Reproduceer hem lokaal met het bijbehorende `make`-doel uit [Testen](testen.md).
3. Heeft de fout niets met je wijziging te maken en slaagt hij bij opnieuw draaien, dan is het
   een wankele test. Draai de job opnieuw en open een issue met de naam van de test en de
   shuffle-seed uit het log.

## Labels

| Label | Gevolg |
|---|---|
| `release:minor`, `release:major` | De release na deze merge verhoogt de minor- of major-versie |
| `no-release` | Mergen start geen release; de wijziging gaat mee met de volgende |
| `no-automerge` | Een pull request voor een afhankelijkheid wacht op een mens |

## Hoe een release tot stand komt

1. Een pull request wordt gemerged in `main`.
2. `auto-release` bepaalt de volgende versie uit de labels van de pull requests sinds de laatste
   tag en start `release`.
3. `release` draait `Lint` en `Unit tests` op precies die commit. Alleen als beide slagen, maakt
   hij de tag `v<major>.<minor>.<patch>` en een GitHub-release.
4. `bundle` bouwt de bundle voor de tag. Dat gebeurt alleen als de repositoryvariabele
   `SK8S_RUNNER` een eigen runner noemt die een EU- of EER-land opgeeft. Zonder die variabele
   wordt de job overgeslagen, want een bundle wordt nooit op een runner van GitHub gebouwd.

Een release in deze repository is de tag met zijn notes. Een cluster wordt bijgewerkt vanaf een
bundle: een tag zonder bundle verandert niets aan een cluster. Zie
[Automatisch updaten](updates.md).

De volledige pagina (Engels): [CI and releases](../dev/ci.md).
