# Monitoring in de clustertemplate

ClusterForge levert een monitoringtemplate mee voor de apps die het uitrolt, en iemand moest die na het uitrollen aan het cluster koppelen. Een cluster dat niemand koppelde, had de controles van zijn machines en geen enkele van zijn app, en niets liet dat zien.

Een clustertemplate noemt nu de monitoringtemplate van zijn app. Met de plugin *Monitoring in de clustertemplate* aan koppelt ClusterForge die vanzelf aan elk cluster dat uit die template is uitgerold, en koppelt het *ClusterForge database* aan elk cluster waarop het een database zette. De plugin is experimenteel en staat uit tot je hem aanzet bij *Instellingen → Plugins*. Hij heeft de monitoringplugin nodig.

## Welke clustertemplate noemt wat

| Clustertemplate | Monitoringtemplate die ze noemt |
| --- | --- |
| `homepage` (LabBeacon) | *ClusterForge homepage* |
| `vaultx` (Vault-X) | *ClusterForge Vault-X* |
| `cssthema` (LookForge) | *ClusterForge cssthema* |
| `media-platform` (HomeCloud-X) | *ClusterForge media* |
| `clusterforge` (ClusterForge zelf) | *ClusterForge zelf (HA)* |

De templates van de apps brengen *ClusterForge Linux-node* en *ClusterForge database* mee, dus ze bewaken ook de database van hun cluster. Wat ze controleren staat in [Monitoring your applications](monitoring-apps.md) en [Databases bewaken](monitoring-databases.md).

De andere clustertemplates, zoals Docker en het generieke cluster, noemen er geen: er is geen meegeleverde template voor wat je erop draait. Hun nodes krijgen de controles van de machine van de templates per [soort node](monitoring-templates.md#soorten-nodes), zoals elke node.

## Een database op het cluster

Een cluster met een database die ClusterForge er zette, krijgt *ClusterForge database*, hoe die database er ook kwam: met de clustertemplate, zoals bij Authentik, Home Assistant en Zabbix, als optie bij het uitrollen, of achteraf met *Database toevoegen*. Dat geldt ook voor een cluster dat ClusterForge niet zelf uitrolde. Ze wordt gekoppeld zodra de database er staat.

Een database die je zelf installeerde, kent ClusterForge niet. Koppel de template daar zelf, aan de node of aan haar rol.

De template wordt geen tweede keer gekoppeld waar de template van de app ze meebrengt. Haal je de koppeling van de app weg, dan koppelt ClusterForge de databasetemplate zelf, zodat de database bewaakt blijft. Haal je ook die koppeling weg, dan blijft ze weg.

## Wanneer een cluster gekoppeld wordt

- **Clusters die er al zijn** worden gekoppeld binnen een minuut nadat je de plugin aanzet.
- **Een nieuw cluster** wordt gekoppeld binnen een minuut nadat het uitrollen gelukt is. Terwijl het uitrollen loopt, worden zijn nodes nog gebouwd, en na een uitrol die halverwege mislukte zouden de controles alarm slaan voor een app die er nooit was. Zo'n cluster wordt gekoppeld na een uitrol die wel lukt.

Een cluster dat ClusterForge niet uitrolde, heeft geen clustertemplate, dus niets noemt er een app voor: koppel zelf wat je wilt.

Zo'n koppeling is een gewone koppeling van een template aan een cluster. Ze staat op de template bij *Monitoring → Templates*, ze geldt ook voor een node die later bij het cluster komt, en je haalt ze daar weg. Het logboek van het cluster krijgt de regel *Monitoring: template gekoppeld*, door het systeem, met de naam van de template.

## Eén keer per cluster

ClusterForge koppelt een template één keer aan een cluster en onthoudt dat het dat deed.

| Als je | ClusterForge |
| --- | --- |
| een koppeling weghaalt die het maakte | laat ze weg. Koppel de template zelf opnieuw als je ze terug wilt |
| de template zelf al aan het cluster had gekoppeld | houdt jouw koppeling en maakt er geen. Haal je de jouwe later weg, dan blijft ze weg |
| de plugin uitzet | haalt niets weg, en koppelt geen nieuwe clusters meer |
| de plugin weer aanzet | koppelt de clusters die er intussen bij kwamen |

Een monitoringtemplate die er niet is, omdat je ze verwijderde, wordt overgeslagen. Is er weer een template met die naam, bijvoorbeeld omdat een herstart van ClusterForge een meegeleverde template terugbracht, dan is dat een nieuwe template en wordt ze gekoppeld.

## Het ClusterForge-cluster

*ClusterForge zelf (HA)* vraagt aan het adres van ClusterForge of de API antwoordt, en leest dat adres uit de macro `{$CF.URL}`. Zet de macro één keer op de template, op het adres waarop je ClusterForge opent. Tot dan hebben de twee items die dat adres vragen geen waarde, geven ze geen probleem, en tellen ze mee bij [Items zonder waarde](monitoring-templates.md#items-zonder-waarde).
