# Agents

Elke node draait een kleine `cf-agent`. Deze pagina gaat over installeren, hoe releases ondertekend zijn, en welke agents een server nog aanvaardt.

## Installeren op een node

Maak in ClusterForge een aanmeldtoken (Nodes → Node toevoegen). Het venster toont het exacte commando voor je server. Wil je installeren met een script van GitHub in plaats van van je server (aanbevolen als je de release zelf wilt nakijken):

```sh
curl -fsSLO https://github.com/jbogaert-labs/clusterforge/releases/download/vX.Y.Z/agent.sh
sudo sh agent.sh --server https://clusterforge.example --token cfe_...
```

Die `agent.sh` heeft de publieke sleutel en de versie `vX.Y.Z` ingebouwd. Hij haalt de agent van **jouw** server en stopt, tenzij:

- de binary klopt met zijn `.sha256`, en
- `cf-agent.manifest` een geldige minisign-handtekening van die sleutel heeft en deze binary met dezelfde sha256 bevat, en
- de versie in het manifest de vastgezette versie is.

Opties:

| Optie | Betekenis |
| --- | --- |
| `--version V` | Installeer exact versie V, anders stoppen. Standaard: de versie die je server aanbiedt (of de release van het script). |
| `--pubkey RW...` | Eis een handtekening met deze sleutel. Standaard: de sleutel van je server (of van de release). |
| `--skip-signature` | Alleen de sha256 controleren. Niet aangeraden. |
| `--upgrade` | Een aangemelde agent bijwerken; de aanmelding blijft. |
| `--allow-http` | Een `http://`-server toelaten, alleen in een vertrouwd netwerk. |
| `--fingerprint sha256//...` | De server is de eigen HTTPS-poort van ClusterForge (8443) met het zelfondertekende certificaat. Het script en de agent vertrouwen alleen de sleutel met deze vingerafdruk. |

### HTTPS zonder reverse proxy

ClusterForge luistert voor agents op HTTPS-poort 8443 (`CF_TLS_LISTEN`), met hetzelfde zelfondertekende certificaat als NATS. De vingerafdruk van de sleutel staat bij het starten in de serverlog (`"pin":"sha256//..."`) en bij Instellingen → Adres voor agents. Zet je het adres voor agents op `https://<server>:8443`, dan pint het installcommando die sleutel:

```sh
curl -fsSL -k --pinnedpubkey sha256//PIN https://192.0.2.10:8443/install/agent.sh \
  | sudo sh -s -- --server https://192.0.2.10:8443 --fingerprint sha256//PIN --token cfe_...
```

Bij een **nieuwe installatie** is dit HTTPS-adres de standaard: het installatiescript zet `CF_NATS_ADVERTISE` op het adres van de machine, zodat nieuwe nodes, Proxmox-bootstraps en uitrollen zich over HTTPS aanmelden met de sleutel vastgezet. Installaties van vroeger houden gewoon HTTP als standaard tot je hier een HTTPS-adres instelt; poort 8080 blijft beschikbaar voor een reverse proxy. ClusterForge naar een eigen cluster verhuizen vraagt een HTTPS-adres voor agents, omdat de verhuizing de hoofdsleutel en de database doorgeeft; daarna gaan de agents naar de HTTPS-poort van het cluster zodra die met dezelfde sleutel antwoordt, anders blijven ze op HTTP.

`-k` slaat alleen de controle tegen publieke autoriteiten over: curl weigert nog altijd elke andere sleutel. Bestaande agents zet je op dezelfde pagina om naar het HTTPS-adres; dat vraagt agentprotocol 73 of nieuwer, dus werk oudere agents eerst bij. Over gewoon `http://` gaan aanmeldtokens en gedownloade agents onbeschermd over het netwerk.

De handtekening wordt gecontroleerd met `minisign` als dat er is, anders met `openssl` 3 (Debian 12+, Ubuntu 22.04+). Op Debian 11 eerst `apt install minisign`.

Een server die zonder sleutel gebouwd is (eigen build), biedt niet-ondertekende agents aan. Het script zegt dat dan en controleert alleen de sha256, tenzij je `--pubkey` gaf.

### Een node opnieuw aanmelden

Een algemeen aanmeldtoken (Nodes → Node toevoegen) meldt alleen nieuwe nodes aan, of nodes zonder actieve agent. Wil je een node die nog een agent heeft opnieuw aanmelden, bijvoorbeeld na het herinstalleren van de machine, maak dan een token voor die node: Nodes → de node → Agent installeren. Een algemeen token met de hostname van zo'n node wordt geweigerd.

## Ondertekende releases

Elke release heeft `cf-agent.manifest` (versie, protocol en sha256 van elke agent-binary) en `cf-agent.manifest.minisig`, een [minisign](https://jedisct1.github.io/minisign/)-handtekening. De publieke sleutel staat in de release-notes en in `minisign.pub`. Met de hand nakijken:

```sh
minisign -Vm cf-agent.manifest -P RW...
sha256sum cf-agent-linux-amd64   # moet gelijk zijn aan de regel in cf-agent.manifest
```

De server controleert dezelfde handtekening bij het starten. Klopt die niet, dan logt hij een fout en biedt hij geen agentupdates aan. Zet `CF_AGENT_PUBKEY` op de server om de sleutel vast te zetten in plaats van de `minisign.pub` uit het image te vertrouwen.

### Eigen builds ondertekenen

```sh
go run ./cmd/cf-release-sign keygen -out cf-agent-signing
```

Zet de volledige inhoud van `cf-agent-signing.key` in het repository-geheim `CF_AGENT_SIGNING_KEY` (GitHub → Settings → Secrets and variables → Actions → New repository secret). Een sleutel van `minisign -G` met wachtwoord werkt ook; zet het wachtwoord dan in `CF_AGENT_SIGNING_PASSWORD`. Bewaar een offline kopie en wis het lokale bestand. De CI ondertekent dan de agents in elk image; een releasetag faalt zonder het geheim. De geheime sleutel komt nooit in de repo of in een laag van het image (BuildKit-geheim).

## Compatibiliteit agent en server

Elke agent meldt zijn protocolversie. Een server aanvaardt agents vanaf protocol **23** (de eerste die zichzelf vanuit de webinterface bijwerkt); `CF_AGENT_MIN_PROTOCOL` kan dat verhogen, nooit verlagen.

Een oudere agent wordt geweigerd met **"update agent"**:

- aanmelden geeft HTTP 426 met `update agent: ...`, en de agent toont dat;
- een verbonden oudere agent blijft zichtbaar bij Nodes, maar de server negeert zijn facts, metrics en journaal en stuurt hem geen commando's behalve agent bijwerken; het logboek toont "Update agent op ...".

Werk zo'n agent één keer met de hand bij:

```sh
curl -fsSL https://clusterforge.example/install/agent.sh | sudo sh -s -- --server https://clusterforge.example --upgrade
```

Vanaf protocol 23 doet Nodes → Agents bijwerken het vanuit de webinterface, met terugzetten naar de vorige agent als de nieuwe niet binnen 3 minuten opnieuw verbindt.
