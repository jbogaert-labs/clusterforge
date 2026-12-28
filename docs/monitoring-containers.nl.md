# Containers bewaken

ClusterForge bewaakt de Docker-containers van een node op twee niveaus.

- **Per node, altijd.** De template *ClusterForge Linux-node* telt wat er op de node mis is en geeft het alarm. Je hoeft niets in te stellen.
- **Per container, als je erom vraagt.** De template *ClusterForge Docker-containers* geeft elke container zijn eigen waarden, met hun geschiedenis, en vier regels die alleen tonen.

## Wat de node meldt

| Regel | Ernst | Wanneer |
| --- | --- | --- |
| *Container is niet gezond* | Gemiddeld | Een container draait terwijl zijn eigen gezondheidscontrole al 5 minuten faalt |
| *Container blijft herstarten* | Gemiddeld | Docker start een container al 3 minuten opnieuw, of startte in een kwartier `{$DOCKER.RESTARTS.MAX}` (3) keer containers opnieuw |
| *Compose-project ... draait niet helemaal* | Gemiddeld | Een Compose-project draait al 5 minuten niet volledig |
| *Proces gestopt wegens geheugentekort (OOM)* | Gemiddeld | De kernel stopte in het laatste uur een proces, op de node of in een container met een eigen limiet |
| *Docker antwoordt niet* | Gemiddeld | Docker is geïnstalleerd en geeft al 3 minuten zijn containers niet |
| *Versie van Docker gewijzigd* | Informatie | Docker heeft een andere versie dan bij de vorige meting; zie [Grenzen en wijzigingen op een node](monitoring-templates.md#grenzen-en-wijzigingen-op-een-node) |

De eerste twee noemen de containers in de melding, en hoe vaak elke container opnieuw startte:

```text
db, web (4×)
```

Zolang Docker niet antwoordt, zegt niets hoe het met de containers van de node gaat: de controles van de agent over Docker mislukken, en een mislukte controle geeft geen waarde die een regel kan lezen. *Docker antwoordt niet* is de regel die dat meldt, en de regels over de Compose-projecten van de node wachten erachter, zodat er één probleem staat in plaats van één per project. De regel is niet van toepassing op een node zonder Docker, op een node met alleen de client van Docker, en ook niet waar Docker met opzet uit staat: de dienst is uitgeschakeld (disabled) of gemaskeerd (masked).

## Elke container volgen

De template *ClusterForge Docker-containers* komt mee met ClusterForge en is nergens aan gekoppeld: één node kan tientallen containers draaien, en elke container geeft vijf of zes items. Open de template op *Monitoring → Templates* en kies **Koppelen**: één host, een cluster, een rol of een soort node. [Monitoringtemplates](monitoring-templates.md) beschrijft de keuzes.

- Op een node zonder Docker vindt de template niets. Je kunt hem dus gerust aan een hele soort node koppelen.
- De agent van de node moet de items kennen. Tot hij bijgewerkt is, zegt de regel op de host dat hij een nieuwere agent vraagt, en maakt hij niets.
- De regel zoekt elke tien minuten naar containers.

### Welke containers

Een container wordt gevolgd onder de naam die Docker hem geeft, ook als hij gestopt is. Een container die opnieuw gemaakt wordt onder dezelfde naam, zoals `docker compose` na een update doet, houdt zijn items en zijn geschiedenis.

Containers die elke keer een andere naam krijgen, worden overgeslagen: `docker run --rm`, `docker compose run` en de taken van een Swarm-dienst.

Wil je er meer weglaten, zet dan de macro `{$CONTAINER.IGNORE}` op de host of de template op een reguliere expressie op de naam, zoals `^(tmp-|buildx_)`.

Een container die verwijderd wordt, houdt zijn items nog een dag. Daarna gaan ze weg, samen met een probleem dat nog open stond.

### De waarden per container

| Item | Waarde |
| --- | --- |
| *toestand* | Wat de container doet: `running`, `running (healthy)`, `running (unhealthy)`, `restarting`, `paused`, `created`, of `exited (137)` met de exitcode |
| *image* | Het image zoals het gevraagd is en zijn korte id: `nginx:1.27 (0f5c1a9d3b7e)`. De geschiedenis toont wanneer een tag zoals `latest` verschoof |
| *gezondheidscontrole faalt* | 1 zolang de container draait en zijn gezondheidscontrole faalt. Alleen voor een container die een gezondheidscontrole heeft |
| *automatische herstarts* | Hoe vaak Docker de container opnieuw startte sinds de vorige meting |
| *proces gestopt wegens geheugentekort* | 1 zolang Docker zegt dat de kernel een proces van de container stopte |
| *leeftijd van het image* | De tijd sinds het image gebouwd is |

### De regels per container

Alle vier zijn informatief: het probleem staat in de lijst op de host met een begin en een einde, en er gaat geen melding uit. De regels van de node hierboven sturen de melding, zodat niets twee keer een melding geeft.

| Regel | Wanneer | Het probleem toont |
| --- | --- | --- |
| *Container web: niet gezond* | De gezondheidscontrole faalt al 5 minuten | `running (unhealthy)` |
| *Container web: blijft herstarten* | Docker startte de container in een kwartier `{$CONTAINER.RESTARTS.MAX}` (3) keer opnieuw | `restarting` |
| *Container web: proces gestopt wegens geheugentekort (OOM)* | Docker zegt dat de kernel een proces van de container stopte omdat het geheugen op was | `exited (137)` |
| *Container web: image ouder dan de termijn* | Het image is meer dan `{$CONTAINER.IMAGE.AGE.MAX}` (365 dagen) geleden gebouwd | `nginx:1.19 (0f5c1a9d3b7e); 402d` |

Een container die vaker mag herstarten, of waarvan het image ouder mag zijn, krijgt een eigen waarde met zijn naam als context: `{$CONTAINER.RESTARTS.MAX:"web"}` = `10`, `{$CONTAINER.IMAGE.AGE.MAX:"registry"}` = `0`.

### Wat Docker over het geheugen zegt

Wat de geheugenvlag van Docker betekent, hangt af van de versie.

| Docker | De waarde is 1 |
| --- | --- |
| 24 en later | Vanaf het moment dat de kernel eender welk proces in de container stopt, tot de container opnieuw start. Ook als alleen een hulpproces gestopt is en de container verder draait |
| Tot en met 23 | Als de container de laatste keer dat hij stopte, stopte door geheugentekort. Dat blijft staan terwijl de container weer draait |

Een container die Docker meteen opnieuw start, wist de vlag op Docker 24 en later, vaak voor de agent ze leest. Die keer gaat niet verloren: de herstart telt voor de container, en *Proces gestopt wegens geheugentekort (OOM)* op de node meldt elk proces dat de kernel stopte.

### De leeftijd van een image

De leeftijd telt vanaf de dag dat de maker het image bouwde, niet vanaf de dag dat je het ophaalde. Een image van een jaar oud krijgt geen updates meer, of de container is al die tijd niet bijgewerkt.

Het item is niet van toepassing, en de regel blijft stil, als het image niet zegt wanneer het gebouwd is (sommige bouwprogramma's laten de datum weg), of als het image van de node gehaald is terwijl zijn container nog bestaat.

## Macro's

| Macro | Standaard | Betekenis |
| --- | --- | --- |
| `{$DOCKER.RESTARTS.MAX}` | 3 | Op *ClusterForge Linux-node*: herstarts van alle containers van de node in een kwartier |
| `{$CONTAINER.IGNORE}` | `^$` | Containers die de ontdekking overslaat, als reguliere expressie op de naam; standaard geen |
| `{$CONTAINER.RESTARTS.MAX}` | 3 | Herstarts van één container in een kwartier; per container met zijn naam als context |
| `{$CONTAINER.IMAGE.AGE.MAX}` | 365d | Tijd sinds het image gebouwd is; per container met zijn naam als context; `0` zet de regel uit |

## Items voor je eigen templates

| Sleutel | Waarde |
| --- | --- |
| `cf.docker.health[unhealthy]`, `cf.docker.health[unhealthy.list]` | Hoeveel draaiende containers een falende gezondheidscontrole hebben, en hun namen |
| `cf.docker.health[restarting]`, `cf.docker.health[restarting.list]` | Hoeveel containers Docker opnieuw probeert te starten, en de namen daarvan en van de containers die in het laatste kwartier opnieuw startten, met hoe vaak |
| `cf.docker.health[restarts]` | Automatische herstarts van alle containers, geteld sinds ze gemaakt zijn |
| `cf.docker.answers` | 1 als Docker zijn containers geeft, 0 als het geïnstalleerd is en dat niet doet. *Niet van toepassing* op een node zonder Docker of met alleen de client, of waar de dienst uitgeschakeld of gemaskeerd is. Vraagt een agent van deze versie |
| `cf.docker.version` | De versie van Docker, uit wat de agent over de node meldt. *Niet van toepassing* zonder Docker |
| `cf.docker.container.discovery` | De containers: `{#CONTAINER}` (de naam), `{#IMAGE}` (het image zoals het gevraagd is), `{#PROJECT}` (het Compose-project, of leeg) en `{#HEALTHCHECK}` (1 met een gezondheidscontrole, anders 0) |
| `cf.docker.container[<naam>,state]` | Wat de container doet, zoals hierboven |
| `cf.docker.container[<naam>,image]` | Het image en zijn korte id |
| `cf.docker.container[<naam>,unhealthy]` | 1 zolang hij draait en zijn gezondheidscontrole faalt; niet van toepassing zonder gezondheidscontrole |
| `cf.docker.container[<naam>,restarts]` | Automatische herstarts sinds de container gemaakt is. Docker begint weer bij 0 voor een container die opnieuw gemaakt wordt, dus bewaar de wijziging, met de voorbewerking `SIMPLE_CHANGE` |
| `cf.docker.container[<naam>,oom]` | 1 zolang Docker zegt dat de kernel een proces ervan stopte door geheugentekort |
| `cf.docker.container[<naam>,image.age]` | Seconden sinds zijn image gebouwd is |

Met een eigen regel op de toestand zeg je dat één container moet draaien. Deze regel, op de host, is een probleem zodra `db` niet draait:

```text
find(/<host>/cf.docker.container[db,state],,"like","running")=0
```
