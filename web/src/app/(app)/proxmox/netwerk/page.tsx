"use client";

import { useSearchParams } from "next/navigation";
import { Suspense, useState } from "react";
import { askConfirm } from "@/components/Confirm";
import { Empty, QueryState, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { ActionMenu, DatacenterGate, TypedConfirm, useCallRunner } from "@/components/pve/bits";
import { Check, FormModal } from "@/components/pve/guest/common";
import { Tabs } from "@/components/Tabs";
import { Alert, Badge, Button, Card, Field, Input, PageHeader, Select } from "@/components/ui";
import { useIsAdmin } from "@/lib/inventory";
import { isGatewayAddress, usePveGet, type Datacenter, type NetIface, type SdnSubnet, type SdnVnet, type SdnZone } from "@/lib/pve";
import { tr } from "@/lib/tr";

// Netwerk van de Proxmox-hosts (fase 26 M6): bridges, bonds en VLAN's per
// host, en SDN (zones, VNets, subnets) voor het hele datacenter. Proxmox zet
// wijzigingen klaar; pas "Toepassen" maakt ze echt.

export default function NetworkPage() {
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("common.netwerk")}
        description={tr("p.proxmox.netwerk.bridges_bonds_en_vlan_s")}
      />
      <Suspense>
        <DatacenterGate>{(dc) => <NetworkView key={dc.id} dc={dc} />}</DatacenterGate>
      </Suspense>
    </div>
  );
}

type Tab = "ifaces" | "sdn";

function NetworkView({ dc }: { dc: Datacenter }) {
  const t = useSearchParams().get("tab");
  const [tab, setTab] = useState<Tab>(t === "sdn" ? "sdn" : "ifaces");
  const nodes = dc.hosts.map((h) => h.pve_node);
  const [node, setNode] = useState(nodes[0] ?? "");
  return (
    <div className="space-y-4">
      <Tabs
        value={tab}
        onChange={setTab}
        label={tr("common.netwerk")}
        tabs={[
          { key: "ifaces", label: tr("p.proxmox.netwerk.interfaces_per_host") },
          { key: "sdn", label: "SDN" },
        ]}
      />
      {tab === "ifaces" && (
        <>
          {nodes.length > 1 && (
            <Field label={tr("common.host")} htmlFor="nw-node">
              <Select id="nw-node" value={node} onChange={(e) => setNode(e.target.value)} className="max-w-xs">
                {nodes.map((n) => (
                  <option key={n}>{n}</option>
                ))}
              </Select>
            </Field>
          )}
          {node && <Interfaces key={node} dc={dc} node={node} />}
        </>
      )}
      {tab === "sdn" && <Sdn dc={dc} />}
    </div>
  );
}

const typeWord: Record<string, string> = { bridge: tr("common.bridge"), bond: tr("p.proxmox.netwerk.bond"), eth: tr("p.proxmox.netwerk.netwerkkaart"), vlan: "VLAN", OVSBridge: tr("p.proxmox.netwerk.ovs_bridge"), OVSBond: tr("p.proxmox.netwerk.ovs_bond"), OVSPort: tr("p.proxmox.netwerk.ovs_poort"), OVSIntPort: tr("p.proxmox.netwerk.ovs_intern"), alias: tr("p.proxmox.netwerk.alias"), unknown: tr("common.onbekend") };

function Interfaces({ dc, node }: { dc: Datacenter; node: string }) {
  const isAdmin = useIsAdmin();
  const q = usePveGet<NetIface[]>(dc.id, `/nodes/${node}/network`, { refetch: 30_000 });
  const { run, pending, banner } = useCallRunner(dc.id);
  const [dialog, setDialog] = useState<{ kind: "add"; type: string } | { kind: "edit"; i: NetIface } | { kind: "apply" } | null>(null);
  const close = () => setDialog(null);
  const list = [...(q.data ?? [])].sort((a, b) => order(a) - order(b) || a.iface.localeCompare(b.iface, undefined, { numeric: true }));

  const remove = async (i: NetIface) => {
    if (!(await askConfirm(tr("p.proxmox.netwerk.weghalen_dat_staat_klaar_tot", { iface: i.iface })))) return;
    void run({ method: "delete", path: `/nodes/${node}/network/${i.iface}` });
  };

  return (
    <div className="space-y-4">
      {banner}
      <Card
        title={
          <span className="flex flex-wrap items-center justify-between gap-2">
            <span>{tr("p.proxmox.netwerk.interfaces_van", { node })}</span>
            {isAdmin && (
              <span className="flex flex-wrap gap-2">
                <Button variant="secondary" disabled={pending} onClick={() => setDialog({ kind: "add", type: "bridge" })}>
                  {tr("common.bridge")}</Button>
                <Button variant="secondary" disabled={pending} onClick={() => setDialog({ kind: "add", type: "vlan" })}>
                  VLAN
                </Button>
                <Button variant="secondary" disabled={pending} onClick={() => setDialog({ kind: "add", type: "bond" })}>
                  {tr("p.proxmox.netwerk.bond")}</Button>
              </span>
            )}
          </span>
        }
      >
        <QueryState q={q}>
          {list.length === 0 ? (
            <Empty>{tr("p.proxmox.netwerk.geen_interfaces_gevonden")}</Empty>
          ) : (
            <div className="relative -mx-4 overflow-x-auto sm:mx-0">
              <table className={tableClass}>
                <thead>
                  <tr>
                    <th className={thClass}>{tr("common.naam")}</th>
                    <th className={thClass}>{tr("common.soort")}</th>
                    <th className={thClass}>{tr("common.adres")}</th>
                    <th className={thClass}>{tr("common.gateway")}</th>
                    <th className={thClass}>{tr("common.poorten")}</th>
                    <th className={thClass}>{tr("common.status")}</th>
                    <th className={`${thClass} relative`}>
                      <span className="sr-only">{tr("common.acties")}</span>
                    </th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                  {list.map((i) => (
                    <tr key={i.iface}>
                      <td className={tdClass}>
                        <span className="font-mono font-medium">{i.iface}</span>
                        {i.comments && <span className="block text-xs text-slate-500">{i.comments}</span>}
                      </td>
                      <td className={tdClass}>
                        {typeWord[i.type] ?? i.type}
                        {i.bridge_vlan_aware ? <span className="block text-xs text-slate-500">{tr("p.proxmox.netwerk.vlan_bewust")}</span> : null}
                        {i.type === "bond" && i.bond_mode ? <span className="block text-xs text-slate-500">{i.bond_mode}</span> : null}
                      </td>
                      <td className={tdClass + " font-mono text-xs"}>
                        {i.cidr ?? (i.method === "dhcp" ? "DHCP" : "–")}
                        {i.cidr6 && <span className="block">{i.cidr6}</span>}
                      </td>
                      <td className={tdClass + " font-mono text-xs"}>{i.gateway ?? "–"}</td>
                      <td className={tdClass + " font-mono text-xs"}>{i.bridge_ports || i.slaves || i["vlan-raw-device"] || "–"}</td>
                      <td className={tdClass}>
                        {i.active ? <Badge tone="green">{tr("common.actief_2")}</Badge> : <Badge tone="slate">{tr("common.niet_actief")}</Badge>}
                        {!i.autostart && i.type !== "eth" ? <span className="block text-xs text-slate-500">{tr("p.proxmox.netwerk.start_niet_vanzelf")}</span> : null}
                      </td>
                      <td className={tdClass + " text-right"}>
                        {isAdmin && i.type !== "eth" && i.type !== "unknown" && (
                          <ActionMenu
                            disabled={pending}
                            items={[
                              { label: tr("common.wijzigen"), onClick: () => setDialog({ kind: "edit", i }) },
                              { label: tr("common.weghalen"), onClick: () => void remove(i), danger: true },
                            ]}
                          />
                        )}
                        {isAdmin && i.type === "eth" && (
                          <ActionMenu disabled={pending} items={[{ label: tr("common.wijzigen"), onClick: () => setDialog({ kind: "edit", i }) }]} />
                        )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </QueryState>
        {isAdmin && (
          <div className="mt-4 flex flex-wrap items-center gap-2 border-t border-slate-100 pt-4 dark:border-slate-800">
            <Button disabled={pending} onClick={() => setDialog({ kind: "apply" })}>
              {tr("p.proxmox.netwerk.wijzigingen_toepassen")}</Button>
            <Button
              variant="secondary"
              disabled={pending}
              onClick={async () => {
                if (await askConfirm(tr("p.proxmox.netwerk.alle_klaargezette_netwerkwijzigingen_op", { node }))) void run({ method: "delete", path: `/nodes/${node}/network` });
              }}
            >
              {tr("p.proxmox.netwerk.klaargezette_wijzigingen_vergeten")}</Button>
            <span className="text-xs text-slate-500">{tr("p.proxmox.netwerk.wijzigingen_worden_pas_actief_na")}</span>
          </div>
        )}
      </Card>
      {dialog?.kind === "add" && <IfaceDialog node={node} type={dialog.type} existing={q.data ?? []} run={run} pending={pending} onClose={close} />}
      {dialog?.kind === "edit" && <IfaceDialog node={node} type={dialog.i.type} edit={dialog.i} existing={q.data ?? []} run={run} pending={pending} onClose={close} />}
      {dialog?.kind === "apply" && (
        <TypedConfirm
          title={tr("p.proxmox.netwerk.netwerk_van_toepassen", { node })}
          expect={node}
          confirmLabel={tr("common.toepassen")}
          pending={pending}
          onClose={close}
          onConfirm={(typed) => void run({ method: "set", path: `/nodes/${node}/network`, confirm: typed }).then((ok) => ok && close())}
        >
          <p className="text-sm">
            {tr("p.proxmox.netwerk.proxmox_herlaadt_het_netwerk_van", { node })}</p>
        </TypedConfirm>
      )}
    </div>
  );
}

const order = (i: NetIface) => ({ eth: 0, bond: 1, bridge: 2, vlan: 3 })[i.type] ?? 4;

type Runner = ReturnType<typeof useCallRunner>["run"];

function IfaceDialog({ node, type, edit, existing, run, pending, onClose }: { node: string; type: string; edit?: NetIface; existing: NetIface[]; run: Runner; pending: boolean; onClose: () => void }) {
  const nextName = (prefix: string) => {
    for (let n = 0; n < 4095; n++) if (!existing.some((e) => e.iface === `${prefix}${n}`)) return `${prefix}${n}`;
    return prefix;
  };
  const [name, setName] = useState(edit?.iface ?? (type === "bridge" ? nextName("vmbr") : type === "bond" ? nextName("bond") : ""));
  const [cidr, setCidr] = useState(edit?.cidr ?? "");
  const [gateway, setGateway] = useState(edit?.gateway ?? "");
  const [ports, setPorts] = useState(edit?.bridge_ports ?? edit?.slaves ?? "");
  const [vlanAware, setVlanAware] = useState(!!edit?.bridge_vlan_aware);
  const [bondMode, setBondMode] = useState(edit?.bond_mode ?? "active-backup");
  const [raw, setRaw] = useState(edit?.["vlan-raw-device"] ?? existing.find((e) => e.type === "bridge")?.iface ?? "");
  const [tag, setTag] = useState(edit?.["vlan-id"] ? String(edit["vlan-id"]) : "");
  const [mtu, setMtu] = useState(edit?.mtu ? String(edit.mtu) : "");
  const [autostart, setAutostart] = useState(edit ? !!edit.autostart : true);
  const [comments, setComments] = useState(edit?.comments ?? "");
  const vlanName = type === "vlan" && !edit ? (raw && tag ? `${raw}.${tag}` : "") : name;
  const iface = type === "vlan" ? vlanName : name;
  const otherGw = existing.find((e) => e.gateway && e.iface !== edit?.iface);

  const error =
    !edit && !/^[A-Za-z][A-Za-z0-9_.]{1,20}$/.test(iface)
      ? type === "vlan"
        ? tr("p.proxmox.netwerk.kies_de_onderliggende_interface_en")
        : tr("p.proxmox.netwerk.geef_een_naam_bijvoorbeeld_vmbr1")
      : !edit && existing.some((e) => e.iface === iface)
        ? tr("p.proxmox.netwerk.bestaat_al", { iface })
        : type === "bridge" && !/^vmbr\d{1,4}$/.test(iface)
          ? tr("p.proxmox.netwerk.een_bridge_heet_vmbrn_bijvoorbeeld")
          : type === "vlan" && !edit && !(Number(tag) >= 1 && Number(tag) <= 4094)
            ? tr("p.proxmox.netwerk.een_vlan_tag_ligt_tussen")
            : cidr && !/^\d{1,3}(\.\d{1,3}){3}\/\d{1,2}$/.test(cidr)
              ? tr("p.proxmox.netwerk.geef_het_adres_als_cidr")
              : isGatewayAddress(cidr)
                ? tr("p.proxmox.netwerk.adressen_1_tot_3_zijn")
                : gateway && !cidr
                  ? tr("p.proxmox.netwerk.een_gateway_heeft_een_adres")
                  : gateway && otherGw
                    ? tr("p.proxmox.netwerk.er_is_al_een_standaardgateway", { iface: otherGw.iface })
                    : mtu && !(Number(mtu) >= 576 && Number(mtu) <= 65520)
                      ? tr("p.proxmox.netwerk.mtu_ligt_tussen_576_en")
                      : type === "bond" && !ports.trim()
                        ? tr("p.proxmox.netwerk.een_bond_heeft_minstens_een")
                        : null;

  const submit = () => {
    const p: Record<string, string> = { type, autostart: autostart ? "1" : "0" };
    const del: string[] = [];
    const opt = (k: string, v: string) => {
      if (v) p[k] = v;
      else if (edit) del.push(k);
    };
    opt("cidr", cidr);
    opt("gateway", gateway);
    opt("mtu", mtu);
    opt("comments", comments);
    if (type === "bridge") {
      opt("bridge_ports", ports.trim());
      p.bridge_vlan_aware = vlanAware ? "1" : "0";
    }
    if (type === "bond") {
      p.slaves = ports.trim();
      p.bond_mode = bondMode;
    }
    if (type === "vlan" && !edit) {
      p["vlan-raw-device"] = raw;
      p["vlan-id"] = tag;
    }
    if (del.length) p.delete = del.join(",");
    const call = edit
      ? { method: "set" as const, path: `/nodes/${node}/network/${edit.iface}`, params: p }
      : { method: "create" as const, path: `/nodes/${node}/network`, params: { ...p, iface } };
    void run(call).then((ok) => ok && onClose());
  };

  const eths = existing.filter((e) => e.type === "eth" || e.type === "bond").map((e) => e.iface);
  return (
    <FormModal
      title={edit ? tr("common.f.wijzigen", { name: edit.iface }) : type === "bridge" ? tr("p.proxmox.netwerk.bridge_toevoegen") : type === "bond" ? tr("p.proxmox.netwerk.bond_toevoegen") : tr("p.proxmox.netwerk.vlan_toevoegen")}
      onClose={onClose}
      onSubmit={submit}
      submitLabel={tr("p.proxmox.netwerk.klaarzetten")}
      disabled={pending}
      error={error}
      wide
    >
      <div className="grid gap-3 sm:grid-cols-2">
        {type !== "vlan" || edit ? (
          <Field label={tr("common.naam")} htmlFor="if-n">
            <Input id="if-n" value={name} disabled={!!edit} onChange={(e) => setName(e.target.value)} className="font-mono" />
          </Field>
        ) : (
          <>
            <Field label={tr("p.proxmox.netwerk.op_interface")} htmlFor="if-raw">
              <Select id="if-raw" value={raw} onChange={(e) => setRaw(e.target.value)}>
                {existing
                  .filter((e) => ["bridge", "bond", "eth"].includes(e.type))
                  .map((e) => (
                    <option key={e.iface}>{e.iface}</option>
                  ))}
              </Select>
            </Field>
            <Field label={tr("p.proxmox.netwerk.vlan_tag")} htmlFor="if-tag" hint={vlanName ? tr("p.proxmox.netwerk.wordt", { vlanName }) : undefined}>
              <Input id="if-tag" inputMode="numeric" value={tag} onChange={(e) => setTag(e.target.value.replace(/\D/g, ""))} />
            </Field>
          </>
        )}
        {type === "bridge" && (
          <Field label={tr("common.poorten")} htmlFor="if-p" hint={tr("p.proxmox.netwerk.netwerkkaarten_of_bonds_met_spaties", { eths: eths.join(", ") || "geen" })}>
            <Input id="if-p" value={ports} onChange={(e) => setPorts(e.target.value)} className="font-mono" />
          </Field>
        )}
        {type === "bond" && (
          <>
            <Field label={tr("p.proxmox.netwerk.netwerkkaarten")} htmlFor="if-s" hint={tr("p.proxmox.netwerk.met_spaties_beschikbaar", { v: existing.filter((e) => e.type === "eth").map((e) => e.iface).join(", ") })}>
              <Input id="if-s" value={ports} onChange={(e) => setPorts(e.target.value)} className="font-mono" />
            </Field>
            <Field label={tr("common.modus")} htmlFor="if-bm">
              <Select id="if-bm" value={bondMode} onChange={(e) => setBondMode(e.target.value)}>
                <option value="active-backup">{tr("p.proxmox.netwerk.active_backup_werkt_op_elke")}</option>
                <option value="802.3ad">{tr("p.proxmox.netwerk.lacp_802_3ad_switch_moet")}</option>
                <option value="balance-alb">{tr("p.proxmox.netwerk.balance_alb")}</option>
                <option value="balance-tlb">{tr("p.proxmox.netwerk.balance_tlb")}</option>
                <option value="balance-rr">{tr("p.proxmox.netwerk.balance_rr")}</option>
                <option value="balance-xor">{tr("p.proxmox.netwerk.balance_xor")}</option>
                <option value="broadcast">{tr("p.proxmox.netwerk.broadcast")}</option>
              </Select>
            </Field>
          </>
        )}
        <Field label={tr("p.proxmox.netwerk.adres_cidr")} htmlFor="if-c" hint={tr("p.proxmox.netwerk.leeg_voor_een_bridge_alleen")}>
          <Input id="if-c" value={cidr} onChange={(e) => setCidr(e.target.value.trim())} className="font-mono" placeholder="192.0.2.11/24" />
        </Field>
        <Field label={tr("common.gateway")} htmlFor="if-g" hint={tr("p.proxmox.netwerk.alleen_op_de_interface_naar")}>
          <Input id="if-g" value={gateway} onChange={(e) => setGateway(e.target.value.trim())} className="font-mono" placeholder="192.0.2.1" />
        </Field>
        <Field label="MTU" htmlFor="if-m" hint={tr("p.proxmox.netwerk.leeg_is_1500")}>
          <Input id="if-m" inputMode="numeric" value={mtu} onChange={(e) => setMtu(e.target.value.replace(/\D/g, ""))} />
        </Field>
        <Field label={tr("common.opmerking")} htmlFor="if-cm">
          <Input id="if-cm" value={comments} onChange={(e) => setComments(e.target.value)} />
        </Field>
      </div>
      {type === "bridge" && (
        <Check id="if-va" checked={vlanAware} onChange={setVlanAware}>
          {tr("p.proxmox.netwerk.vlan_bewust_gasten_kiezen_zelf")}</Check>
      )}
      <Check id="if-as" checked={autostart} onChange={setAutostart}>
        {tr("p.proxmox.netwerk.vanzelf_starten_bij_opstarten")}</Check>
    </FormModal>
  );
}

function Sdn({ dc }: { dc: Datacenter }) {
  const isAdmin = useIsAdmin();
  const zones = usePveGet<SdnZone[]>(dc.id, "/cluster/sdn/zones", { refetch: 30_000 });
  const vnets = usePveGet<SdnVnet[]>(dc.id, "/cluster/sdn/vnets", { refetch: 30_000 });
  const { run, pending, banner } = useCallRunner(dc.id);
  const [dialog, setDialog] = useState<{ kind: "zone" } | { kind: "vnet" } | { kind: "subnet"; v: SdnVnet } | { kind: "apply" } | null>(null);
  const close = () => setDialog(null);
  const pendingChanges = [...(zones.data ?? []), ...(vnets.data ?? [])].some((x) => x.state && x.state !== "available");

  const remove = async (what: string, path: string) => {
    if (await askConfirm(tr("p.proxmox.netwerk.weghalen_gasten_die_dit_gebruiken", { what }))) void run({ method: "delete", path });
  };

  return (
    <div className="space-y-4">
      {banner}
      {pendingChanges && <Alert kind="info">{tr("p.proxmox.netwerk.er_staan_sdn_wijzigingen_klaar")}</Alert>}
      <Card
        title={
          <span className="flex items-center justify-between gap-2">
            <span>{tr("p.proxmox.netwerk.zones")}</span>
            {isAdmin && (
              <Button variant="secondary" disabled={pending} onClick={() => setDialog({ kind: "zone" })}>
                {tr("p.proxmox.netwerk.zone_toevoegen")}</Button>
            )}
          </span>
        }
      >
        <QueryState q={zones}>
          {(zones.data ?? []).length === 0 ? (
            <Empty>{tr("p.proxmox.netwerk.nog_geen_sdn_zones_een")}</Empty>
          ) : (
            <ul className="divide-y divide-slate-100 text-sm dark:divide-slate-800">
              {zones.data!.map((z) => (
                <li key={z.zone} className="flex flex-wrap items-center justify-between gap-2 py-2">
                  <span>
                    <span className="font-medium">{z.zone}</span> <span className="text-slate-500">{z.type}</span>
                    {z.bridge && <span className="text-slate-500"> {" "}{tr("p.proxmox.netwerk.op", { bridge: z.bridge })}</span>}
                    {z.state && z.state !== "available" && (
                      <span className="ml-2">
                        <Badge tone="amber">{z.state}</Badge>
                      </span>
                    )}
                  </span>
                  {isAdmin && (
                    <Button variant="secondary" disabled={pending} onClick={() => void remove(tr("p.proxmox.netwerk.zone", { zone: z.zone }), `/cluster/sdn/zones/${z.zone}`)}>
                      {tr("common.weghalen")}</Button>
                  )}
                </li>
              ))}
            </ul>
          )}
        </QueryState>
      </Card>

      <Card
        title={
          <span className="flex items-center justify-between gap-2">
            <span>{tr("p.proxmox.netwerk.vnets")}</span>
            {isAdmin && (
              <Button variant="secondary" disabled={pending || (zones.data ?? []).length === 0} onClick={() => setDialog({ kind: "vnet" })}>
                {tr("p.proxmox.netwerk.vnet_toevoegen")}</Button>
            )}
          </span>
        }
      >
        <QueryState q={vnets}>
          {(vnets.data ?? []).length === 0 ? (
            <Empty>{tr("p.proxmox.netwerk.nog_geen_vnets")}</Empty>
          ) : (
            <div className="relative -mx-4 overflow-x-auto sm:mx-0">
              <table className={tableClass}>
                <thead>
                  <tr>
                    <th className={thClass}>{tr("p.proxmox.netwerk.vnet")}</th>
                    <th className={thClass}>{tr("p.proxmox.netwerk.zone_2")}</th>
                    <th className={thClass}>{tr("common.tag")}</th>
                    <th className={thClass}>{tr("p.proxmox.netwerk.subnets")}</th>
                    <th className={`${thClass} relative`}>
                      <span className="sr-only">{tr("common.acties")}</span>
                    </th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                  {vnets.data!.map((v) => (
                    <tr key={v.vnet}>
                      <td className={tdClass}>
                        <span className="font-medium">{v.vnet}</span>
                        {v.alias && <span className="block text-xs text-slate-500">{v.alias}</span>}
                      </td>
                      <td className={tdClass}>{v.zone}</td>
                      <td className={tdClass}>{v.tag ?? "–"}</td>
                      <td className={tdClass}>
                        <Subnets dc={dc} vnet={v.vnet} />
                      </td>
                      <td className={tdClass + " text-right"}>
                        {isAdmin && (
                          <ActionMenu
                            disabled={pending}
                            items={[
                              { label: tr("p.proxmox.netwerk.subnet_toevoegen"), onClick: () => setDialog({ kind: "subnet", v }) },
                              { label: tr("common.weghalen"), onClick: () => void remove(tr("p.proxmox.netwerk.vnet_2", { vnet: v.vnet }), `/cluster/sdn/vnets/${v.vnet}`), danger: true },
                            ]}
                          />
                        )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </QueryState>
      </Card>
      {isAdmin && (
        <Button disabled={pending} onClick={() => setDialog({ kind: "apply" })}>
          {tr("p.proxmox.netwerk.sdn_toepassen")}</Button>
      )}
      {dialog?.kind === "zone" && <ZoneDialog taken={(zones.data ?? []).map((z) => z.zone)} nodes={dc.hosts.map((h) => h.pve_node)} run={run} pending={pending} onClose={close} />}
      {dialog?.kind === "vnet" && <VnetDialog zones={zones.data ?? []} taken={(vnets.data ?? []).map((v) => v.vnet)} run={run} pending={pending} onClose={close} />}
      {dialog?.kind === "subnet" && <SubnetDialog vnet={dialog.v} run={run} pending={pending} onClose={close} />}
      {dialog?.kind === "apply" && (
        <TypedConfirm
          title={tr("p.proxmox.netwerk.sdn_toepassen")}
          expect="sdn"
          confirmLabel={tr("common.toepassen")}
          pending={pending}
          onClose={close}
          onConfirm={(typed) => void run({ method: "set", path: "/cluster/sdn", confirm: typed }).then((ok) => ok && close())}
        >
          <p className="text-sm">{tr("p.proxmox.netwerk.elke_host_herlaadt_zijn_netwerk")}</p>
        </TypedConfirm>
      )}
    </div>
  );
}

function Subnets({ dc, vnet }: { dc: Datacenter; vnet: string }) {
  const q = usePveGet<SdnSubnet[]>(dc.id, `/cluster/sdn/vnets/${vnet}/subnets`, { refetch: 60_000 });
  if (!q.data?.length) return <span className="text-slate-500">–</span>;
  return (
    <ul className="font-mono text-xs">
      {q.data.map((s) => (
        <li key={s.subnet}>
          {s.cidr ?? s.subnet}
          {s.gateway ? ` via ${s.gateway}` : ""}
          {s.snat ? " (SNAT)" : ""}
        </li>
      ))}
    </ul>
  );
}

function ZoneDialog({ taken, nodes, run, pending, onClose }: { taken: string[]; nodes: string[]; run: Runner; pending: boolean; onClose: () => void }) {
  const [zone, setZone] = useState("");
  const [type, setType] = useState("vlan");
  const [bridge, setBridge] = useState("vmbr0");
  const [tag, setTag] = useState("");
  const error = !/^[a-z][a-z0-9]{0,7}$/.test(zone)
    ? tr("p.proxmox.netwerk.een_zonenaam_is_1_tot")
    : taken.includes(zone)
      ? tr("p.proxmox.netwerk.die_zone_bestaat_al")
      : type !== "simple" && !bridge
        ? tr("p.proxmox.netwerk.geef_de_bridge")
        : type === "qinq" && !(Number(tag) >= 1 && Number(tag) <= 4094)
          ? tr("p.proxmox.netwerk.geef_de_buitenste_vlan_tag")
          : null;
  const submit = () => {
    const p: Record<string, string> = { zone, type, nodes: nodes.join(",") };
    if (type !== "simple") p.bridge = bridge;
    if (type === "qinq") p.tag = tag;
    void run({ method: "create", path: "/cluster/sdn/zones", params: p }).then((ok) => ok && onClose());
  };
  return (
    <FormModal title={tr("p.proxmox.netwerk.zone_toevoegen")} onClose={onClose} onSubmit={submit} submitLabel={tr("p.proxmox.netwerk.klaarzetten")} disabled={pending} error={error}>
      <div className="grid gap-3 sm:grid-cols-2">
        <Field label={tr("common.naam")} htmlFor="z-n">
          <Input id="z-n" value={zone} onChange={(e) => setZone(e.target.value)} />
        </Field>
        <Field label={tr("common.soort")} htmlFor="z-t">
          <Select id="z-t" value={type} onChange={(e) => setType(e.target.value)}>
            <option value="vlan">{tr("p.proxmox.netwerk.vlan_tags_op_een_bestaande")}</option>
            <option value="simple">{tr("p.proxmox.netwerk.simple_los_netwerk_per_host")}</option>
            <option value="qinq">{tr("p.proxmox.netwerk.qinq")}</option>
          </Select>
        </Field>
        {type !== "simple" && (
          <Field label={tr("common.bridge")} htmlFor="z-b">
            <Input id="z-b" value={bridge} onChange={(e) => setBridge(e.target.value)} className="font-mono" />
          </Field>
        )}
        {type === "qinq" && (
          <Field label={tr("p.proxmox.netwerk.buitenste_tag")} htmlFor="z-tag">
            <Input id="z-tag" inputMode="numeric" value={tag} onChange={(e) => setTag(e.target.value.replace(/\D/g, ""))} />
          </Field>
        )}
      </div>
    </FormModal>
  );
}

function VnetDialog({ zones, taken, run, pending, onClose }: { zones: SdnZone[]; taken: string[]; run: Runner; pending: boolean; onClose: () => void }) {
  const [vnet, setVnet] = useState("");
  const [zone, setZone] = useState(zones[0]?.zone ?? "");
  const [tag, setTag] = useState("");
  const [alias, setAlias] = useState("");
  const z = zones.find((x) => x.zone === zone);
  const needsTag = z?.type === "vlan" || z?.type === "qinq" || z?.type === "vxlan";
  const error = !/^[a-z][a-z0-9]{0,7}$/.test(vnet)
    ? tr("p.proxmox.netwerk.een_vnet_naam_is_1")
    : taken.includes(vnet)
      ? tr("p.proxmox.netwerk.dat_vnet_bestaat_al")
      : needsTag && !(Number(tag) >= 1 && Number(tag) <= 16777215)
        ? tr("p.proxmox.netwerk.geef_de_vlan_tag_van")
        : null;
  const submit = () => {
    const p: Record<string, string> = { vnet, zone };
    if (needsTag) p.tag = tag;
    if (alias) p.alias = alias;
    void run({ method: "create", path: "/cluster/sdn/vnets", params: p }).then((ok) => ok && onClose());
  };
  return (
    <FormModal title={tr("p.proxmox.netwerk.vnet_toevoegen")} onClose={onClose} onSubmit={submit} submitLabel={tr("p.proxmox.netwerk.klaarzetten")} disabled={pending} error={error}>
      <div className="grid gap-3 sm:grid-cols-2">
        <Field label={tr("common.naam")} htmlFor="v-n" hint={tr("p.proxmox.netwerk.gasten_kiezen_dit_als_bridge")}>
          <Input id="v-n" value={vnet} onChange={(e) => setVnet(e.target.value)} />
        </Field>
        <Field label={tr("p.proxmox.netwerk.zone_2")} htmlFor="v-z">
          <Select id="v-z" value={zone} onChange={(e) => setZone(e.target.value)}>
            {zones.map((x) => (
              <option key={x.zone}>{x.zone}</option>
            ))}
          </Select>
        </Field>
        {needsTag && (
          <Field label={tr("p.proxmox.netwerk.vlan_tag")} htmlFor="v-t">
            <Input id="v-t" inputMode="numeric" value={tag} onChange={(e) => setTag(e.target.value.replace(/\D/g, ""))} />
          </Field>
        )}
        <Field label={tr("common.beschrijving")} htmlFor="v-a" hint={tr("p.proxmox.netwerk.bijvoorbeeld_zabbix_vlan")}>
          <Input id="v-a" value={alias} onChange={(e) => setAlias(e.target.value)} />
        </Field>
      </div>
    </FormModal>
  );
}

function SubnetDialog({ vnet, run, pending, onClose }: { vnet: SdnVnet; run: Runner; pending: boolean; onClose: () => void }) {
  const [cidr, setCidr] = useState("");
  const [gateway, setGateway] = useState("");
  const [snat, setSnat] = useState(false);
  const error = !/^\d{1,3}(\.\d{1,3}){3}\/\d{1,2}$/.test(cidr) ? tr("p.proxmox.netwerk.geef_het_subnet_als_cidr") : gateway && !/^\d{1,3}(\.\d{1,3}){3}$/.test(gateway) ? tr("p.proxmox.netwerk.de_gateway_is_een_ipv4") : null;
  const submit = () => {
    const p: Record<string, string> = { subnet: cidr, type: "subnet" };
    if (gateway) p.gateway = gateway;
    if (snat) p.snat = "1";
    void run({ method: "create", path: `/cluster/sdn/vnets/${vnet.vnet}/subnets`, params: p }).then((ok) => ok && onClose());
  };
  return (
    <FormModal title={tr("p.proxmox.netwerk.subnet_op", { vnet: vnet.vnet })} onClose={onClose} onSubmit={submit} submitLabel={tr("p.proxmox.netwerk.klaarzetten")} disabled={pending} error={error}>
      <div className="grid gap-3 sm:grid-cols-2">
        <Field label={tr("common.subnet")} htmlFor="s-c">
          <Input id="s-c" value={cidr} onChange={(e) => setCidr(e.target.value.trim())} className="font-mono" />
        </Field>
        <Field label={tr("common.gateway")} htmlFor="s-g" hint={tr("p.proxmox.netwerk.bij_een_vlan_zone_is")}>
          <Input id="s-g" value={gateway} onChange={(e) => setGateway(e.target.value.trim())} className="font-mono" />
        </Field>
      </div>
      <Check id="s-snat" checked={snat} onChange={setSnat}>
        {tr("p.proxmox.netwerk.snat_gasten_gaan_via_het")}</Check>
    </FormModal>
  );
}
