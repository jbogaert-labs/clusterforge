# Beveiliging

ClusterForge beheert infrastructuur met root-toegang via zijn agents. Dit zijn de standaarden en de stappen die het veilig houden.

## Een kwetsbaarheid melden

Open geen publiek issue. Meld het privé op GitHub: **Security → Report a vulnerability** op [de repository](https://github.com/jbogaert-labs/clusterforge/security). Het volledige beleid (reactietijden, ondersteunde versies, scope) staat in [SECURITY.md](https://github.com/jbogaert-labs/clusterforge/blob/main/SECURITY.md).

## Poorten en firewall

| Poort | Dienst | Wie heeft ze nodig |
| --- | --- | --- |
| 8080/tcp | Webinterface en API (gewone HTTP) | Alleen je reverse proxy, of je eigen pc tijdens het testen |
| 4222/tcp | NATS met TLS, voor de agents | Alleen de netwerken waar je agents staan |
| 8428/tcp | VictoriaMetrics (geen login) | Standaard niemand: gebonden aan `127.0.0.1`; open het alleen naar je Grafana (`CF_VM_BIND`) |

De scripts binden de webinterface op Linux aan `0.0.0.0` (op Windows `127.0.0.1`). Draait er een reverse proxy op dezelfde machine, zet dan `CF_BIND=127.0.0.1` in `.env` en voer `docker compose up -d` uit.

### Proxmox-hosts

Het firewallplan van een Proxmox VE-host zet de clusterpoorten van Proxmox (corosync op UDP 5404-5412, rpcbind op 111) alleen open voor de andere leden van het ClusterForge-cluster van die host. Een host zonder cluster houdt ze open voor het LAN, omdat dichtzetten het Proxmox-cluster zou breken, en het plan toont een waarschuwing. Zet de hosts in hun clustergroep via **Proxmox → Hosts → Clustergroep van de Proxmox-hosts**: dat maakt een cluster van het type *Proxmox-hosts* en voegt elke Proxmox-host met een agent en nog zonder cluster toe. ClusterForge rolt niets uit op dat cluster en op de hosts gebeurt niets; alleen de firewallplannen van de leden veranderen, en die worden toegepast zoals altijd. Installeer eerst de agent op elk lid van een Proxmox-cluster: een host die ClusterForge niet kent, zou buiten corosync vallen.

## TLS en beveiligingsheaders

ClusterForge zelf spreekt gewone HTTP op poort 8080: zet het achter een reverse proxy (Nginx Proxy Manager, Nginx, Caddy, Traefik) die TLS afhandelt, en zet daarna `CF_SECURE_COOKIES=true` (en `CF_TRUST_PROXY_HEADERS=true` als de server alleen via de proxy bereikbaar is). Laat de proxy HSTS en de gebruikelijke beveiligingsheaders toevoegen; zet WebSockets aan voor de live schermen. Beter dan `CF_TRUST_PROXY_HEADERS=true` is `CF_TRUSTED_PROXIES=<adres van de proxy>`: dan kan een client die poort 8080 rechtstreeks bereikt niet kiezen welk adres de rem en het logboek zien.

Apps die ClusterForge uitrolt en die achter Nginx Proxy Manager staan (LabBeacon, LookForge, Vault-X en HomeCloud-X), hebben een lijst met vertrouwde proxy's, zodat ze het echte adres van de bezoeker zien. Is Nginx Proxy Manager ingesteld bij Publicatie, dan houdt ClusterForge die lijst bij: het voegt het adres van elke NPM-node en het gedeelde adres van het NPM-cluster toe, en haalt een adres dat het zelf toevoegde weer weg zodra die node verdwenen is of een ander adres heeft. Een adres dat je zelf invulde, blijft altijd staan. LabBeacon wordt ook gevuld als de lijst leeg is; de andere apps alleen als er al een waarde staat. De wijziging is een nieuwe revisie van het cluster die wacht op Toepassen, zodat het plan haar toont zoals elke andere wijziging. Zonder bekend NPM-adres verandert er niets: een lege of onleesbare lijst maakt de toegang nooit ruimer.

De rem op inloggen telt mislukte pogingen per gebruikersnaam en adres samen: 10 binnen 15 minuten blokkeren die naam vanaf dat adres 15 minuten. De naam alleen wordt pas geblokkeerd na 50 mislukkingen vanaf meerdere adressen, een adres na 30 mislukkingen voor eender welke namen. Kan geen beheerder meer inloggen, hef een blokkade dan op de server op met `clusterforge-server user unblock <naam>` (of `<naam|adres>`, of `-ip <adres>`).

## Accounts en geheimen

- Elk account meldt zich aan met een wachtwoord en kan (beheerders: moeten) tweestapsverificatie gebruiken. Bij het instellen vraagt ClusterForge je wachtwoord en eindigen je andere sessies. Single sign-on via OIDC is een toevoeging; de lokale login blijft werken.
- Een account met alleen kijkrechten ziet de stand van alles, zonder geheimen. Wie een account heeft, wie vanaf welk adres aanmeldt en welke sleutels er zijn, is voor beheerders: *Wat moet ik doen*, het weekrapport en de beveiligingspagina zeggen een kijker alleen hoeveel er aandacht vragen, en *Publicatie → Logins* ziet een kijker niet.
- In Kubernetes ziet een account met alleen kijkrechten wat de rol `view` van Kubernetes toont: alles wat Kubernetes zelf kent, zonder de waarden van Secrets. Van een geïnstalleerde soort, zoals een HelmChart, toont de YAML dat account alleen de metadata. Omgevingsvariabelen en ConfigMaps zijn zichtbaar, net als met `kubectl`, dus zet wachtwoorden in een Secret.
- Een open console van een Proxmox-host, VM of container sluit binnen 15 seconden nadat de sessie waarmee je hem opende eindigt, en ook als het account wordt uitgeschakeld of geen beheerder meer is.
- `.env` bevat het databasewachtwoord en `CF_MASTER_KEY`, die opgeslagen geheimen versleutelt: Proxmox- en Git-tokens, de sleutel van de agentverbinding (NATS), de CA van het sender-protocol en de wachtwoorden en SNMP-geheimen van de monitoring. Zonder die sleutel start ClusterForge niet op die database. De scripts maken het bestand alleen leesbaar voor de eigenaar. Bewaar een kopie buiten de machine, maar nooit in een onversleutelde back-up die je netwerk verlaat.
- Agents zijn ondertekend (minisign) en vastgepind op een versie; de server weigert te oude agents. Zie [Agents](agents.nl.md).
- Met de plugin *Knoppen in de melding* aan draagt een melding op ntfy knoppen die werken zonder aanmelden. Elke knop heeft een ondertekende sleutel voor één actie op één probleem, goed voor één keer binnen 24 uur. Wie de melding kan lezen, kan de knop gebruiken: neem dus een topic dat alleen jij kunt lezen. Zie [Knoppen in de melding](monitoring-buttons.nl.md).

## Monitoringproxy's

Elke monitoringproxy meldt zich bij NATS van de server aan met een eigen sleutel (een ed25519-nkey). De privésleutel blijft in de statusmap van de proxy (`CF_MON_STATE_DIR`, een volume); de server bewaart de publieke sleutel onder **Monitoring → Proxy's → Sleutels van de proxy's**. Met zijn sleutel mag een proxy alleen zijn eigen berichten gebruiken (`cf.mon.proxy.<naam>.>`). Een proxy kan dus de checks of inloggegevens van een andere niet overnemen, en je kunt één proxy intrekken zonder de andere te raken.

Proxy's van vroeger hadden alleen het token dat alle proxy's deelden. Na de update registreert elke proxy één keer zijn eigen sleutel met dat token en gebruikt hij daarna de sleutel. Heeft elke proxy een actieve sleutel, zet dan op dezelfde pagina het gedeelde token uit. Een nieuwe proxy staat er vanaf dan als *wacht op goedkeuring*; vergelijk de sleutel met die in de log van de proxy voor je hem goedkeurt.

Een nieuwe installatie heeft helemaal geen gedeeld token: de proxy's schrijven zich in met de eenmalige code hieronder. Op een installatie die al proxy's had, toont de pagina welke actieve proxy's het token nog gebruiken; gebruikt geen enkele het nog, zet het dan uit. Uitzetten verwijdert het token, zodat een kopie ervan niets meer waard is, ook als het token later weer aan gaat (dat maakt een nieuw).

Een proxy heeft geen toegang tot de database. In de Docker Compose-installatie en op een ClusterForge HA-cluster legt ClusterForge twee bestanden in de statusmap van de proxy: het certificaat van zijn NATS (openbaar, zodat de proxy het kan vastpinnen) en, zolang de proxy daar nog geen actieve sleutel heeft, een eenmalige inschrijfcode (`enroll.code`, alleen leesbaar voor de gebruiker van de proxy, 24 uur geldig, één keer bruikbaar). Een nieuwe proxy registreert daarmee zijn sleutel en is meteen actief, zonder het gedeelde token en zonder te wachten op goedkeuring. De verbinding die hij daarvoor gebruikt, mag niets anders dan de code afgeven. Op een HA-cluster schrijft de monitoringunit de bestanden net voor de proxy start (`clusterforge-server monproxy-bootstrap`); die stap leest het databasewachtwoord uit `base.env`, dat alleen root kan lezen, de container van de proxy krijgt het niet. Een proxy elders, zonder zo'n code, wacht zoals hierboven op goedkeuring. Een naam die al een actieve sleutel heeft, krijgt alleen met zo'n code een nieuwe sleutel, bijvoorbeeld nadat de proxy opnieuw geïnstalleerd is; de oude sleutel werkt dan niet meer. Een ingetrokken sleutel blijft geweigerd, ook als je hem uit de lijst verwijdert: verwijder `proxy.nk` in de statusmap van die proxy om hem een nieuwe te laten maken. Per adres kunnen hoogstens vijf onbekende sleutels op goedkeuring wachten.

Antwoordt een proxy niet, dan gaat een check alleen binnen hetzelfde netwerk naar een andere proxy. Een host met een zelfgekozen proxy wacht op die proxy.

De SSH-sleutels van de doelen van `ssh.run` bewaart de server, niet elke proxy apart. De eerste sleutel die een proxy voor een `host:poort` ziet, wordt vertrouwd en bij elke check aan elke proxy meegegeven, ook na een herstart of als een andere proxy het overneemt. Toont een doel later een andere sleutel, dan weigert de proxy de verbinding, komt er een event in het logboek en blijft het item in fout tot een beheerder de nieuwe sleutel vertrouwt onder **Monitoring → Proxy's → SSH-sleutels**. Een item kan zijn sleutel nog altijd vastleggen met de parameter `host_key`.

Waarden die via het sender-protocol binnenkomen (`zabbix_sender`, poort 10151 op een HA-cluster) kunnen via TLS komen met een clientcertificaat per host. Onder **Monitoring → Hosts → Sender-TLS** maakt een beheerder een certificaat voor een host; de sleutel wordt één keer getoond en niet bewaard. De proxy aanvaardt een TLS-verbinding alleen met een certificaat van de eigen CA van de monitoring, en de server neemt alleen waarden aan voor de host waarvoor het certificaat gemaakt is. Een ingetrokken certificaat wordt meteen geweigerd. Met **Alleen waarden aannemen via TLS** weigert een host gewone senders, ook vanaf zijn eigen adres; een API-token met de scope `monitor.send` blijft werken. Elke proxy met een eigen sleutel krijgt zijn servercertificaat van dezelfde CA en vernieuwt het een maand voor het afloopt; zijn privésleutel blijft op de proxy. Gewone senders blijven werken voor hosts die geen TLS eisen, zodat scripts één voor één kunnen overstappen:

```
zabbix_sender -z <proxy> -p 10151 -s "<host>" -k <sleutel> -o <waarde> \
  --tls-connect cert --tls-ca-file sender-ca.pem \
  --tls-cert-file <host>.crt --tls-key-file <host>.key
```

## Geen telemetrie

ClusterForge stuurt niets over je installatie naar buiten. Zie [Privacy](privacy.nl.md) voor elke uitgaande verbinding die het kan maken.
