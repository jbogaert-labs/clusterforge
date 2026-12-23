# Configuration

Most settings live in the web interface (Settings). The server itself is configured with environment variables in `/opt/clusterforge/.env`; after a change run `docker compose up -d`. The full list with comments is in `.env.example`.

| Variable | Default | Meaning |
| --- | --- | --- |
| `POSTGRES_PASSWORD` | — (required) | Password of the bundled PostgreSQL |
| `CF_MASTER_KEY` | — | 64 hex characters (`openssl rand -hex 32`); encrypts stored secrets |
| `CF_IMAGE` | — | The image and tag that runs, e.g. `ghcr.io/jbogaert-labs/clusterforge-server:v0.22.0` |
| `CF_BIND` | `127.0.0.1` | Address of the web interface on the host |
| `CF_SECURE_COOKIES` | `true` | `false` only while testing without TLS. Requests over the built-in HTTPS listener always get secure cookies. |
| `CF_TLS_LISTEN` | `:8443` in `compose.yaml` | Built-in HTTPS listener for agents and the web interface, with the self-signed NATS certificate. Empty turns it off. Published on `CF_TLS_BIND` (default `CF_BIND`). |
| `CF_TRUST_PROXY_HEADERS` | `false` | Trust `X-Forwarded-For` from every client. Prefer `CF_TRUSTED_PROXIES`; the server warns at start when this is on without it. |
| `CF_TRUSTED_PROXIES` | — | Addresses or networks of your reverse proxies, comma-separated (`192.0.2.20, 10.0.5.0/24`). `X-Forwarded-For` then counts only on requests from these. |
| `CF_OIDC_ALLOW_HTTP` | `false` | Allow an `http://` SSO issuer on a host other than localhost. Keys and tokens then cross the network in clear text. |
| `CF_NATS_BIND` / `CF_NATS_ADVERTISE` | `0.0.0.0` / — | Where agents reach NATS (port 4222) |
| `CF_SESSION_TTL` / `CF_SESSION_MAX_AGE` | `12h` / `720h` | Session lifetime |
| `CF_TEST_WINDOW` | `sun 03:00-05:00` | Window for scheduled failover and backup tests |
| `CF_BACKUP_KEEP` / `CF_BACKUP_DIR` | `7` / `./backups` | Nightly database dumps with Docker Compose: how many stay (`0` makes none) and where |
| `CF_VM_RETENTION` | `90d` | How long metrics are kept |
| `CF_DEFAULT_LANGUAGE` | `en` | Default language of the web interface (`en`, `nl`) |
| `CF_RELEASES_URL` | — | Where to look for new releases (`https://github.com/jbogaert-labs/clusterforge`); empty = never |
| `CF_RELEASES_IMAGE` | — | Image of the releases, without tag |
| `CF_DOCS_URL` / `CF_COFFEE_URL` | — | Links on Settings → About & updates |
| `TZ` | `UTC` | Time zone of schedules |

`CF_RELEASES_URL`, `CF_RELEASES_IMAGE`, `CF_DOCS_URL` and `CF_COFFEE_URL` can also be set in Settings → About & updates; what you save there wins.

## Plugins

Settings → Plugins switches features on and off. A plugin that is off runs no background loops, its API answers `404 plugin_off` and it disappears from the menu. Its data stays, so switching it on again continues where it stopped.

## Language

Settings → Language: every user picks their own language; admins set the default for the installation and the login page.
