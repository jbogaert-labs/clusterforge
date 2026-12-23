# Eén probleemlijst

ClusterForge meldt op twee manieren dat er iets mis is. Een trigger van de monitoring die afgaat, is een probleem onder *Monitoring → Problemen*. ClusterForge zelf geeft ook meldingen waar geen trigger achter zit: een cluster dat plat ligt of split-brain heeft, een systemd-dienst die een uur gefaald is, een schijffout, een VIP dat van buiten niet antwoordt. Die volgen de regels onder *Instellingen → Meldingen* en stonden nooit in die lijst.

De plugin *Eén probleemlijst* toont de tweede soort in de lijst van de eerste, op de host of het cluster waar het over gaat. De plugin is experimenteel en staat uit tot je hem aanzet onder *Instellingen → Plugins*. Hij heeft de monitoringplugin nodig.

## Wat het toevoegt

| Met de plugin aan | |
| --- | --- |
| Eén plek om te kijken | Elk probleem staat onder *Monitoring → Problemen*, met het merk *ClusterForge zelf* als het van een melding van ClusterForge komt en niet van een trigger |
| De beschikbaarheid van een dienst | Een dienst telt de problemen met zijn tags, dus een cluster dat een uur plat lag is een uur uitval in zijn SLA |
| Herinneringen en escalatie | De latere stappen van de alarmacties gelden: een escalatie na enkele minuten, een herinnering tot iemand het probleem bevestigt |
| Bevestigen en sluiten | Met een opmerking, zoals bij elk ander probleem |
| Gepland onderhoud | Een onderhoudsvenster van de monitoring dekt ook deze problemen |

Aan de manier waarop ClusterForge zijn eigen meldingen stuurt, verandert niets. De eerste melding en het bericht dat het voorbij is komen nog altijd van ClusterForge zelf, met de regels, de dempingen en de kanalen onder *Instellingen → Meldingen*. Niets komt dubbel en niets valt weg.

## Wat in de lijst komt

| Soort | Voorbeelden | Wanneer het eindigt |
| --- | --- | --- |
| Wat nu plat ligt | Een cluster dat niet werkt of split-brain heeft, een gast die moet draaien en uit staat, een mount die niet antwoordt | Zodra ClusterForge het niet meer als plat toont |
| Een melding met een einde | Een incident, een systemd-dienst die een uur gefaald is, een replica die niet repliceert, een database die niet start, een VIP dat van buiten niet antwoordt, verloren bestanden in SeaweedFS, een firewall die niet hersteld kon worden | Wanneer ClusterForge meldt dat het voorbij is |
| Een melding die eindigt zonder bericht | PostgreSQL dat bijna geen verbindingen meer heeft, een database die vastzit, een dienst in een crashlus, ZFS dat zijn cache blijft opruimen, een standby die niet klaar is, een CrowdSec-bron waarvan geen regel herkend wordt | Wanneer ClusterForge in het logboek noteert dat het voorbij is. Daar bestaat geen melding voor; de lijst volgt het logboek |
| Een alarm zonder einde | Een SMART-fout, een versleten schijf, een VIP dat van eigenaar blijft wisselen, een achtergebleven PostgreSQL-proces, een mislukte config-back-up, een beveiligingstool die zijn tijdslimiet haalde | Wanneer je het sluit, of vanzelf na de dagen onder *Monitoring → Ruis* |

De problemen van de monitoring zelf en van Zabbix worden niet overgenomen: die hebben hun lijst al.

De naam van het probleem is de titel van de melding en de laatste waarde is haar tekst. Dezelfde melding opnieuw past de tekst aan en, als het erger werd, de ernst; er komt nooit een tweede probleem bij.

### Waar het staat

| De melding gaat over | Het probleem staat op |
| --- | --- |
| Een node die de monitoring kent | De host van die node, met zijn tags |
| Een cluster, of een node die de monitoring niet kent | Het cluster |
| Geen van beide | *ClusterForge* |

Op de tags van de host of het cluster (`role`, `cluster`, `env` en je eigen tags) zoeken een dienst en een alarmactie hun problemen.

### Ernst

De ernst is de prioriteit van de melding in de vaste tabel van de centrale meldingen.

| Prioriteit | Ernst |
| --- | --- |
| 5 | Ramp |
| 4 | Hoog |
| 3 | Gemiddeld |
| 2 | Waarschuwing |
| 1 | Informatie |

## Wie welk bericht stuurt

| Bericht | Gestuurd door | Naar |
| --- | --- | --- |
| De eerste melding | ClusterForge zelf, zoals voorheen | De kanalen van *Instellingen → Meldingen* |
| Een latere stap of een herinnering | De alarmacties van de monitoring die bij het probleem passen | De kanalen van de stap |
| Bevestigd, of met de hand gesloten | De monitoring, als de actie dat zegt | De kanalen die een stap of een herinnering kregen |
| Het is voorbij | ClusterForge zelf. Alleen als het dat bericht niet stuurt (de regel staat uit, of er bestaat geen melding voor het einde) zegt de monitoring het | Van de monitoring: de kanalen die een stap of een herinnering kregen |

Een actie waarvan de eerste stap geen wachttijd heeft, telt die stap als gezet: ClusterForge stuurde de melding. De herhaling ervan en de stappen erna gaan uit zoals bij elk probleem. Een eerste stap met een wachttijd gaat uit wanneer die tijd om is en het probleem nog open staat en niet bevestigd is.

Zonder alarmactie gaan er geen herinneringen uit: alleen de eigen melding van ClusterForge.

### Een probleem dat geen melding gaf

Een melding die ClusterForge niet stuurde, geeft toch een probleem: de regel staat uit onder *Instellingen → Meldingen*, of een beheerder dempte ze. De lijst toont waarom, en er gaan geen herinneringen voor uit. Loopt de demping af terwijl het nog plat ligt, of gaat een latere melding over hetzelfde probleem wel uit, dan beginnen de herinneringen vanaf dan.

De knop *Dempen* van de monitoring staat niet bij deze problemen. Demp de melding waar ze vandaan komt, onder *Instellingen → Meldingen*; de lijst volgt.

### Met de centrale meldingen

Met de plugin *Centrale meldingen* aan draagt elk bericht over een probleem één probleemnummer. Een herinnering, een bevestiging en het einde dat de monitoring stuurt, gaan uit onder het nummer van de eerste melding van ClusterForge, zodat een telefoon één draad per probleem toont.

De centrale meldingen houden hun eigen lijst bij. Een alarm zonder einde vervalt daar zes uur na het laatste bericht erover, en een probleem op die pagina sluiten sluit het niet onder *Monitoring → Problemen*. Een probleem met de hand sluiten onder *Monitoring → Problemen* sluit het daar wel wanneer de monitoring dat bericht stuurt, dus wanneer er een stap of een herinnering uitging.

## Onderhoud en de SLA

Een onderhoudsvenster van de monitoring dat de host of het cluster dekt, of een node die in onderhoud is of leeggemaakt wordt, maakt het probleem gepland. Het blijft in de lijst staan, er gaan geen herinneringen uit en de tijd telt niet als uitval. Is het onderhoud voorbij en is het probleem er nog, dan telt het weer mee en gaan de herinneringen verder.

Een dienst telt een probleem van ClusterForge zelf mee als het de tags van de dienst draagt, vanaf zijn laagste ernst. Een alarm zonder einde telt nooit als uitval: het zegt dat er iets gebeurde, niet hoe lang.

## Sluiten

Elk probleem van ClusterForge zelf kan met de hand dicht, met *Bevestigen* en het vakje *Probleem sluiten*. Dat is bewust zo: de lijst volgt wat ClusterForge meldt, en een einde dat nooit aankomt mag een probleem niet voor altijd open houden.

| Met de hand gesloten | Het komt terug |
| --- | --- |
| Een probleem dat nu plat ligt | Nadat het weer werkte en opnieuw plat ging |
| Elk ander probleem | Bij de volgende melding van ClusterForge erover, als een nieuw probleem |

Een probleem zonder nieuws gedurende het aantal dagen onder *Monitoring → Ruis* (*Vanzelf sluiten na*, standaard 14, 0 is uit) sluit vanzelf, zoals de problemen van de monitoring. Dat dekt een alarm dat niemand sloot en een probleem waarvan het einde gemist werd.

## De plugin aan- en uitzetten

Aanzetten begint vanaf dat moment. Eerdere meldingen worden niet opnieuw afgespeeld; wat op dat moment plat ligt, verschijnt meteen.

Uitzetten sluit de open problemen van ClusterForge zelf in de lijst, zonder bericht. Aan de meldingen van ClusterForge verandert niets.

## API

`GET /api/v1/monitor/problems` geeft deze problemen samen met de andere. Het veld `source` is `core` voor een probleem van ClusterForge zelf en leeg voor een probleem van een trigger. Zo'n probleem heeft geen `trigger_id`, en `manual_close` is waar. Bevestigen en sluiten gaan via `POST /api/v1/monitor/problems/{id}/ack`, zoals bij elk probleem.

De events `monitor.problem_opened`, `monitor.problem_escalated`, `monitor.problem_acked` en `monitor.problem_resolved` van zo'n probleem dragen `alert_key`: de sleutel van de melding van ClusterForge erachter, die een webhook ontvangt als `key`.
