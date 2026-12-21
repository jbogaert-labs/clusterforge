# Compatibele monitoring-API

De monitoringplugin beantwoordt een JSON-RPC 2.0-API met dezelfde methoden, parameters en veldnamen als de Zabbix-API. Dashboards, scripts en koppelingen die vandaag uit Zabbix lezen (bijvoorbeeld de Grafana-databron, of scripts met een Zabbix-API-bibliotheek) blijven werken als je ze naar ClusterForge laat wijzen. De plugin **Monitoring** moet aan staan.

Het is een compatibele deelverzameling: ze leest, en ze kan problemen bevestigen en sluiten. Instellen gebeurt in ClusterForge zelf. Onbekende methoden antwoorden `Method not found.` (`-32601`), onbekende parameters worden genegeerd.

## Adres en token

- `POST /api/v1/monitor/jsonrpc`, ook als `POST /api_jsonrpc.php` voor programma's die dat pad zelf achter het basisadres zetten.
- Maak onder **Instellingen → API-tokens** een token met als doel **Compatibele monitoring-API (lezen)** (scope `monitor.api`) of **(lezen en problemen bevestigen)** (scopes `monitor.api` en `monitor.ack`).
- Stuur het token als `Authorization: Bearer <token>`. Oudere programma's die het in het veld `auth` van de aanvraag zetten, werken ook. `user.login` met gebruikersnaam en wachtwoord kan niet.
- `apiinfo.version` antwoordt zonder token en meldt `7.0.0`.

Zie de [Engelse pagina](monitoring-api.md) voor de tabel met methoden en parameters, en hoe ClusterForge op het model wordt afgebeeld.
