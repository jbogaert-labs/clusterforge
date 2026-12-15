"use client";

import { Suspense } from "react";
import { formatBytes, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { ago, OpnGate } from "@/components/opnsense/bits";
import { ItemTiles, type ItemSpec } from "@/components/opnsense/ItemTable";
import { Tile as Win } from "@/components/Tiles";
import { Badge, Card, PageHeader } from "@/components/ui";
import { useOpnGet, type OpnFirewall, type OpnSearch } from "@/lib/opnsense";
import { tr } from "@/lib/tr";

export default function OpnVpnPage() {
  return (
    <div className="space-y-6">
      <PageHeader title="VPN" description={tr("p.opnsense.vpn.wireguard_openvpn_en_ipsec_op")} />
      <Suspense>
        <OpnGate>
          {(c) => (
            <ItemTiles
              key={c.key}
              c={c}
              specs={specs}
              extra={(n) => (
                <>
                  <Win wide>
                    <WireGuardStatus n={n} />
                  </Win>
                  <Win>
                    <OpenVPNSessions n={n} />
                  </Win>
                  <Win>
                    <IPsecSessions n={n} />
                  </Win>
                </>
              )}
            />
          )}
        </OpnGate>
      </Suspense>
    </div>
  );
}

const specs: ItemSpec[] = [
  {
    title: tr("p.opnsense.vpn.wireguard_peers"),
    search: "wireguard/client/searchClient",
    base: "wireguard/client",
    x: tr("p.opnsense.vpn.client"),
    root: "client",
    what: "WireGuard-peer",
    name: "name",
    cols: [
      ["name", tr("common.naam")],
      ["tunneladdress", tr("p.opnsense.vpn.tunneladres")],
      ["serveraddress", tr("p.opnsense.vpn.endpoint")],
      ["keepalive", tr("p.opnsense.vpn.keepalive")],
    ],
    fields: () => [
      { key: "enabled", label: tr("common.aan"), kind: "check" },
      { key: "name", label: tr("common.naam") },
      { key: "pubkey", label: tr("p.opnsense.vpn.publieke_sleutel"), wide: true },
      { key: "psk", label: tr("p.opnsense.vpn.pre_shared_key"), hint: tr("p.opnsense.vpn.leeg_laten_om_hem_te"), wide: true },
      { key: "tunneladdress", label: tr("p.opnsense.vpn.toegelaten_adressen"), hint: tr("p.opnsense.vpn.bijvoorbeeld_10_10_10_2") },
      { key: "serveraddress", label: tr("p.opnsense.vpn.endpoint"), hint: tr("p.opnsense.vpn.alleen_als_de_firewall_zelf") },
      { key: "serverport", label: tr("p.opnsense.vpn.endpointpoort") },
      { key: "keepalive", label: tr("p.opnsense.vpn.keepalive_s") },
    ],
    defaults: { enabled: "1", keepalive: "25" },
  },
  {
    title: tr("p.opnsense.vpn.wireguard_instanties"),
    search: "wireguard/server/searchServer",
    base: "wireguard/server",
    x: tr("common.server"),
    root: "server",
    what: tr("p.opnsense.vpn.wireguard_instantie"),
    name: "name",
    noAdd: true,
    hint: tr("p.opnsense.vpn.een_nieuwe_instantie_maak_je"),
    cols: [
      ["name", tr("common.naam")],
      ["interface", tr("common.apparaat")],
      ["port", tr("common.poort")],
      ["tunneladdress", tr("p.opnsense.vpn.tunneladres")],
    ],
    fields: () => [
      { key: "enabled", label: tr("common.aan"), kind: "check" },
      { key: "name", label: tr("common.naam") },
      { key: "port", label: tr("p.opnsense.vpn.luisterpoort") },
      { key: "tunneladdress", label: tr("p.opnsense.vpn.tunneladres") },
      { key: "mtu", label: "MTU" },
      { key: "dns", label: "DNS" },
    ],
  },
  {
    title: tr("p.opnsense.vpn.openvpn_instanties"),
    search: "openvpn/instances/search",
    base: "openvpn/instances",
    x: "",
    root: "instance",
    what: tr("p.opnsense.vpn.openvpn_instantie"),
    name: "description",
    noAdd: true,
    hint: tr("p.opnsense.vpn.instanties_met_certificaten_maak_je"),
    cols: [
      ["description", tr("common.naam")],
      ["role", tr("common.rol")],
      ["dev_type", tr("common.soort")],
      ["proto", tr("common.protocol")],
      ["port", tr("common.poort")],
    ],
    fields: () => [
      { key: "enabled", label: tr("common.aan"), kind: "check" },
      { key: "description", label: tr("common.naam") },
      { key: "port", label: tr("common.poort") },
      { key: "server", label: tr("p.opnsense.vpn.tunnelnet_server") },
    ],
  },
];

type WGRow = {
  type: string;
  name?: string;
  ifname?: string;
  "public-key"?: string;
  endpoint?: string;
  "allowed-ips"?: string;
  "latest-handshake"?: number;
  "transfer-rx"?: number;
  "transfer-tx"?: number;
  "peer-status"?: string;
};

function WireGuardStatus({ n }: { n: OpnFirewall }) {
  const q = useOpnGet<{ rows: WGRow[] }>(n.node_id, "wireguard/service/show");
  const peers = (q.data?.rows ?? []).filter((r) => r.type === "peer");
  return (
    <Card title={tr("p.opnsense.vpn.wg_verbindingen") + (q.data ? ` · ${peers.filter((p) => p["peer-status"] === "online").length} online` : "")}>
      {q.isError ? (
        <p className="text-sm text-slate-500">{tr("p.opnsense.vpn.geen_wireguard_op_deze_firewall", { message: (q.error as Error).message })}</p>
      ) : peers.length === 0 ? (
        <p className="text-sm text-slate-500">{tr("p.opnsense.vpn.geen_peers")}</p>
      ) : (
        <div className="overflow-x-auto">
          <table className={tableClass}>
            <thead>
              <tr>
                <th className={thClass}>{tr("p.opnsense.vpn.peer")}</th>
                <th className={thClass}>{tr("p.opnsense.vpn.instantie")}</th>
                <th className={thClass}>{tr("p.opnsense.vpn.endpoint")}</th>
                <th className={thClass}>{tr("p.opnsense.vpn.laatste_handshake")}</th>
                <th className={thClass}>{tr("p.opnsense.vpn.in_uit")}</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
              {peers.map((p) => (
                <tr key={`${p.ifname}-${p["public-key"]}`}>
                  <td className={tdClass}>
                    <span className="inline-flex items-center gap-2">
                      {p.name || p["public-key"]?.slice(0, 10)}
                      <Badge tone={p["peer-status"] === "online" ? "green" : "slate"}>{p["peer-status"] ?? "?"}</Badge>
                    </span>
                  </td>
                  <td className={tdClass}>{p.ifname}</td>
                  <td className={`${tdClass} font-mono text-xs`}>{p.endpoint || "–"}</td>
                  <td className={tdClass}>{p["latest-handshake"] ? ago(p["latest-handshake"]) : tr("common.nooit")}</td>
                  <td className={tdClass}>
                    {formatBytes(p["transfer-rx"] ?? 0)} / {formatBytes(p["transfer-tx"] ?? 0)}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </Card>
  );
}

type OVPNSession = {
  description?: string;
  common_name?: string;
  real_address?: string;
  virtual_address?: string;
  connected_since?: string;
  status?: string;
};

function OpenVPNSessions({ n }: { n: OpnFirewall }) {
  const q = useOpnGet<OpnSearch<OVPNSession>>(n.node_id, "openvpn/service/searchSessions");
  const rows = q.data?.rows ?? [];
  return (
    <Card title={tr("p.opnsense.vpn.ovpn_sessies") + `${q.data ? ` · ${rows.length}` : ""}`}>
      {q.isError ? (
        <p className="text-sm text-slate-500">{tr("p.opnsense.vpn.geen_openvpn_op_deze_firewall")}</p>
      ) : rows.length === 0 ? (
        <p className="text-sm text-slate-500">{tr("p.opnsense.vpn.niemand_verbonden")}</p>
      ) : (
        <ul className="divide-y divide-slate-100 text-sm dark:divide-slate-800">
          {rows.map((r, i) => (
            <li key={i} className="py-1.5">
              <span className="font-medium">{r.common_name || r.description}</span>
              <span className="ml-2 font-mono text-xs text-slate-500">
                {r.real_address} → {r.virtual_address}
              </span>
              {r.connected_since && <span className="block text-xs text-slate-500">{tr("p.opnsense.vpn.sinds", { connected_since: r.connected_since })}</span>}
            </li>
          ))}
        </ul>
      )}
    </Card>
  );
}

type IPsecSA = { name?: string; "local-addrs"?: string; "remote-addrs"?: string; connected?: boolean; phase1desc?: string };

function IPsecSessions({ n }: { n: OpnFirewall }) {
  const q = useOpnGet<OpnSearch<IPsecSA>>(n.node_id, "ipsec/sessions/searchPhase1");
  const rows = q.data?.rows ?? [];
  return (
    <Card title={`IPsec: tunnels${q.data ? ` · ${rows.length}` : ""}`}>
      {q.isError ? (
        <p className="text-sm text-slate-500">{tr("p.opnsense.vpn.geen_ipsec_op_deze_firewall")}</p>
      ) : rows.length === 0 ? (
        <p className="text-sm text-slate-500">{tr("p.opnsense.vpn.geen_tunnels")}</p>
      ) : (
        <ul className="divide-y divide-slate-100 text-sm dark:divide-slate-800">
          {rows.map((r, i) => (
            <li key={i} className="flex items-center justify-between gap-2 py-1.5">
              <span>
                {r.phase1desc || r.name}
                <span className="ml-2 font-mono text-xs text-slate-500">
                  {r["local-addrs"]} ↔ {r["remote-addrs"]}
                </span>
              </span>
              <Badge tone={r.connected ? "green" : "red"}>{r.connected ? tr("p.opnsense.vpn.verbonden") : tr("common.niet_verbonden")}</Badge>
            </li>
          ))}
        </ul>
      )}
    </Card>
  );
}
