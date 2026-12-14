"use client";

import { Suspense } from "react";
import { ifaceOptions, ItemTiles, type ItemSpec } from "@/components/opnsense/ItemTable";
import { OpnGate } from "@/components/opnsense/bits";
import { PageHeader } from "@/components/ui";
import { tr } from "@/lib/tr";

export default function OpnDhcpDnsPage() {
  return (
    <div className="space-y-6">
      <PageHeader title={tr("p.opnsense.dhcp_dns.dhcp_en_dns")} description={tr("p.opnsense.dhcp_dns.unbound_overrides_en_doorsturen_dns")} />
      <Suspense>
        <OpnGate>{(c) => <ItemTiles key={c.key} c={c} specs={specs} />}</OpnGate>
      </Suspense>
    </div>
  );
}

const specs: ItemSpec[] = [
  {
    title: tr("p.opnsense.dhcp_dns.unbound_host_overrides"),
    search: "unbound/settings/searchHostOverride",
    base: "unbound/settings",
    x: "HostOverride",
    root: "host",
    what: tr("p.opnsense.dhcp_dns.dns_override"),
    name: "hostname",
    cols: [
      ["hostname", tr("common.host")],
      ["domain", tr("p.opnsense.dhcp_dns.domein")],
      ["rr", tr("common.type")],
      ["server", tr("common.adres")],
      ["description", tr("common.omschrijving")],
    ],
    fields: () => [
      { key: "enabled", label: tr("common.aan"), kind: "check" },
      { key: "hostname", label: tr("common.host"), hint: tr("p.opnsense.dhcp_dns.voor_het_hele_domein") },
      { key: "domain", label: tr("p.opnsense.dhcp_dns.domein") },
      {
        key: "rr",
        label: tr("common.type"),
        kind: "select",
        options: [
          ["A", tr("p.opnsense.dhcp_dns.a_ipv4")],
          ["AAAA", tr("p.opnsense.dhcp_dns.aaaa_ipv6")],
          ["MX", "MX"],
        ],
      },
      { key: "server", label: tr("common.adres") },
      { key: "description", label: tr("common.omschrijving"), wide: true },
    ],
    defaults: { enabled: "1", rr: "A" },
  },
  {
    title: tr("p.opnsense.dhcp_dns.unbound_domein_overrides"),
    search: "unbound/settings/searchDomainOverride",
    base: "unbound/settings",
    x: "DomainOverride",
    root: "domain",
    what: tr("p.opnsense.dhcp_dns.domein_override"),
    name: "domain",
    cols: [
      ["domain", tr("p.opnsense.dhcp_dns.domein")],
      ["server", tr("common.server")],
      ["description", tr("common.omschrijving")],
    ],
    fields: () => [
      { key: "enabled", label: tr("common.aan"), kind: "check" },
      { key: "domain", label: tr("p.opnsense.dhcp_dns.domein") },
      { key: "server", label: tr("common.server"), hint: tr("p.opnsense.dhcp_dns.bijvoorbeeld_192_168_10_10") },
      { key: "description", label: tr("common.omschrijving"), wide: true },
    ],
    defaults: { enabled: "1" },
  },
  {
    title: tr("p.opnsense.dhcp_dns.kea_dhcpv4_subnets"),
    search: "kea/dhcpv4/searchSubnet",
    base: "kea/dhcpv4",
    x: tr("common.subnet"),
    root: "subnet4",
    what: tr("p.opnsense.dhcp_dns.kea_subnet"),
    name: "subnet",
    toggle: false,
    cols: [
      ["subnet", tr("common.subnet")],
      ["pools", tr("p.opnsense.dhcp_dns.bereik")],
      ["description", tr("common.omschrijving")],
    ],
    fields: () => [
      { key: "subnet", label: tr("common.subnet"), hint: tr("p.opnsense.dhcp_dns.zoals_192_168_20_0") },
      { key: "pools", label: tr("p.opnsense.dhcp_dns.bereik"), hint: tr("p.opnsense.dhcp_dns.zoals_192_168_20_100") },
      { key: "option_data_autocollect", label: tr("p.opnsense.dhcp_dns.router_en_dns_vanzelf"), kind: "check" },
      { key: "option_data.routers", label: tr("p.opnsense.dhcp_dns.router"), hint: tr("p.opnsense.dhcp_dns.alleen_als_vanzelf_uit_staat") },
      { key: "option_data.domain_name_servers", label: tr("common.dns_servers"), hint: tr("p.opnsense.dhcp_dns.met_komma_s") },
      { key: "description", label: tr("common.omschrijving"), wide: true },
    ],
    defaults: { option_data_autocollect: "1" },
    hint: tr("p.opnsense.dhcp_dns.vergeet_niet_kea_aan_te"),
  },
  {
    title: tr("p.opnsense.dhcp_dns.dnsmasq_dhcp_bereiken"),
    search: "dnsmasq/settings/searchRange",
    base: "dnsmasq/settings",
    x: tr("p.opnsense.dhcp_dns.range"),
    root: "range",
    what: tr("p.opnsense.dhcp_dns.dhcp_bereik"),
    name: "start_addr",
    toggle: false,
    cols: [
      ["interface", tr("common.interface")],
      ["start_addr", tr("common.van_2")],
      ["end_addr", tr("common.tot")],
      ["description", tr("common.omschrijving")],
    ],
    fields: (n, r) => [
      { key: "interface", label: tr("common.interface"), kind: "select", options: ifaceOptions(n, r?.interface) },
      { key: "start_addr", label: tr("common.van_2") },
      { key: "end_addr", label: tr("common.tot") },
      { key: "lease_time", label: tr("p.opnsense.dhcp_dns.leasetijd_s") },
      { key: "domain", label: tr("p.opnsense.dhcp_dns.domein") },
      { key: "description", label: tr("common.omschrijving"), wide: true },
    ],
  },
  {
    title: tr("p.opnsense.dhcp_dns.unbound_doorsturen_dns_over_tls"),
    search: "unbound/settings/searchForward",
    base: "unbound/settings",
    x: tr("p.opnsense.dhcp_dns.forward"),
    root: "dot",
    what: tr("p.opnsense.dhcp_dns.dns_doorsturing"),
    name: "server",
    cols: [
      ["type", tr("common.soort")],
      ["domain", tr("p.opnsense.dhcp_dns.domein")],
      ["server", tr("common.server")],
      ["port", tr("common.poort")],
      ["verify", tr("p.opnsense.dhcp_dns.tls_naam")],
    ],
    fields: () => [
      { key: "enabled", label: tr("common.aan"), kind: "check" },
      {
        key: "type",
        label: tr("common.soort"),
        kind: "select",
        options: [
          ["dot", tr("p.opnsense.dhcp_dns.dns_over_tls")],
          ["forward", tr("p.opnsense.dhcp_dns.gewoon_doorsturen")],
        ],
      },
      { key: "domain", label: tr("p.opnsense.dhcp_dns.domein"), hint: tr("p.opnsense.dhcp_dns.leeg_voor_alles") },
      { key: "server", label: tr("common.server"), hint: tr("p.opnsense.dhcp_dns.zoals_9_9_9_9") },
      { key: "port", label: tr("common.poort"), hint: tr("p.opnsense.dhcp_dns.n853_voor_tls") },
      { key: "verify", label: tr("p.opnsense.dhcp_dns.tls_naam"), hint: tr("p.opnsense.dhcp_dns.zoals_dns_quad9_net") },
      { key: "description", label: tr("common.omschrijving"), wide: true },
    ],
    defaults: { enabled: "1", type: "dot", port: "853" },
  },
  {
    title: tr("p.opnsense.dhcp_dns.kea_dhcpv4_reservaties"),
    search: "kea/dhcpv4/searchReservation",
    base: "kea/dhcpv4",
    x: tr("p.opnsense.dhcp_dns.reservation"),
    root: "reservation",
    what: tr("p.opnsense.dhcp_dns.dhcp_reservatie"),
    name: "hostname",
    toggle: false,
    cols: [
      ["subnet", tr("common.subnet")],
      ["ip_address", tr("common.adres")],
      ["hw_address", "MAC"],
      ["hostname", tr("common.host")],
      ["description", tr("common.omschrijving")],
    ],
    fields: () => [
      { key: "subnet", label: tr("p.opnsense.dhcp_dns.subnet_uuid_of_net"), hint: tr("p.opnsense.dhcp_dns.zoals_kea_het_subnet_kent") },
      { key: "ip_address", label: tr("common.adres") },
      { key: "hw_address", label: tr("p.opnsense.dhcp_dns.mac_adres") },
      { key: "hostname", label: tr("common.host") },
      { key: "description", label: tr("common.omschrijving"), wide: true },
    ],
  },
  {
    title: tr("p.opnsense.dhcp_dns.kea_leases"),
    search: "kea/leases4/search",
    base: "kea/leases4",
    x: "",
    root: "",
    what: "lease",
    name: "address",
    readonly: true,
    cols: [
      ["address", tr("common.adres")],
      ["hwaddr", "MAC"],
      ["hostname", tr("common.host")],
      ["if_descr", tr("common.interface")],
    ],
  },
  {
    title: tr("p.opnsense.dhcp_dns.dnsmasq_hosts"),
    search: "dnsmasq/settings/searchHost",
    base: "dnsmasq/settings",
    x: tr("common.host"),
    root: "host",
    what: tr("p.opnsense.dhcp_dns.dnsmasq_host"),
    name: "host",
    toggle: false,
    cols: [
      ["host", tr("common.host")],
      ["domain", tr("p.opnsense.dhcp_dns.domein")],
      ["ip", tr("common.adres")],
      ["hwaddr", "MAC"],
      ["descr", tr("common.omschrijving")],
    ],
    fields: () => [
      { key: "host", label: tr("common.host") },
      { key: "domain", label: tr("p.opnsense.dhcp_dns.domein") },
      { key: "ip", label: tr("common.adres") },
      { key: "hwaddr", label: tr("p.opnsense.dhcp_dns.mac_adres_voor_dhcp") },
      { key: "descr", label: tr("common.omschrijving"), wide: true },
    ],
  },
  {
    title: tr("p.opnsense.dhcp_dns.dnsmasq_leases"),
    search: "dnsmasq/leases/search",
    base: "dnsmasq/leases",
    x: "",
    root: "",
    what: "lease",
    name: "address",
    readonly: true,
    cols: [
      ["address", tr("common.adres")],
      ["hwaddr", "MAC"],
      ["hostname", tr("common.host")],
      ["if_descr", tr("common.interface")],
    ],
  },
];
