# Schijfruimte

Een volle schijf legt diensten stil, kan een database beschadigen en pauzeert een VM die niet meer kan schrijven. De meegeleverde templates bewaken elke plek waar ruimte kan opraken, waarschuwen vooraf als ze in het huidige tempo vol raakt, en geven de hoogste ernst als ze echt vol dreigt te lopen. De monitoring meldt alleen: ze wist nooit iets.

## Wat bewaakt wordt

| Ruimte | Template | Waar de cijfers vandaan komen |
| --- | --- | --- |
| Elk bestandssysteem op een schijf van een node | *ClusterForge Linux-basis* (en elke template die erop bouwt) | De ClusterForge-agent |
| Elke opslagpool van een node: ZFS-pools en thin pools van LVM | *ClusterForge Linux-node* (en elke template die erop bouwt) | De ClusterForge-agent, vanaf deze versie |
| Elke opslag van een Proxmox-node | *ClusterForge Proxmox VE* | De Proxmox-inventaris die ClusterForge bijhoudt; geen agent nodig |
| Een VM die stilstaat | *ClusterForge Proxmox VE* | Dezelfde inventaris, ook voor een VM zonder agent |

## De vier stappen

Elk bestandssysteem, elke opslagpool en elke opslag krijgt dezelfde regels. Een regel hangt af van de ergere, en de bezetting van het tempo, zodat een schijf die volloopt één verhaal vertelt: een schijf die in één keer vol staat geeft één melding en geen vier, en een drempel die gepasseerd wordt terwijl een tempoprobleem open staat, staat in de probleemlijst zonder eigen melding. Ze wordt gemeld als het tempoprobleem sluit terwijl de bezetting nog te hoog is.

| Regel | Ernst | Wanneer |
| --- | --- | --- |
| *bijna vol* | Hoog | 5 minuten boven 90% (een opslag: 15 minuten) |
| *loopt vol* | Hoog | De bezetting bleef de laatste zes uur stijgen en bereikt in dat tempo binnen een dag 100% |
| *loopt snel vol* | Ramp | De bezetting bleef het laatste half uur stijgen en bereikt in dat tempo binnen zes uur 100% |
| *is vol* | Ramp | 3 minuten op 98% of meer (een opslag: 5 minuten) |

Bestandssystemen houden hun waarschuwing bij 80% (*raakt vol*) en de regels voor inodes.

De twee temporegels gebruiken `timeleft()` met de fit `"steady"` (zie [Data-analyse](monitoring-analysis.md)): alleen een bezetting die de hele periode steeg telt, dus één groot bestand, een back-up die eindigt of een download is geen tempo. Hun melding toont de tijd die in dit tempo rest en de bezetting, bijvoorbeeld `Laatste waarde: 2h 44m; 96.2 %`.

De melding van een opslagpool noemt ook wat de ruimte inneemt, zodat je meteen op de juiste plek kijkt: `Laatste waarde: 2h 44m; 96.2 %; top: data/vm-101-disk-0 500 GiB, data/subvol-105-disk-0 210 GiB, backup 96.5 GiB; snapshots: 426 GiB (data/vm-101-disk-0 300 GiB 3× 83d, +2)`.

Een tempoprobleem sluit als de bezetting over een langere periode niet meer op vol afgaat (een pauze in het schrijven sluit het niet), of zodra de bezetting een vol procent onder haar piek zakt, omdat iemand ruimte maakte. Het blijft open zolang de schijf op haar vol-drempel staat: de schijf is niet gestopt met vollopen, ze kan nergens meer heen.

Na een herstart van de server wacht een temporegel tot ze haar hele periode opnieuw gezien heeft. De regels op de bezetting zelf werken meteen.

## Opslagpools

Een pool is waar de schijven van gasten staan, en ze loopt vol op manieren die `df` niet toont: snapshots die oude gegevens vasthouden, thin volumes die groeien, metadata. De agent van de node leest zijn ZFS-pools en zijn thin pools van LVM; een pool heet zoals `zpool` ze noemt (`rpool`) of `vg/pool` (`pve/data`). In een container zijn er geen pools: die zijn van de host.

| Wat | ZFS-pool | Thin pool van LVM |
| --- | --- | --- |
| Bezetting | Gebruikte en beschikbare ruimte van de hoofddataset: wat nog geschreven kan worden, na pariteit en reserveringen. `zpool list` telt ruwe schijfruimte en toont een ander getal. | De data van de pool in gebruik |
| Metadata | Deel van de pool | Apart geteld: een thin pool met ruimte voor data stopt als haar metadata vol is |
| Toestand | `ONLINE`, `DEGRADED`, `FAULTED`, `SUSPENDED`, ... | Niet gemeld |
| Snapshots | De ruimte die alleen snapshots nog vasthouden, per dataset, met het aantal snapshots en de leeftijd van de oudste | Het aantal snapshots en de leeftijd van de oudste |

Naast de vier stappen heeft een pool deze regels:

| Regel | Ernst | Wanneer |
| --- | --- | --- |
| *metadata bijna vol* | Hoog | De metadata van een thin pool staat 5 minuten boven 80% |
| *metadata is vol* | Ramp | De metadata van een thin pool staat 3 minuten op 95% of meer |
| *is gedegradeerd* | Hoog | Een ZFS-pool verloor een schijf en draait zonder reserve |
| *is uitgevallen* | Ramp | Een ZFS-pool is `FAULTED`, `UNAVAIL`, `SUSPENDED`, `REMOVED` of `OFFLINE` |
| *snapshots houden veel ruimte vast* | Waarschuwing | Meer dan 30% van een ZFS-pool wordt alleen nog door snapshots vastgehouden; de melding noemt de datasets |

De melding van de snapshots wacht achter de vier stappen: is de pool bijna vol, dan noemt haar eigen melding de snapshots al.

Een pool waarvan de schijven vasthangen kan `zpool`, `zfs` of `lvs` eindeloos laten wachten. De agent geeft elk van die commando's enkele seconden en start er geen opnieuw zolang de vorige aanroep nog wacht, zodat een pool in de problemen de andere controles van de node niet ophoudt. Een pool die stilgezet is meldt nog haar toestand, ook als ze niet meer zegt hoe vol ze is.

ClusterForge leest de namen, groottes en datums van volumes en snapshots. Het verwijdert nooit een snapshot of een volume.

## Dezelfde ruimte, één probleem

Ruimte is vaak op meer dan één plek te zien. De regels zijn zo opgezet dat één ervan ze meldt:

- **Een ZFS-dataset op de node met de pool** krijgt de regels *loopt vol*, *loopt snel vol* en *is vol* niet: die ruimte is van de pool. Zijn regels op de bezetting (*raakt vol*, *bijna vol*) melden alleen als de dataset meer dan twee punten voller is dan zijn pool, wat een eigen quotum vraagt, of als de agent de pool niet meldt. Een ZFS-dataset in een container is de schijf van die container, met een eigen quotum, en krijgt alle regels.
- **Een netwerkshare** is geen bestandssysteem van de node: de agent meet de schijven van de node zelf. Een share die een Proxmox-opslag is, wordt bewaakt door de regels van de opslag.
- **Een opslag die alle Proxmox-nodes delen** heeft op elke node dezelfde cijfers. Haar regels staan op één node aan: de eerste die online is.
- **Een opslag op een bestandssysteem of een opslagpool die de agent van de node zelf meldt** zwijgt zolang die melding er is; de regel van het bestandssysteem of de pool alarmeert. Valt de agent stil, dan neemt de opslagregel het na tien minuten over. Een map-opslag wordt alleen aan een bestandssysteem gekoppeld als dat zeker is. De agent noemt alles wat op de node gekoppeld is, zodat een map op een share die met de hand gekoppeld is, op een schijf met een bestandssysteem dat de agent niet meet of op een tweede koppeling van een schijf haar eigen regels houdt. Met een agent van voor deze versie wordt alleen een opslag die zelf een koppelpunt is gekoppeld; de andere melden naast hun bestandssysteem tot de agent bijgewerkt is.
- **LVM zonder thin pool** telt toegewezen ruimte, en dat is geen volle schijf: zo'n opslag houdt alleen *bijna vol*, als gemiddeld probleem.

## Een VM die stilstaat

Als een opslag vol is, zet QEMU een VM stil die niet naar haar schijf kan schrijven: de VM blijft in de meeste lijsten "running" maar doet niets. De template *ClusterForge Proxmox VE* telt de gasten van de node in die toestand:

| Regel | Ernst | Wanneer |
| --- | --- | --- |
| *Gast staat stil met een fout* | Hoog | Een gast staat 2 minuten in de toestand `io-error` of `internal-error` |
| *Gast staat op pauze* | Waarschuwing | Een gast staat 15 minuten op `paused` |

De melding noemt de gasten (`101 (win11): io-error`). Maak ruimte vrij en hervat de VM daarna in Proxmox.

## Een bestandssysteem dat alleen-lezen werd

Na een fout op een schijf koppelt de kernel het bestandssysteem alleen-lezen om het te beschermen. Er valt niet meteen iets uit: diensten falen later, wanneer ze willen schrijven. De agent meldt bij elk bestandssysteem hoe het gekoppeld is, en de template *ClusterForge Linux-basis* geeft *alleen-lezen geworden* (hoog) voor een bestandssysteem dat schrijfbaar was en het niet meer is.

- Een bestandssysteem dat alleen-lezen is zolang ClusterForge het meet, geeft geen probleem: een koppeling die zo gemaakt is, een ZFS-dataset die alleen-lezen staat, een snapshot.
- Het probleem blijft tot het bestandssysteem weer schrijfbaar is of niet meer gekoppeld is. Het sluit niet vanzelf zolang het bestandssysteem alleen-lezen is.
- Of het bestandssysteem eerder schrijfbaar was, leest ClusterForge uit de metingen van de laatste 24 uur, niet uit wat de server onthoudt. Een fout tijdens een update of een failover van ClusterForge wordt dus ook gemeld.
- Wie een bestandssysteem bewust alleen-lezen koppelt, krijgt hetzelfde probleem. Sluit het met de hand, of zet `{$VFS.FS.READONLY.CONTROL:"/data"}` op `0` voor dat koppelpunt.

Twee fouten zie je zo niet. Een XFS-bestandssysteem dat na een fout stopte, blijft als schrijfbaar gekoppeld en beantwoordt elke schrijfactie met een fout. Een ZFS-pool die opgeschort is, verandert zijn koppelingen niet; de toestand van de pool meldt dat (zie [Opslagpools](#opslagpools)).

## Drempels

Alle drempels zijn macro's van de template. Wijzig er een voor één schijf met een macro-context op de host of de template, zoals `{$VFS.FS.PUSED.MAX.FULL:"/mnt/media"}` = `99.5`.

| Macro | Standaard | Betekenis |
| --- | --- | --- |
| `{$VFS.FS.PUSED.MAX.WARN}` | 80 | Bestandssysteem: waarschuwing |
| `{$VFS.FS.PUSED.MAX.CRIT}` | 90 | Bestandssysteem: bijna vol |
| `{$VFS.FS.PUSED.MAX.FULL}` | 98 | Bestandssysteem: vol |
| `{$VFS.FS.FULL.TIME.CRIT}` | 6h | Bestandssysteem: termijn van *loopt snel vol*; `0` zet de regel uit |
| `{$VFS.FS.FULL.TIME.WARN}` | 1d | Bestandssysteem: termijn van *loopt vol*; `0` zet de regel uit |
| `{$VFS.FS.READONLY.CONTROL}` | 1 | Bestandssysteem: `0` zet *alleen-lezen geworden* uit |
| `{$POOL.PUSED.MAX}` | 90 | Opslagpool: bijna vol |
| `{$POOL.PUSED.MAX.FULL}` | 98 | Opslagpool: vol |
| `{$POOL.FULL.TIME.CRIT}` | 6h | Opslagpool: termijn van *loopt snel vol*; `0` zet de regel uit |
| `{$POOL.FULL.TIME.WARN}` | 1d | Opslagpool: termijn van *loopt vol*; `0` zet de regel uit |
| `{$POOL.META.PUSED.MAX}` | 80 | Thin pool: metadata bijna vol |
| `{$POOL.META.PUSED.MAX.FULL}` | 95 | Thin pool: metadata vol |
| `{$POOL.SNAPSHOTS.PUSED.MAX}` | 30 | ZFS-pool: deel dat alleen snapshots vasthouden |
| `{$PVE.STORAGE.PUSED.MAX}` | 90 | Opslag: bijna vol |
| `{$PVE.STORAGE.PUSED.MAX.FULL}` | 98 | Opslag: vol |
| `{$PVE.STORAGE.FULL.TIME.CRIT}` | 6h | Opslag: termijn van *loopt snel vol*; `0` zet de regel uit |
| `{$PVE.STORAGE.FULL.TIME.WARN}` | 1d | Opslag: termijn van *loopt vol*; `0` zet de regel uit |

De context van een bestandssysteem is het koppelpunt, die van een opslagpool en van een opslag haar naam: `{$POOL.PUSED.MAX:"rpool"}`.

## Items

| Sleutel | Waarde |
| --- | --- |
| `vfs.fs.size[<koppelpunt>,pused]` | Bezetting van een bestandssysteem in procent, zoals `df` ze toont |
| `cf.fs.readonly[<koppelpunt>]` | Hoe een bestandssysteem gekoppeld is: 0 schrijfbaar, 1 alleen-lezen, 2 alleen-lezen terwijl het in de laatste 24 uur nog schrijfbaar was |
| `cf.pool.discovery` | De opslagpools van de node: `{#POOL}` en `{#POOLTYPE}` (`zfs` of `lvmthin`) |
| `cf.pool[<pool>,pused]` | Bezetting van een opslagpool in procent |
| `cf.pool[<pool>,size]`, `cf.pool[<pool>,free]` | Haar grootte en haar vrije ruimte in bytes |
| `cf.pool[<pool>,meta]` | Metadata van een thin pool in gebruik, in procent |
| `cf.pool[<pool>,health]` | Toestand van een ZFS-pool |
| `cf.pool[<pool>,snapshots]` | Ruimte van een ZFS-pool die alleen snapshots vasthouden, in bytes |
| `cf.pool[<pool>,detail]` | De drie grootste volumes en wat de snapshots vasthouden |
| `pve.storage.pused[<node>,<opslag>]` | Bezetting van een Proxmox-opslag in procent |
| `pve.guests.count[<toestand>,...]` | Aantal gasten van de Proxmox-node in een van deze toestanden |
| `pve.guests.list[<toestand>,...]` | Die gasten: VMID, naam en toestand |

De `cf.pool`-items leest de agent van de node, en ze vragen een agent van deze versie; op een oudere agent meldt de ontdekking dat ze een nieuwere vraagt en blijven de andere regels werken. `cf.fs.readonly` vraagt een agent die meldt hoe een bestandssysteem gekoppeld is; op een oudere agent toont het item *niet van toepassing* tot de agent is bijgewerkt. De ontdekking van de bestandssystemen geeft `{#FSPOOL}` naast `{#FSNAME}`, `{#FSTYPE}` en `{#FSDEVICE}`: de opslagpool van een ZFS-dataset op de node die de pool heeft, anders leeg.

De ontdekking van de opslag geeft, naast `{#NODE}`, `{#STORAGE}`, `{#TYPE}` en `{#SHARED}`: `{#PRIMARY}` (1 op de node die een gedeelde opslag meldt), en `{#POOL}` en `{#FSNAME}` (de opslagpool of het bestandssysteem waar de opslag op staat, uit de opslagconfiguratie van Proxmox en de bestandssystemen van de node).
