# Nodes vervangen en het node-OS kiezen

Een node wordt nooit ter plekke omgebouwd. Een andere OS-versie betekent: een nieuw template
bouwen en de nodes één voor één vervangen. Dat kan in de console (*Compute → Nodes → Replace
nodes*) of op de installer-host.

## Welk besturingssysteem

Een bundle bevat één of meer node-besturingssystemen; `./sk8s.sh bundle-info` toont ze. De
builder bepaalt welke, met `NODE_OS` in `bundle/versions.env` (de eerste is de standaard):

```bash
NODE_OS="ubuntu-26.04 debian-13"     # standaard; bekend: debian-12 debian-13 ubuntu-24.04 ubuntu-26.04 fedora-coreos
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

### Fedora CoreOS (experimenteel)

`fedora-coreos` voegt Fedora CoreOS toe als node-OS, alleen voor VM-nodes: het is een
onveranderbaar image en kan niet als LXC-container draaien (de installer weigert het als een
node een LXC-container is). Het is niet de standaard en niet in de standaard `NODE_OS`; voeg het
toe om een bundle ermee te bouwen:

```bash
NODE_OS="ubuntu-26.04 fedora-coreos" bundle/build.sh all
```

- **Image**: het `proxmoxve`-image van Fedora's `stable`-stream, vastgezet op de release uit de
  stream-metadata en gecontroleerd met beide checksums.
- **Pakketten**: geen `apt`. De paar pakketten die de nodes nodig hebben (keepalived,
  conntrack-tools, ipset, python3, python3-bcrypt, python3-libselinux, qemu-guest-agent) worden
  door `bundle/fcos-rpms.sh` opgelost en gedownload van `FEDORA_MIRROR` (een EU-mirror) en bij het
  bouwen van het template offline op het image gelegd met `rpm-ostree install -C`. Het image heeft
  geen python en geen guest-agent; de installer zet die eerst via SSH neer.
- **Gebruikers**: Proxmox kan alleen de eerste gebruiker (`core`) een SSH-sleutel geven; het
  templateproces maakt `sk8s` aan met de installer-sleutel, zodat elke node net als op elk ander OS
  bereikt wordt.
- **SELinux** staat op permissive op de nodes, automatische updates (`zincati`) staan uit en de tijd
  komt van chrony met je `time.ntp_servers`.
- **Clones**: Ignition draait maar één keer, in de template-bouw-VM, en kan in een clone niet
  opnieuw draaien. Een kleine unit in het template (`sk8s-cloudinit`) leest het adres, de
  DNS-servers en de naam die Proxmox op de cloud-init-drive van de clone zet en past die toe voordat
  het netwerk start. Daar leunen de autoscaler en het vervangen van nodes op; de autoscaler hoeft
  niet te veranderen.

!!! warning "Experimenteel"
    Fedora's pakketten en image worden gebouwd door Red Hat/Fedora in de Verenigde Staten (de
    Kubernetes-binaries en alle containerimages blijven de in de EU gebouwde versies). Het pad is
    stap voor stap op een Proxmox-testcluster geprobeerd; een volledig cluster op Fedora CoreOS en
    het vervangen van nodes ermee hebben nog niet gedraaid. Probeer het eerst op een testcluster.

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
