# FAQ

**Is this a Kubernetes replacement?**
No. ClusterForge manages classic clusters (Keepalived, Galera, Patroni, Docker, cron). It can roll out k3s, but that is optional.

**Do I need Proxmox?**
No, but it helps: with Proxmox, ClusterForge creates VMs and containers from templates, takes snapshots and tests backups. Without it, install the agent on existing machines.

**Does ClusterForge need SSH or root passwords?**
No. The agent connects out to the server over NATS with TLS. You install it once per node with a one-time token.

**What if the ClusterForge server is down?**
Your clusters keep running: Keepalived, databases and services do not depend on ClusterForge. You lose the dashboard and automation until it is back. For more, run ClusterForge as its own HA cluster.

**Can I switch off features I do not use?**
Yes, Settings → Plugins. Nothing of a switched-off plugin runs.

**Which languages are available?**
English and Dutch. Adding a language is adding a translation file (`web/src/locales/<code>.json`); contributions are welcome.

**Which outside hosts does it contact?**
Only those of features you use, such as the daily vulnerability feeds or Cloudflare with an API token. [Privacy](privacy.md) lists every host, when it is contacted and how to stop it.

**Does it phone home?**
No. See [Privacy](privacy.md).
