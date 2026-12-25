# sovereign-k8s — offline Kubernetes op Proxmox VE, gebouwd in Europa

[![Lint](https://github.com/jwklijnsma/sovereign-k8s/actions/workflows/lint.yml/badge.svg)](https://github.com/jwklijnsma/sovereign-k8s/actions/workflows/lint.yml)
[![Docs](https://github.com/jwklijnsma/sovereign-k8s/actions/workflows/docs.yml/badge.svg)](https://jwklijnsma.github.io/sovereign-k8s/)
[![Release](https://img.shields.io/github/v/release/jwklijnsma/sovereign-k8s?sort=semver)](https://github.com/jwklijnsma/sovereign-k8s/releases)

🇬🇧 [English README](README.md)

Zet **Kubernetes** op **Proxmox VE** neer **zonder internettoegang**, draait **alleen software die
op je eigen EU-builder is gecompileerd**, en geeft je een **webconsole in OpenShift-stijl met
projecten en RBAC** en **workers die zichzelf schalen** — zoals [Shiftmox](https://github.com/jwklijnsma/shift-mox),
maar zonder OpenShift.

> sovereign-k8s is een onafhankelijk project, niet verbonden aan of goedgekeurd door Red Hat, Inc. "Red Hat" en "OpenShift" zijn handelsmerken van hun eigenaar en worden alleen gebruikt om te beschrijven waar de console op lijkt. Zie [NOTICE](NOTICE) en de [juridische pagina](docs/nl/legal.md).

📖 **Documentatie: <https://jwklijnsma.github.io/sovereign-k8s/>** (Nederlandse pagina's: [nl/](docs/nl/index.md))

```text
EU-builder (self-hosted runner, SK8S_BUILD_COUNTRY=NL)
  upstream-tags ─► uit broncode compileren ─► images FROM scratch / eigen Debian-basis
                ─► manifest + SHA256SUMS + handtekening ─► sk8s-bundle-<versie>.tar
                                                              │  (USB, intern netwerk)
air-gapped locatie                                            ▼
  sk8s.sh bundle-import (handtekening, checksums, EU-herkomst) ─► Ansible ─► Proxmox VE
     registry-VM (alleen lezen) · control plane ×3 (kube-vip) · workers · NodePools (autoscaling)
     console + Dex SSO ─► Kubernetes RBAC         admission: images alleen uit het cluster-register
```

![De console](docs/assets/console-overview.png)

## Functies

- **Volledig offline** — OS-image, OS-pakketten (standaard Ubuntu 26.04 LTS, Debian 13 optioneel),
  Kubernetes, elk containerimage en de deploy-code zitten in één ondertekende bundle. Alleen
  `ansible.builtin` wordt gebruikt; ter plaatse wordt niets gedownload.
- **SBOM** — CycloneDX-bestanden voor elk image, de node-software en de broncode, ondertekend met
  de bundle. [SBOM](docs/install/bundle.md#sbom)
- **Alleen in de EU gebouwd** — de bundle-build weigert op GitHub-hosted runners of op een builder
  die geen EU/EER-land opgeeft; elke binary en elk image wordt uit vastgepinde upstream-tags
  gecompileerd (images `FROM scratch` of van een Debian-basis uit een EU-mirror, gebouwd met
  `--network=none`). Ter plaatse worden handtekening, checksums, herkomst en elke image-digest
  gecontroleerd; het register is alleen-lezen; containerd bereikt geen ander register; een
  admission-policy weigert images van elders. [Details en grenzen](docs/concepts/sovereignty.md)
- **Console in OpenShift-stijl** — Administrator- en Developer-perspectief, projecten met
  self-service-aanvragen en een projectsjabloon (quota, limieten, netwerkisolatie), gebruikers/groepen
  en rolbindingen, logs, YAML bewerken, "+Add" deployen met een route, NodePools met − / + en
  autoscaling-instellingen. Werkt met het eigen token van de gebruiker: het geeft nooit meer rechten dan RBAC.
- **Single sign-on** — Dex als OAuth-server van het cluster (lokale gebruikers, LDAP, je Keycloak);
  de API-server controleert de ID-tokens zelf.
- **HA-adressen zoals OpenShift** — keepalived (VRRP met health checks) houdt het API-VIP op de
  control plane en het apps-VIP op de router-nodes; kube-vip is het alternatief.
  [HA-adressen](docs/configuration/ha.md)
- **LoadBalancer-adressen** — optioneel **MetalLB**, uit broncode gebouwd: adrespools via
  layer 2 (ARP), BGP naar je routers, of beide. [MetalLB](docs/configuration/loadbalancer.md)
- **security.txt** — optioneel [RFC 9116](docs/console/overview.md#securitytxt)-contactbestand voor je
  installatie, geserveerd door de console.
- **Routerbescherming** — limieten op aantal verzoeken per clientadres en HSTS op alles onder
  `*.apps`, standaard aan. [Routerbescherming](docs/configuration/router.md)
- **Keuze van podnetwerk** — kube-router (klein, standaard), **Calico** met alle opties
  (eBPF-, nftables- of iptables-dataplane, BGP, VXLAN/IPIP, WireGuard-versleuteling, Typha,
  LoadBalancer-IPAM, hostbescherming, globale policies en tiers) of **Cilium** (eBPF
  kube-proxy-vervanging, VXLAN/Geneve of native routing, WireGuard, Hubble, BGP, L2-aankondigingen,
  LoadBalancer-IPAM, host-firewall). [Podnetwerk](docs/configuration/networking.md)
- **GitOps** — optioneel **Flux** (source-, kustomize-, helm- en notification-controllers) of
  **Argo CD** (webinterface achter de single sign-on van het cluster, Applications en
  ApplicationSets), uit broncode gebouwd: het cluster volgt een Git-repository op je eigen netwerk.
  [GitOps](docs/configuration/gitops.md)
- **Veilig of licht: VM's of LXC-containers** — elke node een QEMU/KVM-VM met eigen kernel
  (standaard), of een privileged LXC-container die de Proxmox-kernel deelt voor een fractie van de
  overhead; per rol als je wilt (bijv. een containerregister naast VM-nodes).
  [VM's of LXC-containers](docs/configuration/guests.md)
- **Node-OS kiezen en vervangen** — Ubuntu 26.04 LTS (standaard), Ubuntu 24.04 LTS, Debian 13,
  Debian 12 of Fedora CoreOS (experimenteel, alleen VM-nodes), te kiezen in de console of met `./sk8s.sh node-os`. Nodes worden nooit ter plekke
  aangepast: bouw een nieuw template en vervang workers en control planes één voor één (etcd wordt
  bij elke stap gecontroleerd). Renovate let ook op nieuwe Alpine- (LXC-template), Ubuntu- en
  Debian-releases. [Nodes vervangen](docs/nl/nodes-vervangen.md)
- **Autoscaling workers** — `NodePool` = MachineSet + ClusterAutoscaler: pending pods klonen een
  worker-VM van het gouden template en voegen die toe via de QEMU guest agent (geen SSH, geen
  statusbestand); inactieve workers worden gedraind en verwijderd.
- **Zelfde toolchain als Shiftmox** — Zensical-docs op GitHub Pages, workflows voor lint / docs /
  release / auto-release / automerge / renovate / reviewdog, plus `bundle` (EU-builder).
- **Klein en controleerbaar** — de console en de autoscaler zijn twee Go-binaries die alleen de
  standaardbibliotheek gebruiken.

## Snel starten

```bash
# op de EU-builder (of: Actions → bundle → Run workflow op je self-hosted runner)
SK8S_BUILD_COUNTRY=NL SK8S_SIGNING_KEY_FILE=~/sk8s-builder.key bundle/build.sh all
# een oudere Kubernetes-lijn in plaats van de standaard 1.38: K8S_MINOR=1.37 (of 1.36) bundle/build.sh all

# op locatie
git clone https://github.com/jwklijnsma/sovereign-k8s && cd sovereign-k8s
$EDITOR inventory/hosts.yml group_vars/all/cluster.yml
./sk8s.sh bundle-import sk8s-bundle-<versie>.tar
./sk8s.sh deploy
./sk8s.sh status
./sk8s.sh node-os ubuntu-26.04     # optioneel: de standaard van een nieuwe bundle
./sk8s.sh replace-nodes all        # later: elke node opnieuw van een nieuwer template (nieuwe OS-versie)
```

Kort de eisen: Proxmox VE 8/9, een subnet met twee VIP's en een adresbereik voor autoscaling
workers, DNS voor `api.`, `*.apps.` en `registry.<cluster>.<domein>` (of laat sovereign-k8s
`/etc/hosts` schrijven), en een EU-builder met Docker en `mmdebstrap`.

## Wat er in het cluster draait

Zie de tabel met componenten en versies in de [Engelse README](README.md#what-runs-in-the-cluster)
(die komt uit `bundle/versions.env`).

## Ontwikkeling

```bash
make test lint render bundle-test   # Go-tests, linters, templates renderen, ondertekening heen en terug
make unit                           # unittests: Go (dekkingsgrenzen), console-UI (Vitest), Python (pytest)
zensical serve                      # docs-preview (pip install -r requirements-docs.txt)
```

Wil je bijdragen? Begin bij [CONTRIBUTING.md](CONTRIBUTING.md) (Engels): hoe je test, wat CI
draait en hoe de documentatie wordt geschreven.

Licentie: Apache-2.0
