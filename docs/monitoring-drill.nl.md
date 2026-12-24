# Vaste oefening van de meldketen

Tussen een probleem en wie ervan moet horen staat een keten: de alarmactie die het probleem neemt, het kanaal, het token van dat kanaal, de telefoon en haar abonnement. Elk stuk kan ophouden met werken zonder dat je iets merkt: een token verloopt, een telefoon is haar abonnement kwijt, een alarmactie past niet meer na een wijziging. Je merkt het op de dag dat het ertoe doet.

Het *Testalarm* van een alarmactie toont dat een kanaal een bericht aanneemt op het moment dat je op de knop drukt. Het toont niet dat het kanaal dat volgende maand nog doet, dat een echt probleem dezelfde weg gaat, of dat iemand het bericht ziet.

Met de plugin *Vaste oefening van de meldketen* aan opent ClusterForge elke week op een vast moment een oefenprobleem. Het gaat de weg van een echt probleem, en iemand moet het bevestigen. De plugin is experimenteel en staat uit tot je hem aanzet onder *Instellingen → Plugins*. Hij heeft de monitoringplugin nodig.

## Hoe een oefening loopt

1. Op het wekelijkse moment opent ClusterForge het probleem *Oefening van de meldketen: bevestig deze melding* onder *Monitoring → Problemen*. Het gaat over ClusterForge zelf en heeft de ernst die je koos. Er is niets stuk, en de melding zegt dat.
2. Het probleem gaat door je alarmacties zoals een echt probleem van die ernst: de eerste stap meteen, de latere stappen en de herinneringen zolang niemand het bevestigt. De oefening stuurt zelf niets, en daar gaat het om.
3. Iemand bevestigt het probleem, in de lijst of met de knop in de melding (plugin [Knoppen in de melding](monitoring-buttons.md)). De oefening is meteen voorbij en het probleem sluit.
4. Bevestigt niemand het binnen de wachttijd, dan eindigt de oefening als niet bevestigd, en blijft het probleem *Meldketen niet bewezen: de laatste oefening is niet bevestigd* in de lijst staan tot een latere oefening bevestigd is.

De oefening telt nergens als uitval: ze zit niet in de beschikbaarheid van een dienst.

## Welke alarmacties de oefening nemen

Dezelfde die een echt probleem van die ernst over ClusterForge zelf nemen:

- Een actie neemt de oefening als haar laagste ernst op of onder die van de oefening ligt en haar voorwaarde op de naam, als ze die heeft, past. De voorwaarde op de naam ziet de naam zoals hij bewaard is: `Oefening van de meldketen: bevestig deze melding`.
- Een actie die beperkt is tot clusters, hosts of tags neemt ze niet: de oefening heeft er geen.
- Zonder enige alarmactie gaat een probleem naar elk kanaal, en de oefening dus ook.

De kaart noemt de alarmacties die de oefening nemen, en waarschuwt als geen enkele dat doet: de oefening bereikt dan niemand. Kies de ernst waarvan je de weg wilt bewijzen. Wil je een tweede kanaal bewijzen, geef een alarmactie dan een latere stap met dat kanaal: de oefening bereikt het als het eerste onbeantwoord blijft.

De meldingen behandelen de alarmen van de oefening als die van een echt probleem van die ernst. Stille uren, dempen en de limiet per uur gelden op dezelfde manier, en de kaart zegt het als ze een alarm tegenhielden.

## Bevestigen

Bevestig het probleem onder *Monitoring → Problemen*, of druk op *Bevestigen* in de melding. Het probleem met de hand sluiten bevestigt het ook.

- De oefening is voorbij op het moment dat ze bevestigd wordt. Het bericht dat het probleem voorbij is, zegt wie de oefening bevestigde en na hoeveel minuten. Het gaat naar de kanalen die van de oefening hoorden, van de alarmacties met *Melden als het probleem opgelost is* aan. Een actie met *Melden wie het probleem bevestigde* aan stuurt ook dat bericht, zoals voor elk probleem.
- *1 uur stil* is geen bevestiging. De herinneringen wachten, de oefening blijft wachten, en haar wachttijd loopt door.

## Een oefening die niemand bevestigt

Is de wachttijd om, dan sluit het oefenprobleem. Het bericht dat het voorbij is, zegt dat niemand de oefening bevestigde en dat de meldketen niet bewezen is.

Het probleem *Meldketen niet bewezen: de laatste oefening is niet bevestigd* staat dan in de lijst, met ernst waarschuwing en het moment van de oefening. Het stuurt zelf geen alarm: de oefening heeft haar alarmen al gestuurd, en een alarm dat niemand zag is niet geholpen met nog een. Het eindigt als een latere oefening bevestigd is, een wekelijkse of een met de hand. Je kunt het met de hand sluiten.

*Monitoring → Alarmacties* toont wat er voor de gemiste oefening verstuurd is. Begin daar met zoeken.

## De kaart onder Alarmacties

Met de plugin aan toont *Monitoring → Alarmacties* een kaart voor beheerders.

- **Instellen** kiest de dag van de week, het uur, de tijdzone, de ernst en de wachttijd.
- **Nu oefenen** start een oefening met de hand, naast de wekelijkse: om de keten te proberen nadat je een kanaal of een alarmactie wijzigde. Ze telt zoals een wekelijkse oefening.
- De kaart zegt wanneer de volgende oefening is, en welke alarmacties haar nemen.
- De laatste twaalf oefeningen, elk met:

| Kolom | Wat ze toont |
| --- | --- |
| *Wanneer* | De start van de oefening, en of het de wekelijkse was of een met de hand |
| *Uitkomst* | *wacht op bevestiging*, *bevestigd* met wie en hoe snel, *niet bevestigd*, of *gestopt* |
| *Stap* | De hoogste stap van een alarmactie die verstuurd is |
| *Afgeleverd* | De kanalen waar de meldingen de alarmen van de oefening naartoe stuurden: groen als elk alarm afgeleverd is, oranje als er enkele mislukten, rood als er geen aankwam. Ga erover voor de aantallen. Ernaast waarom de meldingen een alarm tegenhielden: gebundeld, een herhaling, gedempt, boven de limiet, of stille uren |

Wat er afgeleverd is, blijft zichtbaar zolang de meldingen hun logboek bewaren: 30 dagen.

## De instellingen

| Instelling | Standaard | Betekenis |
| --- | --- | --- |
| Dag en uur | maandag 09:00 | Het wekelijkse moment |
| Tijdzone | die van de server | De tijdzone van de dag en het uur, zoals `Europe/Brussels`. Het uur blijft hetzelfde op de klok bij de overgang naar of van zomertijd |
| Ernst | hoog | Waarschuwing, gemiddeld, hoog of ramp. De alarmacties behandelen de oefening als een echt probleem van deze ernst. Onder waarschuwing staat een probleem alleen in de lijst, dus valt er niets te oefenen |
| Wachttijd | 240 minuten | Hoe lang de oefening op een bevestiging wacht, van 15 minuten tot 24 uur |

## Wanneer een oefening start

- **Op het wekelijkse moment**, binnen de minuut.
- **De wekelijkse momenten tellen vanaf het aanzetten van de plugin of het bewaren van de instellingen.** Een moment dat toen al voorbij was, start geen oefening: om tien uur bewaren wat op negen uur stond, start niets tot volgende week.
- **Lag ClusterForge plat op het moment**, dan start de oefening als het terug is, tot drie uur te laat. Later dan dat wacht ze op volgende week, zodat er geen oefening komt op een moment dat niemand haar verwacht.
- **Eén oefening tegelijk.** *Nu oefenen* wordt geweigerd terwijl een oefening op haar bevestiging wacht, en een wekelijks moment dat in een lopende oefening valt, start zijn oefening als die voorbij is, binnen dezelfde drie uur.

## De plugin uitzetten

Een oefening die loopt, eindigt zonder bericht en staat als *gestopt* in de lijst. Het probleem *Meldketen niet bewezen* sluit. De geschiedenis van de oefeningen en de instellingen blijven. Zet je de plugin weer aan, dan tellen de wekelijkse momenten vanaf dan.

## API

Voor beheerders, onder `/api/v1`:

| Aanroep | Wat hij doet |
| --- | --- |
| `GET /monitor/drill` | De instellingen, het volgende moment, de alarmacties die de oefening nemen en de laatste twaalf oefeningen |
| `PUT /monitor/drill` | Bewaart de instellingen: `weekday` (0 is zondag), `time` (`uu:mm`), `timezone`, `severity` (2 tot 5) en `wait_minutes` (15 tot 1440) |
| `POST /monitor/drill/start` | Start een oefening met de hand |

## In het logboek

Het logboek krijgt een regel als de instellingen bewaard worden, als een oefening start en als ze eindigt: *Monitoring: oefening van de meldketen ingesteld*, *Monitoring: oefening van de meldketen gestart* en *Monitoring: oefening van de meldketen afgelopen*. De regel van het einde zegt wie de oefening bevestigde en na hoeveel minuten, of dat niemand het deed.
