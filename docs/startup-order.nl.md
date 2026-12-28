# Opstartvolgorde

Na een stroomstoring of een herstart van een Proxmox-host start Proxmox de gasten waarbij *Start bij opstarten* aan staat. Zonder startvolgorde gaat dat op nummer. Een toepassing kan dan opkomen voor de database die ze nodig heeft, en blijft haperen tot iemand haar herstart: de storing is voorbij, maar de helft van de diensten is niet terug.

Proxmox heeft hiervoor een instelling per gast (*Start/Shutdown order*), maar iemand moet de volgorde uitrekenen en ze juist houden terwijl er gasten bijkomen en weggaan. ClusterForge weet al welke dienst welke nodig heeft. Met de plugin *Opstartvolgorde* aan rekent het de volgorde per host uit die afhankelijkheden uit, toont ze naast wat er nu staat, en schrijft ze naar Proxmox wanneer je op een knop drukt. De plugin is experimenteel en staat uit tot je hem aanzet onder *Instellingen → Plugins*.

## Hoe Proxmox gasten start

Het voorstel steunt op wat Proxmox met de instelling doet:

- Alleen een gast waarbij *Start bij opstarten* aan staat, start wanneer zijn host opstart.
- Een gast met een lagere plaats start eerst. Gasten met dezelfde plaats starten op nummer.
- Een gast zonder plaats start na alle gasten die er een hebben.
- Na een gast wacht Proxmox de *startup delay* van die gast voor het de volgende start. Proxmox kijkt niet of een dienst in de gast al draait: die wachttijd is alle tijd die de gast krijgt.
- De volgorde telt alleen tussen gasten op dezelfde host.
- Een gast onder Proxmox HA wordt gestart door de HA-manager, die niet naar de volgorde kijkt.

## Wat ClusterForge voorstelt

Ga naar *Proxmox → Opstartvolgorde*. Per host staan de gasten in de volgorde waarin ze zouden starten, met wat er nu staat, het voorstel en de reden.

- **Wat anderen nodig hebben, start eerst.** Een gast die op niets wacht maar waar anderen op wachten, krijgt plaats 2, de gasten die erop wachten plaats 3, enzovoort. Plaats 1 blijft vrij voor de gasten die je zelf vooraan zet.
- **Afhankelijkheden.** De volgorde volgt *Diensten → Afhankelijkheden*: bevestigde afhankelijkheden, en voorgestelde, die de pagina als voorgesteld aanduidt. Een afhankelijkheid die je op negeren zette, telt niet. Een dienst van een cluster draait op elke node van dat cluster; een gast wacht dus op de node van dat cluster op zijn eigen host.
- **De wachttijd.** Een gast waar anderen op wachten, krijgt de wachttijd die je bovenaan de pagina instelt (30 seconden tot je ze wijzigt, hoogstens 600). Neem de tijd die je traagste database nodig heeft om te starten. Een gast waar niemand op wacht, houdt de wachttijd die hij heeft.
- **Gasten die er niet bij horen.** Een gast die op zijn host op niets wacht en waar daar niets op wacht, houdt zijn instelling. Dat geldt ook voor een gast die niet bij het opstarten start, en voor een gast onder Proxmox HA.
- **De wachttijd bij het afsluiten** van een gast verandert nooit.

De pagina zegt ook wat een volgorde niet kan:

- De gast die nodig is, draait op een andere host. Tussen hosts kan Proxmox geen volgorde afdwingen; hosts die tegelijk opstarten, starten hun gasten los van elkaar.
- De gast die nodig is, staat onder Proxmox HA of start niet bij het opstarten.
- Gasten die elkaar in een kring nodig hebben, krijgen dezelfde plaats.

## Zelf kiezen

Per gast, onder *Zelf kiezen*:

- **Vanzelf**: de plaats volgt uit de afhankelijkheden.
- **Eerst**: plaats 1, voor alle andere gasten, met de wachttijd. Gebruik dit voor wat de afhankelijkheden niet kennen, zoals een router, een firewall of een DNS-server.
- **Met rust laten**: ClusterForge wijzigt de instelling van deze gast nooit. Een gast die hem nodig heeft, kan er niet op wachten, en de pagina zegt dat.

Een gast die zijn eigen instelling houdt, houdt ook zijn eigen plaats: een gast die zelf plaats 1 heeft, start samen met de gasten die je vooraan zette.

## Toepassen

*Volgorde toepassen* bij een host start een taak met één stap per gast die wijzigt.

- Elke stap leest de instelling die de gast op dat moment in Proxmox heeft, en wijzigt alleen de plaats en, voor een gast waar anderen op wachten, de wachttijd. Wat iemand intussen in Proxmox instelde, blijft staan.
- Er herstart geen gast. De volgorde telt de volgende keer dat de host opstart.
- Een gast die sinds het voorstel naar een andere host verhuisde, wordt niet gewijzigd: de volgorde was uitgerekend voor de host waar hij stond. De andere gasten gaan wel door, en de taak zegt welke gast is overgeslagen.
- Een stap die mislukt, houdt de andere niet tegen. *Opnieuw proberen* bij de taak doet alleen wat nog overblijft.

Terugdraaien: de taak toont per gast wat er eerst stond (`startup: order=5 → order=4`). Zet dat terug bij de gast onder *Opties*, of in Proxmox.

ClusterForge past nooit vanzelf een volgorde toe. Een nieuwe gast of een nieuwe afhankelijkheid verschijnt op de pagina als wijziging tot je ze toepast.

## Wat het API-token nodig heeft

De volgorde lezen vraagt niets meer dan wat de koppeling al heeft. Ze wijzigen vraagt meer dan de rol uit de uitleg bij de koppeling geeft:

| Recht | Voor | Waarom |
| --- | --- | --- |
| `VM.Config.Options` | elke gast | De startvolgorde is een optie van de gast |
| `Sys.Modify` op `/` | virtuele machines | Proxmox vraagt dit omdat de startvolgorde verandert wat de host bij het opstarten doet |

Op een Proxmox-host, voor de rol `ClusterForge` uit die uitleg:

```
pveum role modify ClusterForge --append 1 --privs "VM.Config.Options Sys.Modify"
```

*Volgorde toepassen* controleert de rechten eerst en noemt het recht dat ontbreekt. `Sys.Modify` is een ruim recht. Wil je het niet geven, kies dan *Met rust laten* voor de virtuele machines en stel hun volgorde zelf in Proxmox in; containers hebben alleen `VM.Config.Options` nodig.

## Na een update

De eerste keer toont de pagina *nog niet gelezen* bij een gast tot ClusterForge zijn configuratie opnieuw gelezen heeft, binnen tien minuten na de update. Tot dan stelt het voor die gast niets voor, zodat een gast die in Proxmox al een volgorde heeft er niet per vergissing een andere krijgt.

## De plugin uitzetten

De pagina en haar API verdwijnen. Wat toegepast is, blijft in Proxmox staan, en je keuzes per gast blijven bewaard voor wanneer je de plugin weer aanzet.

## API

Onder `/api/v1`, met de plugin aan:

| Aanroep | Wat |
| --- | --- |
| `GET /startup-order` | Het voorstel per host, voor elke ingelogde gebruiker |
| `PUT /startup-order/settings` | `{"delay_seconds": 45}`: de wachttijd na een gast waar anderen op wachten (beheerder) |
| `PUT /startup-order/guests/{connectionId}/{vmid}` | `{"pin": "first"}`, `"keep"` of `""` voor vanzelf (beheerder) |
| `POST /startup-order/apply` | `{"connection_id": "...", "host": "pve1"}`: start de taak en antwoordt ermee; `409` wanneer er niets wijzigt of het token een recht mist (beheerder) |

Een andere wachttijd, een keuze voor een gast en elke toegepaste volgorde staan in het logboek.
