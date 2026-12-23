# Security policy

ClusterForge manages infrastructure with root access through its agents, so we take security reports seriously.

## Reporting a vulnerability

**Do not open a public issue for a security problem.**

Report it privately through GitHub: **Security → Report a vulnerability** on this repository (private vulnerability reporting). Include:

- the affected version (Settings → About & updates, or `clusterforge-server version`),
- what an attacker can do and what they need (network access, a viewer account, ...),
- steps to reproduce, and a proof of concept if you have one.

You get an acknowledgement within **7 days**. We aim to ship a fix for confirmed high and critical issues within **30 days**, and we credit you in the release notes unless you prefer otherwise.

## Audit status

The code has been through a separate AI-assisted security review, and its findings are tracked in the [changelog](CHANGELOG.md). No human third party has audited this project yet.

## Supported versions

Only the latest release receives security fixes before 1.0. After 1.0, the latest minor version of the current major version is supported.

## Scope

In scope: the server (`clusterforge-server`), the agent (`cf-agent`), the web interface, the install script and the container images published by this repository.

Out of scope: vulnerabilities in third-party software that ClusterForge installs or manages (report those upstream), and issues that need an already compromised admin account or root on a managed node.

## Hardening tips

- Put the web interface behind a reverse proxy with TLS and set `CF_SECURE_COOKIES=true`.
- Turn on two-factor authentication for every admin account.
- Keep `CF_MASTER_KEY` out of backups that leave your network unencrypted.
- Expose NATS (port 4222) only to the networks your agents live in.
