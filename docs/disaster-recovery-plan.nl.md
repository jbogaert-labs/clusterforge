# Rampenplan

Een rampenplan (DRP, disaster recovery plan) beantwoordt drie vragen voordat er iets misgaat: wat ben ik kwijt, hoe lang duurt het herstel, en wat doe ik in welke volgorde. ClusterForge weet al veel van wat zo'n plan nodig heeft: welke app van welke afhangt, waar elke node draait, hoe oud de back-ups zijn en hoe lang terugzetten in de sandbox duurde.

De plugin *Rampenplan (DRP)* zet daar een plan bovenop. Hij is experimenteel en staat uit tot je hem aanzet onder *Instellingen → Plugins*.

Het plan begint bij de apps: hoe belangrijk elke app is, hoe lang ze plat mag liggen en hoeveel data ze mag verliezen. Al het andere in een plan wordt aan die drie waarden afgemeten, dus die komen eerst.

## Apps

Een app is een cluster, of een node zonder cluster. Een node die bij een cluster hoort, is deel van de app van dat cluster. Een Proxmox-host is geen app: hoe zwaar zijn uitval weegt, volgt uit wat erop draait.

De firewall (OPNsense), de back-upserver (Proxmox Backup Server), een opslagserver (TrueNAS) en ClusterForge zelf zijn apps zoals alle andere. Het plan weet wat ze zijn en stelt hun belang daaruit voor. ClusterForge herkent zichzelf aan de template van zijn cluster, of aan de gast waarop deze server draait.

Een node die uit gebruik genomen is, doet niet mee.

### VM's en containers die niet in het plan staan

Een VM of container in Proxmox staat in het plan als de node die erop draait, deel is van een app. Sommige zijn dat niet: een VM zonder agent, een VM waarvan de node nog niet gekoppeld is, of een VM waarvan de node uit gebruik genomen is. Het plan kan niet zeggen hoe belangrijk die zijn en noemt ze in geen enkel herstel. Daarom staan ze apart op de pagina onder *niet in het plan*, met de host waarop ze staan en of ze draaien. Installeer de agent op zo'n VM, of koppel ze aan haar node onder *Proxmox*: dan krijgt ze een belang en doelen zoals elke andere app.

Templates en de sandboxes van de back-upcontrole doen niet mee: daar valt niets voor te plannen.

## Belang, RTO en RPO

Elke app heeft een van drie niveaus van belang. Bij elk niveau hoort een voorstel voor twee doelen:

- **RTO**, de hersteltijd: hoe lang de app plat mag liggen.
- **RPO**, het dataverlies: hoeveel data de app mag verliezen, als de tijd tussen de laatste bruikbare back-up en het moment dat het misging.

| Belang | Wat het betekent | Voorgestelde RTO | Voorgestelde RPO |
| --- | --- | --- | --- |
| Kritiek | Zonder deze app werken andere niet, of wordt herstellen zelf moeilijk. Ze komt eerst terug | 1 uur | 26 uur |
| Belangrijk | Je merkt meteen dat ze plat ligt. Ze volgt zodra het kritieke weer werkt | 4 uur | 26 uur |
| Kan wachten | Ze kan wachten tot de rest weer werkt | 3 dagen | 8 dagen |

De getallen volgen wat ClusterForge al gebruikte: 1 uur en 26 uur zijn de doelen van een prod-cluster zonder eigen doelen (een nachtelijke back-up met wat ruimte), en 8 dagen is de oudste back-up die de back-upcontrole aanvaardt als niemand iets anders koos. Ze zijn een vertrekpunt. Je past ze per app aan.

Een doel van 0 betekent dat er geen doel is.

## Wat ClusterForge voorstelt

ClusterForge stelt voor elke app een belang voor en zegt waarom, in deze volgorde:

| App | Voorstel |
| --- | --- |
| ClusterForge zelf | Kritiek: zonder ClusterForge is er geen bewaking, geen melding en geen hulp bij het herstel |
| De firewall | Kritiek: alles wat erachter staat, hangt ervan af |
| De back-upserver | Kritiek: zonder hem valt er niets terug te zetten |
| Een app waar een prod-app niet zonder werkt | Kritiek, met de namen van die prod-apps |
| Een opslagserver | Belangrijk; kies het belang naar wat erop staat |
| Een ander prod-cluster | Belangrijk |
| Een cluster in test of lab | Kan wachten tot prod weer werkt |
| Een andere node zonder cluster | Kan wachten: ClusterForge kent zijn omgeving niet |

Welke app niet zonder welke werkt, komt uit de afhankelijkheden (*Infrastructuur → Kaart → Afhankelijkheden*). Alleen een afhankelijkheid die iemand bevestigde en die hard is, telt: zonder een zachte afhankelijkheid blijft een app werken, en een voorstel waar niemand naar keek, is geen grond voor een plan. Een app is ook via een andere app nodig voor een prod-app: heeft de winkel de loginservice nodig en de loginservice de database, dan is ook de database kritiek.

Klopt een voorstel niet, kijk dan eerst de afhankelijkheden na. Een afhankelijkheid die ontbreekt of niet bevestigd is, is de gewone oorzaak.

## Bevestigen en aanpassen

Ga naar *Onderhoud → Rampenplan*. De pagina toont de apps per niveau van belang, met voor elke app haar doelen, waarom ClusterForge voorstelt wat het voorstelt, welke apps ze nodig heeft en welke apps haar nodig hebben.

Een waarde die nog niemand bevestigde, is gemerkt als *voorstel*. Als beheerder kun je:

- een app **bevestigen**: haar voorstel wordt bewaard zoals het er staat;
- een app **aanpassen**: kies een ander belang, of typ andere doelen in minuten, uren of dagen. Een doel dat nog het voorstel van het oude niveau was, volgt naar het voorstel van het nieuwe niveau; een doel dat je zelf typte, blijft staan;
- **terug naar voorstel**: vergeten wat voor de app gekozen was;
- **alle voorstellen overnemen**: elke app die nog een voorstel toont in één keer bevestigen. Wat je zelf koos, blijft zoals het is.

Zolang je niets kiest, rekent het plan met het voorstel. Een bevestigde waarde blijft staan, ook als de afhankelijkheden later veranderen. De pagina toont er dan naast wat ClusterForge nu zou voorstellen.

Elke aangemelde gebruiker kan het plan lezen. Alleen een beheerder wijzigt het.

## De doelen van een cluster en zijn DR-repetitie

De RTO en RPO van een cluster zijn dezelfde twee getallen als de doelen van zijn DR-repetitie (de pagina van het cluster, bij *Rampoefeningen*). Wijzig je ze op de ene plaats, dan toont de andere hetzelfde. Zo vergelijken het plan en de repetitie nooit met verschillende doelen.

Daar volgen twee dingen uit:

- Zolang de doelen van een cluster een voorstel zijn, blijft zijn DR-repetitie vergelijken met de standaard van zijn omgeving: 1 uur en 26 uur voor prod, geen doel voor test en lab. Bevestig je het voorstel, dan is het ook het doel van de repetitie.
- Met *Terug naar voorstel* volgt het cluster weer de standaard van zijn omgeving.

De doelen van een node zonder cluster bewaart het plan zelf.

## Wat het plan niet doet

Het plan leest alleen. Het start geen herstel, wijzigt geen back-up en geen back-upjob, en raakt geen node aan. Het enige wat het schrijft, zijn zijn eigen keuzes en, voor een cluster, de twee doelen.

## De plugin uitzetten

De pagina en de API verdwijnen. Wat je koos, blijft bewaard en staat er weer als je de plugin opnieuw aanzet. De doelen van een cluster blijven gelden voor zijn DR-repetitie.

## API

Onder `/api/v1`, met de plugin aan:

| Aanroep | Wat hij doet |
| --- | --- |
| `GET /drp/apps` | De apps met het belang en de doelen die nu gelden, welke daarvan gekozen zijn, wat ClusterForge voorstelt en waarom, en welke apps ze nodig hebben. Ook de drie niveaus met hun voorgestelde doelen, en de VM's en containers die niet in het plan staan. Voor elke aangemelde gebruiker |
| `PUT /drp/apps/{kind}/{id}` | Kiest het belang en de doelen van een app (beheerders): `tier` (`critical`, `important` of `deferrable`), `rto_minutes` (0 tot 10080) en `rpo_hours` (0 tot 8760). `kind` is `cluster` of `node` |
| `DELETE /drp/apps/{kind}/{id}` | Vergeet wat voor een app gekozen was (beheerders) |
| `POST /drp/apps/accept` | Bevestigt elk voorstel dat nog openstaat (beheerders). Antwoordt 503 als de afhankelijkheden op dat moment niet te lezen waren, want dan zouden de voorstellen anders zijn dan de pagina toonde |

## In het logboek

Het logboek krijgt een regel als het belang of de doelen van een app wijzigen, als een app terug naar haar voorstel gaat en als de voorstellen overgenomen worden, met wie het deed.
