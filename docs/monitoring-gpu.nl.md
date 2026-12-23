# Grafische kaarten bewaken

De template *ClusterForge Linux-node* bewaakt de NVIDIA-kaarten van een node met de ClusterForge-agent. Je hoeft niets in te stellen: de regel *Grafische kaarten* vraagt de agent elk uur welke kaarten `nvidia-smi` opsomt, en maakt per kaart de items en de regels. Een node zonder kaart, of zonder `nvidia-smi`, krijgt niets.

Alleen NVIDIA-kaarten: de andere merken hebben geen programma dat dit allemaal beantwoordt.

## Wie meet wat

Een kaart wordt vaak gedeeld: de Proxmox-host heeft ze en leent ze uit aan containers. Als elke node die de kaart ziet haar temperatuur meldde, gaf één hete kaart evenveel meldingen als er nodes zijn.

| Node | Wat ze meldt |
| --- | --- |
| De machine waar de kaart in zit: een Proxmox-host, een andere server, of een VM die de hele kaart krijgt | Of ze de kaart ziet, en de temperatuur, de belasting, het geheugen, het verbruik en wie de kaart gebruikt |
| Een container die de kaart van zijn host leent | Alleen of hij de kaart nog ziet |

Een container waarvan de host geen agent of geen `nvidia-smi` heeft, kan de kaart toch meten: de agent beantwoordt elk item ook daar, dus voeg de items die je wilt zelf toe aan de node (de sleutels staan hieronder).

## Wat een melding geeft

| Regel | Ernst | Wanneer |
| --- | --- | --- |
| *GPU 0 is niet meer zichtbaar* | Hoog op de machine waar de kaart in zit, gemiddeld in een container die ze leent | De node zag de kaart en ziet ze al 5 minuten niet meer |
| *GPU 0: temperatuur hoog* | Waarschuwing | 5 minuten warmer dan `{$GPU.TEMP.MAX}` (85 °C); per kaart met een macro-context, zoals `{$GPU.TEMP.MAX:"0"}` |

De temperatuurmelding toont de temperatuur en wie de kaart gebruikt.

Een grafische hulpdienst die stopte is geen regel van de kaart: zijn container hoort bij een Compose-project, en *Compose-project ... draait niet helemaal* meldt dat.

### Een kaart die weg is

De melding toont wat `nvidia-smi` zegt. De antwoorden die het vaakst voorkomen:

| Waarde | Wat het meestal is |
| --- | --- |
| `Failed to initialize NVML: Driver/library version mismatch` | De driver is bijgewerkt en iets draait nog de oude versie. In een container: de NVIDIA-software in de container past niet meer bij de driver van de host, dus zet ze op dezelfde versie. Op de host zelf: de oude kernelmodule is nog geladen, en een herstart laadt de nieuwe |
| `NVIDIA-SMI has failed because it couldn't communicate with the NVIDIA driver` | De kernelmodule is niet geladen, vaak na een kernelupdate waarvoor de module niet gebouwd is |
| `No devices were found`, `Unable to determine the device handle for GPU ...` | De driver draait en de kaart antwoordt niet: ze viel van de bus, of ze is aan iets anders gegeven. Het kernel-logboek zegt meer |
| `nvidia-smi not found` | Het programma zelf is weg van de node |
| `nvidia-smi does not answer` | Het wacht langer dan 8 seconden in de driver; de agent start er geen tweede naast |
| `not listed by nvidia-smi` | Het somt andere kaarten op, deze niet |

Wat op de kaart rekent, zoals ondertiteling, upscaling of een taalmodel, werkt intussen niet of valt terug op de processor.

Het probleem sluit met het eerste antwoord waarin de kaart weer staat. Zonder antwoord van de agent opent en sluit het niet.

Haalde je de kaart bewust weg, of gaf je ze aan een VM? Sluit het probleem met de hand: het blijft dicht tot de kaart één keer terug was. Of zet `{$GPU.LOST.CONTROL}` op de host op 0, wat de regel daar uitzet. Na zeven dagen zonder de kaart vergeet ClusterForge ze: haar items en haar probleem verdwijnen.

## Wie de kaart gebruikt

Het item *GPU 0: in gebruik door* noemt de programma's die op de kaart rekenen, met het geheugen dat ze er vasthouden, het grootste eerst:

```text
CT 210 llm: ollama 5.2 GiB, docker upscaler: python3 2 GiB, hashcat
```

| Een programma in | Heet |
| --- | --- |
| Een container van een Proxmox-host | `CT <nummer> <naam>: <programma>` |
| Een Docker-container op de node zelf | `docker <container>: <programma>` |
| Een systemd-dienst | `<dienst>: <programma>`, of één keer als beide dezelfde naam hebben |
| Iets anders | Het programma |

Programma's van dezelfde eigenaar met dezelfde naam tellen als één. De lijst noemt er vijf en telt de rest. Het zijn de programma's die `nvidia-smi` als rekenend opsomt; een bureaublad dat alleen tekent hoort er niet bij. Alleen de machine waar de kaart in zit kent ze: een container ziet de kaart, niet wat de anderen erop draaien.

## Items voor je eigen templates

| Sleutel | Wat het geeft |
| --- | --- |
| `cf.gpu.discovery` | De kaarten: `{#GPUID}` (de UUID van de kaart, of haar index als de driver er geen geeft), `{#GPU}` (de index), `{#GPUNAME}` en `{#GPUWHERE}` (`machine`, of `container` op een node die de kaart leent) |
| `cf.gpu[<gpu>,visible]` | 1 zolang de node de kaart ziet, anders 0 |
| `cf.gpu[<gpu>,state]` | `ok`, of wat er volgens `nvidia-smi` mis is |
| `cf.gpu[<gpu>,temperature]` | Graden Celsius |
| `cf.gpu[<gpu>,util]` | Belasting in procent |
| `cf.gpu[<gpu>,memory.used]`, `cf.gpu[<gpu>,memory.total]` | Geheugen in gebruik en geheugen van de kaart, in bytes |
| `cf.gpu[<gpu>,memory.pused]` | Geheugen in gebruik in procent |
| `cf.gpu[<gpu>,power]` | Verbruik van de kaart, in watt |
| `cf.gpu[<gpu>,fan]` | Snelheid van de ventilator in procent |
| `cf.gpu[<gpu>,processes]` | Hoeveel programma's op de kaart rekenen |
| `cf.gpu[<gpu>,users]` | Van wie ze zijn, zoals hierboven |

`<gpu>` is de UUID van de kaart (`GPU-...`), die nooit verandert, of haar index (`0`), die kan verschuiven als er een kaart bijkomt of wegvalt. De meegeleverde regel gebruikt de UUID.

Een cijfer dat de kaart niet meldt, zoals de ventilator van een kaart zonder, is *niet van toepassing*; net als de cijfers van een kaart die de node niet ziet, en `processes` en `users` in een container. Het geheugen van een kaart heeft geen regel: een model dat het vult is hoe een kaart gebruikt wordt. Twee taken tegelijk op de kaart hebben ook geen regel, omdat een taalmodel vaak nog even geladen blijft na de laatste vraag; `cf.gpu[<gpu>,processes]` is er voor een regel van jezelf.

De items vragen de agent van de release waarin ze kwamen. De agent draait `nvidia-smi` één keer per verzoek voor de kaarten en, op de machine waar de kaart in zit, één keer voor de programma's: ongeveer twee keer per minuut.
