# ClusterForge

ClusterForge beheert, bewaakt, rolt uit en onderhoudt klassieke Linux-HA-clusters (Proxmox, Debian/Ubuntu, Keepalived, Galera- en Patroni-databases, Docker en cronclusters) vanuit één webinterface. Het is geen Kubernetes-kloon: het werkt met de clusters die je al hebt.

![ClusterForge demo](assets/screenshots/demo.gif)

## Hoe het werkt

- **Server**: één Go-binary (`clusterforge-server`) met PostgreSQL, een ingebouwde NATS en VictoriaMetrics voor metrics. Draait met Docker Compose op één machine, of als eigen HA-cluster.
- **Agent**: een kleine `cf-agent` op elke node. Die meldt metrics en toestand, voert commando's uit en past templates toe. Agents verbinden met de server via NATS met TLS; SSH is niet nodig.
- **Webinterface**: alles gebeurt hier. Functies buiten de kern zijn **plugins** die je kunt uitzetten.

## Waar beginnen

1. [Installeer](install.nl.md) de server.
2. Maak het eerste beheerdersaccount en zet tweestapsverificatie aan.
3. Installeer de agent op een node (Nodes → Agent installeren) en koppel Proxmox (Instellingen → Proxmox-koppeling).
4. Rol een cluster uit vanuit een template, of neem een bestaand cluster over.

Zie ook: [Configuratie](configuration.nl.md) · [Back-up en terugzetten](backup.nl.md) · [Bijwerken](updating.nl.md) · [Beveiliging](security.nl.md) · [Veelgestelde vragen](faq.nl.md) · [Privacy](privacy.nl.md)
