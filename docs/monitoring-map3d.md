# 3D network map

*Monitoring → Dashboards → 3D map* shows everything monitoring knows about the network in one view.

## What is on it

- **Networks** are horizontal planes, stacked from the lowest to the highest address. A network is the smallest of these that holds an address: a firewall interface seen by [network discovery](monitoring-subnets.md) (with its VLAN), a subnet rule, or a network of a monitoring proxy. Other addresses get their /24. Hosts known only by name sit on a separate plane at the bottom.
- **Hosts** sit on the plane of their address (for node hosts: the node's primary address), in the color of their worst open problem; green without problems, hollow when disabled.
- **Discovered devices** (grey, smaller) are addresses that network discovery saw in the last 7 days or that answered the last subnet scan, and that are not a host yet.
- **Clusters** float above their members and link to them; their colour is the worst open cluster problem.
- **Firewalls** stand to the left and link to the networks their interfaces serve; **monitoring proxies** stand to the right and link to the networks they check.

Discovered devices, proxies and firewalls are only shown to users who may see every host. Users limited to host groups see their own hosts and networks.

## Using it

- Drag to turn the map, scroll to zoom, click a dot for details and links to its latest data and problems.
- *Problems only* dims everything without an open problem; the search box highlights names and addresses.
- *Rotate* turns the map slowly, for a wall screen.

The map refreshes every 30 seconds. It is drawn in the browser without any 3D library, and is limited to 3000 dots.

API: `GET /api/v1/monitor/map3d` returns the layers, nodes and links.
