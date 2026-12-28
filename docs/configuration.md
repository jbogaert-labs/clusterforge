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

The list is in groups (monitoring, notifications, security and so on) and has a search box and filters for on, off, new and experimental. A plugin that needs another plugin switches it on along with itself, and switching off a plugin that others need switches those off as well; the question names every plugin that changes before anything happens.

A plugin that comes with an update is off. The list marks it as **New** and names the new plugins at the top, until someone switches the plugin on or off, an administrator chooses *Mark as seen*, or 60 days have passed.

## Language

Settings → Language: every user picks their own language; admins set the default for the installation and the login page.

## House style

Settings → House style (administrators): an accent colour, a logo and a background image for everyone, on the sign-in page too. Without a choice ClusterForge looks as it always did, also after an update.

- **Accent colour**: picked with the colour picker or typed as `#rrggbb`; the page shows it at once and *Save* keeps it. Text on a button becomes near black or white by its WCAG luminance (limit 0.179). Links, borders and focus rings get darker in light mode and lighter in dark mode until they have a contrast of at least 4.5:1, so any colour stays readable.
- **Logo**: in the top bar, the menu and on the sign-in page.
- **Background**: fills the screen; the content sits on a panel in the colour of the theme (90% opaque, 12 px blur) and the top bar is 82% opaque. A switch turns it off without losing the picture.
- **Uploads**: PNG, JPEG or WebP, up to 1 MB for the logo and 5 MB for the background. The server checks the type by the first bytes and refuses anything else, SVG included, because an SVG can carry script.
- Everything is stored in the database, so every node of a ClusterForge cluster shows the same and a backup includes it. Each part has its own button to go back to the default; every change is in the audit log.

Light, dark or as the system stays each user's own choice under Settings → Appearance.
