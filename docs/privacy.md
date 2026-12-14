# Privacy

**ClusterForge has no telemetry.** It does not collect usage statistics, crash reports or anything about your installation, and there is no "phone home".

ClusterForge only makes outgoing connections that you configure yourself:

| Connection | When |
| --- | --- |
| Proxmox, OPNsense, TrueNAS, PBS, Zabbix API | when you connect them |
| Your Git repository (GitOps, documentation) | when you connect one |
| Notifications (ntfy, mail, Discord, Slack, Telegram, webhook) | when you set them up |
| Container registry (GHCR) and package mirrors | when you update ClusterForge, agents or nodes |
| Releases API (e.g. GitHub) | **only** when a release URL is set in Settings → About & updates. It is an anonymous `GET` of the release list with a fixed user agent; nothing about your installation is sent. |
| An AI model | only with the AI plugin switched on, and only the model you configure (local Ollama or an API key you enter) |

Leave the release URL empty to never check for releases. The "buy me a coffee" link is a plain link: nothing loads from that site until you click it.
