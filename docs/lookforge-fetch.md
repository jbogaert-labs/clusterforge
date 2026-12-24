# LookForge fetch API

LookForge builds a theme from the look of an existing website. To do that it needs the static files of the site: HTML, CSS, JavaScript, images and fonts. With the plugin **LookForge fetch API** (off by default) LookForge fetches those files itself through ClusterForge, from directories that an administrator approved. Nothing runs a browser on your devices: the agent only reads files.

## How it works

1. An administrator approves a directory under **Publishing → LookForge**: a directory on a node, or a directory inside a container. Inside a container the directory must be on a volume or bind mount; the agent reads it on the host, not through the container.
2. LookForge gets an API key with only the scope `lookforge.fetch`.
3. LookForge lists the approved apps, starts a fetch and downloads the bundle (a zip file) when it is ready.

## Approving a directory

- **Find web directories** asks the agent of the node for likely web roots: the `root` of nginx and the `DocumentRoot` of Apache, directories under `/var/www`, and the volumes of running containers.
- **Check what is sent** lists what a fetch would contain and what is skipped, without approving anything.
- **Approve** stores the directory. Approving needs a successful listing, so a directory the agent cannot read is never approved. Every approval and withdrawal is in the audit log.

A directory must be an absolute path at least two levels deep, may not be a symbolic link and may not lie under system directories such as `/etc`, `/root`, `/proc` or `/var/lib/clusterforge`.

## What the agent sends

- Only these file types: `html`, `htm`, `css`, `js`, `mjs`, images (`png`, `jpg`, `jpeg`, `gif`, `webp`, `avif`, `svg`, `ico`, `bmp`), fonts (`woff`, `woff2`, `ttf`, `otf`, `eot`) and `webmanifest`.
- JSON only for `manifest.json`, `site.webmanifest` and files in a `locales/`, `i18n/` or `lang/` directory.
- Never: hidden files and directories, source maps (`.map`), symbolic links (they are not followed, also not halfway the path), and anything else.
- Limits: at most 2000 files, 5 MB per file and 50 MB per bundle, at most 16 directory levels deep. The agent sends the files in chunks; the server checks the SHA-256 of every file.

SVG files are sent as they are. LookForge must show them as images, never inline in its own pages.

## The API

All routes need `Authorization: Bearer <key>` with a key that has the scope `lookforge.fetch` (**Settings → API tokens → LookForge only**). That key can do nothing else.

| Route | Answer |
| --- | --- |
| `GET /api/v1/lookforge/apps` | `{"apps": [{"app_id", "name", "node_id", "node_name", "public_url"}]}` |
| `POST /api/v1/lookforge/apps/{app_id}/fetch` | `202` with the fetch: `fetch_id`, `status` |
| `GET /api/v1/lookforge/fetches/{fetch_id}` | the fetch: `status` (`queued`, `running`, `done`, `failed`), `files`, `skipped`, `bytes`, `error`, `expires_at` |
| `GET /api/v1/lookforge/fetches/{fetch_id}/bundle` | the zip file once the status is `done` |
| `DELETE /api/v1/lookforge/fetches/{fetch_id}` | `204`; the bundle is removed |

The zip holds the files under `site/` and a `clusterforge-manifest.json` with the app, the time of the fetch, every file with its size and SHA-256, and the skipped files with the reason.

A key only sees its own fetches. Errors answer `{"code": "...", "message": "..."}`:

| Code | Status | Meaning |
| --- | --- | --- |
| `invalid_key` | 401 | no key, an unknown key or an expired key |
| `missing_scope` | 403 | the key has no `lookforge.fetch` |
| `not_found` | 404 | unknown app or fetch |
| `fetch_running` | 409 | a fetch for this app is already running |
| `not_ready` | 409 | the bundle is not ready yet |
| `agent_outdated` | 409 | the agent of the node must be updated first |
| `rate_limited` | 429 | more than 10 fetches in the last hour for this key or this app, deleted fetches included (`Retry-After` is set) |

When the plugin is off, every route answers `404`.

## Retention and audit log

Every fetch is in the audit log with the app, the key, the number of files, the skipped files and the size. A bundle is removed after 24 hours, or earlier with `DELETE`. Withdrawing the approval of a directory removes its fetches too.

## Requirements

- The plugin **Publishing** and the plugin **LookForge fetch API** are on (**Settings → Plugins**).
- The agent of the node is up to date (**Nodes → Update agents**); older agents do not know the file requests and the page marks the directory with *Update the agent*.
