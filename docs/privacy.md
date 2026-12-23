# Privacy

**ClusterForge has no telemetry.** It does not collect usage statistics, crash reports or anything about your installation, and there is no "phone home".

ClusterForge only makes outgoing connections for features you use. The tables below list every outside host, when it is contacted and how to stop it. Nothing about your installation is sent to any of them, except what the feature needs (for example the DNS records of your own zone at Cloudflare).

## From the ClusterForge server

| Host | What and when | How to stop it |
| --- | --- | --- |
| `security-tracker.debian.org` | Debian security tracker data, once a day (plugin *Vulnerabilities*, on by default) | Switch off the plugin |
| `www.cisa.gov` | The list of actively exploited vulnerabilities (KEV), once a day (plugin *Vulnerabilities*) | Switch off the plugin |
| `api.github.com` | Release list of ClusterForge, only when a release URL is set in Settings → About & updates; release lists of app templates when you roll out or update an app with version `latest`; your repository with GitOps | Leave the release URL empty; pin app versions; do not connect a repository |
| `api.cloudflare.com` | Only with a Cloudflare API token (plugin *Cloudflare*): your zone's DNS records every 6 hours and the Cloudflare address ranges once a day. Without a token ClusterForge uses its built-in list of ranges and does not contact Cloudflare | Remove the token or switch off the plugin |
| Public blocklists (`raw.githubusercontent.com` for FireHOL, `www.spamhaus.org`, `feodotracker.abuse.ch`, `lists.blocklist.de`) | Only the lists you add under CrowdSec → Lists | Remove the list |
| `api.anthropic.com` | Only with the AI plugin on and a cloud API key entered; a local Ollama needs no outside host | Leave the key empty |
| Proxmox, OPNsense, TrueNAS, PBS, Zabbix API, mail and chat services (ntfy, mail, Discord, Slack, Telegram, webhook) | Only the systems and channels you connect | Disconnect them |

## From the nodes

| Host | What and when | How to stop it |
| --- | --- | --- |
| `deb.debian.org`, `security.debian.org` and other package mirrors | Package updates and the packages a template installs | Your own mirror in the node's APT sources |
| `mirror.gcr.io`, `ghcr.io`, `registry-1.docker.io`, `lscr.io`, `quay.io` | Container images of the apps you roll out; Docker on the nodes uses `mirror.gcr.io` as registry mirror | Your own registry mirror |
| `github.com` | The agent and app releases, when you install or update them | Install from a local copy |
| `api.crowdsec.net`, `hub-data.crowdsec.net` | CrowdSec on the nodes (plugin *CrowdSec*): the community blocklist and its collections | Switch off the plugin |
| `database.clamav.net` | Virus definitions, when ClamAV is installed by a template or security tools | Do not install ClamAV |

Leave the release URL empty to never check for releases. The "buy me a coffee" link is a plain link: nothing loads from that site until you click it.
