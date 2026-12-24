# Security

ClusterForge manages infrastructure with root access through its agents. These are the defaults and the steps that keep it safe.

## Reporting a vulnerability

Do not open a public issue. Report it privately on GitHub: **Security → Report a vulnerability** on [the repository](https://github.com/jbogaert-labs/clusterforge/security). The full policy (response times, supported versions, scope) is in [SECURITY.md](https://github.com/jbogaert-labs/clusterforge/blob/main/SECURITY.md).

## Ports and firewall

| Port | Service | Who needs it |
| --- | --- | --- |
| 8080/tcp | Web interface and API (plain HTTP) | Only your reverse proxy, or your own PC while you test |
| 4222/tcp | NATS with TLS, for the agents | Only the networks your agents live in |
| 8428/tcp | VictoriaMetrics (no login) | Nobody by default: bound to `127.0.0.1`; open it only to your Grafana (`CF_VM_BIND`) |

The installers bind the web interface to `0.0.0.0` on Linux (`127.0.0.1` on Windows). When a reverse proxy on the same machine serves ClusterForge, set `CF_BIND=127.0.0.1` in `.env` and run `docker compose up -d`.

### Proxmox hosts

The firewall plan of a Proxmox VE host opens the cluster ports of Proxmox (corosync on UDP 5404-5412, rpcbind on 111) only to the other members of the host's ClusterForge cluster. A host without a cluster keeps them open to the LAN, because closing them would break the Proxmox cluster, and the plan shows a warning. Put the hosts in their cluster group under **Proxmox → Hosts → Cluster group of the Proxmox hosts**: that creates a cluster of type *Proxmox hosts* and adds every Proxmox host that has an agent and no cluster yet. ClusterForge deploys nothing on that cluster and nothing runs on the hosts; only the firewall plans of the members change, and they are applied as usual. Install the agent on every member of a Proxmox cluster first: a host that ClusterForge does not know would be closed out of corosync.

## TLS and security headers

ClusterForge itself speaks plain HTTP on port 8080: put it behind a reverse proxy (Nginx Proxy Manager, Nginx, Caddy, Traefik) that terminates TLS, then set `CF_SECURE_COOKIES=true` (and `CF_TRUST_PROXY_HEADERS=true` when the server is only reachable through the proxy). Let the proxy add HSTS and the usual security headers; turn on WebSockets for the live views. Better than `CF_TRUST_PROXY_HEADERS=true` is `CF_TRUSTED_PROXIES=<address of the proxy>`: then a client that reaches port 8080 directly cannot choose the address that throttling and the audit log see.

Apps that ClusterForge deploys and that sit behind Nginx Proxy Manager (LabBeacon, LookForge, Vault-X and HomeCloud-X) keep a list of trusted proxies, so that they see the real visitor address. When Nginx Proxy Manager is set up under Publishing, ClusterForge keeps that list up to date: it adds the address of every NPM node and the shared address of the NPM cluster, and removes an address it added itself once that node is gone or has another address. An address you typed always stays. LabBeacon is filled even when its list is empty; the other apps only when the list already holds a value. The change is a new revision of the cluster that waits for Apply, so the plan shows it like any other change. Without a known NPM address nothing changes: an empty or unreadable list never widens access.

Sign-in throttling counts failed attempts per user name and address together: 10 within 15 minutes block that name from that address for 15 minutes. The name alone is blocked only after 50 failures from several addresses, and an address after 30 failures for any names. When no administrator can sign in, lift a block on the server with `clusterforge-server user unblock <name>` (or `<name|address>`, or `-ip <address>`).

## Accounts and secrets

- Every account signs in with a password and can (admins: should) use two-factor authentication. Setting it up asks for your password and ends your other sessions. Single sign-on through OIDC is an addition; the local login keeps working.
- A read-only account sees the state of everything, without secrets. Who has an account, who signs in from which address and which keys exist is for administrators: *What should I do*, the weekly report and the security page tell a read-only account only how many need attention, and *Publishing → Logins* is not shown.
- In Kubernetes a read-only account sees what the `view` role of Kubernetes shows: everything Kubernetes itself knows, without the values of Secrets. The YAML of an installed kind, such as a HelmChart, shows that account only the metadata. Environment variables and ConfigMaps are visible, as they are with `kubectl`, so keep passwords in a Secret.
- An open console of a Proxmox host, VM or container closes within 15 seconds after the session it was opened with ends, and when the account is disabled or is no longer an administrator.
- `.env` holds the database password and `CF_MASTER_KEY`, which encrypts stored secrets such as Proxmox and Git tokens, the key of the agent connection (NATS), the CA of the sender protocol and the passwords and SNMP secrets of the monitoring. Without it ClusterForge does not start on that database. The installers make it readable only by its owner. Keep a copy outside the machine, but never in an unencrypted backup that leaves your network.
- Agents are signed (minisign) and pinned to a version; the server refuses agents that are too old. See [Agents](agents.md).
- With the plugin *Buttons in the notification* on, a notification on ntfy carries buttons that work without signing in. Each button holds a signed key for one action on one problem, good for one use within 24 hours. Who can read the notification can press the button, so use a topic that only you can read. See [Buttons in the notification](monitoring-buttons.md).

## Monitoring proxies

Each monitoring proxy signs in to the server's NATS with its own key (an ed25519 nkey). The private key stays in the proxy's state directory (`CF_MON_STATE_DIR`, a volume); the server keeps the public key under **Monitoring → Proxies → Proxy keys**. With its key a proxy may only use its own subjects (`cf.mon.proxy.<name>.>`), so one proxy cannot take the checks or credentials meant for another, and you can revoke one proxy without touching the others.

Proxies from before had only the token that all proxies shared. After the update each one registers its own key once, with that token, and then uses the key. When every proxy shows an active key, turn the shared token off on the same page. From then on a new proxy appears there as *waiting for approval*; compare the key with the one in the proxy's log before you approve it.

A new installation has no shared token at all: its proxies enroll with the one-time code below. On an installation that had proxies before, the page says which alive proxies still use the token; when none do, turn it off. Turning it off deletes the token, so a copy of it is worth nothing, also if the token is turned on again later (that makes a new one).

A proxy has no access to the database. In the Docker Compose installation and on a ClusterForge HA cluster, ClusterForge leaves two files in the proxy's state directory: the certificate of its NATS (public, so the proxy can pin it) and, until the proxy there has an active key, a one-time enrollment code (`enroll.code`, readable only by the proxy's user, valid 24 hours, usable once). A new proxy uses that code to register its key and is active at once, without the shared token and without waiting for approval. The connection it uses for this may do nothing but hand in the code. On a HA cluster the monitoring unit writes the files just before the proxy starts (`clusterforge-server monproxy-bootstrap`); that step reads the database password from the root-only `base.env`, the proxy container does not get it. A proxy elsewhere, without such a code, waits for approval as above. A name that already has an active key only gets a new key with such a code, for instance after the proxy was installed again; the old key then stops working. A revoked key stays refused, also after you remove it from the list: delete `proxy.nk` in the state directory of that proxy to let it make a new one. At most five unknown keys from one address can wait for approval.

When a proxy does not answer, a check goes to another proxy only within the same network. A host with a proxy chosen by hand waits for that proxy.

SSH host keys of `ssh.run` targets are kept by the server, not by each proxy. The first key a proxy sees for a `host:port` is trusted and given to every proxy with each check, also after a restart or when another proxy takes over. A target that later shows a different key is refused, an event is logged, and the item stays in error until an administrator trusts the new key under **Monitoring → Proxies → SSH host keys**. An item can still pin its key with the `host_key` parameter.

Values sent with the sender protocol (`zabbix_sender`, port 10151 on a HA cluster) can come over TLS with a client certificate per host. Under **Monitoring → Hosts → Sender TLS** an administrator issues a certificate for a host; the key is shown once and not kept. The proxy only accepts a TLS connection with a certificate of the monitoring's own CA, and the server only takes values for the host the certificate was issued to. A revoked certificate is refused right away. With **Only accept values over TLS** a host refuses plain senders, also from its own address; an API token with the scope `monitor.send` still works. Each proxy with its own key gets its server certificate from the same CA and renews it a month before it ends; its private key stays on the proxy. Plain senders keep working for hosts that do not require TLS, so scripts can move one by one:

```
zabbix_sender -z <proxy> -p 10151 -s "<host>" -k <key> -o <value> \
  --tls-connect cert --tls-ca-file sender-ca.pem \
  --tls-cert-file <host>.crt --tls-key-file <host>.key
```

## No telemetry

ClusterForge sends nothing about your installation anywhere. See [Privacy](privacy.md) for every outgoing connection it can make.
