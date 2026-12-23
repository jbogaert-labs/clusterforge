# Clustercontract

Een ClusterForge-cluster draait interne diensten naast de apps: etcd en Patroni voor PostgreSQL, en SeaweedFS voor de bestanden van HomeCloud-X. Hun API's zijn alleen voor de clusternodes bedoeld. Een app-container mag er nooit bij kunnen, anders volstaat één server-side request forgery (SSRF) in de app om elk opgeslagen bestand te lezen of de databaseconfiguratie te herschrijven.

## Poorten die app-containers niet bereiken

Deze poorten zijn dicht voor app-containers, op de eigen node, op de andere nodes en op het VIP:

- **2379, 2380 (etcd):** de leider van PostgreSQL en de instellingen van Patroni, zonder authenticatie.
- **9333, 19333 (SeaweedFS master):** volumes toewijzen, collecties wissen.
- **8080, 8081, 18080, 18081 (SeaweedFS volume server):** elk bestand rechtstreeks lezen, schrijven en wissen.
- **8888, 18888 (SeaweedFS filer):** de hele bestandsboom.
- **4567, 4568, 4444 (Galera):** wie erbij kan en de clusternaam kent, komt erbij als node en krijgt een volledige kopie van de database.
- **8428, 8429, 9428 (VictoriaMetrics, trends en VictoriaLogs van het ClusterForge-cluster):** alle metrics en logs.

## Poorten alleen voor de clusternodes

etcd (2379, 2380), Galera (4567, 4568, 4444) en op het ClusterForge-cluster 8428, 8429 en 9428 antwoorden alleen aan de andere nodes van het cluster, niet aan het LAN. Op het ClusterForge-cluster vragen de drie opslagdiensten ook een login (parameter *store_login*, standaard aan): gebruiker `cf`, wachtwoord afgeleid van de geheimen van het cluster. Een Grafana die rechtstreeks VictoriaMetrics leest, krijgt basic auth met gebruiker `cf` en het wachtwoord uit `CF_VICTORIAMETRICS_URL` in `/etc/cf-clusterforge/base.env`, en een eigen firewallregel.

## Poorten die app-containers wel bereiken

- **5432 (PostgreSQL):** met de eigen databasegebruiker van de app.
- **8008 (REST van Patroni), alleen op de eigen node:** lezen voor een statuspagina. Elke wijziging vraagt het wachtwoord en komt alleen van localhost en clusterleden.

Een app leest en schrijft bestanden via de mount van SeaweedFS in de container, nooit via de API's van SeaweedFS.

## Hoe ClusterForge het afdwingt

Lees de [Engelse pagina](cluster-contract.md) voor de details. In het kort:

- SeaweedFS krijgt `security.toml` met tokens en een guard.
- Patroni krijgt een wachtwoord en een allowlist.
- Het firewallplan opent deze poorten alleen voor de clusterleden.
- Regels in `DOCKER-USER` houden containers weg van de andere nodes.
- Onder **Kwetsbaarheden → Rapport** staat een bevinding *Clustercontract* zodra een node het contract niet haalt.
