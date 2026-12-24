# Knoppen in de melding

Een melding van de monitoring op ntfy kan knoppen dragen. Zo handel je een probleem af vanop je telefoon, zonder ClusterForge te openen en in te loggen.

De plugin *Knoppen in de melding* is experimenteel en staat uit tot je hem aanzet onder *Instellingen → Plugins*. Hij heeft de monitoringplugin nodig.

## De knoppen

| Knop | Wat hij doet |
| --- | --- |
| *Bevestigen* | Bevestigt het probleem, zoals *Bevestigen* onder *Monitoring → Problemen*. De herinneringen stoppen, en de kanalen die van het probleem hoorden krijgen bericht als de alarmactie dat zegt. Het probleem wordt niet gesloten |
| *1 uur stil* | Een uur lang gaat er voor dit probleem geen stap en geen herinnering van een alarmactie uit. Het is geen bevestiging: is het uur om en staat het probleem nog open, dan gaan de herinneringen verder, te beginnen met een stap die intussen aan de beurt kwam. Het bericht dat het probleem voorbij is, komt nog altijd |
| *Herstellen* | Start het herstel van het probleem: het commando dat je onder *Monitoring → Herstel* aan zijn trigger koppelde. Alleen bij een herstel waar je dat toeliet |

De teksten op de knoppen staan in de taal van de server. De eerste twee halen de melding van je telefoon zodra ClusterForge antwoordde; herstellen laat ze staan, zodat je het bericht ziet dat het probleem voorbij is.

*1 uur stil* gaat over dit ene probleem. Een probleem dat opgelost raakt en binnen het uur terugkomt, is een nieuw probleem en meldt opnieuw. Een trigger die blijft aan- en uitgaan, demp je onder *Monitoring → Problemen*.

## Welke meldingen ze krijgen

| Melding | Knoppen |
| --- | --- |
| De eerste melding van een probleem van de monitoring, en elke latere stap en herinnering | Ja |
| Eén melding voor hetzelfde probleem op meerdere hosts | Nee: ze gaat over meerdere problemen |
| Bevestigd, opgelost | Nee |
| Een melding van ClusterForge zelf: een dienst die plat ligt, split-brain, een schijffout | Met de plugin [Eén probleemlijst](monitoring-one-list.nl.md) aan: *Bevestigen* en *1 uur stil*. Zonder die plugin is zo'n melding geen probleem in de lijst en valt er niets te bevestigen |
| Een testmelding, een overzicht, een rapport | Nee |
| Een kanaal van een andere soort: Telegram, Slack, mail, een webhook | Nee: alleen ntfy toont knoppen |

## Wat je nodig hebt

1. Een kanaal van de soort ntfy onder *Instellingen → Meldingen*.
2. Het *Adres van ClusterForge* op die pagina: het adres waarop je telefoon ClusterForge bereikt, zoals `https://cf.example.com`. Zonder adres komen er geen knoppen.
3. De plugin aangezet.
4. Voor *Herstellen*: het vakje *Mag gestart worden met de knop Herstellen in een melding* bij het herstel zelf.

Een knop stuurt zijn aanvraag van de telefoon rechtstreeks naar ClusterForge, niet via de ntfy-server. In de webapp van ntfy komt ze van je browser. De telefoon moet het adres dus kunnen bereiken: buitenshuis vraagt dat een VPN of een gepubliceerd adres.

## Hoe een knop beveiligd is

Op de telefoon is niemand ingelogd, dus de knop draagt de toestemming zelf: een sleutel die ClusterForge in de melding zet.

- Een sleutel staat voor één actie op één probleem. Voor iets anders is hij niet te gebruiken.
- Hij is ondertekend met een sleutel die van de hoofdsleutel is afgeleid. Zonder de hoofdsleutel kan niemand er een maken of er een wijzigen.
- Hij werkt één keer. Een tweede druk doet niets en zegt dat ook.
- Hij werkt 24 uur nadat de melding verstuurd is.
- *Herstellen* draait alleen voor een herstel dat het toelaat, en dat wordt opnieuw nagekeken op het moment van de druk. De vangrails van een herstel gelden zoals bij een klik: eerst de snapshot, nooit twee leden van een cluster tegelijk.
- Foute sleutels vanaf één adres worden afgeremd.
- De sleutel zit in de inhoud van de aanvraag, nooit in het adres, zodat hij niet in het toegangslog van een proxy belandt.

!!! warning "Wie de melding kan lezen, kan de knop gebruiken"
    De sleutel reist mee met de melding. Wie het topic op je ntfy-server kan lezen, kan het probleem bevestigen, het een uur stil houden en, waar je dat toeliet, het herstel starten.

    - Gebruik een ntfy-server die je vertrouwt, en een topic dat alleen jij kan lezen: beveiligd met een token, geen publiek topic met een naam die anderen kunnen raden.
    - Bereik ClusterForge over https.
    - Laat *Herstellen* alleen toe voor een commando dat geen kwaad kan als het start op een moment dat je niet koos, zoals een dienst herstarten.

## Wat je achteraf ziet

| Waar | Wat |
| --- | --- |
| *Monitoring → Problemen* | Een opmerking bij het probleem van *knop in de melding*, met de naam van het kanaal. Zolang een probleem stil gehouden wordt, staat bij zijn status *herinneringen stil tot* met het uur |
| *Monitoring → Herstel* | De geschiedenis toont dat een run met een knop gestart is, en vanuit welk kanaal |
| Het logboek | De bevestiging, het stille uur en de run van het herstel, telkens met de knop en zijn kanaal als wie het deed |

## API

Een knop stuurt `POST /api/v1/notify/button` met zijn sleutel als inhoud, als platte tekst. De aanvraag heeft geen sessie nodig.

| Antwoord | Betekenis |
| --- | --- |
| 200 | Gedaan, of er valt niets meer te doen: de knop is al gebruikt, het probleem is voorbij, of iemand bevestigde het al. `message` zegt welke |
| 400 `invalid_button` | Geen sleutel van deze ClusterForge |
| 404 `plugin_off` | De plugin staat uit |
| 409 `refused` | De sleutel is goed en de actie kan nu niet: het herstel laat de knop niet toe, of een vangrail zegt nu niet. De knop is niet opgebruikt |
| 410 `button_expired` | De melding is ouder dan 24 uur |
| 429 `rate_limited` | Te veel aanvragen vanaf dit adres |

ntfy toont bij 200 dat het gelukt is en bij elk ander antwoord dat het mislukte.

Een melding van ClusterForge zelf gaat enkele seconden uit voor haar probleem in de lijst staat. Een druk in die seconden geeft 409, en dezelfde knop werkt een ogenblik later.

In de rest van de API: `snoozed_until` bij een probleem (`GET /api/v1/monitor/problems`), `button` bij een herstel en `via` bij een run van een herstel. Het event `monitor.problem_snoozed` legt een stil uur vast.

## De plugin uitzetten

De knoppen in meldingen die al verstuurd zijn, werken meteen niet meer. Een probleem dat stil is, blijft stil tot zijn uur om is.
