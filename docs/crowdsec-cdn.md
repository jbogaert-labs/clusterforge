# Blocking by real visitor address behind a CDN

When your sites are published through Cloudflare, every request reaches Nginx Proxy Manager (NPM) from an address of Cloudflare. The CrowdSec firewall bouncer on an NPM node then only sees those addresses, so it cannot block a single visitor without blocking Cloudflare as a whole. ClusterForge solves this on the HTTP level: nginx compares the **real** visitor address (taken from Cloudflare's header after `real_ip`) with the active CrowdSec bans and answers `403`.

## How it works

1. On every NPM node the agent adds one block to `/data/nginx/custom/http_top.conf`:

   ```nginx
   geo $cf_blocked {
       default 0;
       include /data/nginx/custom/cf-blocked*.geo;
   }
   ```

   The `include` uses a pattern, so nginx starts and serves every site even when the file is missing.

2. The agent writes the active bans to `cf-blocked.geo`. Bans from your own detections follow within about 2 minutes; large blocklists are written at most every 30 minutes.

3. A proxy host that has blocking turned on gets its own marked block in *Advanced*:

   ```nginx
   if ($cf_blocked) { return 403; }
   ```

The firewall bouncer stays in place for all traffic that does not come through the CDN.

## Safety rails

- Cloudflare, the exceptions under *CrowdSec → Settings*, the addresses of your own nodes and ranges that are too wide (shorter than /16 for IPv4 or /32 for IPv6) never go into the file. The same exceptions are kept in a CrowdSec allowlist, so imported blocklists respect them too (CrowdSec 1.6.6 or later).
- Every line is checked. An empty, missing or invalid list leaves the previous file in place.
- `nginx -t` always runs before a reload; when it fails, the previous file comes back.
- NPM is never restarted, only reloaded, and only when the file really changed.
- Turning a proxy host on is refused until every running NPM node has the `geo` block.

## Turning it on

1. *CrowdSec → Settings → Block by real visitor address → Turn on for the NPM nodes.* Wait until every NPM node shows *OK* (this needs agent protocol 76).
2. Open one proxy host under *Publication*, edit it and tick *Refuse visitors with a CrowdSec ban (403)*. Check the plan and run it.
3. When that host behaves as expected, use *Turn on for all publications*.

*Turn everything off now* empties the file on every NPM node at once: nobody is blocked anymore, and the proxy hosts keep working without any change.
