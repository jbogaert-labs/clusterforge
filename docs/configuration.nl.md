# Configuratie

De meeste instellingen staan in de webinterface (Instellingen). De server zelf stel je in met omgevingsvariabelen in `/opt/clusterforge/.env`; na een wijziging `docker compose up -d`. De volledige lijst met uitleg staat in `.env.example`.

| Variabele | Standaard | Betekenis |
| --- | --- | --- |
| `POSTGRES_PASSWORD` | — (verplicht) | Wachtwoord van de meegeleverde PostgreSQL |
| `CF_MASTER_KEY` | — | 64 hextekens (`openssl rand -hex 32`); versleutelt opgeslagen geheimen |
| `CF_IMAGE` | — | Het image en de tag die draait, bv. `ghcr.io/jbogaert-labs/clusterforge-server:v0.22.0` |
| `CF_BIND` | `127.0.0.1` | Adres van de webinterface op de host |
| `CF_SECURE_COOKIES` | `true` | `false` alleen om zonder TLS te testen. Over de ingebouwde HTTPS-poort zijn cookies altijd secure. |
| `CF_TLS_LISTEN` | `:8443` in `compose.yaml` | Ingebouwde HTTPS-poort voor agents en de webinterface, met het zelfondertekende NATS-certificaat. Leeg zet hem uit. Gepubliceerd op `CF_TLS_BIND` (standaard `CF_BIND`). |
| `CF_TRUST_PROXY_HEADERS` | `false` | `X-Forwarded-For` van elke client vertrouwen. Gebruik liever `CF_TRUSTED_PROXIES`; de server waarschuwt bij het starten als dit aan staat zonder. |
| `CF_TRUSTED_PROXIES` | — | Adressen of netwerken van je reverse proxy's, met komma's (`192.0.2.20, 10.0.5.0/24`). `X-Forwarded-For` telt dan alleen bij aanvragen van die adressen. |
| `CF_OIDC_ALLOW_HTTP` | `false` | Een `http://`-issuer voor SSO toestaan op een andere host dan localhost. Sleutels en tokens gaan dan onversleuteld over het netwerk. |
| `CF_NATS_BIND` / `CF_NATS_ADVERTISE` | `0.0.0.0` / — | Waar agents NATS bereiken (poort 4222) |
| `CF_SESSION_TTL` / `CF_SESSION_MAX_AGE` | `12h` / `720h` | Hoe lang sessies gelden |
| `CF_TEST_WINDOW` | `sun 03:00-05:00` | Venster voor geplande failover- en back-uptests |
| `CF_BACKUP_KEEP` / `CF_BACKUP_DIR` | `7` / `./backups` | Nachtelijke dumps van de database met Docker Compose: hoeveel er blijven (`0` maakt er geen) en waar |
| `CF_VM_RETENTION` | `90d` | Hoe lang metrics bewaard blijven |
| `CF_DEFAULT_LANGUAGE` | `en` | Standaardtaal van de webinterface (`en`, `nl`) |
| `CF_RELEASES_URL` | — | Waar nieuwe releases staan (`https://github.com/jbogaert-labs/clusterforge`); leeg = nooit kijken |
| `CF_RELEASES_IMAGE` | — | Image van de releases, zonder tag |
| `CF_DOCS_URL` / `CF_COFFEE_URL` | — | Links bij Instellingen → Over & updates |
| `TZ` | `UTC` | Tijdzone van planningen |

`CF_RELEASES_URL`, `CF_RELEASES_IMAGE`, `CF_DOCS_URL` en `CF_COFFEE_URL` kun je ook bij Instellingen → Over & updates instellen; wat je daar bewaart, wint.

## Plugins

Instellingen → Plugins zet functies aan en uit. Een plugin die uit staat, draait geen achtergrondlussen, zijn API antwoordt `404 plugin_off` en hij verdwijnt uit het menu. Zijn gegevens blijven, zodat weer aanzetten verdergaat waar hij stopte.

De lijst staat in groepen (monitoring, meldingen, beveiliging enzovoort) en heeft een zoekveld en filters voor aan, uit, nieuw en experimenteel. Een plugin die een andere plugin nodig heeft, zet die mee aan, en een plugin uitzetten die andere nodig hebben, zet die mee uit; de vraag noemt elke plugin die verandert voor er iets gebeurt.

Een plugin die met een update meekomt, staat uit. De lijst merkt hem als **Nieuw** en noemt de nieuwe plugins bovenaan, tot iemand de plugin aan- of uitzet, een beheerder *Markeer als gezien* kiest, of er 60 dagen voorbij zijn.

## Taal

Instellingen → Taal: elke gebruiker kiest zijn eigen taal; beheerders kiezen de standaard voor de installatie en de loginpagina.

## Huisstijl

Instellingen → Huisstijl (beheerders): een accentkleur, een logo en een achtergrond voor iedereen, ook op de aanmeldpagina. Zonder keuze ziet ClusterForge eruit zoals altijd, ook na een update.

- **Accentkleur**: kies ze met de kleurkiezer of typ ze als `#rrggbb`; de pagina toont ze meteen en *Bewaren* houdt ze bij. Tekst op een knop wordt bijna zwart of wit volgens de WCAG-luminantie (grens 0,179). Links, randen en focusringen worden in de lichte modus donkerder en in de donkere modus lichter tot ze een contrast van minstens 4,5:1 hebben, zodat elke kleur leesbaar blijft.
- **Logo**: in de bovenbalk, het menu en op de aanmeldpagina.
- **Achtergrond**: vult het scherm; de inhoud staat op een paneel in de kleur van het thema (90% dekkend, 12 px vervaging) en de bovenbalk is 82% dekkend. Met een schakelaar zet je ze uit zonder de foto te verliezen.
- **Uploads**: PNG, JPEG of WebP, tot 1 MB voor het logo en 5 MB voor de achtergrond. De server controleert het type aan de eerste bytes en weigert al de rest, ook SVG, want daar kan script in zitten.
- Alles staat in de database, zodat elke node van een ClusterForge-cluster hetzelfde toont en een back-up het meeneemt. Elk onderdeel heeft een eigen knop om terug te gaan naar de standaard; elke wijziging staat in het logboek.

Licht, donker of zoals het systeem blijft de keuze van elke gebruiker zelf, bij Instellingen → Weergave.
