# Privacy

**ClusterForge heeft geen telemetrie.** Het verzamelt geen gebruiksstatistieken, crashrapporten of iets over je installatie, en het "belt niet naar huis".

ClusterForge maakt alleen uitgaande verbindingen voor functies die je gebruikt. De tabellen hieronder geven elke externe host, wanneer ClusterForge hem contacteert en hoe je dat stopt. Er gaat niets over je installatie naar die hosts, behalve wat de functie nodig heeft (zoals de DNS-records van je eigen zone bij Cloudflare).

## Vanaf de ClusterForge-server

| Host | Wat en wanneer | Zo stop je het |
| --- | --- | --- |
| `security-tracker.debian.org` | Gegevens van de Debian Security Tracker, één keer per dag (plugin *Kwetsbaarheden*, standaard aan) | Zet de plugin uit |
| `www.cisa.gov` | De lijst met actief misbruikte kwetsbaarheden (KEV), één keer per dag (plugin *Kwetsbaarheden*) | Zet de plugin uit |
| `api.github.com` | De releases van ClusterForge, alleen als er een release-URL staat bij Instellingen → Over & updates; de releases van app-templates als je een app uitrolt of bijwerkt met versie `latest`; je repository bij GitOps | Laat de release-URL leeg; zet app-versies vast; koppel geen repository |
| `api.cloudflare.com` | Alleen met een API-token van Cloudflare (plugin *Cloudflare*): de DNS-records van je zone om de 6 uur en de adresreeksen van Cloudflare één keer per dag. Zonder token gebruikt ClusterForge zijn ingebouwde lijst met reeksen en contacteert het Cloudflare niet | Haal het token weg of zet de plugin uit |
| Publieke blocklists (`raw.githubusercontent.com` voor FireHOL, `www.spamhaus.org`, `feodotracker.abuse.ch`, `lists.blocklist.de`) | Alleen de lijsten die je toevoegt bij CrowdSec → Lijsten | Haal de lijst weg |
| `api.anthropic.com` | Alleen met de AI-plugin aan en een ingevulde cloud-API-sleutel; een lokale Ollama heeft geen externe host nodig | Laat de sleutel leeg |
| Proxmox, OPNsense, TrueNAS, PBS, Zabbix-API, mail- en chatdiensten (ntfy, mail, Discord, Slack, Telegram, webhook) | Alleen de systemen en kanalen die je koppelt | Ontkoppel ze |

## Vanaf de nodes

| Host | Wat en wanneer | Zo stop je het |
| --- | --- | --- |
| `deb.debian.org`, `security.debian.org` en andere pakketmirrors | Pakketupdates en de pakketten die een template installeert | Een eigen mirror in de APT-bronnen van de node |
| `mirror.gcr.io`, `ghcr.io`, `registry-1.docker.io`, `lscr.io`, `quay.io` | Container-images van de apps die je uitrolt; Docker op de nodes gebruikt `mirror.gcr.io` als registry-mirror | Een eigen registry-mirror |
| `github.com` | De releases van de agent en de apps, als je ze installeert of bijwerkt | Installeer uit een lokale kopie |
| `api.crowdsec.net`, `hub-data.crowdsec.net` | CrowdSec op de nodes (plugin *CrowdSec*): de community-blocklist en de collecties | Zet de plugin uit |
| `database.clamav.net` | Virusdefinities, als een template of de beveiligingstools ClamAV installeren | Installeer ClamAV niet |

Laat de release-URL leeg om nooit naar releases te kijken. De link "buy me a coffee" is een gewone link: er laadt niets van die site tot je erop klikt.
