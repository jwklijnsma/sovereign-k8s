# Een cluster installeren

Installeer sovereign-k8s op Proxmox VE vanaf een ondertekende bundle. Aan het eind heb je een
draaiend cluster, de console en de admin-login.

## Vereisten

- Je locatie voldoet aan de [eisen](../getting-started/requirements.md): Proxmox VE, de adressen
  en een machine waarop Ansible draait. Die machine is de installer host.
- Je hebt een bundle, `sk8s-bundle-<versie>.tar`, gebouwd op je EU-builder. Zie
  [Air-gap bundle](../install/bundle.md).
- Je hebt de publieke sleutel van die builder.

## Procedure

1. Haal op de installer host de installer op:

    ```bash
    git clone https://github.com/jwklijnsma/sovereign-k8s /root/sovereign-k8s
    cd /root/sovereign-k8s
    ```

    Op een locatie zonder internet kopieer je een checkout van de release.

2. Zet de publieke sleutel van je builder in `keys/sk8s-builder.pub`. De installer weigert een
   bundle die niet met deze sleutel is ondertekend.

3. Vul in `inventory/hosts.yml` je Proxmox-host in.

4. Vul in `group_vars/all/cluster.yml` de clusternaam, het netwerk en de groottes in. Zie
   [cluster.yml](../configuration/cluster.md).

5. Importeer de bundle:

    ```bash
    ./sk8s.sh bundle-import /media/usb/sk8s-bundle-<versie>.tar
    ```

    De handtekening en elke checksum worden gecontroleerd voordat er iets wordt uitgepakt.

6. Rol uit:

    ```bash
    ./sk8s.sh deploy
    ```

    Dit bouwt de template, de machines, de registry, Kubernetes en het platform. De laatste taak
    toont hoe je inlogt: het adres van de console, waar het admin-wachtwoord staat, het adres van
    de API en de plek van de kubeconfig.

7. Voeg `.work/state/<clusternaam>/pki/ca.crt` toe aan de vertrouwde certificaatautoriteiten van
   je browser of besturingssysteem. Tot die tijd waarschuwt de browser dat het certificaat van
   de console niet wordt vertrouwd, omdat het cluster zijn eigen certificaten ondertekent.

## Controle

1. Controleer op de installer host het cluster:

    ```bash
    ./sk8s.sh status
    ```

    Elke node is `Ready`.

2. Open het adres van de console en log in als de admin-gebruiker. De pagina **Overview** toont
   de versie van het cluster, en elke cluster operator is beschikbaar.

## Hierna

- LDAP of Keycloak toevoegen: [Identity and login](../configuration/identity.md)
- Teams projecten geven: [Projects and RBAC](../console/rbac.md)
- Nodes vervangen door een nieuwe OS-versie: [Nodes vervangen](nodes-vervangen.md)
- Automatisch updaten: [Automatisch updaten](updates.md)
