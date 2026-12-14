# Privacy

**ClusterForge heeft geen telemetrie.** Het verzamelt geen gebruiksstatistieken, crashrapporten of iets over je installatie, en belt niet naar huis.

ClusterForge maakt alleen verbinding naar buiten voor wat je zelf instelt:

| Verbinding | Wanneer |
| --- | --- |
| Proxmox, OPNsense, TrueNAS, PBS, Zabbix-API | als je ze koppelt |
| Je Git-repository (GitOps, documentatie) | als je er een koppelt |
| Meldingen (ntfy, mail, Discord, Slack, Telegram, webhook) | als je ze instelt |
| Container-registry (GHCR) en pakketmirrors | als je ClusterForge, agents of nodes bijwerkt |
| Releases-API (bv. GitHub) | **alleen** als er een release-URL staat bij Instellingen → Over & updates. Het is een anonieme `GET` van de releaselijst met een vaste user agent; er gaat niets over je installatie mee. |
| Een AI-model | alleen met de AI-plugin aan, en alleen het model dat je instelt (lokale Ollama of een API-sleutel die je invult) |

Laat de release-URL leeg en ClusterForge kijkt nooit naar releases. De koffielink is een gewone link: er laadt niets van die site tot je erop klikt.
