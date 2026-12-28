# Start order

After a power cut or a reboot of a Proxmox host, Proxmox starts the guests that have *Start at boot* on. Without a start order it starts them by number. An application can then come up before the database it needs, and keep failing until someone restarts it: the outage is over, but half of the services are not back.

Proxmox has a setting for this per guest (*Start/Shutdown order*), but someone has to work out the order and keep it right as guests come and go. ClusterForge already knows which service needs which. With the plugin *Start order* on, it works out the order per host from those dependencies, shows it next to what is set now, and writes it to Proxmox when you press a button. The plugin is experimental and off until you turn it on under *Settings → Plugins*.

## How Proxmox starts guests

The proposal relies on what Proxmox does with the setting:

- Only a guest with *Start at boot* on starts when its host boots.
- A guest with a lower order starts first. Guests with the same order start by number.
- A guest without an order starts after every guest that has one.
- After a guest Proxmox waits the *startup delay* of that guest before it starts the next one. Proxmox does not check whether a service in the guest is up: the delay is all the time the guest gets.
- The order only counts between guests on the same host.
- A guest under Proxmox HA is started by the HA manager, which does not look at the order.

## What ClusterForge proposes

Go to *Proxmox → Start order*. Per host the page lists the guests in the order they would start, with what is set now, the proposal, and the reason.

- **What others need starts first.** A guest that waits for nothing but that others wait for gets place 2, the guests that wait for it place 3, and so on. Place 1 is kept for the guests you put first yourself.
- **Dependencies.** The order follows *Services → Dependencies*: confirmed dependencies, and suggested ones, which the page marks as suggested. A dependency you set to ignore does not count. A service of a cluster runs on every node of that cluster, so a guest waits for the node of that cluster on its own host.
- **The wait.** A guest that others wait for gets the wait you set at the top of the page (30 seconds unless you change it, at most 600). Take the time your slowest database needs to start. A guest nobody waits for keeps the delay it has.
- **Guests that are not part of it.** A guest that waits for nothing on its host, and that nothing there waits for, keeps its setting. So does a guest that does not start at boot, and a guest under Proxmox HA.
- **The delay at shutdown** of a guest is never changed.

The page also says what an order cannot do:

- The guest that is needed runs on another host. Proxmox cannot enforce an order between hosts; hosts that boot at the same time start their guests independently.
- The guest that is needed is under Proxmox HA, or does not start at boot.
- Guests that need each other in a circle get the same place.

## Your own choices

Per guest, under *Your choice*:

- **Automatic**: the place follows from the dependencies.
- **First**: place 1, before every other guest, with the wait. Use it for what the dependencies do not know, such as a router, a firewall or a DNS server.
- **Leave alone**: ClusterForge never changes the setting of this guest. A guest that needs it cannot wait for it, and the page says so.

A guest that keeps its own setting keeps its own place too: one that has order 1 of its own starts together with the guests you put first.

## Applying

*Apply order* on a host starts a task with one step per guest that changes.

- Each step reads the setting the guest has in Proxmox at that moment, and changes only the place and, for a guest others wait for, the wait. What someone set in Proxmox in the meantime stays.
- No guest restarts. The order counts the next time the host boots.
- A guest that moved to another host since the proposal was made is not changed: the order was worked out for the host it was on. The other guests are still done, and the task says which guest was left out.
- A step that fails does not stop the others. *Try again* on the task only does what is left.

To undo a change: the task shows per guest what was set before (`startup: order=5 → order=4`). Set it back at the guest under *Options*, or in Proxmox.

ClusterForge never applies an order by itself. A new guest or a new dependency shows up on the page as a change until you apply it.

## What the API token needs

Reading the order needs nothing beyond what the connection already has. Changing it needs more than the role from the help of the connection page gives:

| Privilege | For | Why |
| --- | --- | --- |
| `VM.Config.Options` | every guest | The start order is an option of the guest |
| `Sys.Modify` on `/` | virtual machines | Proxmox asks it because the start order changes what the host does at boot |

On a Proxmox host, for the role `ClusterForge` from that help:

```
pveum role modify ClusterForge --append 1 --privs "VM.Config.Options Sys.Modify"
```

*Apply order* checks the privileges first and names the one that is missing. `Sys.Modify` is a broad privilege. To do without it, set *Leave alone* for the virtual machines and set their order in Proxmox yourself; containers only need `VM.Config.Options`.

## After an update

The first time, the page shows *not read yet* for a guest until ClusterForge has read its configuration again, within ten minutes of the update. Until then it proposes nothing for that guest, so a guest that already has an order in Proxmox does not get another one by mistake.

## Turning the plugin off

The page and its API disappear. What was applied stays in Proxmox, and your choices per guest stay stored for when you turn the plugin on again.

## API

Under `/api/v1`, with the plugin on:

| Call | What |
| --- | --- |
| `GET /startup-order` | The proposal per host, for every signed-in user |
| `PUT /startup-order/settings` | `{"delay_seconds": 45}`: the wait after a guest that others wait for (administrator) |
| `PUT /startup-order/guests/{connectionId}/{vmid}` | `{"pin": "first"}`, `"keep"` or `""` for automatic (administrator) |
| `POST /startup-order/apply` | `{"connection_id": "...", "host": "pve1"}`: starts the task and answers with it; `409` when nothing changes or the token lacks a privilege (administrator) |

Changing the wait, a choice for a guest and every applied order are in the event log.
