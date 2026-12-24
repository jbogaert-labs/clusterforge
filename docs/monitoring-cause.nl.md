# Oorzaak boven gevolg

Valt er iets uit waar andere dingen op staan, dan loopt de lijst vol. Een Proxmox-host valt weg: elke gast erop antwoordt niet meer, elk cluster met een lid op die host verliest een node, en elke controle via een van die gasten mislukt. Dat is één uitval, en een scherm vol problemen die elk apart melden.

De plugin *Oorzaak boven gevolg* maakt daar één probleem voor de uitval van, met wat eruit volgt eronder. Hij is experimenteel en staat uit tot je hem aanzet bij *Instellingen → Plugins*. Hij heeft de monitoringplugin nodig.

## Wat telt als een uitval

| Uitval | ClusterForge noemt het zo wanneer | Wat eruit volgt |
| --- | --- | --- |
| Een Proxmox-host | De agent van de host weg is en ook geen enkele gast erop antwoordt | Elk probleem van de host en zijn gasten, en van de clusters die er een node door verliezen |
| De firewall | Elke firewall die een gateway-adres draagt weg is, en ook elke node die dat adres als gateway heeft | Elk probleem van die firewalls en van de nodes achter die adressen, en van de clusters met zo'n node |
| Een dienst waar andere van afhangen | De afhankelijkhedengraaf zegt dat een cluster of node plat ligt doordat een dienst elders plat ligt | De problemen van de apps van dat cluster of die node. Wat de machines zelf zeggen (een schijf, de load, updates) volgt niet: dat heeft niets met de dienst te maken |

Een node is weg wanneer ClusterForge zijn agent 90 seconden niet gehoord heeft, hetzelfde moment waarop de pagina van de node hem offline noemt.

Een gast die nog antwoordt bewijst dat zijn host draait: dan is alleen de agent van de host weg, en dat is een probleem zoals elk ander. Op dezelfde manier bewijst een node die nog antwoordt via een gateway-adres dat de firewall routeert. Bij twee firewalls (CARP) moeten ze allebei weg zijn.

Voor een dienst telt alleen een harde afhankelijkheid, een die platlegt wat ervan afhangt. Een afhankelijkheid die een app alleen slechter maakt is geen uitval.

Waar twee uitvallen overlappen is er één oorzaak. Een firewall die als gast draait op de host die uitvalt hoort bij die host, met alles erachter. Een host achter de firewalls die uitvallen hoort bij de firewall, met zijn gasten. Een dienst waarvan elke node door zo'n uitval onbereikbaar is, volgt ook uit die uitval.

### Waar ClusterForge het uit leest

Er valt niets in te stellen: de plugin gebruikt wat ClusterForge al weet.

| Gegeven | Bron |
| --- | --- |
| Welke gast op welke host draait | De Proxmox-koppeling, dezelfde link die de host toont op de pagina van een node |
| Welke node een Proxmox-host is | De gegevens van de agent op de host |
| Welke firewall welk adres draagt | De gegevens van de agent op een OPNsense-firewall: zijn eigen adressen en de virtuele |
| De gateway van een node | De gegevens van zijn agent |
| Welke dienst van welke afhangt | De bevestigde diensten en pijlen bij *Afhankelijkheden* |

## Wat je ziet

De uitval krijgt een eigen probleem bij *Monitoring → Problemen*, met het label *Oorzaak*.

| Uitval | Naam van het probleem | Het staat op |
| --- | --- | --- |
| Een Proxmox-host | *Proxmox-host niet bereikbaar: zijn gasten vallen mee uit* | De host |
| De firewall | *Firewall niet bereikbaar: alles erachter valt mee uit* | De eerste firewall op naam |
| Een dienst | *postgresql ligt plat: wat ervan afhangt valt mee uit*, met de naam van de dienst | Het cluster of de node waar de dienst draait |

De laatste waarde zegt hoeveel eruit volgt en noemt de ergste vijf: `12 problemen op 4 hosts volgen hieruit: web-1: Agent niet bereikbaar; …`.

Eronder, ingeklapt, hangen de gevolgen. Een gevolg dat de uitval tegenhield zegt dat ook: *Geen melding: gevolg van: uitval van pve-1*.

Het probleem van de uitval is zo ernstig als het ergste probleem eronder dat zelf gemeld zou hebben. Zolang het open is wordt het nooit lichter. Je kunt het bevestigen, met een opmerking, zoals elk probleem. Met de hand sluiten kan niet: ClusterForge ziet zelf wanneer de uitval voorbij is, en zou het meteen opnieuw openen. Het eindigt wanneer de uitval voorbij is, of wanneer er niets meer uit volgt.

In de beschikbaarheid van een dienst telt het probleem van de uitval niet mee. De gevolgen wel, elk op zijn eigen host, zoals zonder de plugin.

## Welke problemen volgen

| Een probleem | Wat er gebeurt |
| --- | --- |
| Gaat open terwijl de uitval bezig is | Het hangt onder de uitval en meldt niet |
| Meldde in de tijd tussen het begin van de uitval en het moment waarop ClusterForge ze zag, ongeveer anderhalve minuut | Het houdt zijn melding en hangt onder de uitval. Zijn herinneringen wachten. Dat geldt ook voor problemen die als één groepsmelding uitgingen |
| Was al open voor de uitval begon | Het blijft op zichzelf staan: het heeft een andere oorzaak |
| Werd tegengehouden door zijn eigen onderhoud of taak, die tijdens de uitval afloopt | Het wacht onder de uitval in plaats van te melden over een machine die niet kan antwoorden |
| Is een melding van ClusterForge zelf over een node die door de uitval wegvalt (plugin [Eén probleemlijst](monitoring-one-list.nl.md)) | ClusterForge stuurt zijn melding zoals altijd. Het probleem hangt onder de uitval en zijn herinneringen wachten |

Een uitval begint op het moment dat het laatste van wat erdoor wegvalt nog gehoord werd. Een agent die een dag voor zijn host stopte, maakt niet dat een dag aan problemen uit de uitval volgt.

## Meldingen

De uitval meldt via de alarmacties bij *Monitoring → Alarmacties*, zoals een probleem van een trigger: de kanalen van de acties die passen bij zijn host, zijn tags en zijn ernst, daarna de latere stappen en de herinneringen tot iemand het bevestigt.

| Moment | Bericht |
| --- | --- |
| ClusterForge ziet de uitval, en er volgt iets uit dat zou melden | Eén melding voor de uitval |
| Later volgt er iets ergers uit | De uitval meldt opnieuw, met de hogere ernst. Een groep verbergt nooit een ramp |
| De uitval is voorbij | *Opgelost*, naar de kanalen die ervan hoorden |
| Vijf minuten later | Wat nog open is meldt zelf, en zijn herinneringen lopen verder |
| Een gevolg dat nooit meldde herstelt | Geen bericht |
| Een gevolg dat eerder gemeld had herstelt | Zijn eigen *Opgelost* |

De uitval meldt nooit over iets dat zonder de uitval stil gebleven was. Een gevolg dat door een demping, zijn eigen onderhoud of een afhankelijkheid stil is, maakt de uitval niet ernstiger.

De vijf minuten zijn er omdat een host die terug is zijn gasten nog niet terug heeft. Een probleem dat in die minuten opengaat op een gast die nog opstart, wacht ook.

## Gepland werk

Een uitval die je gepland hebt is verwacht, en alles wat eruit volgt ook. Het probleem van de uitval staat in de lijst met de reden en meldt niet, en wat eronder hangt evenmin, zolang:

- de node van de oorzaak in onderhoud is of leeggemaakt wordt,
- een onderhoudsvenster van de monitoring zijn host of zijn cluster dekt,
- er een taak van ClusterForge op loopt, zoals een herstart of een update.

Is het werk voorbij en is de oorzaak nog steeds weg, dan meldt de uitval.

## Beperkingen

- Na een start van de server wacht de motor twee minuten voor hij gelooft dat een node weg is: de agents moeten zich nog opnieuw melden. In die minuten blijft wat onder een uitval hangt daar hangen, en meldt een nieuw probleem zoals zonder de plugin.
- De vijf minuten na een uitval zitten in het geheugen. Herstart de server in die tijd, dan meldt wat nog open is zodra de twee minuten hierboven om zijn.
- Een host wordt alleen als uitgevallen gezien via zijn agent. Een Proxmox-host zonder de ClusterForge-agent, of een zonder gast die zich ooit meldde, geeft geen uitval.
- Alleen OPNsense-firewalls met de agent tellen als firewall.
- Een toestel dat de monitoring zonder agent bewaakt (een switch, een camera die alleen gepingd wordt) wordt niet op een host of achter een firewall geplaatst: zijn problemen blijven op zichzelf staan.
- Melden twee nodes dezelfde naam in Proxmox, dan kan ClusterForge niet weten op welke host een gast draait, en komt er voor die naam geen uitval.

## Uitzetten

Met de plugin uit verdwijnen de problemen van de uitvallen uit de lijst zonder bericht: er is niets voorbij, de lijst groepeert alleen niet meer. Wat een uitval tegenhield meldt in de volgende ronde, zoals zonder de plugin.
