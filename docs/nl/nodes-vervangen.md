# Nodes vervangen en het node-OS kiezen

Een node wordt nooit ter plekke omgebouwd. Een andere OS-versie betekent: een nieuw template
bouwen en de nodes één voor één vervangen. Dat kan in de console (*Compute → Nodes → Replace
nodes*) of op de installer-host.

## Welk besturingssysteem

Een bundle bevat één of meer node-besturingssystemen; `./sk8s.sh bundle-info` toont ze. De
builder bepaalt welke, met `NODE_OS` in `bundle/versions.env` (de eerste is de standaard):

```bash
NODE_OS="ubuntu-26.04 debian-13"     # standaard; bekend: debian-12 debian-13 ubuntu-24.04 ubuntu-26.04
```

Elk besturingssysteem brengt zijn eigen nodepakketten, VM-image en LXC-rootfilesystem mee
(ongeveer 0,6 GB per extra). Debian komt van de Debian-mirror in `versions.env`, Ubuntu van
`UBUNTU_MIRROR` (een EU-mirror) en de cloud-images van Canonical; voor Ubuntu is het pakket
`ubuntu-keyring` nodig op de builder. Kubernetes, containerd en de andere nodebinaries zijn op
elk besturingssysteem dezelfde in de EU gebouwde versies.

!!! info "Ubuntu 26.04 LTS is de standaard"
    Een bundle die met de standaard `NODE_OS` is gebouwd bevat Ubuntu 26.04 LTS (standaard) en
    Debian 13. Ubuntu 24.04-nodes zijn gebouwd en hebben op een testcluster gedraaid, inclusief
    het vervangen van alle nodes. Ubuntu 26.04 en Debian 12 gebruiken dezelfde bouwstappen maar
    hebben nog niet op een echt cluster gedraaid: probeer ze eerst op een testcluster.

!!! note "Alpine LXC"
    Renovate volgt het Alpine LXC-template (`ALPINE_LXC_RELEASE` in `bundle/os-templates.env`),
    zodat een nieuwe Alpine-release als PR verschijnt. Alpine is geen node-OS: `NODE_OS` kent
    alleen Debian en Ubuntu. Een nieuwe release-lijn van Alpine, Ubuntu of Debian is een seintje
    voor een mens (label `os-template`, nooit automerge), want een nieuw node-OS vraagt ook om
    `bundle/build.sh`, tests en docs. Ubuntu volgt alleen de LTS-lijnen (`xx.04`).

    De versies in de tabel in `README.md` volgen `bundle/versions.env`: Renovate past beide in één
    PR aan en `tests/check_renovate.py` (Lint) faalt als ze uit elkaar lopen.

Welk besturingssysteem de nodes krijgen, in deze volgorde:

1. een keuze in de console of met `./sk8s.sh node-os ID` (bewaard in de installer-state;
   `./sk8s.sh node-os reset` vergeet die),
2. `node_os` in `cluster.yml`,
3. de standaard van de bundle.

| Van | Naar | Hoe |
| --- | --- | --- |
| Debian 12 | Debian 13 | bundle met `debian-13`, nieuw template, nodes vervangen |
| Debian | Ubuntu 26.04 / 24.04 | bundle met die Ubuntu, kiezen, nieuw template, nodes vervangen |
| elk | zelfde release, nieuwere pakketten | nieuwere bundle, nieuw template, nodes vervangen |

```bash
./sk8s.sh node-os                   # wat de bundle bevat, * = gekozen
./sk8s.sh node-os ubuntu-26.04      # kiezen
./sk8s.sh rebuild-template
./sk8s.sh replace-nodes all
```

Een cluster mag gemengd draaien zolang de vervanging duurt; *Compute → Nodes* toont het
besturingssysteem per node.

## Volgorde en veiligheid

- Workers: eerst gedraind, dan vervangen. Control planes één per keer, met een etcd-snapshot
  vooraf en een gezondheidscontrole van de overige etcd-leden voor en na elke stap.
- Begin met een testcluster; vervang als laatste de eerste control plane (die houdt vaak het API-VIP).
