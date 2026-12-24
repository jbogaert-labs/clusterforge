# A website check for every publication

What ClusterForge publishes through Nginx Proxy Manager is what your visitors use. The monitoring watched the machines and the applications behind those sites, and nothing asked the sites themselves whether they answer, unless someone added a website check by hand for each of them. A site that was published later had none until someone thought of it.

With the plugin *A website check for every publication* on, every name that ClusterForge publishes gets a website check by itself, and the check follows the publication from then on. The plugin is experimental and off until you turn it on under *Settings → Plugins*. It needs the monitoring plugin and the plugin *Publication*, and a monitoring proxy that is alive (*Monitoring → Proxies*): the proxy is what asks the sites.

## What gets a check

Every name of a proxy host that ClusterForge manages: the ones it made and the ones you took over under *Publication → Proxy hosts*.

- A proxy host with several names gets a check for each name.
- A wildcard name, such as `*.example.com`, gets none: there is no single site to ask.
- A proxy host that ClusterForge does not manage gets none. Take it over, which changes nothing in NPM, or add a website check yourself with *Monitoring → Hosts → Add device*.
- A proxy host that is switched off in NPM gets its check once it is switched on.

## What the check is

A host in the monitoring, called after the site, with the template *ClusterForge website* and the tag `source: publication`. It is the host that *Add device* makes when you tick *Website*: you find it under *Monitoring → Hosts* and change it there like any host.

| Item | Value |
| --- | --- |
| `http.status[{$WEB.URL}]` | The HTTP code of the answer, every minute. Redirects are followed |
| `http.time[{$WEB.URL}]` | Seconds until the answer, every minute |
| `tls.cert.days[{$WEB.URL}]` | Days until the certificate that the site presents expires, every hour |

| Rule | Severity | When |
| --- | --- | --- |
| *Site unreachable* | High | No answer for five minutes |
| *Site returns an error* | Average | The last three answers had a code outside `{$WEB.STATUS.OK}` |
| *Site slow* | Warning | Every answer of the last five minutes took longer than `{$WEB.TIME.MAX}` seconds |
| *Certificate of the site expires* | Average | Fewer than `{$WEB.CERT.DAYS.MIN}` days left |

ClusterForge sets two macros on the host:

| Macro | Value |
| --- | --- |
| `{$WEB.URL}` | `https://<name>/` when the publication has a certificate, `http://<name>/` without. Over http the certificate item does not apply |
| `{$WEB.STATUS.OK}` | `200-399,401,403` when an access list of NPM stands before the publication. The check has no login and may come from an address the list does not allow, so 401 and 403 say that NPM answers and guards the site. Without an access list the host has no value of its own and the `200-399` of the template holds |

The other two macros keep the values of the template: `{$WEB.TIME.MAX}` is 5 seconds and `{$WEB.CERT.DAYS.MIN}` is 14 days. Set a macro on the host to change it for one site, or on the template for every website check.

A publication behind Authentik answers with a redirect to the login page. The check follows the redirect, so the code it gets is that of the login page.

A site that answers its front page with another code, such as an API that gives 404 on `/`, raises *Site returns an error*. Point `{$WEB.URL}` on the host at a page that answers, or add the code to `{$WEB.STATUS.OK}`.

The proxy asks the site from where it stands. A proxy inside your network resolves the name with the DNS of that network, so the check says that the site works from there.

## When a publication gets its check

- **Publications that already exist** get their check within two minutes after you turn the plugin on. The first minutes after that show which of your sites do not answer today: a publication whose target is gone raises its problem like any other site.
- **A new publication** gets its check within two minutes after it is on in NPM.
- **Without a monitoring proxy that is alive** no check is made: a check that nothing measures would only report its site as unreachable. The checks come once a proxy is back.

## The check follows the publication

| When | ClusterForge |
| --- | --- |
| the publication is switched off in NPM | switches the host of the check off. Its open problems close and its history stays |
| the publication is switched on again | switches the host on again |
| ClusterForge no longer publishes the name: the proxy host was removed through ClusterForge or released, or it lost the name | switches the host off, and on again when the name is published again |
| the publication gets or loses its certificate | changes `{$WEB.URL}` to https or http |
| the publication gets or loses its access list | adds `{$WEB.STATUS.OK}` with `200-399,401,403`, or removes it |

ClusterForge never removes a host. A check that is off keeps what it measured, and you remove the host yourself when the site is gone for good.

What ClusterForge knows about a publication comes from the last time it read NPM. A proxy host that ClusterForge manages and that NPM no longer lists, because someone removed it in NPM itself or because NPM lost its data, keeps its check as it is. The site does not answer then, and the check is what raises the alarm.

## What you decide stays

| When you | ClusterForge |
| --- | --- |
| remove the host of a check | makes no new one while the name stays published. A name that is no longer published is forgotten; published again later, it is a new publication and gets a check |
| switch the host off or on yourself | leaves it as you set it. It switches the host again only when the publication itself changes after that, and it switches a host on only when it was the one that switched it off |
| change `{$WEB.URL}`, for instance to the page that matters | keeps your address, also when the certificate comes or goes |
| set `{$WEB.STATUS.OK}` yourself | keeps your codes, also when the access list comes or goes |
| already had a website check for the site: a host whose `{$WEB.URL}` names it | makes no second one, also not when you remove yours later |
| turn the plugin off | removes nothing and switches nothing. The checks stay as they are, and new publications get none |
| turn the plugin on again | makes the checks of the publications that came in between, and follows the publications again |

When another host already has the name of the site, a node for instance, the check is called after the site with ` (site)` behind it: `nas.example.com (site)`.

## Many sites at once

When NPM itself goes down, or the connection through which the proxy reaches the sites, every site stops answering at the same moment. The monitoring groups a rule that fires on three hosts or more: one alert that counts the sites and names them instead of an alert per site, and one message when it is over. The number is *Group from (hosts)* under *Monitoring → Noise*.

## In the event log

The event log gets a line, by the system, when ClusterForge adds a check and when it switches one off or on: *Monitoring: website check added for a publication* and *Monitoring: website check of a publication switched off or on*.
