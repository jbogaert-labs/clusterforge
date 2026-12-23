<p align="center">
  <img src="docs/assets/logo.svg" alt="ClusterForge" width="96">
</p>

<h1 align="center">ClusterForge</h1>

<p align="center">
  <b>A homelab manager for Proxmox and Linux nodes: clusters with high availability, updates, backups, firewall and monitoring from one place.</b><br>
  English · <a href="README.nl.md">Nederlands</a>
</p>

<p align="center">
  <a href="https://github.com/jbogaert-labs/clusterforge/releases"><img src="https://img.shields.io/github/v/release/jbogaert-labs/clusterforge?include_prereleases" alt="Release"></a>
  <a href="LICENSE"><img src="https://img.shields.io/github/license/jbogaert-labs/clusterforge" alt="License"></a>
  <!-- Activated after the security test round:
  <a href="https://scorecard.dev/viewer/?uri=github.com/jbogaert-labs/clusterforge"><img src="https://api.scorecard.dev/projects/github.com/jbogaert-labs/clusterforge/badge" alt="OpenSSF Scorecard"></a>
  <a href="https://github.com/jbogaert-labs/clusterforge/actions/workflows/codeql.yml"><img src="https://github.com/jbogaert-labs/clusterforge/actions/workflows/codeql.yml/badge.svg" alt="CodeQL"></a>
  <a href="https://www.bestpractices.dev/projects/PROJECT_ID"><img src="https://www.bestpractices.dev/projects/PROJECT_ID/badge" alt="OpenSSF Best Practices"></a>
  -->
</p>

<p align="center">
  <a href="https://docs.jbogaert.be/clusterforge/"><b>📖 Documentation</b></a> ·
  <a href="https://github.com/jbogaert-labs/clusterforge/issues">💬 Questions &amp; ideas</a> ·
  <a href="https://github.com/sponsors/Jonasz1996">💖 Sponsor</a> ·
  <a href="https://buymeacoffee.com/jbogaertlabs">☕ Buy me a coffee</a>
</p>

<p align="center">
  <img src="docs/assets/screenshots/overview.png" alt="ClusterForge overview" width="900">
</p>

<details>
<summary>More screenshots</summary>

| | |
|---|---|
| ![Clusters](docs/assets/screenshots/clusters.png) | ![Nodes](docs/assets/screenshots/nodes.png) |
| ![Updates](docs/assets/screenshots/updates.png) | ![Backups](docs/assets/screenshots/backups.png) |

<sub>Screenshots with made-up demo data.</sub>

</details>

> [!WARNING]
> **Experimental.** ClusterForge manages my own 5-node Proxmox homelab every day, but it changes fast and makes real changes on your servers (packages, firewall, databases). Start on test machines, keep backups, and expect breaking changes before v1.0.

## Key features

- **Clusters with HA**: 3-node app clusters with a shared virtual IP, PostgreSQL (Patroni) or MariaDB (Galera) with automatic failover and self-healing.
- **Lightweight agent** on every node: inventory, health, package updates and commands, no SSH keys needed.
- **Updates you can trust**: a database dump or snapshot before app updates (on by default when the database changes), rolling updates node by node.
- **Backups**: nightly dumps of the databases it manages, Proxmox and PBS backups in view, and restore tests in a sandbox.
- **Firewall and hardening** per node, with automatic rollback when a check fails after applying.
- **Monitoring**: hosts, templates, triggers and alarms built in, or a Zabbix integration, plus a security overview (SOC) and notifications via ntfy and mail.
- **Publishing**: put an app online behind your reverse proxy (Nginx Proxy Manager) and SSO (Authentik) in a few clicks.
- **App catalogue**: install the other jbogaert-labs apps as HA packages. English and Dutch interface.

## Quick start

**Linux** (Debian, Ubuntu, Proxmox LXC, … with or without Docker installed):
```bash
curl -fsSL https://docs.jbogaert.be/clusterforge/install.sh | bash
```

**Windows** (PowerShell, with Docker Desktop): `irm https://docs.jbogaert.be/clusterforge/install.ps1 | iex`

The script checks your system, offers to install Docker, creates a `.env` with random secrets and starts ClusterForge.
Running the same command again updates it; your `.env` is never overwritten.
It then asks for the first admin account (which sets up two-factor authentication at its first sign-in) and prints the URL to open.
Locked out later? `clusterforge-server user reset` gives a temporary password; see [First login](https://docs.jbogaert.be/clusterforge/install/#locked-out).

On a minimal Debian, run `apt install curl` first; as root, leave out `sudo` in the commands of this page and the docs.

### Try it in 10 minutes

No cluster and no Proxmox needed. One Linux machine is enough: a small VM, an LXC container or a spare PC with 2 cores and 2 GB RAM.

1. Run the install line above (about 3 minutes, most of it downloading images).
2. Open the address it prints, sign in and set up two-factor authentication.
3. Go to *Nodes → Install agent* and run the command it shows on the same machine. The agent enrolls within a minute.
4. Look around: inventory, package updates, firewall and hardening checks, the security overview. Nothing changes on the machine until you press a button.
5. Done? Remove everything with the steps under [Uninstall](https://docs.jbogaert.be/clusterforge/install/#uninstall).

## Requirements

| | Minimum | Recommended |
|---|---|---|
| CPU | 2 cores (amd64 or arm64) | 2-4 cores |
| RAM | 1.5 GB | 2 GB |
| Disk | 10 GB | 20 GB SSD |
| Software | Docker with Compose v2 (the installer can install Docker) | Proxmox VE 8+ for the managed nodes |
| Proxmox LXC | Unprivileged, with nesting and keyctl enabled | |
| Nodes (agent) | 64-bit Linux with systemd (or FreeBSD, TrueNAS) | |

Measured on a fresh install: about 480 MB RAM after 10 minutes and about 670 MB once it holds data, plus 1.1 GB disk and the images. With every optional part on (network scanner, all plugins, many nodes): 2 GB RAM and 20 GB minimum, 4 cores, 4 GB and 40 GB recommended. Windows with Docker Desktop needs 4 GB RAM. Details: [Installation](https://docs.jbogaert.be/clusterforge/install/#requirements).

## Other ways to install

- **Docker Compose by hand**: download [`compose.yaml`](compose.yaml) and [`.env.example`](.env.example), fill in the secrets, `docker compose up -d`. See [Installation](https://docs.jbogaert.be/clusterforge/install/).
- **Agent on your nodes**: after the first login, *Nodes → Install agent* shows a one-line command for each Linux host or LXC container.
- **ClusterForge in HA**: run the server itself on 3 nodes with a shared VIP. See [High availability](https://docs.jbogaert.be/clusterforge/ha/).

## Documentation

[Installation](https://docs.jbogaert.be/clusterforge/install/) ·
[Agents](https://docs.jbogaert.be/clusterforge/agents/) ·
[Clusters &amp; HA](https://docs.jbogaert.be/clusterforge/ha/) ·
[Updating](https://docs.jbogaert.be/clusterforge/updating/) ·
[Security](https://docs.jbogaert.be/clusterforge/security/)

## Security

Found a vulnerability? Please **do not** open a public issue. Report it privately as described in [SECURITY.md](SECURITY.md).

## Support the project

ClusterForge is free. If it helps you, you can [💖 sponsor me on GitHub](https://github.com/sponsors/Jonasz1996) or [☕ buy me a coffee](https://buymeacoffee.com/jbogaertlabs). It keeps the updates coming.

## About this project

Built by a sysadmin as a homelab hobby, developed with the help of AI (Claude) and tested daily on a multi-node Proxmox cluster.
The code is largely "vibe-coded" with Claude: I design, test and run it, the AI writes most of the code. Review it like you would any young project before trusting it with important data.

## License

[GNU AGPL-3.0](LICENSE). You may use, change and share it; if you offer a modified version as a service, you must share your changes too.

Third-party material and its origin is listed in [NOTICE](NOTICE).
