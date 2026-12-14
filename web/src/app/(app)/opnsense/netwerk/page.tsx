"use client";

import { Suspense } from "react";
import { ifaceOptions, ItemTiles, type ItemSpec } from "@/components/opnsense/ItemTable";
import { OpnGate } from "@/components/opnsense/bits";
import { PageHeader } from "@/components/ui";
import { tr } from "@/lib/tr";

export default function OpnNetworkPage() {
  return (
    <div className="space-y-6">
      <PageHeader title={tr("common.netwerk")} description={tr("p.opnsense.netwerk.virtuele_ip_s_carp_en")} />
      <Suspense>
        <OpnGate>{(c) => <ItemTiles key={c.key} c={c} specs={specs} />}</OpnGate>
      </Suspense>
    </div>
  );
}

const specs: ItemSpec[] = [
  {
    title: tr("p.opnsense.netwerk.virtuele_ip_s"),
    search: "interfaces/vip_settings/searchItem",
    base: "interfaces/vip_settings",
    x: tr("common.item"),
    root: "vip",
    what: "VIP",
    name: "subnet",
    toggle: false,
    hint: tr("p.opnsense.netwerk.een_carp_vip_verandert_op"),
    cols: [
      ["interface", tr("common.interface")],
      ["mode", tr("common.soort")],
      ["subnet", tr("common.adres")],
      ["subnet_bits", tr("p.opnsense.netwerk.bits")],
      ["vhid", "VHID"],
      ["descr", tr("common.omschrijving")],
    ],
    fields: (n, r) => [
      {
        key: "mode",
        label: tr("common.soort"),
        kind: "select",
        options: [
          ["carp", "CARP"],
          ["ipalias", tr("p.opnsense.netwerk.ip_alias")],
          ["proxyarp", tr("p.opnsense.netwerk.proxy_arp")],
          ["other", tr("p.opnsense.netwerk.anders")],
        ],
      },
      { key: "interface", label: tr("common.interface"), kind: "select", options: ifaceOptions(n, r?.interface) },
      { key: "subnet", label: tr("common.adres") },
      { key: "subnet_bits", label: tr("p.opnsense.netwerk.prefix_bits") },
      { key: "vhid", label: "VHID", hint: tr("p.opnsense.netwerk.uniek_per_netwerk_1_255") },
      { key: "advbase", label: tr("p.opnsense.netwerk.advertentie_interval_s") },
      { key: "advskew", label: tr("p.opnsense.netwerk.skew"), hint: tr("p.opnsense.netwerk.n0_op_de_master_de") },
      { key: "password", label: tr("p.opnsense.netwerk.wachtwoord_carp"), hint: tr("p.opnsense.netwerk.leeg_laten_om_het_te") },
      { key: "descr", label: tr("common.omschrijving"), wide: true },
    ],
    defaults: { mode: "carp", subnet_bits: "24", advbase: "1", advskew: "0" },
  },
  {
    title: tr("p.opnsense.netwerk.vlan_s"),
    search: "interfaces/vlan_settings/searchItem",
    base: "interfaces/vlan_settings",
    x: tr("common.item"),
    root: "vlan",
    what: "VLAN",
    name: "vlanif",
    toggle: false,
    cols: [
      ["vlanif", tr("common.apparaat")],
      ["if", tr("common.op_2")],
      ["tag", tr("p.opnsense.netwerk.tag")],
      ["pcp", tr("p.opnsense.netwerk.prioriteit")],
      ["descr", tr("common.omschrijving")],
    ],
    fields: () => [
      { key: "if", label: tr("p.opnsense.netwerk.fysieke_interface"), hint: tr("p.opnsense.netwerk.bijvoorbeeld_vtnet1") },
      { key: "tag", label: tr("p.opnsense.netwerk.tag"), hint: "1-4094" },
      { key: "pcp", label: tr("p.opnsense.netwerk.prioriteit_pcp") },
      { key: "descr", label: tr("common.omschrijving"), wide: true },
    ],
    defaults: { pcp: "0" },
  },
  {
    title: tr("p.opnsense.netwerk.gateways"),
    search: "routing/settings/searchGateway",
    base: "routing/settings",
    x: tr("common.gateway"),
    root: "gateway_item",
    what: "gateway",
    name: "name",
    cols: [
      ["name", tr("common.naam")],
      ["interface", tr("common.interface")],
      ["gateway", tr("common.adres")],
      ["monitor", tr("p.opnsense.netwerk.monitor")],
      ["defaultgw", tr("common.standaard_2")],
      ["descr", tr("common.omschrijving")],
    ],
    fields: (n, r) => [
      { key: "name", label: tr("common.naam") },
      { key: "interface", label: tr("common.interface"), kind: "select", options: ifaceOptions(n, r?.interface) },
      {
        key: "ipprotocol",
        label: tr("p.opnsense.netwerk.ip_versie"),
        kind: "select",
        options: [
          ["inet", tr("common.ipv4")],
          ["inet6", tr("common.ipv6")],
        ],
      },
      { key: "gateway", label: tr("common.adres"), hint: tr("p.opnsense.netwerk.leeg_of_dynamic_bij_dhcp") },
      { key: "monitor", label: tr("p.opnsense.netwerk.monitoradres"), hint: tr("p.opnsense.netwerk.bijvoorbeeld_1_1_1_1") },
      { key: "defaultgw", label: tr("p.opnsense.netwerk.standaardgateway"), kind: "check" },
      { key: "monitor_disable", label: tr("p.opnsense.netwerk.niet_monitoren"), kind: "check" },
      { key: "descr", label: tr("common.omschrijving"), wide: true },
    ],
    defaults: { ipprotocol: "inet" },
  },
  {
    title: tr("p.opnsense.netwerk.statische_routes"),
    search: "routes/routes/searchroute",
    base: "routes/routes",
    x: "route",
    root: "route",
    what: tr("p.opnsense.netwerk.statische_route"),
    name: "network",
    cols: [
      ["network", tr("common.netwerk")],
      ["gateway", tr("common.gateway")],
      ["descr", tr("common.omschrijving")],
    ],
    fields: () => [
      { key: "network", label: tr("common.netwerk"), hint: tr("p.opnsense.netwerk.bijvoorbeeld_10_20_0_0") },
      { key: "gateway", label: tr("common.gateway"), hint: tr("p.opnsense.netwerk.naam_van_de_gateway") },
      { key: "descr", label: tr("common.omschrijving"), wide: true },
    ],
  },
];
