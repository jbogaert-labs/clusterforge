# Monitoringtemplates

ClusterForge levert monitoringtemplates mee voor wat het uitrolt en beheert. Een template meet pas iets als hij op een host van toepassing is.

## Waar een template voor geldt

Met **Koppelen** op een template geldt hij voor een van deze:

| Koppelen aan | Geldt voor |
| --- | --- |
| Alle nodes van een soort | elke node van die soort, ook een die later bijkomt |
| Alle nodes van een cluster | de nodes van één cluster |
| Alle nodes met een rol | de nodes met die rol in hun cluster, zoals `galera` |
| Eén host | alleen die host |

Een host krijgt elke template die op een van deze manieren voor hem geldt.

De templates van apps en databases horen bij een cluster. Met de plugin [Monitoring in de clustertemplate](monitoring-cluster-template.md) aan koppelt ClusterForge ze vanzelf aan de clusters die het uitrolt en aan de clusters waarop het een database zette.

## Soorten nodes

ClusterForge leest de soort van een node uit wat zijn agent meldt.

| Soort | Meegeleverde template |
| --- | --- |
| LXC-container | *ClusterForge LXC-container* |
| Virtuele machine | *ClusterForge VM* |
| Linux op eigen hardware | *ClusterForge Linux-node* |
| Proxmox-host | *ClusterForge Proxmox VE* |
| Proxmox Backup Server | *ClusterForge PBS* |
| OPNsense-firewall | *ClusterForge OPNsense* |
| TrueNAS-server | geen |

Een node kan meer dan één soort hebben: een Proxmox Backup Server in een container is beide. Een node waarvan de agent zich nog niet gemeld heeft, heeft geen soort, en een apparaat zonder agent ook niet.

Een nieuwe installatie koppelt deze templates vanzelf aan hun soort, zodat elke node van bij het begin bewaakt wordt. Een installatie die de templates al had, houdt haar eigen koppelingen. Daar voegt **Standaardtemplates koppelen** op *Monitoring → Hosts* de ontbrekende koppelingen in één stap toe. Haal een koppeling weg op de template als je zelf wilt kiezen.

Eén meegeleverde template wacht op jou: *ClusterForge Docker-containers* volgt elke container van een node apart, en is nergens aan gekoppeld tot je hem koppelt. Zie [Containers bewaken](monitoring-containers.md).

## Hosts zonder template

Op een host waarvoor geen enkele template geldt, controleert ClusterForge niets.

- *Monitoring → Hosts* noemt deze hosts bovenaan de pagina.
- De template *ClusterForge zelfbewaking* geeft na een half uur de waarschuwing *Hosts zonder template*. Het item ernaast geeft de namen. In een cluster van ClusterForge-nodes meldt alleen de node met de hoofd-VIP dit, zodat het probleem één keer verschijnt.

## Items zonder waarde

Een controle die mislukt, geeft geen waarde, en een regel op een item zonder waarde zegt niets: ze meldt niet, en nergens blijkt dat ze dat niet kan. De template *ClusterForge zelfbewaking* telt die items over alle hosts en geeft de waarschuwing *Items zonder waarde* als het er een kwartier lang meer zijn dan `{$CF.MON.ITEMS.FAILING.MAX}` (standaard 0). Het probleem noemt per host hoeveel het er zijn, met het eerste item en zijn fout: `web1: 3 (cf.http.local[8088,/health]: geen antwoord op poort 8088)`. *Laatste waarden* van de host toont ze allemaal.

Een item telt mee als zijn controles nog lopen en mislukken, en zijn laatste waarde minstens een half uur en twee van zijn intervallen oud is. Wat niet meetelt:

- een item dat niet van toepassing is op de host, en een item dat alleen geen waarde heeft omdat het item waaruit het volgt er geen heeft;
- een host in onderhoud, en een node waarvan de agent niet antwoordt: de regel *Agent meldt zich niet* spreekt voor die node, en elk item ervan zou meetellen;
- een item dat niemand meer controleert, zoals dat van een host waarvan de proxy weg is.

De gewone oorzaken zijn een agent die te oud is voor het item, een dienst of een pad dat op die host niet bestaat, ontbrekende rechten, of een apparaat dat niet antwoordt. Los de oorzaak op of zet het item uit op die host; verhoog de macro als een bekend aantal zo mag blijven.

| Item | Waarde |
| --- | --- |
| `cf.mon.items.failing` | Aantal items zonder waarde over alle hosts |
| `cf.mon.items.failing.list` | De hosts, die met de meeste eerst, hooguit twintig |

In een cluster van ClusterForge-nodes meldt alleen de node met de hoofd-VIP dit, zodat het probleem één keer verschijnt.

## Een template importeren

Op *Monitoring* leest **Template importeren** een Zabbix-export (YAML of JSON), een pakket dat ClusterForge meelevert of een Nagios-configuratie. **Controleren** toont per template wat meekomt; er wordt niets opgeslagen tot **Importeren**.

Het verslag van een template heeft twee lijsten, en elke regel geeft de reden:

- **Onderdelen niet meegenomen** is wat ClusterForge niet kan lezen. Een item blijft achter als een van zijn voorbewerkingsstappen een soort is die ClusterForge niet heeft, een JSONPath of een reguliere expressie bevat die het niet kan lezen, of JavaScript draait dat iets gebruikt wat zijn JavaScript niet heeft, zoals `HttpRequest`. Elk item dat van dat item gemaakt wordt en elke trigger die het nodig heeft, gaat mee. Een prototype dat niet te lezen is, blijft alleen zelf achter: zijn ontdekkingsregel houdt de andere.
- **Onderdelen geïmporteerd maar niet gemeten** is wat zonder waarde in de template blijft staan: een sleutel die de ClusterForge-agent niet kent (hij krijgt alleen een waarde op een node met een `UserParameter` ervoor), een scriptitem, een logitem, een HTTP-item dat zich aanmeldt, en elk item dat van een van deze gemaakt wordt. Een trigger op zo'n item meldt nooit.

Triggerprototypes die een export onder een itemprototype zet, komen mee, samen met hun afhankelijkheden. Twee triggers met dezelfde naam in één template krijgen hun ernst achter de naam, zoals `Disk space is low (Warning)`.

## API

| Aanroep | Doet |
| --- | --- |
| `POST /api/v1/monitor/templates/{id}/links` met `{"node_kind": "lxc"}` | koppelt een template aan een soort: `lxc`, `vm`, `physical`, `proxmox`, `pbs`, `opnsense` of `truenas` |
| `POST /api/v1/monitor/default-links` | koppelt de meegeleverde templates aan hun soort waar die koppeling ontbreekt; geeft de gemaakte koppelingen terug |
| `GET /api/v1/monitor/hosts` | elke host met de templates die voor hem gelden |
