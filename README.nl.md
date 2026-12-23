<p align="center">
  <img src="docs/assets/logo.svg" alt="ClusterForge" width="96">
</p>

<h1 align="center">ClusterForge</h1>

<p align="center">
  <b>Een homelabbeheerder voor Proxmox en Linux-nodes: clusters met hoge beschikbaarheid, updates, back-ups, firewall en monitoring vanuit één plek.</b><br>
  <a href="README.md">English</a> · Nederlands
</p>

<p align="center">
  <a href="https://github.com/jbogaert-labs/clusterforge/releases"><img src="https://img.shields.io/github/v/release/jbogaert-labs/clusterforge?include_prereleases" alt="Release"></a>
  <a href="LICENSE"><img src="https://img.shields.io/github/license/jbogaert-labs/clusterforge" alt="Licentie"></a>
  <!-- Geactiveerd na de securitytestronde:
  <a href="https://scorecard.dev/viewer/?uri=github.com/jbogaert-labs/clusterforge"><img src="https://api.scorecard.dev/projects/github.com/jbogaert-labs/clusterforge/badge" alt="OpenSSF Scorecard"></a>
  <a href="https://github.com/jbogaert-labs/clusterforge/actions/workflows/codeql.yml"><img src="https://github.com/jbogaert-labs/clusterforge/actions/workflows/codeql.yml/badge.svg" alt="CodeQL"></a>
  <a href="https://www.bestpractices.dev/projects/PROJECT_ID"><img src="https://www.bestpractices.dev/projects/PROJECT_ID/badge" alt="OpenSSF Best Practices"></a>
  -->
</p>

<p align="center">
  <a href="https://docs.jbogaert.be/clusterforge/nl/"><b>📖 Documentatie</b></a> ·
  <a href="https://github.com/jbogaert-labs/clusterforge/issues">💬 Vragen &amp; ideeën</a> ·
  <a href="https://github.com/sponsors/Jonasz1996">💖 Sponsor</a> ·
  <a href="https://buymeacoffee.com/jbogaertlabs">☕ Koop me een koffie</a>
</p>

<p align="center">
  <img src="docs/assets/screenshots/overview.nl.png" alt="Overzicht van ClusterForge" width="900">
</p>

<details>
<summary>Meer schermafbeeldingen</summary>

| | |
|---|---|
| ![Clusters](docs/assets/screenshots/clusters.nl.png) | ![Nodes](docs/assets/screenshots/nodes.nl.png) |
| ![Updates](docs/assets/screenshots/updates.nl.png) | ![Back-ups](docs/assets/screenshots/backups.nl.png) |

<sub>Schermafbeeldingen met verzonnen voorbeeldgegevens.</sub>

</details>

> [!WARNING]
> **Experimenteel.** ClusterForge beheert elke dag mijn eigen Proxmox-homelab van 5 nodes, maar het verandert snel en maakt echte wijzigingen op je servers (pakketten, firewall, databases). Begin op testmachines, houd back-ups bij en verwacht ingrijpende wijzigingen vóór v1.0.

## Belangrijkste functies

- **Clusters met HA**: app-clusters van 3 nodes met een gedeeld virtueel IP, PostgreSQL (Patroni) of MariaDB (Galera) met automatische failover en zelfherstel.
- **Lichte agent** op elke node: inventaris, gezondheid, pakketupdates en commando's, geen SSH-sleutels nodig.
- **Updates waar je op kunt rekenen**: een databasedump of snapshot vóór app-updates (standaard aan als de database verandert), rolling updates node per node.
- **Back-ups**: elke nacht dumps van de databases die het beheert, Proxmox- en PBS-back-ups in beeld, en hersteltests in een sandbox.
- **Firewall en verharding** per node, met automatisch terugdraaien als een controle na het toepassen faalt.
- **Monitoring**: ingebouwd met hosts, templates, triggers en alarmen, of een Zabbix-integratie, plus een beveiligingsoverzicht (SOC) en meldingen via ntfy en mail.
- **Publiceren**: zet een app in een paar klikken online achter je reverse proxy (Nginx Proxy Manager) en SSO (Authentik).
- **App-catalogus**: installeer de andere jbogaert-labs-apps als HA-pakket. Engelse en Nederlandse interface.

## Snel starten

**Linux** (Debian, Ubuntu, Proxmox-LXC, … met of zonder Docker):
```bash
curl -fsSL https://docs.jbogaert.be/clusterforge/install.sh | CF_LANGUAGE=nl bash
```

**Windows** (PowerShell, met Docker Desktop): `$env:CF_LANGUAGE = 'nl'; irm https://docs.jbogaert.be/clusterforge/install.ps1 | iex`

Het script controleert je systeem, biedt aan Docker te installeren, maakt een `.env` met willekeurige geheimen en start ClusterForge.
Hetzelfde commando opnieuw uitvoeren werkt bij; je `.env` wordt nooit overschreven.
Daarna vraagt het het eerste beheerdersaccount (dat bij de eerste aanmelding tweestapsverificatie instelt) en toont het de URL.

Op een minimale Debian voer je eerst `apt install curl` uit; als root laat je `sudo` weg in de commando's van deze pagina en de documentatie.

### Probeer het in 10 minuten

Geen cluster en geen Proxmox nodig. Eén Linux-machine volstaat: een kleine VM, een LXC-container of een reserve-pc met 2 kernen en 2 GB RAM.

1. Voer de installatieregel hierboven uit (ongeveer 3 minuten, vooral images downloaden).
2. Open het adres dat het toont, meld je aan en stel tweestapsverificatie in.
3. Ga naar *Nodes → Agent installeren* en voer het getoonde commando uit op dezelfde machine. De agent meldt zich binnen een minuut aan.
4. Kijk rond: inventaris, pakketupdates, firewall- en verhardingscontroles, het beveiligingsoverzicht. Er verandert niets op de machine tot je op een knop drukt.
5. Klaar? Verwijder alles met de stappen onder [Verwijderen](https://docs.jbogaert.be/clusterforge/nl/install/#verwijderen).

## Vereisten

| | Minimum | Aanbevolen |
|---|---|---|
| CPU | 2 kernen (amd64 of arm64) | 2-4 kernen |
| RAM | 1,5 GB | 2 GB |
| Schijf | 10 GB | 20 GB SSD |
| Software | Docker met Compose v2 (het script kan Docker installeren) | Proxmox VE 8+ voor de beheerde nodes |
| Proxmox-LXC | Unprivileged, met nesting en keyctl aan | |
| Nodes (agent) | 64-bit Linux met systemd (of FreeBSD, TrueNAS) | |

Gemeten op een verse installatie: ongeveer 480 MB RAM na 10 minuten en ongeveer 670 MB zodra er data in staat, plus 1,1 GB schijf en de images. Met alle optionele onderdelen aan (netwerkscanner, alle plugins, veel nodes): minimum 2 GB RAM en 20 GB, aanbevolen 4 kernen, 4 GB en 40 GB. Windows met Docker Desktop vraagt 4 GB RAM. Details: [Installatie](https://docs.jbogaert.be/clusterforge/nl/install/#vereisten).

## Andere manieren om te installeren

- **Docker Compose met de hand**: download [`compose.yaml`](compose.yaml) en [`.env.example`](.env.example), vul de geheimen in, `docker compose up -d`. Zie [Installatie](https://docs.jbogaert.be/clusterforge/nl/install/).
- **Agent op je nodes**: na de eerste aanmelding toont *Nodes → Agent installeren* een commando van één regel voor elke Linux-host of LXC-container.
- **ClusterForge in HA**: draai de server zelf op 3 nodes met een gedeeld VIP. Zie [Hoge beschikbaarheid](https://docs.jbogaert.be/clusterforge/nl/ha/).

## Documentatie

[Installatie](https://docs.jbogaert.be/clusterforge/nl/install/) ·
[Agents](https://docs.jbogaert.be/clusterforge/nl/agents/) ·
[Clusters &amp; HA](https://docs.jbogaert.be/clusterforge/nl/ha/) ·
[Bijwerken](https://docs.jbogaert.be/clusterforge/nl/updating/) ·
[Beveiliging](https://docs.jbogaert.be/clusterforge/nl/security/)

## Beveiliging

Een kwetsbaarheid gevonden? Open **geen** publiek issue. Meld het privé zoals beschreven in [SECURITY.md](SECURITY.md).

## Steun het project

ClusterForge is gratis. Helpt het je, dan kun je me [💖 sponsoren op GitHub](https://github.com/sponsors/Jonasz1996) of [☕ een koffie kopen](https://buymeacoffee.com/jbogaertlabs). Zo blijven de updates komen.

## Over dit project

Built by a sysadmin as a homelab hobby, developed with the help of AI (Claude) and tested daily on a multi-node Proxmox cluster.
The code is largely "vibe-coded" with Claude: I design, test and run it, the AI writes most of the code. Review it like you would any young project before trusting it with important data.

Gebouwd door een systeembeheerder als homelabhobby, ontwikkeld met hulp van AI (Claude) en dagelijks getest op een Proxmox-cluster met meerdere nodes. De code is grotendeels "gevibecodet" met Claude: ik ontwerp, test en draai het, de AI schrijft de meeste code. Bekijk het zoals elk jong project voor je er belangrijke gegevens aan toevertrouwt.

## Licentie

[GNU AGPL-3.0](LICENSE). Je mag het gebruiken, aanpassen en delen; bied je een aangepaste versie als dienst aan, dan deel je ook je wijzigingen.
