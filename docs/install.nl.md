# Installatie

## Installeren met één regel

**Linux** (Debian, Ubuntu en andere 64-bit distributies):

```sh
curl -fsSL https://docs.jbogaert.be/clusterforge/install.sh | CF_LANGUAGE=nl bash
```

**Windows** (PowerShell, met Docker Desktop):

```powershell
$env:CF_LANGUAGE = 'nl'; irm https://docs.jbogaert.be/clusterforge/install.ps1 | iex
```

Dezelfde regel opnieuw uitvoeren **werkt bij**: je `.env` wordt nooit overschreven.

Op een minimale Debian voer je eerst `apt install curl` uit; als root laat je `sudo` weg in de commando's op deze pagina.

## Vereisten

Gemeten op een verse installatie (Debian 13-LXC, in rust na het inrichten): ClusterForge gebruikt ongeveer **480 MB RAM** na 10 minuten en ongeveer **670 MB** zodra er data in staat, plus **1,1 GB schijf** en de container-images.

**Alleen de kern** (server, PostgreSQL, VictoriaMetrics, NATS; optionele onderdelen uit):

|  | Minimum | Aanbevolen |
| --- | --- | --- |
| CPU | 2 kernen, x86-64 (amd64) of ARM64 | 2–4 kernen |
| RAM | 1,5 GB | 2 GB |
| Schijf | 10 GB vrij | 20 GB op SSD |

**Met alles** (netwerkscannercontainer, alle plugins aan, veel nodes, 90 dagen metrics):

|  | Minimum | Aanbevolen |
| --- | --- | --- |
| CPU | 2 kernen | 4 kernen |
| RAM | 2 GB | 4 GB |
| Schijf | 20 GB vrij | 40 GB op SSD (meer als je metrics langer dan 90 dagen bewaart) |

| Software en netwerk | |
| --- | --- |
| Besturingssysteem | 64-bit Linux (Debian 12/13 of Ubuntu 24.04 LTS aangeraden), of Windows 10/11 met Docker Desktop (WSL 2) |
| Docker | Docker Engine met Docker Compose v2 (het Linux-script biedt aan Docker te installeren) |
| Proxmox-LXC | Unprivileged, met nesting en keyctl aan |
| Poorten | 8443 (webinterface en agents via HTTPS, zelfondertekend certificaat), 8080 (webinterface via gewone HTTP, voor een reverse proxy met TLS) en 4222 (agents) |

- **Windows:** Docker Desktop heeft zelf geheugen nodig: reken op minstens **4 GB** RAM in de pc (8 GB aanbevolen).
- **ClusterForge als eigen HA-cluster** (3 nodes): per node ongeveer hetzelfde als hierboven, plus 150–250 MB voor PostgreSQL/Patroni.
- **AI-plugins:** het model draait op je eigen Ollama-machine, niet op ClusterForge; RAM/VRAM hangt af van het model (ongeveer 0,5 GB voor qwen3:0.6b, 5–6 GB voor 8B-modellen).

De scripts controleren CPU, RAM en vrije schijfruimte tegen het minimum van de kern (Windows: 4 GB RAM voor Docker Desktop) en stoppen eronder bij een nieuwe installatie (`CF_SKIP_CHECKS=1` gaat toch door; bij bijwerken waarschuwen ze alleen); onder de aanbevolen waarden waarschuwen ze alleen. Windows is prima om ClusterForge te proberen; draai het voor echte clusters op Linux: de netwerkscanner en ClusterForge naar een eigen cluster verhuizen hebben Linux nodig.

## Wat het script doet

1. Controleert de machine (CPU-architectuur en kernen, RAM, vrije schijfruimte).
2. **Linux:** installeert Docker met het officiële script van [get.docker.com](https://get.docker.com) als het ontbreekt, nadat het je dat vraagt. **Windows:** biedt `winget install -e --id Docker.DockerDesktop` aan als Docker Desktop ontbreekt; start Docker Desktop daarna en voer het commando opnieuw uit.
3. Controleert dat Docker draait en Compose v2 heeft.
4. Haalt `compose.yaml` van de versie die het installeert (de laatste release, `CF_VERSION`, of de versie waarop je `.env` vastgezet is) naar `/opt/clusterforge` (Windows: `%USERPROFILE%\clusterforge`).
5. Bij een nieuwe installatie: schrijft `.env` met een willekeurig databasewachtwoord en hoofdsleutel (alleen voor jou leesbaar). Een bestaande `.env` wordt **nooit** overschreven.
6. Bij bijwerken: maakt eerst een back-up van de database in `backups/` (de vijf nieuwste blijven staan).
7. Voert `docker compose pull` en `docker compose up -d` uit, wacht tot de server gezond is, biedt aan het eerste beheerdersaccount te maken en toont het adres.

### Opties

Zet ze vóór het commando, bv. `curl -fsSL https://docs.jbogaert.be/clusterforge/install.sh | CF_BIND=127.0.0.1 bash`, of in PowerShell eerst `$env:CF_LANGUAGE = 'nl'`.

| Variabele | Standaard | Betekenis |
| --- | --- | --- |
| `CF_DIR` | `/opt/clusterforge` (Windows: `%USERPROFILE%\clusterforge`) | Installatiemap |
| `CF_BIND` | `0.0.0.0` (Windows: `127.0.0.1`) | Adres van de webinterface; `127.0.0.1` = alleen via een reverse proxy op dezelfde machine |
| `CF_LANGUAGE` | `en` | Standaardtaal van de webinterface (`en` of `nl`) |
| `CF_VERSION` | `latest` | Image-tag voor een nieuwe installatie, bv. `v0.22.0` (vanaf de volgende release ook `0.22.0`) |
| `NONINTERACTIVE` | — | `1` = niets vragen (installeert Docker als het ontbreekt; maakt geen beheerdersaccount) |
| `CF_SKIP_CHECKS` | — | `1` = doorgaan onder de minimale vereisten |

`CF_BIND`, `CF_LANGUAGE` en `CF_VERSION` gelden alleen bij een nieuwe installatie; daarna pas je ze aan in `.env`.

## Eerste keer aanmelden

Het script vraagt een gebruikersnaam en wachtwoord voor het eerste beheerdersaccount. Overgeslagen? Voer uit:

```sh
cd /opt/clusterforge && sudo docker compose exec server clusterforge-server admin create -username admin
```

Open `https://<deze machine>:8443` en meld je aan. De browser waarschuwt voor het zelfondertekende certificaat; vergelijk de sleutel met die van het installatiescript. Gewone HTTP op poort 8080 is er voor een reverse proxy. Een beheerdersaccount stelt bij de eerste aanmelding tweestapsverificatie in (een authenticator-app).

### Buitengesloten?

Op de aanmeldpagina geeft *Wachtwoord vergeten of kan niet inloggen?* een herstelcode. Maak er op de server een tijdelijk wachtwoord van:

```sh
cd /opt/clusterforge && sudo docker compose exec server clusterforge-server user reset <herstelcode>
```

Is de aanmeldpagina zelf niet bereikbaar, herstel het account dan op naam:

```sh
cd /opt/clusterforge && sudo docker compose exec server clusterforge-server user reset -user admin
```

Het tijdelijke wachtwoord werkt één keer. Bij de volgende aanmelding kies je een nieuw wachtwoord en stel je tweestapsverificatie opnieuw in. `clusterforge-server user list` toont de accounts.

!!! warning "Bewaar je hoofdsleutel"
    `CF_MASTER_KEY` in `.env` versleutelt de opgeslagen geheimen (Proxmox-token, Git-tokens, ...). Bewaar een kopie buiten de machine. Zonder moet je die geheimen opnieuw invullen.

## Achter een reverse proxy

Laat je reverse proxy (Nginx, Nginx Proxy Manager, Caddy, Traefik) naar `http://<server>:8080` wijzen met TLS en WebSockets aan, en zet in `.env`:

```sh
CF_SECURE_COOKIES=true
CF_TRUST_PROXY_HEADERS=true   # alleen als de server enkel via de proxy bereikbaar is
CF_BIND=127.0.0.1             # als de proxy op dezelfde machine draait
```

en voer `docker compose up -d` uit in de installatiemap.

## Zelf installeren met Docker Compose

```sh
sudo mkdir -p /opt/clusterforge && cd /opt/clusterforge
sudo curl -fsSLO https://raw.githubusercontent.com/jbogaert-labs/clusterforge/main/compose.yaml
sudo tee .env >/dev/null <<EOF
POSTGRES_PASSWORD=$(openssl rand -hex 32)
CF_MASTER_KEY=$(openssl rand -hex 32)
CF_BIND=0.0.0.0
CF_SECURE_COOKIES=false
CF_DEFAULT_LANGUAGE=nl
EOF
sudo chmod 600 .env
sudo docker compose up -d
```

Alle instellingen staan bij [Configuratie](configuration.nl.md).

## Zelf bouwen

Voor ontwikkeling, of om eigen wijzigingen te draaien. `deploy/docker-compose.yml` bouwt het image op de machine zelf:

```sh
git clone https://github.com/jbogaert-labs/clusterforge.git && cd clusterforge/deploy
cp .env.example .env   # en pas aan
docker compose up -d --build
```

Bouwen vraagt ongeveer 3 GB geheugen.

## Verwijderen

!!! danger "Dit wist alle data"
    De commando's hieronder wissen de database, de metrics, de bewaarde geheimen en de images. Daarna is niets meer terug te halen. Bewaar eerst een kopie van `.env` en een databaseback-up (`backups/`) als je ze misschien terug wilt.

Op de server, als root:

```sh
cd /opt/clusterforge && sudo docker compose down -v --rmi all
cd / && sudo rm -rf /opt/clusterforge
```

`down -v --rmi all` stopt de containers en verwijdert ze met hun volumes, netwerk en images. Docker zelf blijft geïnstalleerd.

Op Windows (PowerShell): `cd $env:USERPROFILE\clusterforge; docker compose down -v --rmi all`, en verwijder daarna die map.

Verwijder de agents van je nodes zoals beschreven onder [Agents](agents.md#verwijderen).

## Agents op je nodes

Zie [Agents](agents.nl.md): installeren met een ondertekende, vastgepinde `agent.sh`.
