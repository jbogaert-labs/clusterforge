"use client";

import { Suspense, useMemo, useState } from "react";
import { tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { ChangeDialog, ClusterStrip, JobBanner, OpnGate } from "@/components/opnsense/bits";
import { ChangedList, EditForm, toBody, type Changed, type FieldSpec, type Pending } from "@/components/opnsense/edit";
import { Badge, Button, Card, Input, PageHeader } from "@/components/ui";
import { useMe } from "@/lib/auth";
import { readNode, useOpnGet, type OpnCluster, type OpnFirewall, type OpnSearch } from "@/lib/opnsense";
import type { Job } from "@/lib/proxmox";
import { tr } from "@/lib/tr";

export default function OpnRulesPage() {
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.opnsense.regels.regels_en_aliassen")}
        description={tr("p.opnsense.regels.de_firewallregels_en_aliassen_van")}
      />
      <Suspense>
        <OpnGate>{(c) => <Rules key={c.key} c={c} />}</OpnGate>
      </Suspense>
    </div>
  );
}

type Rule = {
  uuid: string;
  enabled: string;
  sequence?: string;
  action: string;
  quick?: string;
  interface: string;
  direction?: string;
  ipprotocol?: string;
  protocol?: string;
  source_net?: string;
  source_port?: string;
  destination_net?: string;
  destination_port?: string;
  description?: string;
  log?: string;
};

type Alias = {
  uuid: string;
  enabled: string;
  name: string;
  type: string;
  description?: string;
  content?: string;
};

type Result = { kind: "success"; job: Job } | { kind: "error"; message: string } | null;

function Rules({ c }: { c: OpnCluster }) {
  const n = readNode(c);
  const me = useMe();
  const admin = me.data?.user.role === "admin";
  const [result, setResult] = useState<Result>(null);
  const [pending, setPending] = useState<Pending | null>(null);
  if (!n) return <ClusterStrip c={c} />;
  return (
    <div className="space-y-6">
      <ClusterStrip c={c} />
      <JobBanner result={result} />
      <RulesCard n={n} admin={admin} onChange={setPending} />
      <AliasesCard id={n.node_id} admin={admin} onChange={setPending} />
      {pending && (
        <ChangeDialog
          nodeId={n.node_id}
          calls={pending.calls}
          before={pending.before}
          onClose={() => setPending(null)}
          onDone={(job) => {
            setResult({ kind: "success", job });
            setPending(null);
          }}
        />
      )}
    </div>
  );
}

const actionTone = (a: string) => (a === "pass" ? "green" : a === "block" || a === "reject" ? "red" : "slate");

function ifaceOptions(n: OpnFirewall, current?: string): [string, string][] {
  const opts: [string, string][] = (n.facts.interfaces ?? []).map((i) => [i.name, i.descr ? `${i.descr} (${i.name})` : i.name]);
  if (current && !opts.some(([o]) => o === current)) opts.unshift([current, current]);
  return opts;
}

function ruleSpecs(n: OpnFirewall, r?: Rule): FieldSpec[] {
  return [
    { key: "enabled", label: tr("common.aan"), kind: "check" },
    {
      key: "action",
      label: tr("common.actie"),
      kind: "select",
      options: [
        ["pass", tr("p.opnsense.regels.doorlaten_pass")],
        ["block", tr("p.opnsense.regels.blokkeren_block")],
        ["reject", tr("p.opnsense.regels.weigeren_reject")],
      ],
    },
    { key: "interface", label: tr("common.interface"), kind: "select", options: ifaceOptions(n, r?.interface) },
    {
      key: "direction",
      label: tr("p.opnsense.regels.richting"),
      kind: "select",
      options: [
        ["in", tr("p.opnsense.regels.binnenkomend")],
        ["out", tr("common.uitgaand")],
      ],
    },
    {
      key: "ipprotocol",
      label: tr("p.opnsense.regels.ip_versie"),
      kind: "select",
      options: [
        ["inet", tr("common.ipv4")],
        ["inet6", tr("common.ipv6")],
        ["inet46", tr("p.opnsense.regels.ipv4_en_ipv6")],
      ],
    },
    {
      key: "protocol",
      label: tr("common.protocol"),
      kind: "select",
      options: [
        ["any", tr("common.alle_2")],
        ["TCP", "TCP"],
        ["UDP", "UDP"],
        ["TCP/UDP", "TCP/UDP"],
        ["ICMP", "ICMP"],
      ],
    },
    { key: "source_net", label: tr("common.bron"), hint: tr("p.opnsense.regels.any_een_net_192_168") },
    { key: "destination_net", label: tr("common.doel"), hint: tr("p.opnsense.regels.any_een_adres_een_alias") },
    { key: "destination_port", label: tr("p.opnsense.regels.doelpoort"), hint: tr("p.opnsense.regels.leeg_of_een_poort_bereik") },
    { key: "sequence", label: tr("common.volgorde"), hint: tr("p.opnsense.regels.lager_eerst") },
    { key: "log", label: tr("p.opnsense.regels.loggen"), kind: "check" },
    { key: "description", label: tr("common.omschrijving"), wide: true },
  ];
}

function ruleValues(r?: Rule): Record<string, string> {
  if (!r)
    return {
      enabled: "1",
      action: "pass",
      direction: "in",
      ipprotocol: "inet",
      protocol: "any",
      source_net: "any",
      destination_net: "any",
    };
  return {
    enabled: r.enabled,
    action: r.action,
    interface: r.interface,
    direction: r.direction ?? "in",
    ipprotocol: r.ipprotocol ?? "inet",
    protocol: r.protocol ?? "any",
    source_net: r.source_net ?? "",
    destination_net: r.destination_net ?? "",
    destination_port: r.destination_port ?? "",
    sequence: r.sequence ?? "",
    log: r.log ?? "0",
    description: r.description ?? "",
  };
}

function Before({ what, changed }: { what: string; changed: Changed }) {
  return (
    <div className="mt-2">
      <p className="text-slate-600 dark:text-slate-300">{what}</p>
      <ChangedList changed={changed} />
    </div>
  );
}

function RulesCard({ n, admin, onChange }: { n: OpnFirewall; admin: boolean; onChange: (p: Pending) => void }) {
  const q = useOpnGet<OpnSearch<Rule>>(n.node_id, "firewall/filter/searchRule");
  const [filter, setFilter] = useState("");
  const [edit, setEdit] = useState<Rule | "new" | null>(null);
  const rows = useMemo(() => {
    const f = filter.toLowerCase();
    return (q.data?.rows ?? []).filter((r) => !f || JSON.stringify(r).toLowerCase().includes(f));
  }, [q.data, filter]);
  const name = (r: Rule) => r.description || tr("p.opnsense.regels.regel_n", { n: r.sequence ?? "" }).trim();
  return (
    <Card title={tr("p.opnsense.regels.firewallregels") + `${q.data ? ` · ${q.data.rows.length}` : ""}`}>
      {q.isError ? (
        <p className="text-sm text-red-700 dark:text-red-400">{(q.error as Error).message}</p>
      ) : (
        <>
          <div className="mb-3 flex flex-wrap items-center gap-2">
            <Input placeholder={tr("common.zoeken")} value={filter} onChange={(e) => setFilter(e.target.value)} className="max-w-xs" />
            {admin && (
              <Button variant="secondary" onClick={() => setEdit("new")}>
                {tr("common.regel_toevoegen")}</Button>
            )}
          </div>
          {q.data && q.data.rows.length === 0 && (
            <p className="mb-2 text-sm text-slate-500">
              {tr("p.opnsense.regels.geen_regels_via_de_api")}</p>
          )}
          <div className="overflow-x-auto">
            <table className={tableClass}>
              <thead>
                <tr>
                  <th className={thClass}>#</th>
                  <th className={thClass}>{tr("common.actie")}</th>
                  <th className={thClass}>{tr("common.interface")}</th>
                  <th className={thClass}>{tr("common.bron")}</th>
                  <th className={thClass}>{tr("common.doel")}</th>
                  <th className={thClass}>{tr("common.poort")}</th>
                  <th className={thClass}>{tr("common.omschrijving")}</th>
                  {admin && <th className={thClass} />}
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                {rows.map((r) => (
                  <tr key={r.uuid} className={r.enabled === "0" ? "opacity-50" : ""}>
                    <td className={tdClass}>{r.sequence}</td>
                    <td className={tdClass}>
                      <Badge tone={actionTone(r.action)}>{r.action}</Badge>
                    </td>
                    <td className={tdClass}>{r.interface || tr("p.opnsense.regels.zwevend")}</td>
                    <td className={`${tdClass} font-mono text-xs`}>{r.source_net || "any"}</td>
                    <td className={`${tdClass} font-mono text-xs`}>{r.destination_net || "any"}</td>
                    <td className={`${tdClass} font-mono text-xs`}>
                      {r.protocol && r.protocol !== "any" ? `${r.protocol} ` : ""}
                      {r.destination_port || ""}
                    </td>
                    <td className={tdClass}>{r.description}</td>
                    {admin && (
                      <td className={`${tdClass} whitespace-nowrap text-xs`}>
                        <RowActions
                          on={r.enabled !== "0"}
                          onEdit={() => setEdit(r)}
                          onToggle={() =>
                            onChange({
                              calls: [{ path: `firewall/filter/toggleRule/${r.uuid}/${r.enabled === "0" ? 1 : 0}` }],
                              before: <Before what={tr("p.opnsense.regels.regel", { name: name(r), v: r.enabled === "0" ? "aanzetten" : "uitzetten" })} changed={[]} />,
                            })
                          }
                          onDelete={() =>
                            onChange({
                              calls: [{ path: `firewall/filter/delRule/${r.uuid}` }],
                              before: <Before what={tr("p.opnsense.regels.regel_verwijderen", { name: name(r) })} changed={[]} />,
                            })
                          }
                        />
                      </td>
                    )}
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </>
      )}
      {edit && (
        <EditForm
          title={edit === "new" ? tr("p.opnsense.regels.firewallregel_toevoegen") : tr("p.opnsense.regels.firewallregel_wijzigen", { name: name(edit) })}
          specs={ruleSpecs(n, edit === "new" ? undefined : edit)}
          initial={ruleValues(edit === "new" ? undefined : edit)}
          isNew={edit === "new"}
          onClose={() => setEdit(null)}
          onNext={(changed) => {
            const isNew = edit === "new";
            const all = isNew ? ruleValues() : {};
            onChange({
              calls: [
                isNew
                  ? { path: "firewall/filter/addRule", body: toBody("rule", changed, all) }
                  : { path: `firewall/filter/setRule/${edit.uuid}`, body: toBody("rule", changed) },
              ],
              before: <Before what={isNew ? tr("p.opnsense.regels.nieuwe_regel") : tr("p.opnsense.regels.regel_2", { name: name(edit) })} changed={changed} />,
            });
            setEdit(null);
          }}
        />
      )}
    </Card>
  );
}

function RowActions({ on, onEdit, onToggle, onDelete }: { on: boolean; onEdit: () => void; onToggle: () => void; onDelete: () => void }) {
  return (
    <span className="flex gap-2 text-slate-500">
      <button type="button" className="underline" onClick={onEdit}>
        {tr("common.wijzigen_2")}</button>
      <button type="button" className="underline" onClick={onToggle}>
        {on ? tr("common.uitzetten_2") : tr("common.aanzetten_2")}
      </button>
      <button type="button" className="text-red-700 underline dark:text-red-400" onClick={onDelete}>
        {tr("common.verwijderen_2")}</button>
    </span>
  );
}

const aliasTypes: [string, string][] = [
  ["host", tr("p.opnsense.regels.host_s")],
  ["network", tr("p.opnsense.regels.netwerk_en")],
  ["port", tr("p.opnsense.regels.poort_en")],
  ["url", tr("p.opnsense.regels.url_ip_s")],
  ["urltable", tr("p.opnsense.regels.url_tabel")],
  ["geoip", "GeoIP"],
  ["networkgroup", tr("p.opnsense.regels.netwerkgroep")],
  ["mac", tr("p.opnsense.regels.mac_adres")],
  ["asn", "BGP ASN"],
  ["dynipv6host", tr("p.opnsense.regels.dynamische_ipv6_host")],
  ["internal", tr("p.opnsense.regels.intern")],
  ["external", tr("p.opnsense.regels.extern_geavanceerd")],
];

const aliasSpecs: FieldSpec[] = [
  { key: "enabled", label: tr("common.aan"), kind: "check" },
  { key: "name", label: tr("common.naam"), hint: tr("p.opnsense.regels.letters_cijfers_en_zo_heet") },
  { key: "type", label: tr("common.type"), kind: "select", options: aliasTypes },
  { key: "content", label: tr("common.inhoud"), kind: "textarea", hint: tr("p.opnsense.regels.een_waarde_per_regel") },
  { key: "description", label: tr("common.omschrijving"), wide: true },
];

function AliasesCard({ id, admin, onChange }: { id: string; admin: boolean; onChange: (p: Pending) => void }) {
  const q = useOpnGet<OpnSearch<Alias>>(id, "firewall/alias/searchItem");
  const [filter, setFilter] = useState("");
  const [edit, setEdit] = useState<Alias | "new" | null>(null);
  const rows = useMemo(() => {
    const f = filter.toLowerCase();
    return (q.data?.rows ?? []).filter((r) => !f || `${r.name} ${r.description} ${r.content}`.toLowerCase().includes(f));
  }, [q.data, filter]);
  // Aliassen van OPNsense zelf (bogons, sshlockout …) hebben geen echte uuid.
  const own = (a: Alias) => /^[0-9a-f]{8}-/.test(a.uuid);
  const values = (a?: Alias): Record<string, string> =>
    a
      ? {
          enabled: a.enabled,
          name: a.name,
          type: a.type,
          content: (a.content ?? "").split(",").join("\n"),
          description: a.description ?? "",
        }
      : { enabled: "1", type: "host" };
  return (
    <Card title={tr("p.opnsense.regels.aliassen") + `${q.data ? ` · ${q.data.rows.length}` : ""}`}>
      {q.isError ? (
        <p className="text-sm text-red-700 dark:text-red-400">{(q.error as Error).message}</p>
      ) : (
        <>
          <div className="mb-3 flex flex-wrap items-center gap-2">
            <Input placeholder={tr("common.zoeken")} value={filter} onChange={(e) => setFilter(e.target.value)} className="max-w-xs" />
            {admin && (
              <Button variant="secondary" onClick={() => setEdit("new")}>
                {tr("p.opnsense.regels.alias_toevoegen")}</Button>
            )}
          </div>
          <div className="overflow-x-auto">
            <table className={tableClass}>
              <thead>
                <tr>
                  <th className={thClass}>{tr("common.naam")}</th>
                  <th className={thClass}>{tr("common.type")}</th>
                  <th className={thClass}>{tr("common.inhoud")}</th>
                  <th className={thClass}>{tr("common.omschrijving")}</th>
                  {admin && <th className={thClass} />}
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                {rows.map((a) => (
                  <tr key={a.uuid} className={a.enabled === "0" ? "opacity-50" : ""}>
                    <td className={`${tdClass} font-medium`}>{a.name}</td>
                    <td className={tdClass}>{a.type}</td>
                    <td className={`${tdClass} max-w-xs truncate font-mono text-xs`} title={a.content}>
                      {(a.content ?? "").split("\n").join(", ") || "–"}
                    </td>
                    <td className={tdClass}>{a.description || <span className="text-slate-500 dark:text-slate-400">–</span>}</td>
                    {admin && (
                      <td className={`${tdClass} whitespace-nowrap text-xs`}>
                        {own(a) && (
                          <RowActions
                            on={a.enabled !== "0"}
                            onEdit={() => setEdit(a)}
                            onToggle={() =>
                              onChange({
                                calls: [{ path: `firewall/alias/toggleItem/${a.uuid}/${a.enabled === "0" ? 1 : 0}` }],
                                before: <Before what={tr("p.opnsense.regels.alias", { name: a.name, v: a.enabled === "0" ? "aanzetten" : "uitzetten" })} changed={[]} />,
                              })
                            }
                            onDelete={() =>
                              onChange({
                                calls: [{ path: `firewall/alias/delItem/${a.uuid}` }],
                                before: (
                                  <Before
                                    what={tr("p.opnsense.regels.alias_verwijderen_opnsense_weigert_dat", { name: a.name })}
                                    changed={[]}
                                  />
                                ),
                              })
                            }
                          />
                        )}
                      </td>
                    )}
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </>
      )}
      {edit && (
        <EditForm
          title={edit === "new" ? tr("p.opnsense.regels.alias_toevoegen") : tr("p.opnsense.regels.alias_wijzigen", { name: edit.name })}
          specs={aliasSpecs}
          initial={values(edit === "new" ? undefined : edit)}
          isNew={edit === "new"}
          onClose={() => setEdit(null)}
          onNext={(changed) => {
            const isNew = edit === "new";
            // De naam gaat altijd mee, zodat het logboek zegt welke alias.
            const keep = isNew ? values() : { name: edit.name };
            onChange({
              calls: [
                isNew
                  ? { path: "firewall/alias/addItem", body: toBody("alias", changed, keep) }
                  : { path: `firewall/alias/setItem/${edit.uuid}`, body: toBody("alias", changed, keep) },
              ],
              before: <Before what={isNew ? tr("p.opnsense.regels.nieuwe_alias") : tr("p.opnsense.regels.alias_2", { name: edit.name })} changed={changed} />,
            });
            setEdit(null);
          }}
        />
      )}
    </Card>
  );
}
