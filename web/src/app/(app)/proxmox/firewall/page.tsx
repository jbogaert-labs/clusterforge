"use client";

import { Suspense, useState } from "react";
import { askConfirm } from "@/components/Confirm";
import { Empty, QueryState, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { ActionMenu, DatacenterGate, TypedConfirm, useCallRunner } from "@/components/pve/bits";
import { Check, FormModal } from "@/components/pve/guest/common";
import { Alert, Badge, Button, Card, Field, Input, PageHeader, Select } from "@/components/ui";
import { useIsAdmin } from "@/lib/inventory";
import { guestLabel, usePveGet, type Datacenter, type FwAlias, type FwGroup, type FwIpset, type FwIpsetEntry, type FwOptions, type FwRule, type PveResource } from "@/lib/pve";
import { tr } from "@/lib/tr";

// De firewall van Proxmox zelf (fase 26 M6): op datacenter-, host- en
// gastniveau. Niet te verwarren met ufw op de nodes (fase 16, pagina
// Firewall onder Beveiliging).

export default function PveFirewallPage() {
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.proxmox.firewall.proxmox_firewall")}
        description={tr("p.proxmox.firewall.de_firewall_die_proxmox_op")}
      />
      <Suspense>
        <DatacenterGate>{(dc) => <FirewallView key={dc.id} dc={dc} />}</DatacenterGate>
      </Suspense>
    </div>
  );
}

function FirewallView({ dc }: { dc: Datacenter }) {
  const res = usePveGet<PveResource[]>(dc.id, "/cluster/resources", { params: { type: "vm" }, refetch: 60_000 });
  const [scope, setScope] = useState("/cluster");
  const guests = (res.data ?? []).filter((g) => !g.template).sort((a, b) => (a.vmid ?? 0) - (b.vmid ?? 0));
  const label =
    scope === "/cluster"
      ? tr("p.proxmox.firewall.het_datacenter")
      : scope.split("/").length === 3
        ? scope.split("/")[2]
        : (() => {
            const g = guests.find((x) => scope === `/nodes/${x.node}/${x.type}/${x.vmid}`);
            return g ? `${guestLabel(g.type as "qemu" | "lxc")} ${g.vmid} ${g.name ?? ""}` : scope;
          })();
  return (
    <div className="space-y-4">
      <Field label={tr("p.proxmox.firewall.firewall_van")} htmlFor="fw-scope">
        <Select id="fw-scope" value={scope} onChange={(e) => setScope(e.target.value)} className="max-w-md">
          <option value="/cluster">{tr("p.proxmox.firewall.datacenter_alle_hosts")}</option>
          <optgroup label={tr("common.host")}>
            {dc.hosts.map((h) => (
              <option key={h.pve_node} value={`/nodes/${h.pve_node}`}>
                {h.pve_node}
              </option>
            ))}
          </optgroup>
          <optgroup label={tr("common.gast")}>
            {guests.map((g) => (
              <option key={g.id} value={`/nodes/${g.node}/${g.type}/${g.vmid}`}>
                {guestLabel(g.type as "qemu" | "lxc")} {g.vmid} {g.name}
              </option>
            ))}
          </optgroup>
        </Select>
      </Field>
      <Scope key={scope} dc={dc} base={scope} label={label} />
    </div>
  );
}

const macros = ["SSH", "HTTP", "HTTPS", "DNS", tr("p.proxmox.firewall.ping"), "SMTP", "IMAP", "IMAPS", "NTP", "MySQL", "PostgreSQL", tr("p.proxmox.firewall.ceph"), "SMB", "NFS", "SNMP", tr("p.proxmox.firewall.web"), "BitTorrent", tr("common.zabbix")];

function Scope({ dc, base, label }: { dc: Datacenter; base: string; label: string }) {
  const isAdmin = useIsAdmin();
  const isDC = base === "/cluster";
  const isGuest = base.split("/").length > 3;
  const opts = usePveGet<FwOptions>(dc.id, `${base}/firewall/options`, { refetch: 30_000 });
  const rules = usePveGet<FwRule[]>(dc.id, `${base}/firewall/rules`, { refetch: 30_000 });
  const groups = usePveGet<FwGroup[]>(dc.id, "/cluster/firewall/groups", { refetch: 120_000 });
  const { run, pending, banner } = useCallRunner(dc.id);
  const [dialog, setDialog] = useState<{ kind: "rule"; r?: FwRule } | { kind: "enable" } | { kind: "options" } | null>(null);
  const close = () => setDialog(null);
  const enabled = !!opts.data?.enable;
  const list = [...(rules.data ?? [])].sort((a, b) => a.pos - b.pos);

  const toggle = async () => {
    if (!enabled && isDC) return setDialog({ kind: "enable" });
    if (enabled && !(await askConfirm(tr("p.proxmox.firewall.firewall_van_uitzetten_alle_regels", { label })))) return;
    void run({ method: "set", path: `${base}/firewall/options`, params: { enable: enabled ? "0" : "1" } });
  };
  const move = (r: FwRule, to: number) => void run({ method: "set", path: `${base}/firewall/rules/${r.pos}`, params: { moveto: String(to) } });
  const remove = async (r: FwRule) => {
    if (await askConfirm(tr("p.proxmox.firewall.regel_weghalen", { pos: r.pos, describe: describe(r) }))) void run({ method: "delete", path: `${base}/firewall/rules/${r.pos}` });
  };

  return (
    <div className="space-y-4">
      {banner}
      <Card
        title={
          <span className="flex items-center justify-between gap-2">
            <span>{tr("p.proxmox.firewall.firewall_van_2", { label })}</span>
            {isAdmin && opts.data && (
              <span className="flex gap-2">
                <Button variant="secondary" disabled={pending} onClick={() => setDialog({ kind: "options" })}>
                  {tr("common.opties")}</Button>
                <Button variant={enabled ? "secondary" : "primary"} disabled={pending} onClick={() => void toggle()}>
                  {enabled ? tr("common.uitzetten") : tr("common.aanzetten")}
                </Button>
              </span>
            )}
          </span>
        }
      >
        <QueryState q={opts}>
          <div className="flex flex-wrap gap-x-6 gap-y-2 text-sm">
            <span>
              {tr("p.proxmox.firewall.status")}{" "}<Badge tone={enabled ? "green" : "slate"}>{enabled ? tr("common.aan_2") : tr("common.uit")}</Badge>
            </span>
            {"policy_in" in (opts.data ?? {}) || isDC || isGuest ? (
              <>
                <span>
                  {tr("p.proxmox.firewall.binnenkomend_standaard")}{" "}<strong>{opts.data?.policy_in ?? "DROP"}</strong>
                </span>
                <span>
                  {tr("p.proxmox.firewall.uitgaand_standaard")}{" "}<strong>{opts.data?.policy_out ?? "ACCEPT"}</strong>
                </span>
              </>
            ) : null}
          </div>
          {isGuest && enabled && (
            <p className="mt-2 text-xs text-slate-500">{tr("p.proxmox.firewall.een_gastfirewall_werkt_alleen_op")}</p>
          )}
          {!isDC && enabled && <p className="mt-2 text-xs text-slate-500">{tr("p.proxmox.firewall.werkt_alleen_als_ook_de")}</p>}
        </QueryState>
      </Card>

      <Card
        title={
          <span className="flex items-center justify-between gap-2">
            <span>{tr("common.regels")}</span>
            {isAdmin && (
              <Button variant="secondary" disabled={pending} onClick={() => setDialog({ kind: "rule" })}>
                {tr("common.regel_toevoegen")}</Button>
            )}
          </span>
        }
      >
        <QueryState q={rules}>
          {list.length === 0 ? (
            <Empty>{tr("p.proxmox.firewall.geen_regels_alleen_de_standaard")}</Empty>
          ) : (
            <div className="relative -mx-4 overflow-x-auto sm:mx-0">
              <table className={tableClass}>
                <thead>
                  <tr>
                    <th className={thClass}>#</th>
                    <th className={thClass}>{tr("common.richting")}</th>
                    <th className={thClass}>{tr("common.actie")}</th>
                    <th className={thClass}>{tr("common.wat")}</th>
                    <th className={thClass}>{tr("common.van_2")}</th>
                    <th className={thClass}>{tr("common.naar")}</th>
                    <th className={thClass}>{tr("common.opmerking")}</th>
                    <th className={`${thClass} relative`}>
                      <span className="sr-only">{tr("common.acties")}</span>
                    </th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                  {list.map((r, i) => (
                    <tr key={r.pos} className={r.enable ? "" : "opacity-50"}>
                      <td className={tdClass + " tabular-nums"}>{r.pos}</td>
                      <td className={tdClass}>{r.type === "in" ? "in" : r.type === "out" ? tr("common.uit") : tr("p.proxmox.firewall.groep")}</td>
                      <td className={tdClass}>
                        <Badge tone={r.action === "ACCEPT" ? "green" : r.action === "DROP" || r.action === "REJECT" ? "red" : "blue"}>{r.action}</Badge>
                        {!r.enable && <span className="block text-xs text-slate-500">{tr("common.uit")}</span>}
                      </td>
                      <td className={tdClass + " font-mono text-xs"}>{what(r)}</td>
                      <td className={tdClass + " font-mono text-xs"}>{r.source ?? tr("p.proxmox.firewall.overal")}</td>
                      <td className={tdClass + " font-mono text-xs"}>
                        {r.dest ?? tr("p.proxmox.firewall.overal")}
                        {r.iface ? <span className="block text-slate-500">{tr("p.proxmox.firewall.op", { iface: r.iface })}</span> : null}
                      </td>
                      <td className={tdClass + " text-xs"}>{r.comment}</td>
                      <td className={tdClass + " text-right"}>
                        {isAdmin && (
                          <ActionMenu
                            disabled={pending}
                            items={[
                              { label: tr("common.wijzigen"), onClick: () => setDialog({ kind: "rule", r }) },
                              { label: r.enable ? tr("common.uitzetten") : tr("common.aanzetten"), onClick: () => void run({ method: "set", path: `${base}/firewall/rules/${r.pos}`, params: { enable: r.enable ? "0" : "1" } }) },
                              ...(i > 0 ? [{ label: tr("p.proxmox.firewall.omhoog"), onClick: () => move(r, list[i - 1].pos) }] : []),
                              ...(i < list.length - 1 ? [{ label: tr("p.proxmox.firewall.omlaag"), onClick: () => move(r, list[i + 1].pos + 1) }] : []),
                              { label: tr("common.weghalen"), onClick: () => void remove(r), danger: true },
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
        <p className="mt-3 text-xs text-slate-500">{tr("p.proxmox.firewall.proxmox_kijkt_de_regels_van")}</p>
      </Card>

      {(isDC || isGuest) && <AliasesAndSets dc={dc} base={base} isAdmin={isAdmin} run={run} pending={pending} />}

      {dialog?.kind === "rule" && <RuleDialog base={base} edit={dialog.r} groups={(groups.data ?? []).map((g) => g.group)} isGuest={isGuest} run={run} pending={pending} onClose={close} />}
      {dialog?.kind === "options" && opts.data && <OptionsDialog base={base} o={opts.data} isDC={isDC} isGuest={isGuest} run={run} pending={pending} onClose={close} />}
      {dialog?.kind === "enable" && (
        <TypedConfirm
          title={tr("p.proxmox.firewall.firewall_van_het_datacenter_aanzetten")}
          expect="firewall"
          confirmLabel={tr("common.aanzetten")}
          pending={pending}
          onClose={close}
          onConfirm={(typed) => void run({ method: "set", path: "/cluster/firewall/options", params: { enable: "1" }, confirm: typed }).then((ok) => ok && close())}
        >
          <p className="text-sm">
            {tr("p.proxmox.firewall.vanaf_nu_geldt_de_standaard")}{opts.data?.policy_in ?? "DROP"}{tr("p.proxmox.firewall.voor_binnenkomend_verkeer_op_alle")}</p>
        </TypedConfirm>
      )}
    </div>
  );
}

function what(r: FwRule) {
  if (r.type === "group") return tr("p.proxmox.firewall.groep_f", { v: r.action });
  if (r.macro) return r.macro;
  const port = r.dport ? `:${r.dport}` : "";
  return r.proto ? `${r.proto}${port}` : port ? tr("common.f.poort", { v: r.dport }) : tr("common.alles_2");
}

function describe(r: FwRule) {
  return `${r.type} ${r.action} ${what(r)}${r.source ? tr("p.proxmox.firewall.van", { source: r.source }) : ""}`;
}

type Runner = ReturnType<typeof useCallRunner>["run"];

function RuleDialog({ base, edit, groups, isGuest, run, pending, onClose }: { base: string; edit?: FwRule; groups: string[]; isGuest: boolean; run: Runner; pending: boolean; onClose: () => void }) {
  const [type, setType] = useState(edit?.type ?? "in");
  const [action, setAction] = useState(edit?.action ?? (type === "group" ? (groups[0] ?? "") : "ACCEPT"));
  const [mode, setMode] = useState<"macro" | "port">(edit?.macro ? "macro" : edit ? "port" : "macro");
  const [macro, setMacro] = useState(edit?.macro ?? "SSH");
  const [proto, setProto] = useState(edit?.proto ?? "tcp");
  const [dport, setDport] = useState(edit?.dport ?? "");
  const [source, setSource] = useState(edit?.source ?? "");
  const [dest, setDest] = useState(edit?.dest ?? "");
  const [iface, setIface] = useState(edit?.iface ?? "");
  const [comment, setComment] = useState(edit?.comment ?? "");
  const [enable, setEnable] = useState(edit ? !!edit.enable : true);
  const [log, setLog] = useState(edit?.log && edit.log !== "nolog" ? edit.log : "");
  const isGroup = type === "group";
  const addr = /^[!+]?[A-Za-z0-9_.:/,-]*$/;
  const error =
    isGroup && !action
      ? tr("p.proxmox.firewall.er_zijn_nog_geen_beveiligingsgroepen")
      : !isGroup && mode === "port" && dport && !/^[0-9:,]+$/.test(dport)
        ? tr("p.proxmox.firewall.poorten_zijn_getallen_met_voor")
        : !addr.test(source) || !addr.test(dest)
          ? tr("p.proxmox.firewall.van_en_naar_zijn_een")
          : null;

  const submit = () => {
    const p: Record<string, string> = { type, action, enable: enable ? "1" : "0" };
    const del: string[] = [];
    const opt = (k: string, v: string) => {
      if (v) p[k] = v;
      else if (edit && (edit as Record<string, unknown>)[k] !== undefined) del.push(k);
    };
    if (!isGroup) {
      if (mode === "macro") {
        p.macro = macro;
        if (edit?.proto) del.push("proto");
        if (edit?.dport) del.push("dport");
      } else {
        opt("proto", proto);
        opt("dport", dport);
        if (edit?.macro) del.push("macro");
      }
      opt("source", source);
      opt("dest", dest);
      opt("log", log);
    }
    opt("iface", iface);
    opt("comment", comment);
    if (del.length) p.delete = del.join(",");
    const call = edit ? { method: "set" as const, path: `${base}/firewall/rules/${edit.pos}`, params: p } : { method: "create" as const, path: `${base}/firewall/rules`, params: p };
    void run(call).then((ok) => ok && onClose());
  };

  return (
    <FormModal title={edit ? tr("p.proxmox.firewall.regel_wijzigen", { pos: edit.pos }) : tr("common.regel_toevoegen")} onClose={onClose} onSubmit={submit} submitLabel={tr("common.opslaan")} disabled={pending} error={error} wide>
      <div className="grid gap-3 sm:grid-cols-3">
        <Field label={tr("common.richting")} htmlFor="fr-t">
          <Select id="fr-t" value={type} onChange={(e) => (setType(e.target.value), setAction(e.target.value === "group" ? (groups[0] ?? "") : "ACCEPT"))}>
            <option value="in">{tr("p.proxmox.firewall.binnenkomend")}</option>
            <option value="out">{tr("common.uitgaand")}</option>
            {groups.length > 0 && <option value="group">{tr("p.proxmox.firewall.beveiligingsgroep")}</option>}
          </Select>
        </Field>
        <Field label={isGroup ? tr("common.groep") : tr("common.actie")} htmlFor="fr-a">
          <Select id="fr-a" value={action} onChange={(e) => setAction(e.target.value)}>
            {isGroup ? (
              groups.map((g) => <option key={g}>{g}</option>)
            ) : (
              <>
                <option value="ACCEPT">{tr("p.proxmox.firewall.toelaten")}</option>
                <option value="DROP">{tr("common.weggooien")}</option>
                <option value="REJECT">{tr("p.proxmox.firewall.weigeren")}</option>
              </>
            )}
          </Select>
        </Field>
        {!isGroup && (
          <Field label={tr("common.wat")} htmlFor="fr-m">
            <Select id="fr-m" value={mode} onChange={(e) => setMode(e.target.value as "macro" | "port")}>
              <option value="macro">{tr("common.dienst")}</option>
              <option value="port">{tr("p.proxmox.firewall.protocol_en_poort")}</option>
            </Select>
          </Field>
        )}
        {!isGroup && mode === "macro" && (
          <Field label={tr("common.dienst")} htmlFor="fr-mc">
            <Select id="fr-mc" value={macro} onChange={(e) => setMacro(e.target.value)}>
              {(macros.includes(macro) ? macros : [macro, ...macros]).map((m) => (
                <option key={m}>{m}</option>
              ))}
            </Select>
          </Field>
        )}
        {!isGroup && mode === "port" && (
          <>
            <Field label={tr("common.protocol")} htmlFor="fr-p">
              <Select id="fr-p" value={proto} onChange={(e) => setProto(e.target.value)}>
                <option value="tcp">{tr("p.proxmox.firewall.tcp")}</option>
                <option value="udp">{tr("p.proxmox.firewall.udp")}</option>
                <option value="icmp">{tr("p.proxmox.firewall.icmp")}</option>
                <option value="">{tr("common.alle")}</option>
              </Select>
            </Field>
            <Field label={tr("common.poort")} htmlFor="fr-dp">
              <Input id="fr-dp" value={dport} onChange={(e) => setDport(e.target.value.trim())} placeholder={tr("p.proxmox.firewall.poort_voorbeeld")} />
            </Field>
          </>
        )}
        {!isGroup && (
          <>
            <Field label={tr("common.van_2")} htmlFor="fr-s" hint={tr("p.proxmox.firewall.leeg_is_overal")}>
              <Input id="fr-s" value={source} onChange={(e) => setSource(e.target.value.trim())} className="font-mono" placeholder="192.0.2.0/24" />
            </Field>
            <Field label={tr("common.naar")} htmlFor="fr-d" hint={tr("p.proxmox.firewall.leeg_is_overal")}>
              <Input id="fr-d" value={dest} onChange={(e) => setDest(e.target.value.trim())} className="font-mono" />
            </Field>
          </>
        )}
        <Field label={tr("common.interface")} htmlFor="fr-i" hint={isGuest ? tr("p.proxmox.firewall.bijvoorbeeld_net0_leeg_is_alle") : tr("p.proxmox.firewall.leeg_is_alle")}>
          <Input id="fr-i" value={iface} onChange={(e) => setIface(e.target.value.trim())} className="font-mono" />
        </Field>
        {!isGroup && (
          <Field label={tr("p.proxmox.firewall.loggen")} htmlFor="fr-l">
            <Select id="fr-l" value={log} onChange={(e) => setLog(e.target.value)}>
              <option value="">{tr("p.proxmox.firewall.nee")}</option>
              <option value="info">{tr("p.proxmox.firewall.ja_info")}</option>
              <option value="warning">{tr("p.proxmox.firewall.ja_warning")}</option>
            </Select>
          </Field>
        )}
      </div>
      <Field label={tr("common.opmerking")} htmlFor="fr-c">
        <Input id="fr-c" value={comment} onChange={(e) => setComment(e.target.value)} />
      </Field>
      <Check id="fr-e" checked={enable} onChange={setEnable}>
        {tr("p.proxmox.firewall.regel_actief")}</Check>
    </FormModal>
  );
}

function OptionsDialog({ base, o, isDC, isGuest, run, pending, onClose }: { base: string; o: FwOptions; isDC: boolean; isGuest: boolean; run: Runner; pending: boolean; onClose: () => void }) {
  const [pin, setPin] = useState(o.policy_in ?? "DROP");
  const [pout, setPout] = useState(o.policy_out ?? "ACCEPT");
  const [dhcp, setDhcp] = useState(o.dhcp === undefined ? true : !!o.dhcp);
  const [mac, setMac] = useState(o.macfilter === undefined ? true : !!o.macfilter);
  const [smurfs, setSmurfs] = useState(o.nosmurfs === undefined ? true : !!o.nosmurfs);
  const [tcpflags, setTcpflags] = useState(!!o.tcpflags);
  const submit = () => {
    const p: Record<string, string> = {};
    if (isDC || isGuest) Object.assign(p, { policy_in: pin, policy_out: pout });
    if (isGuest) Object.assign(p, { dhcp: dhcp ? "1" : "0", macfilter: mac ? "1" : "0" });
    if (!isDC && !isGuest) Object.assign(p, { nosmurfs: smurfs ? "1" : "0", tcpflags: tcpflags ? "1" : "0" });
    void run({ method: "set", path: `${base}/firewall/options`, params: p }).then((ok) => ok && onClose());
  };
  return (
    <FormModal title={tr("p.proxmox.firewall.firewallopties")} onClose={onClose} onSubmit={submit} submitLabel={tr("common.opslaan")} disabled={pending}>
      {(isDC || isGuest) && (
        <div className="grid gap-3 sm:grid-cols-2">
          <Field label={tr("p.proxmox.firewall.binnenkomend_standaard_2")} htmlFor="fo-in">
            <Select id="fo-in" value={pin} onChange={(e) => setPin(e.target.value)}>
              <option value="DROP">{tr("common.weggooien")}</option>
              <option value="REJECT">{tr("p.proxmox.firewall.weigeren")}</option>
              <option value="ACCEPT">{tr("p.proxmox.firewall.toelaten")}</option>
            </Select>
          </Field>
          <Field label={tr("p.proxmox.firewall.uitgaand_standaard_2")} htmlFor="fo-out">
            <Select id="fo-out" value={pout} onChange={(e) => setPout(e.target.value)}>
              <option value="ACCEPT">{tr("p.proxmox.firewall.toelaten")}</option>
              <option value="DROP">{tr("common.weggooien")}</option>
              <option value="REJECT">{tr("p.proxmox.firewall.weigeren")}</option>
            </Select>
          </Field>
        </div>
      )}
      {isGuest && (
        <>
          <Check id="fo-dhcp" checked={dhcp} onChange={setDhcp}>
            {tr("p.proxmox.firewall.dhcp_toelaten")}</Check>
          <Check id="fo-mac" checked={mac} onChange={setMac}>
            {tr("p.proxmox.firewall.mac_filter_de_gast_mag")}</Check>
        </>
      )}
      {!isDC && !isGuest && (
        <>
          <Check id="fo-sm" checked={smurfs} onChange={setSmurfs}>
            {tr("p.proxmox.firewall.smurf_aanvallen_tegenhouden")}</Check>
          <Check id="fo-tcp" checked={tcpflags} onChange={setTcpflags}>
            {tr("p.proxmox.firewall.ongeldige_tcp_vlaggen_tegenhouden")}</Check>
        </>
      )}
      {pout !== "ACCEPT" && <Alert kind="info">{tr("p.proxmox.firewall.uitgaand_blokkeren_breekt_apt_ghcr")}</Alert>}
    </FormModal>
  );
}

function AliasesAndSets({ dc, base, isAdmin, run, pending }: { dc: Datacenter; base: string; isAdmin: boolean; run: Runner; pending: boolean }) {
  const aliases = usePveGet<FwAlias[]>(dc.id, `${base}/firewall/aliases`, { refetch: 60_000 });
  const ipsets = usePveGet<FwIpset[]>(dc.id, `${base}/firewall/ipset`, { refetch: 60_000 });
  const [dialog, setDialog] = useState<{ kind: "alias" } | { kind: "ipset" } | { kind: "entry"; set: string } | null>(null);
  const close = () => setDialog(null);
  return (
    <div className="grid gap-4 lg:grid-cols-2">
      <Card
        title={
          <span className="flex items-center justify-between gap-2">
            <span>{tr("p.proxmox.firewall.aliassen")}</span>
            {isAdmin && (
              <Button variant="secondary" disabled={pending} onClick={() => setDialog({ kind: "alias" })}>
                {tr("common.toevoegen")}</Button>
            )}
          </span>
        }
      >
        <QueryState q={aliases}>
          {(aliases.data ?? []).length === 0 ? (
            <Empty>{tr("p.proxmox.firewall.geen_aliassen_een_alias_is")}</Empty>
          ) : (
            <ul className="divide-y divide-slate-100 text-sm dark:divide-slate-800">
              {aliases.data!.map((a) => (
                <li key={a.name} className="flex items-center justify-between gap-2 py-1.5">
                  <span>
                    <span className="font-medium">{a.name}</span> <span className="font-mono text-xs text-slate-500">{a.cidr}</span>
                    {a.comment && <span className="block text-xs text-slate-500">{a.comment}</span>}
                  </span>
                  {isAdmin && (
                    <Button
                      variant="secondary"
                      disabled={pending}
                      onClick={async () => {
                        if (await askConfirm(tr("p.proxmox.firewall.alias_weghalen_regels_die_hem", { name: a.name }))) void run({ method: "delete", path: `${base}/firewall/aliases/${a.name}` });
                      }}
                    >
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
            <span>{tr("p.proxmox.firewall.ip_sets")}</span>
            {isAdmin && (
              <Button variant="secondary" disabled={pending} onClick={() => setDialog({ kind: "ipset" })}>
                {tr("common.toevoegen")}</Button>
            )}
          </span>
        }
      >
        <QueryState q={ipsets}>
          {(ipsets.data ?? []).length === 0 ? (
            <Empty>{tr("p.proxmox.firewall.geen_ip_sets_gebruik_ze")}</Empty>
          ) : (
            <ul className="divide-y divide-slate-100 text-sm dark:divide-slate-800">
              {ipsets.data!.map((s) => (
                <li key={s.name} className="py-1.5">
                  <div className="flex items-center justify-between gap-2">
                    <span className="font-medium">+{s.name}</span>
                    {isAdmin && (
                      <Button variant="secondary" disabled={pending} onClick={() => setDialog({ kind: "entry", set: s.name })}>
                        {tr("p.proxmox.firewall.adres_toevoegen")}</Button>
                    )}
                  </div>
                  <IpsetEntries dc={dc} base={base} set={s.name} isAdmin={isAdmin} run={run} pending={pending} />
                </li>
              ))}
            </ul>
          )}
        </QueryState>
      </Card>
      {dialog && <SmallDialog kind={dialog.kind} base={base} set={dialog.kind === "entry" ? dialog.set : undefined} run={run} pending={pending} onClose={close} />}
    </div>
  );
}

function IpsetEntries({ dc, base, set, isAdmin, run, pending }: { dc: Datacenter; base: string; set: string; isAdmin: boolean; run: Runner; pending: boolean }) {
  const q = usePveGet<FwIpsetEntry[]>(dc.id, `${base}/firewall/ipset/${set}`, { refetch: 60_000 });
  if (!q.data?.length) return <p className="text-xs text-slate-500">{tr("common.leeg")}</p>;
  return (
    <ul className="mt-1 flex flex-wrap gap-1">
      {q.data.map((e) => (
        <li key={e.cidr} className="flex items-center gap-1 rounded bg-slate-100 px-2 py-0.5 font-mono text-xs dark:bg-slate-800">
          {e.nomatch ? "!" : ""}
          {e.cidr}
          {isAdmin && (
            <button type="button" aria-label={tr("common.f.weghalen", { name: e.cidr })} disabled={pending} className="text-slate-500 hover:text-red-600" onClick={() => void run({ method: "delete", path: `${base}/firewall/ipset/${set}/${e.cidr}` })}>
              ×
            </button>
          )}
        </li>
      ))}
    </ul>
  );
}

function SmallDialog({ kind, base, set, run, pending, onClose }: { kind: "alias" | "ipset" | "entry"; base: string; set?: string; run: Runner; pending: boolean; onClose: () => void }) {
  const [name, setName] = useState("");
  const [cidr, setCidr] = useState("");
  const [comment, setComment] = useState("");
  const cidrOk = /^[0-9a-fA-F.:]+(\/\d{1,3})?$/.test(cidr);
  const error = kind !== "entry" && !/^[A-Za-z][A-Za-z0-9_-]{1,63}$/.test(name) ? tr("p.proxmox.firewall.geef_een_naam_letters_cijfers") : kind !== "ipset" && !cidrOk ? tr("p.proxmox.firewall.geef_een_ip_adres_of") : null;
  const submit = () => {
    const call =
      kind === "alias"
        ? { method: "create" as const, path: `${base}/firewall/aliases`, params: { name, cidr, ...(comment ? { comment } : {}) } }
        : kind === "ipset"
          ? { method: "create" as const, path: `${base}/firewall/ipset`, params: { name, ...(comment ? { comment } : {}) } }
          : { method: "create" as const, path: `${base}/firewall/ipset/${set}`, params: { cidr, ...(comment ? { comment } : {}) } };
    void run(call).then((ok) => ok && onClose());
  };
  return (
    <FormModal title={kind === "alias" ? tr("p.proxmox.firewall.alias_toevoegen") : kind === "ipset" ? tr("p.proxmox.firewall.ip_set_toevoegen") : tr("p.proxmox.firewall.adres_in", { set })} onClose={onClose} onSubmit={submit} submitLabel={tr("common.opslaan")} disabled={pending} error={error}>
      {kind !== "entry" && (
        <Field label={tr("common.naam")} htmlFor="sd-n">
          <Input id="sd-n" value={name} onChange={(e) => setName(e.target.value)} />
        </Field>
      )}
      {kind !== "ipset" && (
        <Field label={tr("p.proxmox.firewall.adres_of_subnet")} htmlFor="sd-c">
          <Input id="sd-c" value={cidr} onChange={(e) => setCidr(e.target.value.trim())} className="font-mono" placeholder="192.0.2.0/24" />
        </Field>
      )}
      <Field label={tr("common.opmerking")} htmlFor="sd-cm">
        <Input id="sd-cm" value={comment} onChange={(e) => setComment(e.target.value)} />
      </Field>
    </FormModal>
  );
}
