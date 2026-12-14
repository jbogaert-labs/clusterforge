# Beveiliging

ClusterForge beheert infrastructuur met root-toegang via zijn agents. Dit zijn de standaarden en de stappen die het veilig houden.

## Een kwetsbaarheid melden

Open geen publiek issue. Meld het privé op GitHub: **Security → Report a vulnerability** op [de repository](https://github.com/jbogaert-labs/clusterforge/security). Het volledige beleid (reactietijden, ondersteunde versies, scope) staat in [SECURITY.md](https://github.com/jbogaert-labs/clusterforge/blob/main/SECURITY.md).

## Poorten en firewall

| Poort | Dienst | Wie heeft ze nodig |
| --- | --- | --- |
| 8080/tcp | Webinterface en API (gewone HTTP) | Alleen je reverse proxy, of je eigen pc tijdens het testen |
| 4222/tcp | NATS met TLS, voor de agents | Alleen de netwerken waar je agents staan |
| 8428/tcp | VictoriaMetrics (geen login) | Standaard niemand: gebonden aan `127.0.0.1`; open het alleen naar je Grafana (`CF_VM_BIND`) |

De scripts binden de webinterface op Linux aan `0.0.0.0` (op Windows `127.0.0.1`). Draait er een reverse proxy op dezelfde machine, zet dan `CF_BIND=127.0.0.1` in `.env` en voer `docker compose up -d` uit.

## TLS en beveiligingsheaders

ClusterForge zelf spreekt gewone HTTP op poort 8080: zet het achter een reverse proxy (Nginx Proxy Manager, Nginx, Caddy, Traefik) die TLS afhandelt, en zet daarna `CF_SECURE_COOKIES=true` (en `CF_TRUST_PROXY_HEADERS=true` als de server alleen via de proxy bereikbaar is). Laat de proxy HSTS en de gebruikelijke beveiligingsheaders toevoegen; zet WebSockets aan voor de live schermen.

## Accounts en geheimen

- Elk account meldt zich aan met een wachtwoord en kan (beheerders: moeten) tweestapsverificatie gebruiken. Single sign-on via OIDC is een toevoeging; de lokale login blijft werken.
- `.env` bevat het databasewachtwoord en `CF_MASTER_KEY`, die opgeslagen geheimen zoals Proxmox- en Git-tokens versleutelt. De scripts maken het bestand alleen leesbaar voor de eigenaar. Bewaar een kopie buiten de machine, maar nooit in een onversleutelde back-up die je netwerk verlaat.
- Agents zijn ondertekend (minisign) en vastgepind op een versie; de server weigert te oude agents. Zie [Agents](agents.nl.md).

## Geen telemetrie

ClusterForge stuurt niets over je installatie naar buiten. Zie [Privacy](privacy.nl.md) voor elke uitgaande verbinding die het kan maken.
