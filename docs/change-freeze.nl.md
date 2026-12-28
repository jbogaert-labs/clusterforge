# Wijzigingsstop

ClusterForge doet veel vanzelf: het werkt clusters bij in hun venster, draait de onderhoudsbeurt, werkt agents bij, test een failover volgens zijn planning en past instellingen toe waar je *automatisch* koos. Dat wil je in een gewone week. Het is niet wat je wilt als je twee weken weg bent: een update die op de tweede dag van een vakantie misloopt, wacht tot je terug bent of bereikt je daar.

Met de plugin *Wijzigingsstop* aan plan je een periode waarin ClusterForge geen geplande wijziging uit zichzelf begint. Alles wat de omgeving draaiend en veilig houdt, loopt door, net als alles wat je zelf start. De plugin is experimenteel en staat uit tot je hem aanzet onder *Instellingen → Plugins*.

## Wat wacht

Tijdens een stop wachten deze. Per stop kies je welke toch mogen doorgaan.

| Wat wacht | Na de stop |
| --- | --- |
| Automatisch bijwerken van clusters en nodes | De ronde begint meteen als het updatevenster nog open is, anders in het volgende venster |
| Beveiligingsupdates in het updatevenster | Hetzelfde |
| Beveiligingsupdates voor actief misbruikte lekken (KEV), die anders buiten het venster beginnen | Deze gaan door tijdens een stop, tenzij je ze ook aanvinkt. Tegengehouden gaan ze mee met de volgende ronde in het venster |
| Automatisch onderhoud in het onderhoudsvenster | De beurt begint meteen als het venster nog open is, anders in het volgende venster |
| Agents vanzelf bijwerken | Bij de volgende controle, binnen enkele minuten |
| Geplande failovertests | Een test waarvan het moment in de stop valt, wordt overgeslagen met de stop als reden, en komt terug op zijn volgende moment |
| De firewall, CrowdSec, de hardening-baseline, de Zabbix-agent, de Zabbix-templates per app en de Docker-subnetten automatisch toepassen | Bij de volgende controle. Hun eigen pagina's blijven tonen wat er zou veranderen |
| OPNsense automatisch bijhouden (aliassen, DNS, DHCP) | Bij de volgende controle |

Er gaat niets verloren: wat wachtte, begint na de stop vanzelf, op dezelfde manier en met dezelfde controles als altijd.

## Wat altijd doorloopt

- Bewaking, meldingen en incidenten.
- Back-ups, hun controles en de hersteloefeningen.
- Zelfherstel: een gestopte dienst herstarten, een databasereplica opnieuw opbouwen, een volle schijf vrijmaken, een gestopte CrowdSec-bouncer herstellen.
- Aanvallers blokkeren: CrowdSec-bans worden nog gedeeld tussen de nodes.
- Alles wat je zelf start, met een knop of via de API: een update, een onderhoudsbeurt, *Toepassen*, een failovertest. Een stop houdt tegen wat ClusterForge zou beginnen, nooit wat jij begint.
- Een taak die al liep toen de stop begon. Die loopt uit.

## Een stop plannen

Ga als beheerder naar *Onderhoud → Wijzigingsstop*.

1. Kies *Tot*, of een van de snelkeuzes van één tot vier weken. Laat *Van* leeg om nu te beginnen, of vul het in om de stop vooraf te plannen, bijvoorbeeld voor de avond voor je vertrekt.
2. Geef als je wilt een reden, zoals *Vakantie*. Ze staat in de balk en in het logboek.
3. Onder *Wat wacht tijdens de stop* staat alles aangevinkt behalve de updates voor actief misbruikte lekken. Vink uit wat toch vanzelf mag doorgaan.
4. Druk op *Wijzigingsstop starten* of *Wijzigingsstop plannen*, en bevestig.

Een stop duurt hoogstens 90 dagen: langer zonder updates is zelf een risico. Je kunt meerdere stops plannen, en ze mogen overlappen. Een soort wijziging wacht dan zolang één stop die loopt haar tegenhoudt.

## Terwijl een stop loopt

- Een balk bovenaan elke pagina zegt tot wanneer de stop duurt en waarom, zodat niemand zich afvraagt waar een update bleef.
- De pagina toont wat de stop tot nu toe tegenhield: wat, voor welk cluster, welke node of welke test, en wanneer het voor het eerst en het laatst aan de beurt kwam.
- De pagina's van wat wacht zeggen het waar ze een volgend moment of een stand tonen. Een groep beveiligingsupdates toont de stop als reden en geen volgende start; *Docker → Subnetten* zegt dat er nu niets vanzelf wordt aangepast.
- *Nu beëindigen* beëindigt de stop voor zijn tijd, en wat wachtte, begint weer vanzelf. *Intrekken* haalt een stop weg die nog niet begonnen is.

Een stop stuurt geen melding en geeft geen aandachtspunt: je koos hem zelf, het is geen probleem.

## De plugin uitzetten

Alles gaat meteen weer vanzelf, alsof er geen stop liep. Een stop die loopt of gepland staat, blijft bewaard en telt weer als je de plugin binnen zijn periode opnieuw aanzet.

## API

Onder `/api/v1`, met de plugin aan:

| Aanroep | Wat hij doet |
| --- | --- |
| `GET /change-freeze` | De stop die loopt met wat hij tegenhield, de geplande, de laatste tien die voorbij zijn, en de soorten die een stop kan tegenhouden. Voor elke aangemelde gebruiker |
| `POST /change-freeze` | Start of plant een stop (beheerders): `ends_at`, en als je wilt `starts_at`, `reason` (hoogstens 200 tekens) en `allow`, de soorten die toch doorgaan. Zonder `allow` gaan alleen de updates voor actief misbruikte lekken door. Een lege lijst laat niets door, en een lijst met elke soort wordt geweigerd |
| `POST /change-freeze/{id}/end` | Beëindigt een stop die loopt, of trekt een geplande in (beheerders) |

De soorten zijn `updates`, `security-updates`, `kev-updates`, `upkeep`, `agents`, `failover-tests`, `firewall`, `crowdsec`, `baseline`, `opnsense`, `zabbix-agent`, `zabbix-templates` en `docker-subnets`.

## In het logboek

Het logboek krijgt een regel als een stop gepland of gestart wordt, als een geplande stop begint, als iemand er een beëindigt of intrekt en als er een afloopt, met wie het deed. De regel van het einde zegt hoeveel automatische wijzigingen wachtten.
