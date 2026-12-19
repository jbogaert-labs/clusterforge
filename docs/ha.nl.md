# Clusters en hoge beschikbaarheid

## App-clusters

ClusterForge rolt **app-clusters van 3 nodes** uit en beheert ze, op Proxmox-containers of -VM's (of op Linux-machines die je al hebt):

- **Keepalived** geeft het cluster een gedeeld virtueel IP (VIP) dat binnen enkele seconden naar een gezonde node verhuist.
- **Databases** draaien op dezelfde nodes: **PostgreSQL met Patroni** (en etcd) of **MariaDB met Galera**, elk met een eigen database-VIP dat altijd naar de node wijst die schrijfacties aanneemt. Een failover verliest geen bevestigde schrijfactie; een replica die achterloopt, wordt vanzelf opnieuw opgebouwd (met eerst een back-up).
- **Databasebeheer** (Databases → Databasebeheer) is een SQL-console voor deze databases. De agents van de datanodes spreken af wie een query uitvoert (de Synced node met het VIP, of de primary), die node voert hem uit, en na een schrijfquery bevestigen de andere dat ze de wijziging hebben. Elke node toont een live log. Standaard alleen-lezen; schrijven is voor beheerders en komt in het logboek.
- **Templates** (Templates → Uitrollen) beschrijven het hele cluster: pakketten, containers, configbestanden, firewallvereisten en gezondheidscontroles. **Drift** toont waar een node niet meer klopt; **Toepassen** zet het recht, node per node met de VIP-houder als laatste.
- **Failovertests** (Tests) stoppen bewust keepalived of een database en meten hoe lang het VIP nodig heeft om te verhuizen.

Vereisten per node: zie [Installatie](install.nl.md#vereisten) voor de server zelf; app-nodes hebben nodig wat de app nodig heeft, plus ongeveer 150–250 MB RAM voor PostgreSQL/Patroni.

## ClusterForge zelf in HA

Je kunt ClusterForge op een eigen cluster van 3 nodes met een gedeeld VIP draaien:

1. Installeer ClusterForge eerst op één machine ([Installatie](install.nl.md)) en zet de agent ook op die machine (Nodes → Agent installeren).
2. Templates → **ClusterForge zelf (HA)**: rol het uit op drie nieuwe containers, met een vrij VIP voor de webinterface en een vrij VIP voor de database. PostgreSQL (Patroni) komt erbij; VictoriaMetrics draait op elke node.
3. Instellingen → ClusterForge zelf → **Verhuizen naar een eigen cluster**: kies het cluster en bevestig. De taak maakt een dump van de database, de VIP-node neemt dump, hoofdsleutel, instellingen en metrics over, alle agents gaan naar het VIP (elke agent test eerst het nieuwe adres en valt terug als het niet werkt) en de oude server stopt. Zijn gegevens en de dump blijven staan, als weg terug.

Bijwerken van ClusterForge in HA rolt node per node via Instellingen → ClusterForge zelf; zie [Bijwerken](updating.nl.md#clusterforge-als-eigen-cluster).
