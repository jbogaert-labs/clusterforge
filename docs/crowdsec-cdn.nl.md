# Blokkeren op echt bezoekersadres achter een CDN

Publiceer je sites via Cloudflare, dan komt elke aanvraag bij Nginx Proxy Manager (NPM) binnen vanaf een adres van Cloudflare. De firewall-bouncer van CrowdSec op een NPM-node ziet dan alleen die adressen en kan geen enkele bezoeker blokkeren zonder heel Cloudflare te blokkeren. ClusterForge lost dat op het HTTP-niveau op: nginx vergelijkt het **echte** bezoekersadres (uit de header van Cloudflare, na `real_ip`) met de actieve bans van CrowdSec en antwoordt `403`.

## Hoe het werkt

1. Op elke NPM-node zet de agent één blok in `/data/nginx/custom/http_top.conf`:

   ```nginx
   geo $cf_blocked {
       default 0;
       include /data/nginx/custom/cf-blocked*.geo;
   }
   ```

   De `include` gebruikt een patroon, zodat nginx start en elke site bedient, ook als het bestand ontbreekt.

2. De agent schrijft de actieve bans naar `cf-blocked.geo`. Bans van je eigen detecties volgen binnen ongeveer 2 minuten; grote blocklists worden hoogstens om de 30 minuten geschreven.

3. Een proxy host waarop blokkeren aanstaat, krijgt een eigen gemarkeerd blok in *Advanced*:

   ```nginx
   if ($cf_blocked) { return 403; }
   ```

De firewall-bouncer blijft voor al het verkeer dat niet via de CDN komt.

## Vangrails

- Cloudflare, de uitzonderingen onder *CrowdSec → Instellingen*, de adressen van je eigen nodes en te brede reeksen (korter dan /16 voor IPv4 of /32 voor IPv6) komen nooit in het bestand. Dezelfde uitzonderingen staan in een allowlist van CrowdSec, zodat ook geïmporteerde blocklists ze respecteren (CrowdSec 1.6.6 of later).
- Elke regel wordt gecontroleerd. Een lege, ontbrekende of ongeldige lijst laat het vorige bestand staan.
- `nginx -t` gaat altijd vóór het herladen; mislukt het, dan komt het vorige bestand terug.
- NPM wordt nooit herstart, alleen herladen, en alleen als het bestand echt veranderde.
- Een proxy host aanzetten wordt geweigerd tot elke draaiende NPM-node het `geo`-blok heeft.

## Aanzetten

1. *CrowdSec → Instellingen → Blokkeren op echt bezoekersadres → Aanzetten op de NPM-nodes.* Wacht tot elke NPM-node *In orde* toont (dat vraagt agentprotocol 76).
2. Open één proxy host onder *Publicatie*, bewerk hem en vink *Bezoekers met een ban van CrowdSec weigeren (403)* aan. Bekijk het plan en voer het uit.
3. Werkt die host zoals verwacht, gebruik dan *Voor alle publicaties aanzetten*.

*Alles meteen uitzetten* maakt het bestand op elke NPM-node in één keer leeg: niemand wordt nog geblokkeerd, en de proxy hosts blijven zonder wijziging werken.
