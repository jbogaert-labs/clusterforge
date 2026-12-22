# Veelgestelde vragen

**Vervangt dit Kubernetes?**
Nee. ClusterForge beheert klassieke clusters (Keepalived, Galera, Patroni, Docker, cron). Het kan k3s uitrollen, maar dat hoeft niet.

**Heb ik Proxmox nodig?**
Nee, maar het helpt: met Proxmox maakt ClusterForge VM's en containers uit templates, neemt snapshots en test back-ups. Zonder installeer je de agent op bestaande machines.

**Heeft ClusterForge SSH of root-wachtwoorden nodig?**
Nee. De agent verbindt zelf met de server via NATS met TLS. Je installeert hem één keer per node met een eenmalige token.

**Wat als de ClusterForge-server plat ligt?**
Je clusters draaien door: Keepalived, databases en diensten hangen niet af van ClusterForge. Je mist het dashboard en de automatisering tot hij terug is. Wil je meer: draai ClusterForge als eigen HA-cluster.

**Kan ik functies uitzetten die ik niet gebruik?**
Ja, Instellingen → Plugins. Van een uitgezette plugin draait niets.

**Welke talen zijn er?**
Engels en Nederlands. Een taal toevoegen is een vertaalbestand toevoegen (`web/src/locales/<code>.json`); bijdragen zijn welkom.

**Met welke externe hosts praat het?**
Alleen met die van functies die je gebruikt, zoals de dagelijkse kwetsbaarheidsfeeds of Cloudflare met een API-token. [Privacy](privacy.nl.md) geeft elke host, wanneer ClusterForge hem contacteert en hoe je dat stopt.

**Belt het naar huis?**
Nee. Zie [Privacy](privacy.nl.md).
