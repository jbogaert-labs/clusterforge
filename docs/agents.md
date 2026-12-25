# Agents

Every node runs a small `cf-agent`. This page covers installing it, how releases are signed, and which agents a server still accepts.

## Install on a node

A node needs 64-bit Linux with systemd (amd64 or arm64), or FreeBSD or TrueNAS, plus `curl` and root rights. On a minimal Debian, run `apt install curl` first; as root, leave out `sudo`.

Create an enrollment token in ClusterForge (Nodes → Install agent). The dialog shows the exact command for your server. To install with a script you got from GitHub instead of from your server (recommended when you want to check the release yourself):

```sh
curl -fsSLO https://github.com/jbogaert-labs/clusterforge/releases/download/vX.Y.Z/agent.sh
sudo sh agent.sh --server https://clusterforge.example --token cfe_...
```

That `agent.sh` has the public signing key and the version `vX.Y.Z` built in. It downloads the agent from **your** server and stops unless:

- the binary matches its `.sha256`, and
- `cf-agent.manifest` carries a valid minisign signature from that key, and lists this binary with the same sha256, and
- the manifest version is the pinned version.

Options:

| Option | Meaning |
| --- | --- |
| `--version V` | Install exactly version V, otherwise stop. Default: the version your server offers (or the release of the script). |
| `--pubkey RW...` | Require a signature with this key. Default: the key of your server (or of the release). |
| `--skip-signature` | Only check the sha256. Not recommended. |
| `--upgrade` | Update an enrolled agent; the enrollment stays. |
| `--allow-http` | Allow an `http://` server, only on a trusted network. |
| `--fingerprint sha256//...` | The server is ClusterForge's own HTTPS listener (port 8443) with its self-signed certificate. The script and the agent trust only the key with this pin. |

### HTTPS without a reverse proxy

ClusterForge listens for agents on HTTPS port 8443 (`CF_TLS_LISTEN`), with the same self-signed certificate as NATS. Its key pin is in the server log at start (`"pin":"sha256//..."`) and under Settings → Agent address. When you set the agent address to `https://<server>:8443`, the install command pins that key:

```sh
curl -fsSL -k --pinnedpubkey sha256//PIN https://192.0.2.10:8443/install/agent.sh \
  | sudo sh -s -- --server https://192.0.2.10:8443 --fingerprint sha256//PIN --token cfe_...
```

On a **new installation** this HTTPS address is the default: the one-line installer sets `CF_NATS_ADVERTISE` to the machine's address, so new nodes, Proxmox bootstraps and deployments enroll over HTTPS with the key pinned. Installations from before keep plain HTTP as their default until you set an HTTPS address here; port 8080 stays available for a reverse proxy. Moving ClusterForge onto its own cluster needs an HTTPS agent address, because the move sends the master key and the database; afterwards the agents switch to the cluster's HTTPS port once it answers with the same key, otherwise they stay on HTTP.

`-k` only skips the check against public authorities: curl still refuses any key other than the pinned one. Existing agents switch to the HTTPS address with *Switch agents* on the same page; that needs agent protocol 73 or newer, so update older agents first. Over plain `http://`, enrolment tokens and downloaded agents cross the network unprotected.

The signature is checked with `minisign` when it is installed, otherwise with `openssl` 3 (Debian 12+, Ubuntu 22.04+). On Debian 11, run `apt install minisign` first.

A server built without a signing key (your own build) offers unsigned agents. The script then says so and checks only the sha256, unless you passed `--pubkey`.

### Enrolling a node again

A general enrolment token (Nodes → Install agent) only enrols new nodes, or nodes without an active agent. To enrol a node again that still has an agent, for example after reinstalling the machine, create a token for that node: Nodes → the node → Install agent. A general token used with the host name of such a node is refused.

## Connections of the agent

The agent asks services on its node, such as a web application or a storage server, for their state, and closes the connection after the answer. The template *ClusterForge Linux-node* watches that it does: the rule *Agent has many connections open* (average) opens when the agent holds more than `{$AGENT.CONNECTIONS.MAX}` TCP connections (100) for five minutes. The alert names the addresses with the most of them, because the service there holds them open too and can run out of open files.

Restart the agent to close them at once (`systemctl restart cf-agent`), and update it: agents before 0.23.1 left connections open.

| Item | Value |
| --- | --- |
| `cf.agent.connections` | Number of TCP connections the agent has open |
| `cf.agent.connections[top]` | The three addresses with the most, such as `127.0.0.1:9000 980×` |

Both need an agent of 0.23.1 or newer.

## What the agent changes on a node

Installing the agent adds `/usr/local/bin/cf-agent`, its configuration in `/etc/clusterforge/`, its state in `/var/lib/clusterforge/` and the systemd unit `cf-agent.service`. After that the agent enrolls, reports measurements and runs what you start in the web interface.

On a **new installation** nothing else changes on a node by itself:

| What | Default | Where you change it |
| --- | --- | --- |
| Hardening baseline: sysctl, file permissions, SSH settings (root only with a key, MaxAuthTries, X11 off, modern ciphers) | Proposal: shown under Vulnerabilities → Baseline and Hardening; nothing is applied until you fix a finding yourself or switch the profile to automatic | Vulnerabilities → Baseline: set a profile (LXC, VM, Proxmox host or one cluster) to *Automatic*, *Proposal* or *Off* |
| Docker subnets: `default-address-pools` and a registry mirror in `/etc/docker/daemon.json`, bridges moved out of the 192.168 range | Plugin off; when on, proposal only | Settings → Plugins, then Docker → Subnets: *Switch to automatic* or *Back to proposals* |
| Security updates: rolling `apt` rounds for packages with a fixable CVE | Plugin off | Settings → Plugins |
| Firewall (`ufw`) on the nodes of a cluster that you roll out from a template | Managed: ClusterForge sets the rules the template needs, with a rollback timer. Other nodes stay as they are until you turn it on | Firewall, per node |

When a baseline profile is set to *Automatic*, the agents apply it within about five minutes and repair drift every hour. SSH changes come with a rollback timer and a check that the agent and port 22 still answer. `PermitRootLogin prohibit-password` is only set when root has an `authorized_keys`, so whoever logs in as root with a password is never locked out; switching off password logins altogether is a separate opt-in that needs a key for root or a user with a login shell.

Installations from before this default keep what they had (automatic baseline for LXC and VM, automatic Docker subnets, the same plugins on). Turn it off in the same places.

## Uninstall

Remove the agent from a node with the same script, as root:

```sh
sudo sh agent.sh --uninstall
```

Get `agent.sh` from your server (`https://<server>/install/agent.sh`) or from a release. It stops and removes `cf-agent.service` and `cf-agent-fault-clear.service`, `/usr/local/bin/cf-agent` and `/etc/clusterforge/` (with the enrolment).

What stays:

- `/var/lib/clusterforge/`: backups of files the agent changed (SSH, firewall, Docker), so you can still put them back by hand. Delete it when you no longer need it.
- The changes ClusterForge made: installed packages, firewall rules, hardening settings and apps keep running.
- The node in ClusterForge: delete it under Nodes, or enroll it again later.

## Signed releases

Each release ships `cf-agent.manifest` (version, protocol and the sha256 of every agent binary) and `cf-agent.manifest.minisig`, a [minisign](https://jedisct1.github.io/minisign/) signature. The public key is in the release notes and in `minisign.pub`. Check by hand:

```sh
minisign -Vm cf-agent.manifest -P RW...
sha256sum cf-agent-linux-amd64   # must match the line in cf-agent.manifest
```

The server checks the same signature at startup. If it does not match, the server logs an error and offers no agent updates. Set `CF_AGENT_PUBKEY` on the server to pin the key instead of trusting the `minisign.pub` that comes with the image.

### Signing your own builds

```sh
go run ./cmd/cf-release-sign keygen -out cf-agent-signing
```

Put the full contents of `cf-agent-signing.key` in the repository secret `CF_AGENT_SIGNING_KEY` (GitHub → Settings → Secrets and variables → Actions → New repository secret). A key made with `minisign -G` with a password also works; put the password in `CF_AGENT_SIGNING_PASSWORD`. Keep an offline copy of the key and delete the local file. CI then signs the agents in every image; a release tag fails without the secret. The private key never enters the repository or an image layer (BuildKit secret).

## Compatibility between agent and server

Every agent reports its protocol version. A server accepts agents from protocol **23** on (the first that can update itself from the web interface); `CF_AGENT_MIN_PROTOCOL` can raise that, never lower it.

An older agent is refused with **"update agent"**:

- enrolling returns HTTP 426 with `update agent: ...`, which the agent prints;
- a connected older agent stays visible under Nodes, but the server ignores its facts, metrics and journal and sends it no commands except the agent update; the event log shows "Update agent on ...".

Update such an agent once by hand:

```sh
curl -fsSL https://clusterforge.example/install/agent.sh | sudo sh -s -- --server https://clusterforge.example --upgrade
```

From protocol 23 on, Nodes → Update agents does it from the web interface, with a rollback to the previous agent when the new one does not reconnect within 3 minutes.
