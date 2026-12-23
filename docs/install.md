# Installation

## One-line install

**Linux** (Debian, Ubuntu and other 64-bit distributions):

```sh
curl -fsSL https://docs.jbogaert.be/clusterforge/install.sh | bash
```

**Windows** (PowerShell, with Docker Desktop):

```powershell
irm https://docs.jbogaert.be/clusterforge/install.ps1 | iex
```

Run the same line again to **update**: your `.env` is never overwritten.

On a minimal Debian, run `apt install curl` first; as root, leave out `sudo` in the commands on this page.

## Requirements

Measured on a fresh install (Debian 13 LXC, at rest after setting up): ClusterForge uses about **480 MB RAM** after 10 minutes and about **670 MB** once it holds data, plus **1.1 GB disk** and the container images.

**Core only** (server, PostgreSQL, VictoriaMetrics, NATS; optional parts off):

|  | Minimum | Recommended |
| --- | --- | --- |
| CPU | 2 cores, x86-64 (amd64) or ARM64 | 2–4 cores |
| RAM | 1.5 GB | 2 GB |
| Disk | 10 GB free | 20 GB on SSD |

**With everything** (network scanner container, all plugins on, many nodes, 90 days of metrics):

|  | Minimum | Recommended |
| --- | --- | --- |
| CPU | 2 cores | 4 cores |
| RAM | 2 GB | 4 GB |
| Disk | 20 GB free | 40 GB on SSD (more if you keep metrics longer than 90 days) |

| Software and network | |
| --- | --- |
| Operating system | 64-bit Linux (Debian 12/13 or Ubuntu 24.04 LTS recommended), or Windows 10/11 with Docker Desktop (WSL 2) |
| Docker | Docker Engine with Docker Compose v2 (the Linux installer offers to install Docker) |
| Proxmox LXC | Unprivileged, with nesting and keyctl enabled |
| Ports | 8443 (web interface and agents over HTTPS, self-signed certificate), 8080 (web interface over plain HTTP, for a reverse proxy with TLS) and 4222 (agents) |

- **Windows:** Docker Desktop needs memory of its own: count on at least **4 GB** RAM in the PC (8 GB recommended).
- **ClusterForge as its own HA cluster** (3 nodes): per node about the same as above, plus 150–250 MB for PostgreSQL/Patroni.
- **AI plugins:** the model runs on your own Ollama machine, not on ClusterForge; its RAM/VRAM depends on the model (about 0.5 GB for qwen3:0.6b, 5–6 GB for 8B models).

The installers check CPU, RAM and free disk space against the core minimum (Windows: 4 GB RAM for Docker Desktop) and stop below it on a new install (`CF_SKIP_CHECKS=1` continues anyway; an update only warns); below the recommended values they only warn. Windows is fine to try ClusterForge; run it on Linux for real clusters: the network scanner and moving ClusterForge onto its own cluster need Linux.

## What the installer does

1. Checks the machine (CPU architecture and cores, RAM, free disk space).
2. **Linux:** installs Docker with the official script from [get.docker.com](https://get.docker.com) when it is missing, after asking you. **Windows:** offers `winget install -e --id Docker.DockerDesktop` when Docker Desktop is missing; start Docker Desktop afterwards and run the command again.
3. Checks that Docker runs and has Compose v2.
4. Downloads `compose.yaml` of the version it installs (the latest release, `CF_VERSION`, or the version your `.env` is pinned to) to `/opt/clusterforge` (Windows: `%USERPROFILE%\clusterforge`).
5. On a new install, writes `.env` with a random database password and master key (only readable by you). An existing `.env` is **never** overwritten.
6. On an update, backs up the database to `backups/` first (the five newest are kept).
7. Runs `docker compose pull` and `docker compose up -d`, waits until the server is healthy, offers to create the first admin account and shows the address.

### Options

Set these before the command, e.g. `curl -fsSL https://docs.jbogaert.be/clusterforge/install.sh | CF_BIND=127.0.0.1 bash`, or in PowerShell `$env:CF_LANGUAGE = 'nl'` first.

| Variable | Default | Meaning |
| --- | --- | --- |
| `CF_DIR` | `/opt/clusterforge` (Windows: `%USERPROFILE%\clusterforge`) | Install directory |
| `CF_BIND` | `0.0.0.0` (Windows: `127.0.0.1`) | Address of the web interface; `127.0.0.1` = only through a reverse proxy on the same machine |
| `CF_LANGUAGE` | `en` | Default interface language (`en` or `nl`) |
| `CF_VERSION` | `latest` | Image tag for a new install, e.g. `v0.22.0` (from the next release also `0.22.0`) |
| `NONINTERACTIVE` | — | `1` = ask nothing (installs Docker when it is missing; no admin account is created) |
| `CF_SKIP_CHECKS` | — | `1` = continue below the minimum requirements |

`CF_BIND`, `CF_LANGUAGE` and `CF_VERSION` only apply to a new install; change them later in `.env`.

## First login

The installer asks for a username and password for the first admin account. Skipped it? Run:

```sh
cd /opt/clusterforge && sudo docker compose exec server clusterforge-server admin create -username admin
```

Open `https://<this machine>:8443` and sign in. The browser warns about the self-signed certificate; compare its key with the one the installer printed. Plain HTTP on port 8080 is there for a reverse proxy. An admin account sets up two-factor authentication (an authenticator app) at its first sign-in.

### Locked out?

On the sign-in page, *Forgot your password or cannot sign in?* gives a recovery code. On the server, turn that code into a temporary password:

```sh
cd /opt/clusterforge && sudo docker compose exec server clusterforge-server user reset <recovery code>
```

When the sign-in page itself is not reachable, reset the account by name instead:

```sh
cd /opt/clusterforge && sudo docker compose exec server clusterforge-server user reset -user admin
```

The temporary password works once. At the next sign-in you choose a new password and set up two-factor authentication again. `clusterforge-server user list` shows the accounts.

!!! warning "Keep your master key"
    `CF_MASTER_KEY` in `.env` encrypts stored secrets (Proxmox token, Git tokens, ...). Keep a copy outside the machine. Without it, you have to enter those secrets again.

## Behind a reverse proxy

Point your reverse proxy (Nginx, Nginx Proxy Manager, Caddy, Traefik) at `http://<server>:8080` with TLS and WebSockets enabled, then set in `.env`:

```sh
CF_SECURE_COOKIES=true
CF_TRUST_PROXY_HEADERS=true   # only if the server is reachable through the proxy alone
CF_BIND=127.0.0.1             # when the proxy runs on the same machine
```

and run `docker compose up -d` in the install directory.

## Manual install with Docker Compose

```sh
sudo mkdir -p /opt/clusterforge && cd /opt/clusterforge
sudo curl -fsSLO https://raw.githubusercontent.com/jbogaert-labs/clusterforge/main/compose.yaml
sudo tee .env >/dev/null <<EOF
POSTGRES_PASSWORD=$(openssl rand -hex 32)
CF_MASTER_KEY=$(openssl rand -hex 32)
CF_BIND=0.0.0.0
CF_SECURE_COOKIES=false
EOF
sudo chmod 600 .env
sudo docker compose up -d
```

All settings are in [Configuration](configuration.md).

## Build from source

For development, or to run your own changes. `deploy/docker-compose.yml` builds the image on the machine itself:

```sh
git clone https://github.com/jbogaert-labs/clusterforge.git && cd clusterforge/deploy
cp .env.example .env   # and edit it
docker compose up -d --build
```

Building needs about 3 GB of memory.

## Uninstall

!!! danger "This deletes all data"
    The commands below delete the database, the metrics, the stored secrets and the images. Nothing can be recovered afterwards. Keep a copy of `.env` and a database backup (`backups/`) first if you may want them back.

On the server, as root:

```sh
cd /opt/clusterforge && sudo docker compose down -v --rmi all
cd / && sudo rm -rf /opt/clusterforge
```

`down -v --rmi all` stops the containers and removes them with their volumes, network and images. Docker itself stays installed.

On Windows (PowerShell): `cd $env:USERPROFILE\clusterforge; docker compose down -v --rmi all`, then delete that folder.

Remove the agents from your nodes as described in [Agents](agents.md#uninstall).

## Agents on your nodes

See [Agents](agents.md): install with a signed, pinned `agent.sh`.
