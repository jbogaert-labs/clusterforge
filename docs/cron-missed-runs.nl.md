# Gemiste runs van geplande taken

Een geplande taak die mislukt, opent een incident. Een taak die helemaal niet loopt, mislukt nergens: de back-up die twee weken geleden ophield, zwijgt. De plugin *Geplande taken bewaken* opent een incident voor een run die uitbleef.

De plugin is experimenteel en staat uit tot je hem aanzet onder *Instellingen → Plugins*. Hij heeft geen andere plugin nodig. Timers en beheerde jobs worden bewaakt met de agents die je hebt. Regels van cron vragen agents van de versie waarin deze plugin kwam of nieuwer, want die melden de server welke tijdzone hun node aanhoudt: werk ze bij onder *Nodes → Agents bijwerken*.

## Wat telt als een gemiste run

| Taak | Gemist wanneer | Wat er meestal achter zit |
| --- | --- | --- |
| Een systemd-timer | Het moment dat systemd zelf beloofde voor de volgende run is tien minuten voorbij, en de timer startte niet | De machine stond op dat moment uit en de timer heeft geen `Persistent=true`, dus hij haalt niet in. Of de timer staat aan maar is gestopt |
| Een regel van cron, in `/etc/crontab`, `/etc/cron.d` of de crontab van een gebruiker | De laatste run die cron logde valt op het schema, en het volgende moment van het schema is tien minuten voorbij zonder nieuwe run | cron draait niet meer, of de machine stond uit: ook cron haalt niet in |
| Een beheerde cronjob | Geen enkele node startte hem op het geplande moment | Geen node had toen het virtuele adres, of de job kwam nooit op de node |

Een taak blijft gemist tot hij weer loopt. Het incident noemt de eerste run die uitbleef, ook als latere runs ook uitblijven.

Niet bewaakt:

- Taken van pakketten, zoals `apt-daily.timer` of een bestand van een pakket in `/etc/cron.d`. De pagina verbergt ze standaard ook.
- Een taak die uit staat.
- De scripts in `/etc/cron.hourly`, `cron.daily`, `cron.weekly` en `cron.monthly`: `run-parts` logt niet elk script, dus er is niets om op af te gaan.
- Een timer zonder kalendertijd, die alleen `OnBootSec=` of `OnUnitActiveSec=` heeft, en een regel met `@reboot`.
- De timer die een beheerde job op een node zet. De job zelf wordt bewaakt.

## Wanneer ClusterForge niets zegt

Een vals alarm over een back-up is erger dan een laat alarm, dus de server noemt een run alleen gemist als hij het kan weten.

- **Een run van voor de taak bewaakt werd.** De bewaking begint als je de plugin aanzet, als een taak op een node verschijnt en als een taak aangezet wordt. Een run die daarvoor had moeten lopen, telt niet: de taak kan toen uit gestaan hebben. Een taak die een week uit stond, komt dus niet terug met een week gemiste runs, en de plugin aanzetten haalt het verleden niet op. Zijn eerste moment daarna telt wel.
- **Werk aan een node.** Zolang een node niet in dienst is (in onderhoud, bij het leegmaken, tijdens een uitrol), wordt er niets beoordeeld, en een run die toen had moeten lopen, telt achteraf niet. ClusterForge zet een node zelf in onderhoud terwijl het hem bijwerkt. Een run die voor het werk al gemist was, blijft gemist.
- **Een cronregel op een node waarvan de tijdzone niet bekend is.** cron leest een schema in de tijdzone van zijn node, dus de server leest het ook in die zone. In een andere zone gelezen lijkt een job voor de kantooruren elke avond gemist. Een agent die de zone niet meldt, is een oudere: de cronregels op zijn node worden niet beoordeeld, zijn timers wel.
- **Een cronregel waarvan nog nooit een run gezien is.** cron schrijft de start van elke job in de journal en de agent leest hem daar. Waar dat niet zo is, of waar een regel nog nooit liep, blijkt nergens uit dat zijn runs te zien zijn.
- **Een laatste run die niet op het schema valt.** De server kan dan niet weten wanneer de volgende run moest komen. Dat gebeurt als een andere regel hetzelfde commando start, als de crontab een eigen tijdzone zet, en de nacht dat de klok verspringt.
- **Een agent die minder weet dan de server al zag.** Na een herstart leest de agent acht dagen journal terug. Een regel die minder vaak loopt, wordt weer beoordeeld zodra zijn volgende run gezien is. Wat voor de herstart gemist was, blijft gemist.
- **Een node die niet antwoordt.** Zolang hij weg is, wordt er niets beslist. Is hij terug, dan ziet de server wat er gebeurde: een timer die niet inhaalde is gemist, een die wel inhaalde liep te laat.
- **Een beheerde job terwijl een node die hem kan draaien niet antwoordt**, of een klok heeft die meer dan twee minuten afwijkt. Een node die weg was, levert de runs die hij bijhield in als hij terug is; daarom moet een gemiste run ook in twee rondes gezien zijn, vijf minuten na elkaar.

De tijden die een node meldt, worden vergeleken met de klok van die node, niet met die van de server. Een node waarvan de klok twintig minuten achterloopt, start zijn timer volgens de klok van de server twintig minuten te laat, en dat is op tijd.

## Het incident

Het incident heet *Cronjob … liep niet op tijd*, met als reden de run die uitbleef, en voor een taak die op een node gevonden is het bestand waar hij in staat:

> Cronjob /usr/local/bin/backup.sh op nas1 liep niet op tijd
>
> de run van 25/12 03:00 bleef uit (backup.timer)

Het gedraagt zich als het incident van een taak die mislukte:

- De ernst is *laag*. ClusterForge stuurt er een melding voor als *Incidenten* onder *Instellingen → Meldingen* op *Alle incidenten* staat; met *Hoog en kritiek* staat het alleen onder *Incidenten*.
- Met de plugin [Eén probleemlijst](monitoring-one-list.nl.md) aan is het ook een probleem onder *Monitoring → Problemen*.
- Een taak die mislukte en daarna niet liep, heeft één incident met beide redenen.
- Taken van hetzelfde cluster of op dezelfde Proxmox-host die binnen tien minuten van elkaar gemist zijn, delen één incident. Dat krijg je als cron op een node stopt.
- Een beheerde job waarvan het vakje *Een incident openen als de job mislukt* uit staat, opent ook voor een gemiste run geen incident.
- Het eindigt als de taak weer loopt, als de taak uitgezet of verwijderd wordt, en als de plugin uitgaat. Het sluit ook zolang zijn node niet in dienst is, en komt daarna terug als de taak nog altijd niet liep.

Wat telt als weer lopen:

- Voor een beheerde job *Nu uitvoeren*.
- Voor een timer zijn volgende run, en ook zijn service als je die met de hand start. Dat laatste telt niet zolang de timer sinds de start van de machine nog niet zelf afging.
- Voor een cronregel alleen een run die cron start. Een commando dat je met de hand in een shell uitvoert, logt cron niet; het incident eindigt dan bij de volgende run op het schema.

## Op de pagina

*Cronjobs* toont *run gemist* naast de node waar het gebeurde, met de run die uitbleef als je erop wijst, en het aantal gemiste taken in de kop van het cluster. Beheerde jobs toonden daar al een gemiste run; dat is niet veranderd, en het staat er ook met de plugin uit.

## Beperkingen

- Het duurt tien tot vijftien minuten voor een gemiste run gezien wordt: tien minuten marge, en de nodes worden om de vijf minuten gelezen. Een beheerde job duurt vijf minuten langer.
- Een timer op een systemd ouder dan versie 251 meldt geen tijden en wordt dus niet bewaakt.
- Een timer met `RandomizedDelaySec=` krijgt een nieuwe vertraging als systemd herlaadt. Gebeurt dat in de laatste minuten voor de timer zou starten, dan houdt de server hem nog aan het oude moment en kan hij de run gemist noemen; dat is voorbij zodra de timer start.
- Twee cronregels die hetzelfde commando als dezelfde gebruiker op andere tijden starten, delen hun runs. Zo'n regel wordt zelden beoordeeld.
- De nacht dat de klok teruggaat, komt een uur twee keer. Een taak met een vaste tijd in dat uur loopt op een van de twee, en elk van beide telt.
