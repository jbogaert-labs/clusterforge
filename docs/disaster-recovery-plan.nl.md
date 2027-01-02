# Rampenplan

Een rampenplan (DRP, disaster recovery plan) beantwoordt drie vragen voordat er iets misgaat: wat ben ik kwijt, hoe lang duurt het herstel, en wat doe ik in welke volgorde. ClusterForge weet al veel van wat zo'n plan nodig heeft: welke app van welke afhangt, waar elke node draait, hoe oud de back-ups zijn en hoe lang terugzetten in de sandbox duurde.

De plugin *Rampenplan (DRP)* zet daar een plan bovenop. Hij is experimenteel en staat uit tot je hem aanzet onder *Instellingen → Plugins*.

Het plan begint bij de apps: hoe belangrijk elke app is, hoe lang ze plat mag liggen en hoeveel data ze mag verliezen. Al het andere in een plan wordt aan die drie waarden afgemeten, dus die komen eerst. Daarbovenop komen de scenario's: voor elke soort ramp welke apps uitvallen en welke blijven werken, de stappen die ze in volgorde terugbrengen, hoe lang die duren en hoeveel data er weg is. Voor de rampen die alles meenemen, moet het plan ook weten waar de back-ups staan, en dat zeg jij. Daar kies je ook wat in een kopie buitenshuis hoort, en zie je hoe groot ze is en hoe lang het versturen duurt. Als laatste komen de gaten: wat er vandaag ontbreekt om een app te laten terugkomen zoals het plan zegt.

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
- **Stroompanne, ransomware, brand of diefstal.** Alles valt tegelijk uit. ClusterForge kent geen locaties, dus deze scenario's rekenen alsof alles op één plek staat. Ransomware rekent met het ergste geval: elke server op de locatie is besmet, ook ClusterForge en de back-upserver. Welke back-ups er na brand of na ransomware overblijven, volgt uit [waar de back-ups staan](#waar-de-back-ups-staan).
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
- **Een node zonder back-up die overblijft, wordt opnieuw opgebouwd.** De stap zegt waarom: ClusterForge kent geen back-up van de node, elke back-up stond op wat uitvalt, of, na brand of diefstal, elke back-up stond hier.
- **Na ransomware kan een back-up die een server hier kan wissen, weg zijn.** Het plan houdt de stap die de node terugzet, zegt dat die alleen werkt als er een back-up overblijft, en rekent er niet op.
- **Een app waarvan niets stuk is, krijgt geen eigen stap.** Ze werkt weer zodra terug is wat ze nodig heeft. Een laatste stap zet die apps op een rij, om na te kijken.
- **Werk buiten ClusterForge is ook een stap**: het netwerk herstellen, de hosts starten na een stroompanne, voor nieuwe hardware zorgen, de hosts opnieuw installeren na ransomware.

Een stap over één app verwijst naar die app en, voor een cluster, naar zijn draaiboek. Een stap die terugzet, verwijst naar *Back-ups*, en een stap die de instellingen van een host of van de firewall nodig heeft, naar de config-back-up.

De back-ups zijn die van *Back-ups*: de lijst die ClusterForge uit Proxmox leest. De hersteltijden komen van de terugzettingen die gemeten zijn: een back-upcontrole die een node in de sandbox terugzette, of een terugzettest van een van zijn back-ups onder *Back-ups → Proxmox*. Mislukte de laatste lezing van die lijst, wat kan als er iets stuk is, dan rekent het plan met wat het daarvoor las en zegt het dat. Is de lijst nooit gelezen, dan zegt het plan dat het niet weet welke back-up er terug te zetten valt, in plaats van de node er een zonder back-up te noemen.

### De volgorde

1. Bij een host of een opslag: kijk eerst of die vanzelf terugkomt. Is dat zo, en zijn de schijven heel, dan is er niets weg en zijn de andere stappen niet nodig.
2. Wacht op Proxmox HA waar die gasten herstart.
3. De apps die plat liggen en niet kunnen wachten. Eerst de infrastructuur waar het terugzetten op leunt: de opslagserver, de back-upserver en de firewall. Dan de belangrijkste app, en tussen apps die even zwaar wegen die met de kortste RTO.
4. De apps die werken en een node missen, worden weer volledig gemaakt. Tot dan haalt de volgende storing ze ook onderuit.
5. De apps die kunnen wachten, of ze plat liggen of niet.

Waar een app niet zonder werkt, komt altijd vlak vóór die app, hoe weinig het zelf ook weegt. Een lus in de afhankelijkheden wordt zo doorgeknipt dat de belangrijkste app van de lus eerst krijgt wat ze nodig heeft.

### Hoe lang het duurt

Bij elke stap met een duur staat waar het getal vandaan komt:

- **Gemeten**: een terugzetting van een back-up van de node slaagde en werd gemeten. Dat is een back-upcontrole, die de node in de sandbox terugzet en het terugzetten en het opstarten meet, of een terugzettest onder *Back-ups → Proxmox*, waar de tijd loopt van het begin van het terugzetten tot ClusterForge de gast ziet draaien. Het plan neemt de nieuwste daarvan, en toont hoe lang die geleden is. Een container kan niet in de sandbox, dus voor een container is de terugzettest degene die een getal geeft.
- **Aanname**: een schatting voor werk dat niemand vooraf kan meten, in de tabel hieronder. Het plan stelt het getal voor, en als beheerder zet je er je eigen getal voor in de plaats.
- **Duur onbekend**: niemand mat het terugzetten van de node, of niemand kan het weten: een node opnieuw opbouwen, uitzoeken wanneer een besmetting begon, hoe lang de stroom wegblijft. Het plan verzint geen getal. Elke tijd na zo'n stap leest als *minstens*.
- **Minstens**: de stap duurt langer dan wat bekend is. Dat is zo als een deel ervan geen duur heeft, en als het terugzetten dat gemeten is niet het terugzetten van de stap is: terugzetten van buitenshuis terwijl de gemeten terugzetting een back-up hier las, want de kopie moet eerst over de lijn, of terugzetten uit een back-up die het plan niet kan noemen. Een back-upcontrole of een terugzettest die de back-up van de opslag buitenshuis terugzette, geeft de echte tijd.

| Werk | Wat het plan voorstelt |
| --- | --- |
| Proxmox HA merkt de uitval en herstart zijn gasten | 5 minuten |
| Een gast met schijven op gedeelde opslag op een andere host starten | 10 minuten |
| Een host herstellen of vervangen als geen andere host zijn gasten kan overnemen | 4 uur |
| Een app stilleggen waarvan de data beschadigd is | 5 minuten |
| Het netwerk herstellen | 1 uur |
| Een bridge op een host herstellen | 30 minuten |
| De hosts en de opslag starten na een stroompanne | 15 minuten |
| Alles loskoppelen na ransomware | 15 minuten |
| Voor nieuwe hardware zorgen | 3 dagen |
| De hosts installeren | 2 uur |
| De kopie buitenshuis van de back-ups koppelen | 30 minuten |
| ClusterForge opnieuw installeren en de dump van zijn database terugzetten | 1 uur |

Deze getallen zijn de gok van het plan, niet die van jou: hoe lang nieuwe hardware op zich laat wachten, hangt af van wie ze waar bestelt. Dezelfde lijst staat onder de scenario's, in de kaart *Aannames voor de duur* op het tabblad *Scenario's*. Als beheerder kies je daar *Aanpassen* en typ je wat bij jou klopt, van 1 minuut tot 365 dagen. Elk scenario rekent meteen met het nieuwe getal, en de kaart toont ernaast wat het plan voorstelde. *Terug naar voorstel* in dezelfde rij gaat terug naar het getal van het plan. De kaart duidt ook de aannames aan waarmee het scenario op de pagina rekent, zodat je ziet op welke getallen zijn tijden leunen.

Een aanname wijzigen verandert wat het plan zegt, en verder niets. Een duur die je zelf typte, blijft een aanname: de stap houdt dat label, en alleen een test maakt van een tijd een gemeten tijd.

De tijden tellen de stappen na elkaar op: één persoon, één stap tegelijk. Een controle kost in het plan geen tijd.

### Wanneer een app terug is, en wat er weg is

Voor elke geraakte app geeft de pagina twee antwoorden, elk tegenover het doel van de app:

- **Werkt weer na**: de tijd van het begin tot de stap klaar is die de app terugbrengt. Een app die op een andere app wacht, is niet terug vóór die app er is. De RTO is *gehaald* als die tijd binnen het doel valt, *niet gehaald* als ze erover gaat, en *onbekend* als de tijd een minimum is en het deel dat bekend is nog past. Een app die met beperkingen werkt, krijgt zo'n oordeel niet: ze lag nooit plat. Voor haar zegt de pagina wanneer ze weer volledig is.
- **Dataverlies**: de leeftijd van de back-up die teruggaat, alsof de ramp nu gebeurt. Gaan er meerdere nodes van een app terug, dan telt de oudste van hun back-ups. Er is geen verlies te verwachten als er niets teruggezet wordt, of als een node van de app zijn data houdt. Het verlies is onbekend als het plan niet kan zeggen welke back-up teruggaat of of er een overblijft, en alles is weg als er geen back-up is. De RPO is gehaald als de leeftijd binnen het doel valt.

Na ransomware telt het verlies vanaf de nieuwste back-up die overblijft. Begon de besmetting voordat die back-up gemaakt werd, dan gaat er een oudere terug en is er meer weg: de stap die uitzoekt wanneer de besmetting begon, beslist dat.

### Wat het plan nog niet weet

- **Of klopt wat over een opslag gezegd is.** Het plan gelooft wat op het tabblad *Buitenshuis* aangevinkt staat, en kent een kopie elders alleen als Proxmox ze toont.
- **Hoe lang terugzetten duurt als niemand het mat.** Het plan schat niets uit de grootte van een back-up. Laat een back-upcontrole op de node lopen, of voor een container een terugzettest van zijn back-up, en het plan heeft een getal.
- **Wat een DR-repetitie mat.** Een repetitie zet de nodes van een cluster tegelijk terug en meet ze samen. Het plan telt ze als een geslaagde hersteltest, en gebruikt haar tijden nog niet.
- **Hoe echt terugzetten verschilt van de sandbox.** De gemeten tijd is het terugzetten en het opstarten van één node. Bijbenen met een cluster, of een grote database inladen, komt daarbovenop.
- **Of er plaats is.** Het plan rekent erop dat er op een andere host of opslag plaats is om terug te zetten.
- **Bij welke back-upserver een opslag hoort.** Proxmox zegt dat een opslag van een back-upserver is, niet van welke. Valt de back-upserver zelf uit, dan waarschuwt het plan dat back-ups op zo'n opslag niet terug te zetten zijn tot hij terug is, en de gaten noemen de apps die samen met hem uitvallen. Met meer dan één back-upserver kan dat over de andere gaan.

## Waar de back-ups staan

Een back-up helpt alleen als ze er na de ramp nog is. Na brand of diefstal is dat een back-up die ergens anders staat. Na ransomware is het een back-up die geen enkele server op de locatie kon wissen of overschrijven. ClusterForge kan geen van beide zien, dus je zegt het per opslag, op het tabblad *Buitenshuis* van de pagina.

Het tabblad toont elke opslag waarop Proxmox een back-up toont, per Proxmox-koppeling, met het aantal back-ups, het aantal nodes waarvan ze zijn en de leeftijd van de nieuwste. Een beheerder vinkt per opslag twee dingen aan:

- **Staat buitenshuis**: de opslag staat op een andere plek dan de servers waarvan ze de back-ups bewaart. Het scenario *Brand of diefstal* zet elke node dan terug uit zijn nieuwste back-up op zo'n opslag. Een node die alleen hier back-ups heeft, wordt opnieuw opgebouwd, en zijn data is weg.
- **Van hieruit niet te wissen**: geen enkele server op de locatie heeft een sleutel die de back-ups erop kan wissen of overschrijven, bijvoorbeeld omdat de andere kant ze zelf ophaalt. Het scenario *Ransomware* rekent alleen op zulke back-ups, waar ze ook staan. Van een node die alleen andere back-ups heeft, kan het plan niet zeggen of er een overblijft, dus zijn dataverlies is onbekend.

Het zijn twee aparte antwoorden. Een opslag elders waar de hosts hier hun back-ups naartoe schrijven, overleeft een brand, maar niet een aanvaller die een van die hosts in handen heeft. Een tweede back-upserver in hetzelfde gebouw die de back-ups zelf ophaalt, overleeft die aanvaller, maar niet de brand.

Tot je iets anders zegt, telt een opslag als hier en binnen bereik. Een plan waarin niets aangevinkt is, zegt dus dat een brand elke back-up meeneemt, en dat het niet kan zeggen wat er na ransomware overblijft.

Boven de lijst telt het tabblad, voor elk van de twee, de apps die van elke node zo'n back-up hebben. Een link opent het scenario, dat toont wat het voor de andere apps betekent. Zolang een app er een mist, opent een tweede link de gaten, die zeggen welke app en welke node.

Wat je aanvinkt, bewaart alleen het plan. Het wijzigt niets aan de opslag, haar back-ups of haar jobs, en ClusterForge kan het niet nakijken: het plan is zo waar als wat hier gezegd is. Elke aangemelde gebruiker kan het tabblad lezen, alleen een beheerder vinkt aan, en elke wijziging is een regel in het logboek.

De lijst komt uit de back-ups die ClusterForge uit Proxmox leest, dezelfde als *Back-ups* toont. Een kopie op een back-upserver elders die Proxmox niet toont, staat er niet in. Voeg die datastore aan Proxmox toe als opslag, met een sleutel die alleen kan lezen, en ze verschijnt hier. Een opslag die aangevinkt was en geen back-up meer bevat, blijft in de lijst tot de vinkjes weg zijn.

### Wat meegaat buitenshuis

Een kopie buitenshuis is het veiligst als een back-upserver elders de back-ups zelf ophaalt bij een back-upserver hier: geen enkele server hier heeft dan een sleutel die de kopie kan wissen. Onder de opslag heeft het tabblad de kaart *Wat gaat mee buitenshuis*. Daar kies je welke apps in die kopie horen, en zie je vooraf hoe groot ze is en hoe lang de eerste upload duurt.

- **Alles gaat mee tot je een app uitsluit.** Een beheerder vinkt een app uit die geen kopie elders nodig heeft, zoals een testapp, of een app die sneller opnieuw opgebouwd is dan opgehaald. Alleen wat uitgesloten is, wordt bewaard, dus een app die later bijkomt, gaat vanzelf mee.
- **De grootte** is die van de nieuwste back-up van elke node op een Proxmox Backup Server hier, zoals Proxmox ze toont. Voor een VM is dat de grootte van haar schijven, ook het lege deel; voor een container de grootte van zijn bestanden. Een back-up in een bestand op een ander soort opslag telt niet mee, want een back-upserver elders kan ze niet ophalen. Een back-up op een opslag die als buitenshuis aangevinkt is, telt ook niet mee: die staat er al. De kaart zegt per app welke node niets heeft om mee te sturen, en waarom.
- **De geschatte uploadtijd** is die grootte gedeeld door de uploadsnelheid die je invult: hoe snel back-ups de locatie verlaten. Dat is je uploadsnelheid, of de downloadsnelheid aan de andere kant als die lager is. Het plan raadt geen snelheid. Tot je er een invult, toont de kaart groottes en geen tijden.
- **Gasten buiten het plan** zijn één regel. Back-ups op een back-upserver hier van VM's en containers die geen node van een app zijn, gaan als geheel mee of blijven als geheel achter. Dat zijn gasten die niemand aan ClusterForge toevoegde, en gasten die weg zijn terwijl hun back-ups er nog staan.

De tijd is een schatting van de eerste kopie, en ze zit aan de veilige kant voor wat ze telt. Een back-upserver stuurt alleen de stukken die de andere kant nog niet heeft en perst ze samen, dus de nieuwste back-ups duren meestal korter dan de kaart zegt. Oudere back-ups die meegaan, komen erbovenop, elk met wat er veranderde sinds de back-up ervoor. Na de eerste kopie gaat alleen mee wat veranderde. De kaart trekt niet af wat al buitenshuis staat: ze zegt wat een eerste kopie bevat.

Alleen een versleutelde back-up gaat buitenshuis, zodat niemand die de kopie elders in handen krijgt, ze kan lezen. Proxmox versleutelt een back-up op de host zelf, vóór ze naar de back-upserver gaat, als de opslag van die back-upserver in Proxmox een sleutel heeft. Proxmox zegt per back-up of ze versleuteld is, ClusterForge leest dat samen met de back-ups, en de kaart zegt hoeveel van de back-ups die meegaan niet versleuteld zijn, en van welke nodes. Die zouden achterblijven. De grootte en de uploadtijd tellen ze wel mee: zo groot is de kopie zodra ze versleuteld zijn. Om dat te wijzigen, geef je de opslag van de back-upserver in Proxmox een sleutel om te versleutelen: zie [Storage: Proxmox Backup Server](https://pve.proxmox.com/wiki/Storage:_Proxmox_Backup_Server) in de documentatie van Proxmox. Elke back-up daarna is versleuteld en de oudere blijven zoals ze zijn. Drie dingen om vooraf te weten:

- **Zonder de sleutel is een versleutelde back-up niet terug te zetten.** Proxmox bewaart de sleutel alleen op zijn hosts. Bewaar een kopie buiten je servers, anders is de kopie buitenshuis na een brand niets waard.
- **De eerste versleutelde back-up van elke gast gaat volledig over de lijn.** Een back-upserver kan niet hergebruiken wat hij heeft van de back-ups die niet versleuteld waren, dus de datastore groeit tot de oude back-ups opgeruimd zijn.
- **ClusterForge leest en bewaart de sleutel niet.** Het bewaart de vingerafdruk die Proxmox bij een back-up toont: die noemt een sleutel en is de sleutel niet.

Een back-up die gelezen is voordat ClusterForge dit bijhield, is geen van beide: de kaart zegt dat ze het nog niet weet, tot de back-ups opnieuw uit Proxmox gelezen zijn.

Een app uitsluiten wijzigt wat het plan vraagt, niet wat een ramp doet. Het tabblad *Gaten* toont voor die app geen ontbrekende kopie buitenshuis meer en noemt ze als uitgesloten, en de twee tellers bovenaan dit tabblad tellen alleen de apps die meegaan. De scenario's *Brand of diefstal* en *Ransomware* kijken niet naar de keuze: ze blijven tonen wat er weg is.

Kiezen kopieert niets. Het wijzigt geen back-up, geen opslag en geen job: het zegt wat de kopie moet bevatten. Elke aangemelde gebruiker kan de kaart lezen, alleen een beheerder kiest, en elke wijziging is een regel in het logboek.

### De back-upserver elders

Onder *Wat gaat mee buitenshuis* heeft het tabblad de kaart *Back-upserver elders*. Daar stel je de kopie zelf in: een Proxmox Backup Server op een andere plek die de back-ups ophaalt bij een back-upserver hier.

- **De server elders haalt op.** Hij meldt zich op de back-upserver hier aan met een token dat alleen kan lezen. Geen enkele server hier heeft een sleutel van de server elders, dus wie hier een host, de back-upserver of ClusterForge overneemt, kan de kopie niet wissen.
- **ClusterForge beheert de server elders niet.** Het heeft daar geen agent en bewaart er geen sleutel van, om dezelfde reden. Je vult per opslag in hoe die server ophaalt, en ClusterForge schrijft een script dat je daar zelf uitvoert.
- **Het script bevat geen geheim.** Het vraagt het geheim van het leestoken als het loopt, en geeft het alleen aan die server. ClusterForge krijgt het nooit te zien.

Wat je nodig hebt voor je begint:

- Een Proxmox Backup Server op een andere plek, versie 3.4 of nieuwer, met een datastore voor de kopie. Oudere versies kunnen niet alleen versleutelde back-ups ophalen.
- Een weg waarlangs die server de back-upserver hier bereikt op poort 8007, bijvoorbeeld een VPN. De servers hier hoeven de server elders niet te bereiken.
- Een token op de back-upserver hier dat alleen de datastore van de opslag kan lezen. Maak het daar als root:

```
proxmox-backup-manager user create cf-offsite@pbs
proxmox-backup-manager user generate-token cf-offsite@pbs pull
proxmox-backup-manager acl update /datastore/<datastore> DatastoreReader --auth-id cf-offsite@pbs
proxmox-backup-manager acl update /datastore/<datastore> DatastoreReader --auth-id 'cf-offsite@pbs!pull'
```

De tweede opdracht toont het geheim van het token één keer: bewaar het voor het script. De gebruiker en het token krijgen allebei de rol, want een token kan nooit meer dan zijn gebruiker. *DatastoreReader* leest back-ups en kan er geen maken, wijzigen of wissen.

Een beheerder kiest daarna *Instellen* naast de opslag en vult twee helften in:

- **De back-upserver hier**: het adres waarop de server elders hem bereikt, de poort als het niet 8007 is, de vingerafdruk van zijn certificaat (op zijn dashboard, onder *Show Fingerprint*; leeg als een publieke autoriteit het certificaat tekende), de datastore en de namespace van de opslag (bij de opslag in Proxmox, onder *Datacenter → Storage*), en de naam van het leestoken.
- **De back-upserver elders**: de datastore die de kopie bewaart, een namespace voor deze kopie alleen, het uur waarop hij elke dag ophaalt, hoeveel dagelijkse, wekelijkse en maandelijkse back-ups van een gast hij bijhoudt, en een hoogste snelheid als je er een wilt. Het plan stelt de namespace `clusterforge` voor, 05:00 en 7 dagelijkse, 4 wekelijkse en 6 maandelijkse back-ups. Hou elders langer bij dan hier: de kopie overleeft dan ook wat je pas laat opmerkt.

Bewaren wijzigt niets op een back-upserver, een opslag of een job. Het is waaruit het script geschreven wordt. *Script tonen* toont het, om te kopiëren of te downloaden. Zet het op de server elders en voer het daar uit als root, in een terminal: `bash cf-offsite-<opslag>.sh`. Dit doet het:

1. Het kijkt na dat het als root loopt op een Proxmox Backup Server van versie 3.4 of nieuwer en dat de datastore voor de kopie bestaat. Zo niet, dan stopt het voor het iets wijzigt.
2. Het kijkt of de namespace voor de kopie al back-ups bevat die deze kopie er niet zette. Is dat zo, dan zegt het dat en stopt het voor het iets wijzigt, tenzij je zegt dat het moet doorgaan: de opruimjob zou ook die back-ups opruimen.
3. Het maakt een *remote* die naar de back-upserver hier wijst, en vraagt het geheim van het leestoken.
4. Het vraagt de back-upserver hier welke datastores het token mag lezen. Lukt dat niet, of is de datastore van de opslag er niet bij, dan zegt het dat en maakt het geen job, tenzij je zegt dat het moet doorgaan.
5. Het maakt de namespace van de kopie en een *sync-job* die elke dag ophaalt op het uur dat je koos. De job neemt alleen versleutelde back-ups, neemt de namespace van de opslag en niets eronder, neemt de gasten die meegaan volgens de kaart *Wat gaat mee buitenshuis*, en wist daar geen back-up als ze hier verdwijnt.
6. Het maakt een *opruimjob* (prune) die bijhoudt wat je koos. Die job kijkt alleen naar de namespace van de kopie, dus hij komt nooit aan een andere back-up in die datastore. Hij is het enige wat back-ups uit de kopie verwijdert.
7. Het maakt een *controlejob* (verify) die elke nieuwe back-up van de kopie nakijkt, en elke back-up opnieuw na 30 dagen.

De remote heet `cf-`, de naam van de opslag (haar eerste 14 tekens) en zes tekens die per Proxmox-koppeling verschillen, zoals `cf-pbs-1a2b3c`. De drie jobs dragen die naam met `-sync`, `-prune` en `-verify`. Het script raakt niets anders aan op die server en niets op de back-upserver hier. Voer je het opnieuw uit, dan werkt het bij wat het maakte; druk je bij de vraag op Enter, dan houdt de remote het geheim dat hij heeft. De eerste kopie start op het uur dat je koos, of meteen met de opdracht die het script op het einde toont.

Goed om te weten:

- **Het script volgt de keuze op het moment dat je het ophaalt.** Wijzig je wat meegaat, of krijgt een app een node erbij, haal het script dan opnieuw op en voer het opnieuw uit. De server elders hoort het anders niet.
- **Gaan de gasten buiten het plan mee, dan gaat alles in de namespace mee behalve de gasten van de apps die je uitsloot.** Daar horen ook back-ups bij die ClusterForge niet kent, zoals die van een host. Blijven ze achter, dan neemt de job alleen de gasten van de apps die meegaan.
- **Een back-up die niet versleuteld is, blijft achter**, ook die van voor de opslag een sleutel kreeg.
- **ClusterForge ziet de kopie niet.** De kaart zegt *Script klaar* zodra de instellingen bewaard zijn, niet dat de kopie loopt: kijk de sync-job na op de server elders. Het plan telt de kopie mee zodra haar datastore een opslag in Proxmox is, met een token dat alleen kan lezen, en op dit tabblad aangevinkt is als *Staat buitenshuis* en *Van hieruit niet te wissen*. Proxmox bewaart de sleutel om te versleutelen per opslag, dus die opslag heeft dezelfde sleutel nodig voor ze kan terugzetten.
- **Wie hier back-ups kan maken, kan nog altijd slechte sturen.** De server elders haalt op wat hem aangeboden wordt, dus een waardeloze back-up met een latere datum verdringt een goede zodra de opruimjob genoeg nieuwere heeft. Een lange bewaartermijn elders geeft je de tijd om het op te merken, en alleen een hersteltest bewijst dat een back-up terug te zetten is.
- **Het geheim staat even op de opdrachtregel van de server elders**, waar een andere gebruiker van die server het kan lezen terwijl de opdracht loopt. Proxmox Backup Server biedt geen andere manier om het mee te geven.
- **Het uur is dat van de klok van de server elders**, en de ruimte van opgeruimde back-ups komt pas vrij bij de volgende garbage collection van die datastore: geef die een schema.
- **Een back-up die hier beschermd is, is dat daar niet**: Proxmox Backup Server kopieert die markering niet.
- **Een andere namespace later begint een nieuwe kopie.** Wijzig je de namespace van de kopie en voer je het script opnieuw uit, dan verhuizen de jobs naar de nieuwe namespace. Wat in de oude staat, blijft daar staan, en niets ruimt het nog op.

Elke aangemelde gebruiker kan lezen hoe een kopie ingesteld is. Alleen een beheerder stelt ze in en krijgt het script, en instellen, wijzigen en wissen zijn elk een regel in het logboek. Met *Instellingen wissen* vergeet ClusterForge ze: de jobs op de server elders blijven lopen en de kopie blijft staan.

## De gaten

Een scenario zegt wat een ramp doet. Een gat zegt wat er vandaag ontbreekt, zodat je het kunt oplossen voordat er iets misgaat. Het tabblad *Gaten* van de pagina toont per app wat er ontbreekt, de belangrijkste app eerst, en telt de apps per soort gat. Een klik op een teller beperkt de lijst tot die soort.

Er zijn vier soorten:

- **Back-ups halen de RPO niet.** ClusterForge kent geen back-up van een node, zijn nieuwste back-up is ouder dan de app mag verliezen, of er zit tussen twee back-ups gewoonlijk meer tijd dan de app mag verliezen. Dat laatste is het ritme van de back-ups: de middelste van de tijden tussen de nieuwste back-ups van de node, zodat één extra back-up met de hand of één gemiste nacht niet meetelt. Met een ritme dat te traag is, wordt het doel vóór elke volgende back-up gemist, ook vlak nadat er een back-up liep.
- **Geen geslaagde hersteltest.** Niemand bewees de laatste 90 dagen dat een back-up van de node terug te zetten is. Een bewijs is een back-upcontrole van de node, een DR-repetitie die de node terugzette, of een terugzettest van een van zijn back-ups onder *Back-ups → Proxmox*, telkens met een goede uitkomst. Een test die mislukte na de laatste die slaagde, is een gat tot een latere slaagt. Een test die afbrak, overgeslagen werd of geannuleerd werd, bewijst niets, in geen van beide richtingen. Een terugzettest onder *Back-ups → Proxmox* zegt alleen of hij lukte, dus een mislukte telt als mislukt, wat de reden ook was.
- **Geen kopie buitenshuis.** Er staat geen back-up van de node op een opslag die als buitenshuis aangevinkt is, de nieuwste daar is ouder dan de app mag verliezen, of er is een kopie maar een server hier kan elke back-up van de node wissen. Dit volgt wat op het tabblad *Buitenshuis* aangevinkt staat. Zolang daar niets aangevinkt is, zegt het tabblad *Gaten* dat. Een app die op dat tabblad uitgesloten is van de kopie buitenshuis, krijgt dit gat niet. De kopie wordt beoordeeld op haar leeftijd van vandaag: een kopie die één keer per week komt, is een gat op de dagen dat ze ouder is dan de app mag verliezen, en niet op de dag dat ze gemaakt is.
- **Alles op één host.** ClusterForge rekent voor elke host het scenario *Proxmox-host stuk* uit en kijkt wat meegaat: een app die platligt hoewel ze meer dan één node heeft, een node waarvan elke back-up op de host staat waarop hij draait, en een app die samen met de back-upserver uitvalt terwijl elke back-up die overblijft op een opslag van een back-upserver staat. Voor de back-upserver zelf is het een gat als elke back-up ervan op een opslag van een back-upserver staat: is dat hijzelf, dan is er niets om hem uit terug te zetten.

Elk gat noemt de nodes waarvoor het geldt en, waar het ertoe doet, de hosts. Een getal in een gat is dat van de slechtste van die nodes.

Een paar regels bepalen wat een gat is en wat niet:

- Een node zonder back-up mist ook zijn hersteltest en zijn kopie buitenshuis. Een eerste back-up lost geen van beide op, dus alle drie staan in de lijst.
- Een app zonder doel voor haar data heeft niets wat haar back-ups kunnen missen: ze krijgt geen gat voor haar back-ups of voor haar kopie buitenshuis. Heeft ze back-ups, dan telt nog wel of die terug te zetten zijn.
- Een app die uitgesloten is van de kopie buitenshuis, krijgt geen gat voor die kopie. Onder de lijst noemt het tabblad de apps die uitgesloten zijn, zodat niemand een lijst zonder dat gat voor een kopie houdt die er is.
- Een app met één node ligt plat met haar host, wat je ook doet, dus dat is geen gat. Dat geldt ook voor wat Proxmox HA elders herstart, en voor een app die alleen op een andere app wacht.
- Een node waarvan de back-ups niet te lezen waren, blijft buiten de eerste drie soorten. Zonder de infrastructuur blijft de vierde soort weg. Het tabblad zegt beide.

Onder de lijst zegt het tabblad per soort wat je eraan doet, met een link naar waar je dat doet. Het tabblad zelf test niets en wijzigt niets. Het is uitgerekend uit de back-ups die Proxmox toont, de tests die al liepen, wat over de opslag aangevinkt is, welke apps meegaan naar de kopie buitenshuis en het scenario van elke host. Elke aangemelde gebruiker kan het lezen.

## Wat het plan niet doet

Het plan leest alleen. Het start geen herstel, wijzigt geen back-up en geen back-upjob, en raakt geen node of opslag aan. Een scenario en zijn herstel worden uitgerekend uit wat ClusterForge weet: er wordt niets gestopt of teruggezet om te zien wat er gebeurt. Het enige wat het plan schrijft, zijn zijn eigen keuzes, de aannames voor de duur, wat over een opslag gezegd is, wat meegaat naar de kopie buitenshuis, hoe een back-upserver elders ze ophaalt en, voor een cluster, de twee doelen. Het script voor de back-upserver elders voer je zelf uit, op die server: ClusterForge stuurt daar niets naartoe.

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
| `GET /drp/storages` | De opslag met back-ups, per Proxmox-koppeling, met wat over elke opslag gezegd is (`offsite`, `immutable`), het aantal back-ups en nodes, en hoeveel apps van elke node een back-up buitenshuis hebben, of een die van hieruit niet te wissen is. Apps die uitgesloten zijn van de kopie buitenshuis, tellen in die getallen niet mee; `apps_left_out` zegt hoeveel het er zijn. Voor elke aangemelde gebruiker |
| `PUT /drp/storages/{connection}/{storage}` | Zegt of een opslag buitenshuis staat en of een server hier erop kan wissen (beheerders): `offsite` en `immutable`, allebei verplicht. `connection` is het id van de Proxmox-koppeling, `storage` de naam van de opslag in Proxmox. Antwoordt 404 voor een opslag die niet in de lijst staat. Het wijzigt niets aan de opslag |
| `GET /drp/offsite` | Wat meegaat naar de kopie buitenshuis: per app of ze meegaat (`included`), per node de nieuwste back-up op een back-upserver hier (`storage`, `backup_at`, `bytes`), of ze versleuteld is (`encrypted`; `null` zolang het Proxmox nog niet gevraagd is) of waarom er geen is (`source`: `ok`, `none`, `files`, `offsite` of `unread`), en de grootte en de geschatte uploadtijd per app en in totaal (`bytes`, `minutes`). Ook hoeveel back-ups meegaan, hoeveel daarvan niet versleuteld zijn en van hoeveel dat nog niet geweten is (`backups`, `plain`, `encryption_unknown`). Ook de gasten buiten het plan (`others`) en de uploadsnelheid waarmee de tijden uitgerekend zijn (`upload_kbit`; 0 zolang niemand er een invulde, en dan is elke tijd 0). Het wijzigt niets. Voor elke aangemelde gebruiker |
| `PUT /drp/offsite/apps/{kind}/{id}` | Zegt of een app meegaat naar de kopie buitenshuis (beheerders): `included`, verplicht. `kind` is `cluster` of `node`. Het kopieert niets en wijzigt geen back-up |
| `PUT /drp/offsite/settings` | Bewaart de uploadsnelheid en of de gasten buiten het plan meegaan (beheerders): `upload_kbit` in kbit/s, 0 voor geen snelheid of 100 tot 100000000, en `others`, allebei verplicht |
| `GET /drp/offsite/copies` | Hoe een back-upserver elders ophaalt: per opslag op een back-upserver hier die zelf niet buitenshuis staat de instellingen van haar kopie (`copy`, `null` zolang niemand ze instelde), hoeveel back-ups ervan meegaan (`backups`) en de naam van de remote en de jobs op de server elders (`name`). Ook wat het plan voorstelt (`proposal`) en de grenzen (`max_keep`, `min_rate_kbit`, `max_rate_kbit`). Voor elke aangemelde gebruiker |
| `PUT /drp/offsite/copies/{connection}/{storage}` | Bewaart hoe de server elders de back-ups van een opslag ophaalt (beheerders): `host`, `port` (0 voor 8007), `fingerprint`, `datastore`, `namespace`, `auth_id` (`gebruiker@realm!token`), `target_datastore`, `target_namespace`, `sync_at` (`HH:MM`), `keep_daily`, `keep_weekly`, `keep_monthly` (0 tot 999, minstens één boven 0) en `rate_kbit` (0 voor geen limiet, of 100 tot 100000000). Er is geen veld voor een geheim. Het wijzigt niets op een back-upserver, een opslag of een job |
| `DELETE /drp/offsite/copies/{connection}/{storage}` | Vergeet de instellingen van de kopie van een opslag (beheerders). Op de server elders verandert niets |
| `GET /drp/offsite/copies/{connection}/{storage}/script` | Het script voor de back-upserver elders (beheerders), als `text/x-shellscript`, geschreven uit de instellingen en uit wat op dat moment meegaat. Het bevat geen geheim. Antwoordt 404 zolang de kopie niet ingesteld is, en 400 als er niets meegaat |
| `GET /drp/gaps` | Wat er per app ontbreekt: elk gat met zijn soort (`rpo`, `test`, `offsite` of `host`), wat er precies ontbreekt (`code`), de nodes en de hosts waarvoor het geldt en het getal waar het over gaat, in uren, en of de app uitgesloten is van de kopie buitenshuis (`left_out`). Ook het aantal apps per soort, na hoeveel dagen een hersteltest niet meer telt, of er een opslag aangevinkt is, en wat de lijst niet kon bekijken. Het wijzigt niets. Voor elke aangemelde gebruiker |
| `GET /drp/scenarios/{scenario}` | Rekent een scenario uit: wat er met elke app gebeurt, de VM's en containers buiten het plan die mee uitvallen, wat je verder kwijt bent en wat er met ClusterForge zelf gebeurt. Ook het herstel: de stappen in volgorde met hun duur, de aanname die die duur is (`assumption`) en de back-up waaruit elke node terugkomt, de aannames waarmee het herstel rekent (`assumptions`), en voor elke geraakte app wanneer ze terug is en hoeveel data er weg is, tegenover haar doelen. `scenario` is `node`, `host`, `storage`, `database`, `network`, `power`, `ransomware`, `site` of `self`; de eerste vijf vragen `?target=` met de sleutel van een onderdeel uit de lijst. Antwoordt 404 voor een onderdeel dat er niet meer is en 503 als de infrastructuur niet te lezen was. Het wijzigt niets. Voor elke aangemelde gebruiker |
| `GET /drp/assumptions` | Hoe lang het werk in het plan duurt dat niemand kan meten: per soort werk de duur die nu telt (`minutes`), wat het plan voorstelt (`default_minutes`) en of een beheerder ze koos (`changed`). Voor elke aangemelde gebruiker |
| `PUT /drp/assumptions/{key}` | Kiest hoe lang een soort werk duurt (beheerders): `minutes`, 1 tot 525600. `key` is `ha`, `move`, `repair`, `stop`, `network`, `bridge`, `boot`, `isolate`, `hardware`, `install`, `offsite` of `self`. Het getal dat het plan zelf voorstelt, zet de aanname terug op het voorstel. Antwoordt 404 voor een sleutel die niet bestaat |
| `DELETE /drp/assumptions/{key}` | Zet een aanname terug op wat het plan voorstelt (beheerders) |

## In het logboek

Het logboek krijgt een regel als het belang of de doelen van een app wijzigen, als een app terug naar haar voorstel gaat, als de voorstellen overgenomen worden, als iemand wijzigt wat over een opslag met back-ups gezegd is, als iemand wijzigt of een app of de gasten buiten het plan meegaan naar de kopie buitenshuis, als iemand de uploadsnelheid wijzigt, als iemand de instellingen van de kopie buitenshuis van een opslag instelt, wijzigt of wist en als iemand een aanname voor de duur wijzigt of terug op het voorstel zet, met wie het deed.
