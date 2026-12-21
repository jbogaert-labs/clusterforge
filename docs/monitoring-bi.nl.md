# Monitoringgegevens in Power BI en Excel

ClusterForge Monitoring biedt zijn gegevens aan als **OData v4-feed** die je alleen kunt lezen. Power BI, Excel en de meeste andere BI-tools lezen die met hun ingebouwde OData-connector, zonder eigen connector of gateway. De plugin **ClusterForge Monitoring** moet aan staan.

## Adres en token

- Adres van de feed: `https://<jouw ClusterForge>/api/v1/monitor/odata/`
- Maak een token onder **Instellingen → API-tokens** met als doel **Monitoringgegevens voor BI**, scope `monitor.bi`. Het token kan alleen deze feed lezen.
- In Power BI Desktop: **Gegevens ophalen → OData-feed**, plak het adres, kies **Basis**, vul een willekeurige gebruikersnaam in en het token als wachtwoord. Excel: **Gegevens → Gegevens ophalen → Uit andere bronnen → Uit OData-feed**, op dezelfde manier. Voor geplande vernieuwing in de Power BI-service gebruik je dezelfde Basis-gegevens.
- Andere clients kunnen het token sturen als `Authorization: Bearer <token>`.

## Tabellen

| Tabel | Rijen | Standaardbereik |
| --- | --- | --- |
| `Hosts` | Elke bewaakte host met soort, modus, cluster, tags en templates. | alles |
| `Items` | Elk item van elke host met naam, eenheid en laatste waarde (`NumericValue` als het een getal is). | alles |
| `Problems` | Problemen met ernst, begin- en eindtijd, duur in seconden, bevestiging en tags. | geopend in de laatste 90 dagen, plus alle open problemen |
| `HourlyTrends` | Minimum, gemiddelde en maximum per item per uur. | laatste 7 dagen, hoogstens 93 dagen |
| `DailyTrends` | Minimum, gemiddelde en maximum per item per dag. | laatste 90 dagen, hoogstens 2 jaar |

`Time` in de trendtabellen is het begin van het uur of de dag, in UTC. Om de gegevensstroom klein te houden is er geen tabel met elke ruwe waarde: gebruik de trends en beperk ze met een filter.

## Queryopties

- `$filter` met `eq`, `ne`, `gt`, `ge`, `lt`, `le`, `and`, `or`, `not`, haakjes en de functies `contains`, `startswith`, `endswith`, `tolower`, `toupper`, `trim`, `length`, `year`, `month`, `day`, `hour` en `minute`.
- `$select`, `$orderby`, `$top`, `$skip`, `$count=true`, en `/$count` na een tabelnaam.
- Een filter op `Time` (trends) of `OpenedAt` (problemen) bepaalt welk bereik gelezen wordt; een filter op `HostId` of `Key` leest alleen die hosts of items. Voorbeeld: `HourlyTrends?$filter=Key eq 'system.cpu.util' and Time ge 2026-12-01T00:00:00Z`.
- Een antwoord bevat hoogstens 5.000 rijen; de rest volgt via `@odata.nextLink`, die Power BI en Excel zelf volgen. Een client kan kleinere pagina's vragen met `Prefer: odata.maxpagesize=<n>`. Een query die meer dan 1.000.000 rijen zou geven, wordt geweigerd: beperk hem met een filter.
- Opties die de feed niet ondersteunt (zoals `$expand` of rekenen in een filter) antwoorden `501 Not Implemented`.

## Geplande CSV- en Parquet-exports

Onder **Monitoring → Dashboards → BI-export** voegt een beheerder exports toe die een tabel als bestand wegschrijven: elk uur (om :05), elke dag of elke maandag (om 02:15, servertijd). De trendtabellen exporteren alleen de periode sinds de vorige export, zodat elk bestand klein blijft; de andere tabellen zijn een momentopname. Een optionele OData-filter beperkt de rijen (bijvoorbeeld `Severity ge 4`). Elke export bewaart standaard zijn laatste 14 bestanden (1 tot 100); een bestand is hoogstens 64 MB.

- Beheerders downloaden de bestanden op die pagina.
- Een BI-tool leest het nieuwste bestand van een export op `https://<jouw ClusterForge>/api/v1/monitor/bi-files/<export-id>` met hetzelfde `monitor.bi`-token (Basis of Bearer); de pagina heeft een knop die deze link kopieert. Power BI leest het met **Gegevens ophalen → Web** (CSV) of de Parquet-connector.
- CSV-bestanden zijn UTF-8 met byte order mark, tijden in RFC 3339 en UTC, en een `'` vóór tekst die een rekenblad als formule zou uitvoeren. Parquet-bestanden zijn gecomprimeerd met zstd; tijden zijn UTC-tijdstempels in milliseconden.
