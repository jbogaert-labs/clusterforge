# LookForge-ophaal-API

LookForge maakt een thema op basis van de stijl van een bestaande website. Daarvoor heeft het de statische bestanden van de site nodig: HTML, CSS, JavaScript, beelden en lettertypes. Met de plugin **LookForge-ophaal-API** (standaard uit) haalt LookForge die bestanden zelf op via ClusterForge, uit mappen die een beheerder goedkeurde. Er draait geen browser op je toestellen: de agent leest alleen bestanden.

## Hoe het werkt

1. Een beheerder keurt een map goed onder **Publicatie → LookForge**: een map op een node, of een map in een container. In een container moet de map op een volume of bind mount liggen; de agent leest ze op de host, niet via de container.
2. LookForge krijgt een API-sleutel met alleen de scope `lookforge.fetch`.
3. LookForge vraagt de goedgekeurde apps op, start een ophaling en downloadt het pakket (een zip-bestand) zodra het klaar is.

## Een map goedkeuren

- **Webmappen zoeken** vraagt de agent van de node naar waarschijnlijke webmappen: de `root` van nginx en de `DocumentRoot` van Apache, mappen onder `/var/www` en de volumes van draaiende containers.
- **Bekijken wat verstuurd wordt** toont wat een ophaling zou bevatten en wat wordt overgeslagen, zonder iets goed te keuren.
- **Goedkeuren** bewaart de map. Goedkeuren vraagt een geslaagde lijst, dus een map die de agent niet kan lezen, wordt nooit goedgekeurd. Elke goedkeuring en intrekking staat in het logboek.

Een map moet een absoluut pad van minstens twee niveaus diep zijn, mag geen symbolische koppeling zijn en mag niet onder systeemmappen zoals `/etc`, `/root`, `/proc` of `/var/lib/clusterforge` liggen.

## Wat de agent verstuurt

- Alleen deze bestandstypes: `html`, `htm`, `css`, `js`, `mjs`, beelden (`png`, `jpg`, `jpeg`, `gif`, `webp`, `avif`, `svg`, `ico`, `bmp`), lettertypes (`woff`, `woff2`, `ttf`, `otf`, `eot`) en `webmanifest`.
- JSON alleen voor `manifest.json`, `site.webmanifest` en bestanden in een map `locales/`, `i18n/` of `lang/`.
- Nooit: verborgen bestanden en mappen, source maps (`.map`), symbolische koppelingen (die worden niet gevolgd, ook niet halverwege het pad) en al de rest.
- Limieten: hoogstens 2000 bestanden, 5 MB per bestand en 50 MB per pakket, hoogstens 16 mapniveaus diep. De agent verstuurt de bestanden in stukken; de server controleert de SHA-256 van elk bestand.

SVG-bestanden worden verstuurd zoals ze zijn. LookForge moet ze als beeld tonen, nooit rechtstreeks in zijn eigen pagina's.

## De API

Alle routes vragen `Authorization: Bearer <sleutel>` met een sleutel die de scope `lookforge.fetch` heeft (**Instellingen → API-tokens → Alleen LookForge**). Die sleutel kan niets anders.

| Route | Antwoord |
| --- | --- |
| `GET /api/v1/lookforge/apps` | `{"apps": [{"app_id", "name", "node_id", "node_name", "public_url"}]}` |
| `POST /api/v1/lookforge/apps/{app_id}/fetch` | `202` met de ophaling: `fetch_id`, `status` |
| `GET /api/v1/lookforge/fetches/{fetch_id}` | de ophaling: `status` (`queued`, `running`, `done`, `failed`), `files`, `skipped`, `bytes`, `error`, `expires_at` |
| `GET /api/v1/lookforge/fetches/{fetch_id}/bundle` | het zip-bestand zodra de status `done` is |
| `DELETE /api/v1/lookforge/fetches/{fetch_id}` | `204`; het pakket is weg |

De zip bevat de bestanden onder `site/` en een `clusterforge-manifest.json` met de app, het tijdstip, elk bestand met grootte en SHA-256, en de overgeslagen bestanden met de reden.

Een sleutel ziet alleen zijn eigen ophalingen. Fouten antwoorden `{"code": "...", "message": "..."}`:

| Code | Status | Betekenis |
| --- | --- | --- |
| `invalid_key` | 401 | geen sleutel, een onbekende of een verlopen sleutel |
| `missing_scope` | 403 | de sleutel heeft geen `lookforge.fetch` |
| `not_found` | 404 | onbekende app of ophaling |
| `fetch_running` | 409 | er loopt al een ophaling voor deze app |
| `not_ready` | 409 | het pakket is nog niet klaar |
| `agent_outdated` | 409 | de agent van de node moet eerst bijgewerkt worden |
| `rate_limited` | 429 | meer dan 10 ophalingen in het laatste uur voor deze sleutel of deze app, ook verwijderde ophalingen tellen mee (`Retry-After` staat erbij) |

Staat de plugin uit, dan antwoordt elke route `404`.

## Bewaren en logboek

Elke ophaling staat in het logboek met de app, de sleutel, het aantal bestanden, de overgeslagen bestanden en de grootte. Een pakket verdwijnt na 24 uur, of eerder met `DELETE`. Wie de goedkeuring van een map intrekt, verwijdert ook de ophalingen ervan.

## Vereisten

- De plugin **Publicatie** en de plugin **LookForge-ophaal-API** staan aan (**Instellingen → Plugins**).
- De agent van de node is bijgewerkt (**Nodes → Agents bijwerken**); oudere agents kennen de bestandsvragen niet en de pagina zet bij de map *Agent bijwerken*.
