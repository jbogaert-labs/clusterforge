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
| TrueNAS-server | *ClusterForge TrueNAS* |

Een node kan meer dan één soort hebben: een Proxmox Backup Server in een container is beide. Een node waarvan de agent zich nog niet gemeld heeft, heeft geen soort, en een apparaat zonder agent ook niet.

Een nieuwe installatie koppelt deze templates vanzelf aan hun soort, zodat elke node van bij het begin bewaakt wordt. Een installatie die de templates al had, houdt haar eigen koppelingen. Daar voegt **Standaardtemplates koppelen** op *Monitoring → Hosts* de ontbrekende koppelingen in één stap toe. Haal een koppeling weg op de template als je zelf wilt kiezen.

Eén meegeleverde template wacht op jou: *ClusterForge Docker-containers* volgt elke container van een node apart, en is nergens aan gekoppeld tot je hem koppelt. Zie [Containers bewaken](monitoring-containers.md).

## TrueNAS

*ClusterForge TrueNAS* maakt problemen van wat de pagina TrueNAS kritiek noemt: de meldingen van TrueNAS zelf, een pool die niet in orde of bijna vol is, een schijf die te warm is, een mislukte replicatie, cloud-sync of snapshot-taak. Elk is een eigen probleem (hoog), zodat een tweede ook alarm geeft terwijl het eerste nog openstaat. Het sluit als de waarschuwing weg is, ook als je haar in TrueNAS wegklikt. Waarschuwingen die nog niet kritiek zijn, delen één probleem (waarschuwing). Kan ClusterForge de server een kwartier niet lezen, dan zegt *TrueNAS niet leesbaar* (hoog) dat.

De template heeft de plugin *TrueNAS* en de ClusterForge-agent op de server nodig. ClusterForge leest de server elke tien minuten, dus een probleem kan zoveel later komen. De template is nieuw, dus ook een bestaande installatie krijgt haar vanzelf aan elke TrueNAS-server gekoppeld.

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

## Grenzen en wijzigingen op een node

De template *ClusterForge Linux-basis*, waar elke template voor een Linux-node op bouwt, bewaakt de grenzen van de kernel en het verkeer op de netwerkkaarten:

| Regel | Ernst | Wanneer |
| --- | --- | --- |
| *Bijna aan de grens voor processen* | Waarschuwing | Op de node draait meer dan `{$KERNEL.PROC.PUSED.MAX}` (80) procent van de processen die de kernel toelaat (`kernel.pid_max`). Aan de grens start er niets meer: geen dienst, geen taak en geen login |
| *Grens voor processen is laag* | Informatie | De kernel laat minder dan `{$KERNEL.MAXPROC.MIN}` (1024) processen toe |
| *Grens voor open bestanden is laag* | Informatie | De kernel laat op het hele systeem minder dan `{$KERNEL.MAXFILES.MIN}` (256) open bestanden toe (`fs.file-max`) |
| *...: link bijna vol* | Waarschuwing | Het verkeer op een netwerkkaart ligt al een kwartier boven `{$IF.UTIL.MAX}` (90) procent van de snelheid van haar link, in een van beide richtingen. Het probleem sluit 3 procentpunten onder de drempel |

Zet de drempel van één kaart met een macro-context, zoals `{$IF.UTIL.MAX:"eno1"}`. De regel bestaat alleen voor een kaart met een eigen snelheid: een bridge, een VLAN en de interface van een container hebben er geen, en een bond heeft die van zijn kaarten.

Andere regels zeggen niet dat er iets mis is, alleen dat iets niet meer is wat het bij de vorige meting was:

| Regel | Template | Wat veranderde |
| --- | --- | --- |
| *Hostnaam gewijzigd* | *ClusterForge Linux-basis* | De naam die de machine zelf opgeeft. De naam van de node in ClusterForge verandert daar niet door |
| *Besturingssysteem gewijzigd* | *ClusterForge Linux-basis* | De naam of de versie van het besturingssysteem |
| *Aantal geïnstalleerde pakketten gewijzigd* | *ClusterForge Linux-basis* | Er is software bijgekomen of verdwenen. Een pakket dat alleen een nieuwere versie kreeg telt niet |
| */etc/passwd gewijzigd* | *ClusterForge Linux-basis* | Er is een gebruiker bijgekomen, verdwenen of aangepast |
| *Versie van Docker gewijzigd* | *ClusterForge Linux-node* | Docker is bijgewerkt of teruggezet |
| *Versie van ClusterForge gewijzigd* | *ClusterForge zelfbewaking* | De versie van de server zelf. In een cluster van ClusterForge-nodes staat het probleem op de node met de hoofd-VIP |
| *...: andere versie actief* | de templates van de apps | Op de node is een andere versie van de app gebouwd, of er draait een andere |

Deze regels hebben de ernst *Informatie*. Een probleem sluit na een halve dag vanzelf, of eerder met de hand. Een nieuw besturingssysteem brengt ook andere pakketten en gebruikers mee: die twee regels zwijgen dus achter *Besturingssysteem gewijzigd*, en alle drie achter *Hostnaam gewijzigd*.

De items achter deze regels bewaren een waarde als ze verschilt van de vorige, dezelfde waarde één keer per twaalf uur, en de eerste waarde na een mislukte meting. Een leeg antwoord wordt nooit bewaard, dus een dienst die even niets zegt is geen wijziging. Wil je iets anders zo volgen, geef het item dan de voorbewerkingsstappen *komt overeen met reguliere expressie* `\S` met de foutafhandeling *waarde weggooien* en *ongewijzigd weggooien met hartslag* `12h`, en maak een regel met `change(/host/sleutel)<>0`.

| Item | Waarde |
| --- | --- |
| `agent.hostname`, gevraagd aan de agent | De hostnaam die de machine zelf opgeeft. De ingebouwde items `agent.hostname` en `system.hostname` geven de naam van de node in ClusterForge, die niet verandert met de machine |
| `system.sw.os` | De naam en de versie van het besturingssysteem |
| `cf.packages.installed` | Het aantal geïnstalleerde pakketten (dpkg), van de agent. *Niet van toepassing* op een node zonder dpkg |
| `cf.docker.version`, `cf.aiverslag.version` | De versie van Docker en van AI-verslag op de node. *Niet van toepassing* waar het niet geïnstalleerd is |
| `cf.mon.version` | De versie van ClusterForge zelf: die van de server die de monitoring draait, op elke host dezelfde |
| `cf.mon.reporter` | 1 op de host die voor ClusterForge zelf meldt: de node met de hoofd-VIP in een cluster van ClusterForge-nodes, daarbuiten elke host. Zet `and last(/host/cf.mon.reporter)=1` achter een regel over iets dat elke node hetzelfde ziet, en het probleem staat er één keer |

`cf.packages.installed` vraagt een agent van deze versie. Op een oudere agent toont het item *niet van toepassing* en vraagt het om de update, en zijn regel zwijgt.

## Een template importeren

Op *Monitoring* leest **Template importeren** een Zabbix-export (YAML of JSON), een pakket dat ClusterForge meelevert of een Nagios-configuratie. **Controleren** toont per template wat meekomt; er wordt niets opgeslagen tot **Importeren**.

Het verslag van een template heeft twee lijsten, en elke regel geeft de reden:

- **Onderdelen niet meegenomen** is wat ClusterForge niet kan lezen. Een item blijft achter als een van zijn voorbewerkingsstappen een soort is die ClusterForge niet heeft, een JSONPath of een reguliere expressie bevat die het niet kan lezen, of JavaScript draait dat iets gebruikt wat zijn JavaScript niet heeft, zoals `HttpRequest`. Elk item dat van dat item gemaakt wordt en elke trigger die het nodig heeft, gaat mee. Een prototype dat niet te lezen is, blijft alleen zelf achter: zijn ontdekkingsregel houdt de andere.
- **Onderdelen geïmporteerd maar niet gemeten** is wat zonder waarde in de template blijft staan: een sleutel die de ClusterForge-agent niet kent (hij krijgt alleen een waarde op een node met een `UserParameter` ervoor), een scriptitem, een logitem, een HTTP-item dat zich aanmeldt met Kerberos of met een clientcertificaat, en elk item dat van een van deze gemaakt wordt. Een trigger op zo'n item meldt nooit.

Triggerprototypes die een export onder een itemprototype zet, komen mee, samen met hun afhankelijkheden. Twee triggers met dezelfde naam in één template krijgen hun ernst achter de naam, zoals `Disk space is low (Warning)`.

### HTTP-items en webscenario's

Een monitoringproxy vraagt het adres op van een HTTP-item, van een ontdekkingsregel van dat type en van elke stap van een webscenario. Wat de export over de aanvraag zegt, komt mee als parameters van het item, onder de namen van de export:

| Parameter | Betekenis |
| --- | --- |
| `url`, `request_method`, `headers`, `query_fields` | De aanvraag. Een stap van een scenario post zodra hij een inhoud heeft |
| `posts`, `post_type` | De inhoud. Ze gaat mee met de `Content-Type` van het item; zonder die header met `application/json` of `application/xml` als `post_type` `JSON` of `XML` is of de inhoud zo begint, anders als formulier. Een stap van een scenario met formuliervelden (`post_fields`) codeert elk veld nadat de variabelen van het scenario zijn ingevuld |
| `status_codes` | De antwoorden die tellen, zoals `200,301-399`. Zonder de parameter is dat 200, met een lege elk antwoord |
| `retrieve_mode`, `output_format` | `BODY`, `HEADERS` of `BOTH`. Met `output_format` `JSON` is de waarde `{"header": {…}, "body": …}`, de inhoud als JSON wanneer het antwoord zegt dat het JSON is |
| `authtype`, `username`, `password` | Meldt aan met `BASIC`, `DIGEST` of `NTLM` (versie 2; `DOMEIN\gebruiker` noemt het domein). De gegevens gaan alleen naar de server van het item, niet naar het doel van een omleiding naar een andere server. Het wachtwoord wordt als geheim bewaard |
| `http_proxy` | `[schema://][gebruiker[:wachtwoord]@]host[:poort]` met `http`, `https`, `socks5` of `socks5h`; `http` zonder schema en poort 1080 zonder poort, zoals curl het leest. Een wachtwoord in het adres moet uit een macro komen, die geheim kan zijn: `gebruiker:{$PROXY.PASSWORD}@proxy:3128`. Zonder de parameter volgt de aanvraag de omgeving van de monitoringproxy |
| `verify_peer`, `verify_host` | `NO` laat de controle weg dat het certificaat van een instantie komt die de monitoringproxy vertrouwt, of dat het voor de naam in het adres is |
| `follow_redirects`, `timeout` | `NO` stopt bij het eerste antwoord; de tijd die één aanvraag mag duren |

Zabbix controleert het certificaat van de server alleen waar het item erom vraagt. Een geïmporteerd item of scenario krijgt daarom `verify_peer` en `verify_host` `NO`, tenzij de export `YES` zegt; een item dat in ClusterForge gemaakt is, controleert beide tenzij het `NO` zegt.

De aanvragen van één controle delen hun cookies: een omleiding en de volgende stap van een scenario sturen terug wat de site gezet heeft, zodat een scenario zich op een formulier kan aanmelden en een pagina erachter kan openen. Bij een scenario staan de aanmelding, de proxy en de controles van het certificaat naast het scenario en gelden ze voor elke stap.

## API

| Aanroep | Doet |
| --- | --- |
| `POST /api/v1/monitor/templates/{id}/links` met `{"node_kind": "lxc"}` | koppelt een template aan een soort: `lxc`, `vm`, `physical`, `proxmox`, `pbs`, `opnsense` of `truenas` |
| `POST /api/v1/monitor/default-links` | koppelt de meegeleverde templates aan hun soort waar die koppeling ontbreekt; geeft de gemaakte koppelingen terug |
| `GET /api/v1/monitor/hosts` | elke host met de templates die voor hem gelden |
