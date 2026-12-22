# Zone optimisation

The plugin **Zone optimisation** reads the security settings of your public DNS zone at its provider and proposes improvements, one item at a time. It never changes anything by itself: you read the proposal, the reason and the risk, and apply an item only when you agree. Every applied change can be reverted, and ClusterForge verifies it afterwards through public DNS and TLS, the way visitors see it, not through the provider's own API.

Cloudflare is the first provider. The plugin is built around a provider interface, so other DNS or CDN providers can be added later. It is off by default; turn it on under **Settings → Plugins**. The page is **Publishing → Zone optimisation**.

## Token

The plugin uses its own API token, separate from the token that publishing uses, and stores it encrypted with `CF_MASTER_KEY`.

Start with a **read-only** token, limited to the zone:

- Zone: Zone: Read
- Zone: Zone Settings: Read
- Zone: DNS: Read

With that token the page shows every item with its current value and the proposal; applying fails. When you decide to apply an item, add the write right for it (you can take it away again afterwards):

| Item | Right to apply |
| --- | --- |
| Minimum TLS version, SSL mode | Zone: Zone Settings: Edit |
| CAA, DMARC, DNSSEC | Zone: DNS: Edit |

## Items

| Item | Proposal | Risk |
| --- | --- | --- |
| Minimum TLS version | `1.2` when it is lower | Low: very old devices (Android 4.3 and older, Windows XP) can no longer connect. |
| SSL mode to the origin | `strict` (Full strict) | Medium. Only proposed after the certificate check below passes. |
| CAA | `issue` and `issuewild` for each allowed certificate authority (default `letsencrypt.org`) | Medium: other authorities can no longer issue. Existing CAA records stay; with Universal SSL, Cloudflare adds its own authorities. |
| DMARC | No mail in the zone (no MX, no SPF that allows a sender): `p=reject` with strict alignment. Otherwise `p=none`, optionally with a report mailbox. | Low. An existing record is never replaced; `p=none` is pointed out so you can raise it once the reports are clean. |
| DNSSEC | `active` | High: you must add the DS record at the registrar. A wrong DS record makes the domain unreachable for validating resolvers. |
| HSTS | shown only | Never changed. Browsers remember HSTS until `max-age` expires. |
| Always Use HTTPS | shown only | Never changed. |

### Certificate check before strict mode

In strict mode the provider refuses any origin certificate that is not valid. Before it proposes strict mode, ClusterForge connects to every NPM node on port 443 for every published name in the zone (at most 50) and checks that the certificate chains to a trusted root, matches the name and is valid for at least 7 more days. If any combination fails, the item is shown as *not possible yet* with the failing names and nodes.

## Applying, verifying and reverting

Applying reads the zone again first and only applies the proposal that was on screen. If the proposal changed in the meantime, the server refuses and the page refreshes. Each change is stored with its previous value and checked from the outside:

| Item | Verified by |
| --- | --- |
| Minimum TLS version | a TLS 1.2 handshake succeeds and a TLS 1.1 handshake is refused on the public address of a published name |
| SSL mode | an HTTPS request to up to 10 published names does not return 525 or 526 |
| CAA, DMARC | the records are visible through a public DNS-over-HTTPS resolver |
| DNSSEC | the parent zone publishes the DS record and the resolver validates the zone (AD flag) |

A check that fails stays *pending* for an hour (seven days for DNSSEC, which waits for the registrar) and is checked again every hour; after that it is *failed* and written to the event log as `zoneopt.verify_failed`.

**Revert** restores the previous value. For CAA and DMARC it removes only the records ClusterForge created. DNSSEC is only turned off once the registrar no longer publishes the DS record: remove it there first and wait for the TTL to expire, otherwise the domain becomes unreachable.

Settings, applied changes and reverts are in the event log as `zoneopt.settings_changed`, `zoneopt.applied` and `zoneopt.reverted`.

## Network

The server reads the zone through the provider's API and makes the public checks through `dns.google` and `cloudflare-dns.com` (DNS over HTTPS) and HTTPS to the published names, all on TCP 443. The certificate check connects to the NPM nodes on TCP 443.

## API

| Method | Path | Does |
| --- | --- | --- |
| GET | `/api/v1/zoneopt` | settings, the last read per item and the applied changes |
| PUT | `/api/v1/zoneopt/settings` | zone, `caa_issuers`, `dmarc_report`, `token` / `clear_token` (admin) |
| POST | `/api/v1/zoneopt/scan` | read the zone now; changes nothing (admin) |
| POST | `/api/v1/zoneopt/items/{key}/apply` | body `{proposed}`: apply one item (admin) |
| POST | `/api/v1/zoneopt/changes/{id}/revert` | revert a change (admin) |
| POST | `/api/v1/zoneopt/changes/{id}/verify` | check a change again (admin) |
