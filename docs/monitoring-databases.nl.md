# Databases bewaken

De template *ClusterForge database* bewaakt MariaDB (Galera) en PostgreSQL (Patroni) op de nodes met de ClusterForge-agent. De templates van de apps brengen ze mee. Een ander cluster met een database die ClusterForge er zette, zoals Authentik, Home Assistant, Zabbix of een cluster waar je een database aan toevoegde, heeft zo'n template niet: daar koppelt de plugin [Monitoring in de clustertemplate](monitoring-cluster-template.md) ze aan het cluster, of doe je dat zelf. Koppel ze zelf aan een databasenode of aan haar rol als ClusterForge de database niet uitrolde. Ze brengt *ClusterForge etcd* mee voor de etcd van Patroni. Op een node mogen beide databases draaien: elk item geldt alleen waar zijn database staat.

## Waar de cijfers vandaan komen

| Bron | Items | Wat het zegt |
| --- | --- | --- |
| De metingen die de agent met zijn metrics meestuurt | `cf.db.*` | Of elke database antwoordt, verbindingen, achterstand, timeline, cache en, voor Galera, de toestand van de node |
| De REST-API van Patroni op de node | `cf.patroni[...]` | Wat Patroni met PostgreSQL doet: de toestand, een pauze, een herstart die wacht, wat een replica ontvangt |
| PostgreSQL zelf, via de socket met één vaste query | `cf.postgresql[...]` | Wat vastzit: de oudste open transactie, deadlocks, transactie-ID's |
| De dumps die ClusterForge 's nachts maakt | `cf.db.dump.*` | Databases met een mislukte, oude of ontbrekende dump |
| etcd op de node | `cf.etcd[...]` | Of de opslag van Patroni zijn meerderheid heeft |

De agent leest nooit een rij uit een tabel en neemt geen vrije SQL aan: alleen de catalogus en de statistieken van de database.

## Regels per node

| Regel | Ernst | Wanneer |
| --- | --- | --- |
| *Database antwoordt niet* | Hoog | Een database op de node antwoordt al 3 minuten niet |
| *Bijna alle databaseverbindingen in gebruik* | Gemiddeld | 5 minuten boven `{$DB.CONN.PUSED.MAX}` procent van het maximum |
| *Replica loopt achter* | Gemiddeld | 5 minuten meer dan `{$DB.LAG.MAX}` seconden achter |
| *Replica ontvangt geen wijzigingen* | Hoog | PostgreSQL draait op de replica en ze krijgt al 10 minuten niets van de leider |
| *Patroni antwoordt niet* | Gemiddeld | De dienst van Patroni draait en zijn REST-API zwijgt al 3 minuten |
| *PostgreSQL wacht op een herstart* | Informatie | Een gewijzigde instelling wacht al een uur op een herstart |
| *Transactie staat lang open* | Waarschuwing | De oudste open transactie is ouder dan `{$DB.TRANSACTION.AGE.MAX}` seconden |
| *Deadlocks in PostgreSQL* | Waarschuwing | Meer dan `{$DB.DEADLOCKS.MAX}` deadlocks in het laatste uur |
| *Transactie-ID's van PostgreSQL raken op* | Gemiddeld | Meer dan `{$DB.XID.PUSED.MAX}` procent van de ID's is in gebruik |
| *Weinig leesopdrachten uit de cache* | Informatie | 30 minuten onder `{$DB.CACHE.HIT.MIN}` procent |
| *Galera-node niet gesynchroniseerd* | Hoog | 3 minuten niet gesynchroniseerd |
| *Galera-cluster te klein* | Gemiddeld | De node ziet 3 minuten minder dan `{$GALERA.SIZE.MIN}` nodes |
| *Galera pauzeert schrijven* | Waarschuwing | Flow control 10 minuten boven `{$GALERA.FLOW.MAX}` procent van de tijd |
| *etcd-lid is niet gezond* | Gemiddeld | Het lid heeft 3 minuten geen leider of bereikt de meerderheid niet |
| *De database van etcd raakt vol* | Gemiddeld | 15 minuten boven `{$ETCD.DB.PUSED.MAX}` procent van de limiet |
| *etcd wisselt vaak van leider* | Waarschuwing | `{$ETCD.LEADER.CHANGES.MAX}` leiderwissels of meer in een uur |

Op een node met MariaDB en PostgreSQL gaat *Database antwoordt niet* open zodra één van de twee niet meer antwoordt; het item `cf.db.down` zegt welke.

## Regels per cluster

Deze regels kijken naar alle nodes van het cluster samen en geven één probleem voor het cluster.

| Regel | Ernst | Wanneer |
| --- | --- | --- |
| *Meer dan één primaire database (split-brain)* | Ramp | Twee nodes nemen schrijfopdrachten aan |
| *Geen primaire database in het cluster* | Hoog | Patroni koos geen leider terwijl een database antwoordt |
| *VIP van de database staat niet bij de Patroni-leider* | Hoog | Het VIP staat al 5 minuten bij een node die niet mag schrijven, of nergens |
| *Replica op een andere timeline dan de leider* | Hoog | Na een failover blijft een replica 5 minuten op een oudere timeline |
| *Patroni staat op pauze* | Waarschuwing | Het cluster staat al een uur in onderhoudsmodus, dus er is geen failover |
| *Databasedump mislukt of te oud* | Gemiddeld | De laatste dump van een database mislukte of is ouder dan 26 uur |
| *Database zonder dump* | Waarschuwing | Een database heeft nog geen goede dump |
| *etcd werkt niet: geen enkel lid is gezond* | Ramp | Geen lid van etcd antwoordt 3 minuten lang gezond |
| *etcd mist een lid* | Gemiddeld | Een lid is al 5 minuten onbereikbaar voor de andere |

## Wat een melding toont

Een melding noemt wat je anders eerst zou opzoeken:

- *Database antwoordt niet* toont welke database, en voor PostgreSQL wat Patroni zegt: `PostgreSQL; Patroni: start failed`. Terwijl een replica opnieuw wordt opgebouwd staat er `PostgreSQL; Patroni: creating replica`.
- *Transactie staat lang open* toont hoe lang en van wie ze is: `2h 14m; shop@orders (idle in transaction), app worker, 10.42.0.7, pid 4711`. Een voorbereide transactie die niemand afrondde staat er als `shop@orders (prepared), gid tx-42`. Een dump (`pg_dump`) telt niet mee: dat is met opzet één lange transactie.
- *PostgreSQL wacht op een herstart* noemt de instellingen met hun oude en nieuwe waarde, als Patroni die geeft: `max_connections (100 -> 300)`.
- *Deadlocks in PostgreSQL* toont het aantal in het laatste uur.

## Wat je doet

- **Een transactie die open blijft.** Zolang ze openstaat ruimt PostgreSQL geen oude rijen op en houdt ze vergrendelingen vast waar andere query's op wachten. Een sessie die *idle in transaction* blijft, is bijna altijd een fout in de app. Beëindig ze met `SELECT pg_terminate_backend(<pid>)` als ze niet vanzelf stopt.
- **Een replica die niets ontvangt.** De gemeten achterstand blijft nul, want er komt niets binnen dat kan wachten. Meestal ruimde de leider de WAL al op die de replica nog nodig had: bouw ze opnieuw op met een Patroni-reinit. ClusterForge doet dat zelf als het replicaherstel aan staat.
- **Transactie-ID's.** PostgreSQL nummert elke transactie en moet oude nummers vrijgeven met `VACUUM` voor de teller rond is. Een hoog aandeel betekent dat dat al lang niet meer lukt: een transactie of een replicatieslot dat open blijft, of autovacuum dat uit staat. `SELECT datname, age(datfrozenxid) FROM pg_database ORDER BY 2 DESC` noemt de oudste database.
- **Een herstart die wacht.** Herstart de nodes een voor een via ClusterForge, de replica's eerst, op een rustig moment.
- **Een cluster op pauze.** `patronictl resume` zet de failover weer aan.

## Wanneer een item niet van toepassing is

De items van Patroni gelden niet op een node zonder Patroni, die van PostgreSQL niet op een node zonder PostgreSQL, en die van Galera niet op PostgreSQL. Ze zwijgen ook zolang de dienst zelf stilstaat: de regel *draait niet* van *ClusterForge Linux-node* meldt een gestopte dienst, zodat één oorzaak één melding geeft. Sommige items gelden maar voor één rol: alleen een replica ontvangt wijzigingen, en alleen de primary meldt de transactie-ID's, want een replica heeft dezelfde nummers.

## Instellingen

Zet een macro op de template voor elke databasenode, of op een host voor alleen die node.

| Macro | Standaard | Wat |
| --- | --- | --- |
| `{$DB.CONN.PUSED.MAX}` | 80 | Open verbindingen in procent van het maximum |
| `{$DB.LAG.MAX}` | 30 | Seconden dat een replica achter mag lopen |
| `{$DB.CACHE.HIT.MIN}` | 90 | Laagste aandeel leesopdrachten uit de cache, in procent |
| `{$DB.TRANSACTION.AGE.MAX}` | 3600 | Seconden dat een transactie in PostgreSQL open mag staan |
| `{$DB.DEADLOCKS.MAX}` | 0 | Deadlocks in een uur die nog geen melding geven |
| `{$DB.XID.PUSED.MAX}` | 50 | Transactie-ID's in gebruik, in procent |
| `{$GALERA.SIZE.MIN}` | 3 | Nodes in het Galera-cluster |
| `{$GALERA.FLOW.MAX}` | 10 | Procent van de tijd dat Galera schrijven mag pauzeren |
| `{$ETCD.DB.PUSED.MAX}` | 80 | Grootte van de etcd-database in procent van de limiet (op *ClusterForge etcd*) |
| `{$ETCD.LEADER.CHANGES.MAX}` | 3 | Leiderwissels van etcd in een uur (op *ClusterForge etcd*) |

## Agentversie

De items `cf.patroni[...]` en `cf.postgresql[...]` vragen een agent van de versie die ze invoerde. Een oudere agent antwoordt dat de sleutel een nieuwere agent vraagt; werk de agents bij onder *Nodes*. De details over open transacties, deadlocks en transactie-ID's zijn er alleen voor PostgreSQL.
