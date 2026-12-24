# Laatste wijziging in de melding

Een melding over een probleem noemt wat er kort voor het probleem veranderde op die node of in dat cluster, en het adres van het draaiboek van het cluster. De meeste problemen volgen op een wijziging, dus het eerste wat je wilt nakijken komt samen met het alarm aan.

De plugin *Laatste wijziging in de melding* is experimenteel en staat uit tot je hem aanzet bij *Instellingen → Plugins*. Hij vraagt geen andere plugin.

## Wat je krijgt

```text
web-01: nginx antwoordt niet
Probleem (hoog) op web-01. Laatste waarde: 0.

Kort voor het probleem veranderd:
14:02 web-01: nginx bijgewerkt van 1.24.0 naar 1.26.0 (en 11 andere pakketten)
13:51 Toepassen: Web
13:44 web-02: /etc/nginx/nginx.conf aangepast
Draaiboek: https://cf.example.com/documentatie?cluster=web&hoofdstuk=draaiboek
```

Zag ClusterForge niets veranderen, dan zegt de melding dat in één regel: *Geen wijziging gezien in het half uur voor het probleem.* Ook dat is informatie: de oorzaak ligt dan eerder buiten wat ClusterForge kan zien, zoals hardware, het netwerk of een ander systeem.

De regels staan in de taal van de server en de tijden in zijn tijdzone.

## Waar de wijzigingen vandaan komen

| Bron | Wat erin staat |
| --- | --- |
| Het logboek | Wat ClusterForge deed, of wat iemand via ClusterForge deed: een taak zoals toepassen, bijwerken of herstellen, een node die in onderhoud ging, een gewijzigde specificatie, een wijziging uit Git |
| Het journaal van de agent | Wat er op de node gebeurde, ook buiten ClusterForge om: pakketten die geïnstalleerd, bijgewerkt of verwijderd zijn, configuratiebestanden die veranderden, diensten die gestart, gestopt of herstart zijn, een herstart van de machine, een login via SSH, en op een Proxmox-host de acties op zijn gasten |

De agent stuurt zijn journaal elke 30 seconden. Er staat nooit de inhoud van een bestand of een commandoregel in, en een login via SSH wordt genoemd zonder het adres.

Dezelfde analyse die bij een incident *Wat ging er mis* schrijft, rangschikt de wijzigingen. Ze weegt drie dingen:

- **Hoe lang ervoor.** Een wijziging vlak voor het probleem telt volledig; het gewicht halveert elke tien minuten.
- **Hoe dichtbij.** De node zelf telt het zwaarst, dan de andere nodes van zijn cluster, dan een cluster waar het van afhangt en de andere gasten op dezelfde Proxmox-host.
- **Welke soort.** Een taak, een pakketupdate, een gestopte gast of een gewijzigd configuratiebestand weegt zwaarder dan een login.

De melding noemt hoogstens drie wijzigingen, de meest waarschijnlijke oorzaak eerst. Daarom staan de regels niet altijd op volgorde van tijd. Een wijziging die te ver van het probleem ligt om de oorzaak te zijn, blijft weg. Pakketten van één update op een node zijn één regel met een aantal, net als bestanden die samen veranderden en de stappen van één taak.

Alleen wat in het half uur voor het begin van het probleem gebeurde, telt. Wat daarna gebeurde, is een antwoord op het probleem en geen oorzaak, en wordt niet genoemd.

Bij de meeste meldingen begint het probleem met de melding. Weet ClusterForge dat het probleem ouder is dan zijn melding, dan telt het half uur terug vanaf het begin van het probleem:

| Melding | Het half uur telt terug vanaf |
| --- | --- |
| Een dienst die al meer dan een uur gefaald is | Het moment dat ClusterForge hem zag falen |
| Een gast die uit staat terwijl hij bij het opstarten hoort te starten, een mount die niet meer antwoordt | Het moment dat hij stopte of bleef hangen |
| Een probleem van de monitoring | Het moment dat het probleem openging. Dat is vroeger dan de melding bij een volgende stap van een alarmactie, en bij een probleem dat eerst werd tegengehouden, tijdens onderhoud of onder een uitval |
| Een incident | Zijn eerste symptoom, zoals op de pagina van het incident |

## Welke meldingen de regels krijgen

| Melding | Regels |
| --- | --- |
| De eerste melding van een probleem: een probleem van de monitoring, een dienst die plat ligt, een alarm van ClusterForge zelf zoals een unit die blijft falen of een replica die niet meer repliceert, een incident, een probleem uit Zabbix | De wijzigingen en het draaiboek |
| Een volgende stap van een alarmactie, een incident dat erger werd | De wijzigingen en het draaiboek. Het kan het eerste zijn dat iemand van het probleem hoort: de stap gaat naar een ander kanaal, of het incident was eerder niet ernstig genoeg voor een melding |
| Een herinnering van een alarmactie | Alleen het draaiboek. De melding die ze herhaalt, noemde de wijzigingen |
| Opgelost, bevestigd | Geen |
| Een mislukte taak, een login vanaf een nieuw adres, een overzicht, een rapport, een testbericht | Geen: die gaan niet over een probleem op een node of een cluster |
| Meerdere meldingen gebundeld in één | Geen: een bundel toont alleen de titels |

ClusterForge moet weten over welke node of welk cluster de melding gaat. Een probleem op een toestel zonder agent dat in geen cluster zit, krijgt geen regels.

## Het draaiboek

De laatste regel is het adres van het hoofdstuk *Draaiboek* in de documentatie van het cluster: één blad voor als er iets misgaat, met wat het cluster is, hoe je het herstart, hoe failover werkt, waar de back-up staat en wat je doet bij de bekendste alarmen.

- Het gebruikt het *Adres van ClusterForge* bij *Instellingen → Meldingen*. Zonder adres komt er geen regel met het draaiboek.
- Een node die in geen cluster zit, heeft geen draaiboek.
- Een incident over meer dan één cluster noemt er geen, omdat er dan niet één draaiboek is om te openen.

!!! warning "De regels verlaten ClusterForge met de melding"
    Ze gaan naar de kanalen die je instelde, met de namen van nodes, pakketten, bestanden, diensten en taken. Beslis voor een kanaal op een dienst van iemand anders, zoals een publieke ntfy-server of een chatdienst, of dat aanvaardbaar is voor je de plugin aanzet.

## Grenzen

- Van hoogstens 30 meldingen per minuut worden de wijzigingen opgezocht. In een storm van alarmen gaat de rest uit met alleen het draaiboek.
- Opzoeken mag drie seconden duren. Daarna gaat de melding uit zoals ze is, en de meldingen van de volgende minuut ook: een trage database houdt de alarmen nooit op.
- Een melding die een kanaal weigerde, gaat later opnieuw met de regels die ze de eerste keer had.
- Een node met een agent die te oud is voor het journaal toont alleen wat ClusterForge zelf deed.
