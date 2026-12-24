# Elke publicatie een websitecheck

Wat ClusterForge via Nginx Proxy Manager publiceert, is wat je bezoekers gebruiken. De monitoring bewaakte de machines en de apps achter die sites, en niets vroeg aan de sites zelf of ze antwoorden, tenzij iemand voor elke site met de hand een websitecheck toevoegde. Een site die later gepubliceerd werd, had er geen tot iemand eraan dacht.

Met de plugin *Elke publicatie een websitecheck* aan krijgt elke naam die ClusterForge publiceert vanzelf een websitecheck, en volgt die controle de publicatie vanaf dan. De plugin is experimenteel en staat uit tot je hem aanzet bij *Instellingen → Plugins*. Hij heeft de monitoringplugin en de plugin *Publicatie* nodig, en een monitoringproxy die leeft (*Monitoring → Proxies*): de proxy is wat de sites ondervraagt.

## Wat een controle krijgt

Elke naam van een proxy host die ClusterForge beheert: de hosts die het zelf maakte en de hosts die je overnam bij *Publicatie → Proxy hosts*.

- Een proxy host met meerdere namen krijgt een controle per naam.
- Een wildcardnaam, zoals `*.example.com`, krijgt er geen: er is geen ene site om te ondervragen.
- Een proxy host die ClusterForge niet beheert, krijgt er geen. Neem hem over, wat niets verandert in NPM, of voeg zelf een websitecheck toe met *Monitoring → Hosts → Apparaat toevoegen*.
- Een proxy host die uit staat in NPM, krijgt zijn controle zodra hij aan staat.

## Wat de controle is

Een host in de monitoring, genoemd naar de site, met de template *ClusterForge website* en de tag `source: publication`. Het is de host die *Apparaat toevoegen* maakt als je *Website* aanvinkt: je vindt hem bij *Monitoring → Hosts* en past hem daar aan zoals elke host.

| Item | Waarde |
| --- | --- |
| `http.status[{$WEB.URL}]` | De HTTP-code van het antwoord, elke minuut. Omleidingen worden gevolgd |
| `http.time[{$WEB.URL}]` | Seconden tot het antwoord, elke minuut |
| `tls.cert.days[{$WEB.URL}]` | Dagen tot het certificaat dat de site toont verloopt, elk uur |

| Regel | Ernst | Wanneer |
| --- | --- | --- |
| *Site onbereikbaar* | Hoog | Vijf minuten geen antwoord |
| *Site geeft een fout* | Gemiddeld | De laatste drie antwoorden hadden een code buiten `{$WEB.STATUS.OK}` |
| *Site traag* | Waarschuwing | Elk antwoord van de laatste vijf minuten duurde langer dan `{$WEB.TIME.MAX}` seconden |
| *Certificaat van de site verloopt* | Gemiddeld | Minder dan `{$WEB.CERT.DAYS.MIN}` dagen over |

ClusterForge zet twee macro's op de host:

| Macro | Waarde |
| --- | --- |
| `{$WEB.URL}` | `https://<naam>/` als de publicatie een certificaat heeft, `http://<naam>/` zonder. Over http is het item van het certificaat niet van toepassing |
| `{$WEB.STATUS.OK}` | `200-399,401,403` als er een toegangslijst van NPM voor de publicatie staat. De controle heeft geen login en komt misschien van een adres dat de lijst niet toelaat, dus 401 en 403 zeggen dat NPM antwoordt en de site afschermt. Zonder toegangslijst heeft de host geen eigen waarde en geldt de `200-399` van de template |

De andere twee macro's houden de waarden van de template: `{$WEB.TIME.MAX}` is 5 seconden en `{$WEB.CERT.DAYS.MIN}` is 14 dagen. Zet een macro op de host om hem voor één site te wijzigen, of op de template voor elke websitecheck.

Een publicatie achter Authentik antwoordt met een omleiding naar de loginpagina. De controle volgt de omleiding, dus de code die ze krijgt is die van de loginpagina.

Een site die op haar voorpagina een andere code geeft, zoals een API die 404 geeft op `/`, geeft *Site geeft een fout*. Laat `{$WEB.URL}` op de host naar een pagina wijzen die antwoordt, of voeg de code toe aan `{$WEB.STATUS.OK}`.

De proxy ondervraagt de site van waar hij staat. Een proxy in je netwerk zoekt de naam op met de DNS van dat netwerk, dus de controle zegt dat de site van daaruit werkt.

## Wanneer een publicatie haar controle krijgt

- **Publicaties die er al zijn** krijgen hun controle binnen twee minuten nadat je de plugin aanzet. De eerste minuten daarna tonen welke van je sites vandaag niet antwoorden: een publicatie waarvan het doel weg is, geeft haar probleem zoals elke andere site.
- **Een nieuwe publicatie** krijgt haar controle binnen twee minuten nadat ze aan staat in NPM.
- **Zonder monitoringproxy die leeft** komt er geen controle bij: een controle die niets meet, zou haar site alleen als onbereikbaar melden. De controles komen zodra er weer een proxy is.

## De controle volgt de publicatie

| Wanneer | ClusterForge |
| --- | --- |
| de publicatie uitgezet wordt in NPM | zet de host van de controle uit. Zijn open problemen sluiten en zijn geschiedenis blijft |
| de publicatie weer aangezet wordt | zet de host weer aan |
| ClusterForge de naam niet meer publiceert: de proxy host is via ClusterForge verwijderd of losgelaten, of hij verloor de naam | zet de host uit, en weer aan als de naam opnieuw gepubliceerd wordt |
| de publicatie haar certificaat krijgt of verliest | wijzigt `{$WEB.URL}` naar https of http |
| de publicatie haar toegangslijst krijgt of verliest | voegt `{$WEB.STATUS.OK}` met `200-399,401,403` toe, of haalt die weg |

ClusterForge verwijdert nooit een host. Een controle die uit staat, houdt wat ze gemeten heeft, en je verwijdert de host zelf als de site voorgoed weg is.

Wat ClusterForge over een publicatie weet, komt van de laatste keer dat het NPM las. Een proxy host die ClusterForge beheert en die NPM niet meer noemt, omdat iemand hem in NPM zelf verwijderde of omdat NPM zijn gegevens kwijt is, houdt zijn controle zoals ze is. De site antwoordt dan niet, en de controle is wat het alarm geeft.

## Wat je zelf beslist, blijft

| Als je | ClusterForge |
| --- | --- |
| de host van een controle verwijdert | maakt geen nieuwe zolang de naam gepubliceerd blijft. Een naam die niet meer gepubliceerd is, wordt vergeten; later opnieuw gepubliceerd is het een nieuwe publicatie en krijgt ze een controle |
| de host zelf uit of aan zet | laat hem zoals je hem zette. Het zet de host pas weer om als de publicatie zelf daarna verandert, en het zet een host alleen aan als het hem zelf had uitgezet |
| `{$WEB.URL}` wijzigt, bijvoorbeeld naar de pagina die ertoe doet | houdt je adres, ook als het certificaat komt of gaat |
| `{$WEB.STATUS.OK}` zelf zet | houdt je codes, ook als de toegangslijst komt of gaat |
| al een websitecheck voor de site had: een host waarvan `{$WEB.URL}` haar noemt | maakt geen tweede, ook niet als je de jouwe later verwijdert |
| de plugin uitzet | verwijdert niets en zet niets om. De controles blijven zoals ze zijn, en nieuwe publicaties krijgen er geen |
| de plugin weer aanzet | maakt de controles van de publicaties die er intussen bij kwamen, en volgt de publicaties opnieuw |

Heeft een andere host al de naam van de site, een node bijvoorbeeld, dan heet de controle naar de site met ` (site)` erachter: `nas.example.com (site)`.

## Veel sites tegelijk

Valt NPM zelf uit, of de verbinding waarlangs de proxy de sites bereikt, dan antwoordt elke site op hetzelfde moment niet meer. De monitoring voegt een regel die op drie hosts of meer afgaat samen: één melding die de sites telt en noemt in plaats van een melding per site, en één bericht als het voorbij is. Het aantal is *Samenvoegen vanaf (hosts)* bij *Monitoring → Ruis*.

## In het logboek

Het logboek krijgt een regel, door het systeem, als ClusterForge een controle toevoegt en als het er een uit of aan zet: *Monitoring: websitecheck voor een publicatie toegevoegd* en *Monitoring: websitecheck van een publicatie uit- of aangezet*.
