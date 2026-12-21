# Discovery per subnet

Discovery per subnet finds every device in a network range, not only the ones the firewall has seen. Add a rule under *Monitoring → Configuration → Subnets*; a monitoring proxy scans the range on the chosen interval.

## What a scan does

For each address in the subnet (minus the excluded ones) the proxy:

- sends a ping,
- tries the configured TCP ports (up to 32, for example `22, 80, 443`),
- optionally asks SNMP for the system group (name, description, object ID), with v2c or v3 credentials,
- looks up the reverse DNS name of every address that answers.

64 addresses are probed in parallel with a one-second timeout, so a `/24` takes a few seconds. A rule covers at most a `/22` (1024 addresses); use several rules for bigger networks.

The proxy is picked automatically: the one whose own networks contain the subnet, otherwise any live proxy. Set a proxy on the rule to force one (for example a proxy in an isolated VLAN).

## Found devices

*Devices* on a rule lists every address that ever answered, with what it answered on, its DNS and SNMP name, and when it was first and last seen. Addresses that did not answer in the last scan are marked as gone.

- **Add as host** turns a device into a monitored host: it gets the ping template, and the SNMP device template when SNMP answered. If a host with that address already exists, the device is linked to it instead.
- **Add as host automatically** does this for every new device. Hosts added this way get the tag `discovered=<rule name>`.
- **Disable after (days gone)** disables automatically added hosts that have not answered for that many days, and enables them again when they come back. `0` keeps them enabled.

SNMP credentials are stored like secret macros: the API and the page only show `******`, and saving the form without changing them keeps the stored value.

## Items

Use these built-in items on any host (for example on the ClusterForge host) to alarm on changes:

| Key | Value |
| --- | --- |
| `cf.subnet.new[<rule>,<hours>]` | Addresses the rule found for the first time in the last hours (empty rule: all rules) |
| `cf.subnet.up[<rule>]` | Addresses that answered in the last scan |

A trigger such as `last(/ClusterForge/cf.subnet.new[lan,1])>0` reports unknown devices on the network.

## Notes

- Scans come from the proxy's address. Allow ping, the chosen TCP ports and SNMP (UDP 161) from the ClusterForge nodes in the firewall.
- Every save, deletion and automatic host addition is in the event log.
