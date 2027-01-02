# Rampenplan

Een rampenplan (DRP, disaster recovery plan) beantwoordt drie vragen voordat er iets misgaat: wat ben ik kwijt, hoe lang duurt het herstel, en wat doe ik in welke volgorde. ClusterForge weet al veel van wat zo'n plan nodig heeft: welke app van welke afhangt, waar elke node draait, hoe oud de back-ups zijn en hoe lang terugzetten in de sandbox duurde.

De plugin *Rampenplan (DRP)* zet daar een plan bovenop. Hij is experimenteel en staat uit tot je hem aanzet onder *Instellingen → Plugins*.

Het plan begint bij de apps: hoe belangrijk elke app is, hoe lang ze plat mag liggen en hoeveel data ze mag verliezen. Al het andere in een plan wordt aan die drie waarden afgemeten, dus die komen eerst. Daarbovenop komen de scenario's: voor elke soort ramp welke apps uitvallen en welke blijven werken, de stappen die ze in volgorde terugbrengen, hoe lang die duren en hoeveel data er weg is.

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

## Scenario's

Het tabblad *Scenario's* van de pagina rekent uit wat een ramp doet: welke apps uitvallen, welke met beperkingen werken en welke blijven werken, en hoe je ze terugkrijgt. Het plan rekent alsof alles nu gezond is: een plan gaat over hoe alles gebouwd is, niet over wat vandaag toevallig plat ligt. Het is een berekening. Er wordt niets gestopt, teruggezet of gewijzigd.

Er zijn negen scenario's:

| Scenario | Wat uitvalt | Jij kiest |
| --- | --- | --- |
| Node stuk | Eén VM, container of server | De node |
| Proxmox-host stuk | Een host, met elke gast die erop draait | De host |
| Opslag stuk | Een opslag in Proxmox, met de schijven die erop staan | De opslag. Een gedeelde opslag is één onderdeel, een lokale opslag een onderdeel per host |
| Database kapot | De data van één app | De app. De apps met een database die ClusterForge kent, staan eerst |
| Netwerk of firewall weg | Het hele netwerk (de switch of router), de firewall, of een bridge op één host | Welke daarvan |
| Stroompanne | Alles op de locatie tegelijk | Niets |
| Ransomware | Alles wat een gehackte server bereikt | Niets |
| Brand of diefstal | De hardware op de locatie | Niets |
| ClusterForge zelf weg | De server van ClusterForge en zijn database | Niets |

### Wat er met een app gebeurt

Elke app van het plan komt in een van drie lijsten:

- **Valt uit**: de app werkt niet. Een cluster valt uit als al zijn nodes uitvallen, als zijn VIP geen eigenaar meer heeft of als zijn database haar meerderheid verliest.
- **Werkt met beperkingen**: de app werkt, met minder nodes of met minder reserve.
- **Blijft werken**.

Bij elke app die geraakt is, toont de pagina haar belang, hoe lang ze plat mag liggen en hoeveel data ze mag verliezen, welke van haar nodes uitvallen en waarom, en welke van haar diensten stoppen. Daaronder staat wanneer de app weer werkt en hoeveel data er weg is, elk tegenover haar doel. Zie [Het herstel](#het-herstel).

Een app kan uitvallen terwijl er niets van stuk is: een dienst ervan hangt hard af van een dienst die stopt. De pagina zet die apps apart. Ze werken weer zodra wat ze nodig hebben terug is, dus het herstel begint bij de apps erboven. Is van zo'n app ook een node stuk, dan zegt de pagina dat de app met beperkingen werkt zodra wat ze nodig heeft terug is. Alleen een bevestigde, harde afhankelijkheid haalt een app onderuit; met een zachte blijft ze met beperkingen werken.

Waar Proxmox HA een gast op een andere host herstart, noemt de pagina die host en zegt ze wat de app doet zodra HA klaar is.

### Hoe de scenario's uitgerekend worden

De scenario's voor een node, een host, een opslag, een bridge en de firewall gebruiken de wat-als van *Risico*, zodat beide pagina's hetzelfde zeggen. De wat-als weet op welke host elke gast draait, op welke opslag zijn schijven staan, aan welke bridge zijn netwerkkaarten hangen en of Proxmox HA hem elders kan herstarten. Voor die scenario's opent een link onder de lijsten de wat-als met hetzelfde onderdeel, waar elke VM, container en dienst apart staat.

De andere scenario's voegen toe wat de wat-als niet kan weten:

- **Database kapot.** De app ligt plat, wat haar nodes ook doen. Replicatie kopieert de schade naar elke node, dus een andere node of HA helpt niet. Elke app die haar nodig heeft, wacht erop.
- **Het hele netwerk.** Er is niets stuk, maar niemand bereikt nog iets: elke app telt als uitgevallen en komt terug met het netwerk.
- **De firewall.** De firewall valt uit. Elke andere app draait door, maar is van buiten en vanuit andere netwerken niet bereikbaar. Staat er een tweede firewall in het plan, dan zegt de pagina dat het netwerk blijft werken als die het overneemt.
- **Stroompanne, ransomware, brand of diefstal.** Alles valt tegelijk uit. ClusterForge kent geen locaties, dus deze scenario's rekenen alsof alles op één plek staat. Ransomware rekent met het ergste geval: elke server op de locatie is besmet, ook ClusterForge en de back-upserver.
- **ClusterForge zelf weg.** De apps blijven werken, maar bewaking, meldingen, automatische taken en dit plan zijn weg.

### Wat de pagina nog toont

- **Buiten het plan vallen ook uit**: de draaiende VM's en containers die mee uitvallen, maar bij geen app van het plan horen.
- **Wat je verder kwijt bent**: wat er naast de apps weg is, zoals de data sinds de laatste back-up, of de back-ups die op dezelfde opslag stonden.
- **ClusterForge zelf**: valt ClusterForge in het scenario uit, dan waarschuwt de pagina dat het plan dan niet te openen is. Zorg dat je het ook buiten ClusterForge hebt. Weet ClusterForge niet waar het draait, dan zegt de pagina dat en verwijst ze naar de instelling.
- **Opmerkingen**: wat de uitkomst onzeker maakt, zoals een Proxmox-koppeling die bij de laatste sync niet te lezen was.

Het scenario en het onderdeel dat uitvalt, staan in het adres van de pagina. Zo kun je een uitgerekend scenario opnieuw openen of doorgeven.

## Het herstel

Onder de lijsten toont de pagina het herstel van het scenario: wat je in welke volgorde doet, hoe lang elke stap duurt, en voor elke geraakte app wanneer ze weer werkt en hoeveel data er weg is. Een vierde teller bovenaan geeft het totaal en zegt of de doelen gehaald worden.

### De stappen

De stappen volgen uit wat het scenario stukmaakt:

- **Een node die stuk is, komt terug uit zijn back-up.** De stap noemt de back-up die het plan zou terugzetten: de nieuwste die het scenario overlaat, met de opslag waarop ze staat, haar grootte en of Proxmox Backup Server ze geverifieerd heeft. Een back-up op de host of de opslag die uitvalt, telt niet mee.
- **Een gast waarvan alle schijven op gedeelde opslag staan, heeft geen back-up nodig als zijn host uitvalt.** Hij start op een andere host zoals hij was. Beheert Proxmox HA de gast, dan doet HA dat zelf en wacht het plan alleen.
- **Een node zonder back-up die overblijft, wordt opnieuw opgebouwd.** De stap zegt waarom: ClusterForge kent geen back-up van de node, of elke back-up stond op wat uitvalt.
- **Een app waarvan niets stuk is, krijgt geen eigen stap.** Ze werkt weer zodra terug is wat ze nodig heeft. Een laatste stap zet die apps op een rij, om na te kijken.
- **Werk buiten ClusterForge is ook een stap**: het netwerk herstellen, de hosts starten na een stroompanne, voor nieuwe hardware zorgen, de hosts opnieuw installeren na ransomware.

Een stap over één app verwijst naar die app en, voor een cluster, naar zijn draaiboek. Een stap die terugzet, verwijst naar *Back-ups*, en een stap die de instellingen van een host of van de firewall nodig heeft, naar de config-back-up.

De back-ups en de hersteltijden zijn die van *Back-ups*: de lijst die ClusterForge uit Proxmox leest, en de back-upcontroles die een node in de sandbox terugzetten. Mislukte de laatste lezing van die lijst, wat kan als er iets stuk is, dan rekent het plan met wat het daarvoor las en zegt het dat. Is de lijst nooit gelezen, dan zegt het plan dat het niet weet welke back-up er terug te zetten valt, in plaats van de node er een zonder back-up te noemen.

### De volgorde

1. Bij een host of een opslag: kijk eerst of die vanzelf terugkomt. Is dat zo, en zijn de schijven heel, dan is er niets weg en zijn de andere stappen niet nodig.
2. Wacht op Proxmox HA waar die gasten herstart.
3. De apps die plat liggen en niet kunnen wachten. Eerst de infrastructuur waar het terugzetten op leunt: de opslagserver, de back-upserver en de firewall. Dan de belangrijkste app, en tussen apps die even zwaar wegen die met de kortste RTO.
4. De apps die werken en een node missen, worden weer volledig gemaakt. Tot dan haalt de volgende storing ze ook onderuit.
5. De apps die kunnen wachten, of ze plat liggen of niet.

Waar een app niet zonder werkt, komt altijd vlak vóór die app, hoe weinig het zelf ook weegt. Een lus in de afhankelijkheden wordt zo doorgeknipt dat de belangrijkste app van de lus eerst krijgt wat ze nodig heeft.

### Hoe lang het duurt

Bij elke stap met een duur staat waar het getal vandaan komt:

- **Gemeten**: een back-upcontrole zette de node in de sandbox terug en mat het terugzetten en het opstarten. Het plan neemt de laatste geslaagde controle van de node, en toont hoe lang die geleden is.
- **Aanname**: een vaste schatting voor werk buiten ClusterForge, in de tabel hieronder.
- **Duur onbekend**: niemand mat het terugzetten van de node, of niemand kan het weten: een node opnieuw opbouwen, uitzoeken wanneer een besmetting begon, hoe lang de stroom wegblijft. Het plan verzint geen getal. Elke tijd na zo'n stap leest als *minstens*.
- **Minstens**: de stap duurt langer dan wat bekend is. Dat is zo als een deel ervan geen duur heeft, en als het terugzetten dat gemeten is niet het terugzetten van de stap is: uit een kopie elders, die eerst over de lijn moet, of uit back-ups die het plan niet kon lezen.

| Stap | Aanname |
| --- | --- |
| Proxmox HA merkt de uitval en herstart zijn gasten | 5 minuten |
| Een gast met schijven op gedeelde opslag op een andere host starten | 10 minuten |
| Een host herstellen of vervangen als geen andere host zijn gasten kan overnemen | 4 uur |
| Het netwerk herstellen | 1 uur |
| Een bridge op een host herstellen | 30 minuten |
| De hosts en de opslag starten na een stroompanne | 15 minuten |
| Een app stilleggen waarvan de data beschadigd is | 5 minuten |
| Alles loskoppelen na ransomware | 15 minuten |
| De hosts opnieuw installeren | 2 uur |
| Voor nieuwe hardware zorgen | 3 dagen |
| De kopie buitenshuis van de back-ups koppelen | 30 minuten |
| ClusterForge opnieuw installeren en de dump van zijn database terugzetten | 1 uur |

Deze aannames zijn nog niet aan te passen.

De tijden tellen de stappen na elkaar op: één persoon, één stap tegelijk. Een controle kost in het plan geen tijd.

### Wanneer een app terug is, en wat er weg is

Voor elke geraakte app geeft de pagina twee antwoorden, elk tegenover het doel van de app:

- **Werkt weer na**: de tijd van het begin tot de stap klaar is die de app terugbrengt. Een app die op een andere app wacht, is niet terug vóór die app er is. De RTO is *gehaald* als die tijd binnen het doel valt, *niet gehaald* als ze erover gaat, en *onbekend* als de tijd een minimum is en het deel dat bekend is nog past. Een app die met beperkingen werkt, krijgt zo'n oordeel niet: ze lag nooit plat. Voor haar zegt de pagina wanneer ze weer volledig is.
- **Dataverlies**: de leeftijd van de back-up die teruggaat, alsof de ramp nu gebeurt. Gaan er meerdere nodes van een app terug, dan telt de oudste van hun back-ups. Er is geen verlies te verwachten als er niets teruggezet wordt, of als een node van de app zijn data houdt. Het verlies is onbekend als het plan niet kan zeggen welke back-up teruggaat, en alles is weg als er geen back-up is. De RPO is gehaald als de leeftijd binnen het doel valt.

### Wat het plan nog niet weet

- **Welke back-ups buitenshuis staan.** Na ransomware of brand helpt alleen een kopie elders. ClusterForge weet nog niet van welke back-ups er zo een is, dus in die scenario's noemt het plan geen back-up, kan het niet zeggen hoeveel data er weg is en telt het een hersteltijd die hier gemeten is als een minimum.
- **Hoe lang terugzetten duurt als niemand het mat.** Het plan schat niets uit de grootte van een back-up. Laat een back-upcontrole op de node lopen en het plan heeft een getal.
- **Hoe echt terugzetten verschilt van de sandbox.** De gemeten tijd is het terugzetten en het opstarten van één node. Bijbenen met een cluster, of een grote database inladen, komt daarbovenop.
- **Of er plaats is.** Het plan rekent erop dat er op een andere host of opslag plaats is om terug te zetten.
- **Of de back-upserver zijn eigen back-up bewaart.** Valt de back-upserver zelf uit, dan waarschuwt het plan dat back-ups die op hem staan niet terug te zetten zijn tot hij terug is.

## Wat het plan niet doet

Het plan leest alleen. Het start geen herstel, wijzigt geen back-up en geen back-upjob, en raakt geen node aan. Een scenario en zijn herstel worden uitgerekend uit wat ClusterForge weet: er wordt niets gestopt of teruggezet om te zien wat er gebeurt. Het enige wat het plan schrijft, zijn zijn eigen keuzes en, voor een cluster, de twee doelen.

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
| `GET /drp/scenarios` | De negen scenario's, elk met de onderdelen die erin kunnen uitvallen. Voor elke aangemelde gebruiker |
| `GET /drp/scenarios/{scenario}` | Rekent een scenario uit: wat er met elke app gebeurt, de VM's en containers buiten het plan die mee uitvallen, wat je verder kwijt bent en wat er met ClusterForge zelf gebeurt. Ook het herstel: de stappen in volgorde met hun duur en de back-up waaruit elke node terugkomt, en voor elke geraakte app wanneer ze terug is en hoeveel data er weg is, tegenover haar doelen. `scenario` is `node`, `host`, `storage`, `database`, `network`, `power`, `ransomware`, `site` of `self`; de eerste vijf vragen `?target=` met de sleutel van een onderdeel uit de lijst. Antwoordt 404 voor een onderdeel dat er niet meer is en 503 als de infrastructuur niet te lezen was. Het wijzigt niets. Voor elke aangemelde gebruiker |

## In het logboek

Het logboek krijgt een regel als het belang of de doelen van een app wijzigen, als een app terug naar haar voorstel gaat en als de voorstellen overgenomen worden, met wie het deed.
