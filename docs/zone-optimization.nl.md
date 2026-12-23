# Zone-optimalisatie

De plugin **Zone-optimalisatie** leest de beveiligingsinstellingen van je publieke DNS-zone bij de provider en stelt verbeteringen voor, één onderdeel per keer. Hij wijzigt nooit iets uit zichzelf: je leest het voorstel, de reden en het risico, en past een onderdeel pas toe als je akkoord bent. Elke toegepaste wijziging kun je terugdraaien, en ClusterForge controleert ze achteraf via publieke DNS en TLS, zoals bezoekers ze zien, niet via de API van de provider zelf.

Cloudflare is de eerste provider. De plugin is gebouwd rond een providerlaag, zodat andere DNS- of CDN-providers later kunnen volgen. Hij staat standaard uit; zet hem aan onder **Instellingen → Plugins**. De pagina is **Publicatie → Zone-optimalisatie**.

## Token

De plugin gebruikt een eigen API-token, los van het token voor publiceren, en bewaart het versleuteld met `CF_MASTER_KEY`.

Begin met een token dat **alleen mag lezen**, beperkt tot de zone:

- Zone: Zone: Read
- Zone: Zone Settings: Read
- Zone: DNS: Read

Met dat token toont de pagina elk onderdeel met de huidige waarde en het voorstel; toepassen mislukt dan. Beslis je een onderdeel toe te passen, geef het token dan het schrijfrecht ervoor (je kunt het daarna weer weghalen):

| Onderdeel | Recht om toe te passen |
| --- | --- |
| Minimale TLS-versie, SSL-modus | Zone: Zone Settings: Edit |
| CAA, DMARC, DNSSEC | Zone: DNS: Edit |

## Onderdelen

| Onderdeel | Voorstel | Risico |
| --- | --- | --- |
| Minimale TLS-versie | `1.2` als ze lager staat | Laag: erg oude toestellen (Android 4.3 en ouder, Windows XP) kunnen niet meer verbinden. |
| SSL-modus naar de server | `strict` (Full strict) | Middel. Alleen voorgesteld na een geslaagde certificaatcontrole (zie hieronder). |
| CAA | `issue` en `issuewild` per toegelaten certificaatautoriteit (standaard `letsencrypt.org`) | Middel: andere autoriteiten kunnen niet meer uitgeven. Bestaande CAA-records blijven; met Universal SSL voegt Cloudflare zijn eigen autoriteiten toe. |
| DMARC | Geen mail in de zone (geen MX, geen SPF die een afzender toelaat): `p=reject` met strikte alignment. Anders `p=none`, eventueel met een mailbox voor rapporten. | Laag. Een bestaand record wordt nooit vervangen; `p=none` wordt gemeld zodat je het kunt verhogen zodra de rapporten in orde zijn. |
| DNSSEC | `active` | Hoog: je moet het DS-record bij de registrar toevoegen. Een fout DS-record maakt het domein onbereikbaar voor resolvers die DNSSEC controleren. |
| HSTS | alleen getoond | Nooit aangepast. Browsers onthouden HSTS tot `max-age` verloopt. |
| Always Use HTTPS | alleen getoond | Nooit aangepast. |

### Certificaatcontrole vóór de strikte modus

In de strikte modus weigert de provider elk certificaat van de server dat niet geldig is. Voor hij de strikte modus voorstelt, verbindt ClusterForge met elke NPM-node op poort 443 voor elke gepubliceerde naam in de zone (hoogstens 50) en controleert dat het certificaat naar een vertrouwde root leidt, bij de naam past en nog minstens 7 dagen geldig is. Faalt één combinatie, dan staat het onderdeel op *nog niet mogelijk* met de namen en nodes die faalden.

## Toepassen, controleren en terugdraaien

Toepassen leest de zone eerst opnieuw en past alleen het voorstel toe dat op het scherm stond. Is het voorstel intussen veranderd, dan weigert de server en ververst de pagina. Elke wijziging wordt bewaard met haar vorige waarde en van buitenaf gecontroleerd:

| Onderdeel | Gecontroleerd via |
| --- | --- |
| Minimale TLS-versie | een TLS 1.2-handshake lukt en een TLS 1.1-handshake wordt geweigerd op het publieke adres van een gepubliceerde naam |
| SSL-modus | een HTTPS-aanvraag naar tot 10 gepubliceerde namen geeft geen 525 of 526 |
| CAA, DMARC | de records zijn zichtbaar via een publieke DNS-over-HTTPS-resolver |
| DNSSEC | de bovenliggende zone publiceert het DS-record en de resolver valideert de zone (AD-vlag) |

Een controle die faalt, blijft een uur *lopend* (zeven dagen voor DNSSEC, dat op de registrar wacht) en wordt elk uur opnieuw gedaan; daarna staat ze op *mislukt* en komt ze in het logboek als `zoneopt.verify_failed`.

**Terugdraaien** zet de vorige waarde terug. Bij CAA en DMARC verwijdert het alleen de records die ClusterForge maakte. DNSSEC gaat pas uit als de registrar geen DS-record meer publiceert: haal het daar eerst weg en wacht tot de TTL verlopen is, anders wordt het domein onbereikbaar.

Instellingen, toegepaste wijzigingen en terugdraaiingen staan in het logboek als `zoneopt.settings_changed`, `zoneopt.applied` en `zoneopt.reverted`.

## Netwerk

De server leest de zone via de API van de provider en doet de publieke controles via `dns.google` en `cloudflare-dns.com` (DNS over HTTPS) en HTTPS naar de gepubliceerde namen, alles op TCP 443. De certificaatcontrole verbindt met de NPM-nodes op TCP 443.

## API

| Methode | Pad | Doet |
| --- | --- | --- |
| GET | `/api/v1/zoneopt` | instellingen, de laatste lezing per onderdeel en de toegepaste wijzigingen |
| PUT | `/api/v1/zoneopt/settings` | zone, `caa_issuers`, `dmarc_report`, `token` / `clear_token` (admin) |
| POST | `/api/v1/zoneopt/scan` | de zone nu lezen; wijzigt niets (admin) |
| POST | `/api/v1/zoneopt/items/{key}/apply` | body `{proposed}`: één onderdeel toepassen (admin) |
| POST | `/api/v1/zoneopt/changes/{id}/revert` | een wijziging terugdraaien (admin) |
| POST | `/api/v1/zoneopt/changes/{id}/verify` | een wijziging opnieuw controleren (admin) |
