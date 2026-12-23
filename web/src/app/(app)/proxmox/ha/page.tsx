"use client";

import Link from "next/link";
import { Suspense, useState } from "react";
import { askConfirm } from "@/components/Confirm";
import { Empty, QueryState, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { ActionMenu, DatacenterGate, useCallRunner } from "@/components/pve/bits";
import { Check, FormModal } from "@/components/pve/guest/common";
import { Alert, Badge, Button, Card, cx, Field, Input, Select } from "@/components/ui";
import { PageHeader } from "@/components/ui";
import { useIsAdmin } from "@/lib/inventory";
import {
  guestHref,
  guestLabel,
  usePveGet,
  type Datacenter,
  type HaGroup,
  type HaResource,
  type HaRule,
  type HaStatusEntry,
  type PveResource,
} from "@/lib/pve";
import { tr } from "@/lib/tr";

// High availability van Proxmox (fase 26 M4): status, welke gasten onder HA
// staan, en de regels (PVE 9) of groepen (PVE 8) die zeggen waar ze mogen
// draaien.

export default function HaPage() {
  return (
    <div className="space-y-6">
      <PageHeader
        title="HA"
        description={tr("p.proxmox.ha.welke_gasten_proxmox_vanzelf_herstart")}
      />
      <Suspense>
        <DatacenterGate>{(dc) => (dc.standalone ? <Alert kind="info">{tr("p.proxmox.ha.ha_kan_alleen_in_een")}</Alert> : <HaView key={dc.id} dc={dc} />)}</DatacenterGate>
      </Suspense>
    </div>
  );
}

const stateTone = (s?: string) =>
  s === "started" ? ("green" as const) : s === "error" || s === "fence" ? ("red" as const) : s === "stopped" || s === "disabled" || s === "ignored" ? ("slate" as const) : ("amber" as const);

const stateWord: Record<string, string> = {
  started: tr("common.draait_2"),
  stopped: tr("common.gestopt_2"),
  disabled: tr("common.uit"),
  ignored: tr("common.woord.genegeerd"),
  error: tr("common.fout_2"),
  fence: "fencing",
  migrate: tr("common.woord.verhuist"),
  relocate: tr("common.woord.verplaatst"),
  freeze: tr("common.woord.bevroren"),
  recovery: tr("common.woord.herstelt"),
  request_stop: tr("common.woord.stopt"),
  starting: "start",
};

function HaView({ dc }: { dc: Datacenter }) {
  const isAdmin = useIsAdmin();
  const status = usePveGet<HaStatusEntry[]>(dc.id, "/cluster/ha/status/current", { refetch: 10_000 });
  const resources = usePveGet<HaResource[]>(dc.id, "/cluster/ha/resources", { refetch: 15_000 });
  const guests = usePveGet<PveResource[]>(dc.id, "/cluster/resources", { params: { type: "vm" }, refetch: 15_000 });
  const rules = usePveGet<HaRule[]>(dc.id, "/cluster/ha/rules", { refetch: 60_000 });
  const groups = usePveGet<HaGroup[]>(dc.id, "/cluster/ha/groups", { refetch: 60_000, enabled: rules.isError });
  const { run, pending, banner } = useCallRunner(dc.id);
  const [dialog, setDialog] = useState<{ kind: "add" } | { kind: "edit"; r: HaResource } | { kind: "move"; r: HaResource; cmd: "migrate" | "relocate" } | null>(null);
  const close = () => setDialog(null);

  const st = status.data ?? [];
  const quorum = st.find((x) => x.type === "quorum");
  const master = st.find((x) => x.type === "master");
  const lrms = st.filter((x) => x.type === "lrm");
  const svc = new Map(st.filter((x) => x.type === "service").map((x) => [x.sid, x]));
  const byID = new Map((guests.data ?? []).map((g) => [`${g.type === "lxc" ? "ct" : "vm"}:${g.vmid}`, g]));
  const nodes = dc.hosts.map((h) => h.pve_node);

  const setState = (r: HaResource, state: string) => void run({ method: "set", path: `/cluster/ha/resources/${r.sid}`, params: { state } });
  const remove = async (r: HaResource) => {
    if (!(await askConfirm(tr("p.proxmox.ha.uit_ha_halen_de_gast", { sid: r.sid })))) return;
    void run({ method: "delete", path: `/cluster/ha/resources/${r.sid}` });
  };

  return (
    <div className="space-y-6">
      {banner}
      <QueryState q={status}>
        <div className="grid gap-4 sm:grid-cols-3">
          <Card title={tr("p.proxmox.ha.quorum")}>
            <p className={cx("text-lg font-semibold", quorum?.status === "OK" ? "text-emerald-700 dark:text-emerald-300" : "text-red-700 dark:text-red-300")}>
              {quorum?.status === "OK" ? tr("common.in_orde") : (quorum?.status ?? tr("common.onbekend_2"))}
            </p>
          </Card>
          <Card title={tr("p.proxmox.ha.manager")}>
            <p className="text-lg font-semibold">{master?.node ?? "–"}</p>
            <p className="text-xs text-slate-500">{master?.status}</p>
          </Card>
          <Card title={tr("common.hosts")}>
            <ul className="space-y-1 text-sm">
              {lrms.map((l) => (
                <li key={l.id} className="flex justify-between gap-2">
                  <span>{l.node}</span>
                  <Badge tone={/maintenance/.test(l.status ?? "") ? "amber" : /active|idle/.test(l.status ?? "") ? "green" : "red"}>
                    {/maintenance/.test(l.status ?? "") ? tr("p.proxmox.ha.onderhoud") : /active/.test(l.status ?? "") ? tr("common.actief_2") : /idle/.test(l.status ?? "") ? tr("p.proxmox.ha.rust") : (l.status ?? "?")}
                  </Badge>
                </li>
              ))}
            </ul>
          </Card>
        </div>
      </QueryState>

      <Card
        title={
          <span className="flex items-center justify-between gap-2">
            <span>{tr("p.proxmox.ha.gasten_onder_ha")}</span>
            {isAdmin && (
              <Button variant="secondary" disabled={pending} onClick={() => setDialog({ kind: "add" })}>
                {tr("p.proxmox.ha.gast_toevoegen")}</Button>
            )}
          </span>
        }
      >
        <QueryState q={resources}>
          {(resources.data ?? []).length === 0 ? (
            <Empty>{tr("p.proxmox.ha.nog_geen_gasten_onder_ha")}</Empty>
          ) : (
            <div className="relative -mx-4 overflow-x-auto sm:mx-0">
              <table className={tableClass}>
                <thead>
                  <tr>
                    <th className={thClass}>{tr("common.gast")}</th>
                    <th className={thClass}>{tr("p.proxmox.ha.gevraagd")}</th>
                    <th className={thClass}>{tr("common.nu")}</th>
                    <th className={thClass}>{tr("common.host")}</th>
                    <th className={thClass}>{tr("p.proxmox.ha.herstarts_verhuizen")}</th>
                    <th className={`${thClass} relative`}>
                      <span className="sr-only">{tr("common.acties")}</span>
                    </th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                  {resources.data!.map((r) => {
                    const g = byID.get(r.sid);
                    const s = svc.get(r.sid);
                    return (
                      <tr key={r.sid}>
                        <td className={tdClass}>
                          {g ? (
                            <Link href={guestHref(dc.id, { node: g.node, type: g.type, vmid: g.vmid })} className="font-medium hover:underline">
                              {guestLabel(g.type)} {g.vmid} {g.name}
                            </Link>
                          ) : (
                            <span className="font-mono">{r.sid}</span>
                          )}
                          {r.comment && <span className="block text-xs text-slate-500">{r.comment}</span>}
                        </td>
                        <td className={tdClass}>
                          <Badge tone={stateTone(r.state ?? "started")}>{stateWord[r.state ?? "started"] ?? r.state}</Badge>
                        </td>
                        <td className={tdClass}>{s ? <Badge tone={stateTone(s.state)}>{stateWord[s.state ?? ""] ?? s.state}</Badge> : "–"}</td>
                        <td className={tdClass}>{s?.node ?? g?.node ?? "–"}</td>
                        <td className={tdClass + " tabular-nums"}>
                          {r.max_restart ?? 1} / {r.max_relocate ?? 1}
                        </td>
                        <td className={tdClass + " text-right"}>
                          {isAdmin && (
                            <ActionMenu
                              disabled={pending}
                              items={[
                                ...(r.state === "started" || !r.state
                                  ? [
                                      { label: tr("p.proxmox.ha.live_verhuizen"), onClick: () => setDialog({ kind: "move", r, cmd: "migrate" }) },
                                      { label: tr("p.proxmox.ha.verplaatsen_herstart"), onClick: () => setDialog({ kind: "move", r, cmd: "relocate" }) },
                                      { label: tr("common.stoppen"), onClick: () => setState(r, "stopped") },
                                    ]
                                  : [{ label: tr("common.starten"), onClick: () => setState(r, "started") }]),
                                ...(r.state === "error" ? [{ label: tr("p.proxmox.ha.fout_wissen_uit"), onClick: () => setState(r, "disabled") }] : []),
                                { label: tr("common.wijzigen"), onClick: () => setDialog({ kind: "edit", r }) },
                                { label: tr("p.proxmox.ha.uit_ha_halen"), onClick: () => void remove(r), danger: true },
                              ]}
                            />
                          )}
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>
          )}
        </QueryState>
      </Card>

      {rules.isError ? (
        <GroupsCard dc={dc} groups={groups.data ?? []} nodes={nodes} isAdmin={isAdmin} run={run} pending={pending} />
      ) : (
        <RulesCard rules={rules.data ?? []} sids={(resources.data ?? []).map((r) => r.sid)} nodes={nodes} isAdmin={isAdmin} run={run} pending={pending} byID={byID} />
      )}

      {dialog?.kind === "add" && (
        <ResourceDialog guests={(guests.data ?? []).filter((g) => !g.template && !(resources.data ?? []).some((r) => r.sid === `${g.type === "lxc" ? "ct" : "vm"}:${g.vmid}`))} groups={groups.data} run={run} pending={pending} onClose={close} />
      )}
      {dialog?.kind === "edit" && <ResourceDialog edit={dialog.r} guests={[]} groups={groups.data} run={run} pending={pending} onClose={close} />}
      {dialog?.kind === "move" && (
        <MoveDialog r={dialog.r} cmd={dialog.cmd} nodes={nodes.filter((n) => n !== svc.get(dialog.r.sid)?.node)} run={run} pending={pending} onClose={close} />
      )}
    </div>
  );
}

type Runner = ReturnType<typeof useCallRunner>["run"];

function ResourceDialog({ edit, guests, groups, run, pending, onClose }: { edit?: HaResource; guests: PveResource[]; groups?: HaGroup[]; run: Runner; pending: boolean; onClose: () => void }) {
  const [sid, setSid] = useState(edit?.sid ?? (guests[0] ? `${guests[0].type === "lxc" ? "ct" : "vm"}:${guests[0].vmid}` : ""));
  const [state, setState] = useState(edit?.state ?? "started");
  const [restart, setRestart] = useState(String(edit?.max_restart ?? 1));
  const [relocate, setRelocate] = useState(String(edit?.max_relocate ?? 1));
  const [group, setGroup] = useState(edit?.group ?? "");
  const [comment, setComment] = useState(edit?.comment ?? "");
  const error = !sid ? tr("p.proxmox.ha.alle_gasten_staan_al_onder") : !/^\d+$/.test(restart) || !/^\d+$/.test(relocate) ? tr("p.proxmox.ha.herstarts_en_verhuizingen_zijn_aantallen") : null;
  const submit = () => {
    const p: Record<string, string> = { state, max_restart: restart, max_relocate: relocate };
    if (comment) p.comment = comment;
    if (groups && group) p.group = group;
    const call = edit
      ? { method: "set" as const, path: `/cluster/ha/resources/${edit.sid}`, params: { ...p, ...(groups && !group && edit.group ? { delete: "group" } : {}) } }
      : { method: "create" as const, path: "/cluster/ha/resources", params: { ...p, sid } };
    void run(call).then((ok) => ok && onClose());
  };
  return (
    <FormModal title={edit ? tr("p.proxmox.ha.ha_van", { sid: edit.sid }) : tr("p.proxmox.ha.gast_onder_ha_zetten")} onClose={onClose} onSubmit={submit} submitLabel={tr("common.opslaan")} disabled={pending} error={error}>
      {!edit && (
        <Field label={tr("common.gast")} htmlFor="ha-sid">
          <Select id="ha-sid" value={sid} onChange={(e) => setSid(e.target.value)}>
            {guests.map((g) => (
              <option key={g.id} value={`${g.type === "lxc" ? "ct" : "vm"}:${g.vmid}`}>
                {guestLabel(g.type)} {g.vmid} {g.name} {" "}{tr("p.proxmox.ha.op", { node: g.node })}</option>
            ))}
          </Select>
        </Field>
      )}
      <div className="grid gap-3 sm:grid-cols-2">
        <Field label={tr("p.proxmox.ha.gevraagde_toestand")} htmlFor="ha-state">
          <Select id="ha-state" value={state} onChange={(e) => setState(e.target.value)}>
            <option value="started">{tr("p.proxmox.ha.draaien")}</option>
            <option value="stopped">{tr("p.proxmox.ha.gestopt_blijft_onder_ha")}</option>
            <option value="disabled">{tr("common.uit_2")}</option>
            <option value="ignored">{tr("p.proxmox.ha.negeren_ha_laat_hem_met")}</option>
          </Select>
        </Field>
        {groups && (
          <Field label={tr("common.groep")} htmlFor="ha-group">
            <Select id="ha-group" value={group} onChange={(e) => setGroup(e.target.value)}>
              <option value="">{tr("p.proxmox.ha.geen_alle_hosts")}</option>
              {groups.map((g) => (
                <option key={g.group}>{g.group}</option>
              ))}
            </Select>
          </Field>
        )}
        <Field label={tr("p.proxmox.ha.herstarts_op_dezelfde_host")} htmlFor="ha-rs" hint={tr("p.proxmox.ha.voor_ha_hem_verhuist")}>
          <Input id="ha-rs" inputMode="numeric" value={restart} onChange={(e) => setRestart(e.target.value)} />
        </Field>
        <Field label={tr("p.proxmox.ha.verhuizingen")} htmlFor="ha-rl" hint={tr("p.proxmox.ha.voor_ha_opgeeft")}>
          <Input id="ha-rl" inputMode="numeric" value={relocate} onChange={(e) => setRelocate(e.target.value)} />
        </Field>
      </div>
      <Field label={tr("common.opmerking")} htmlFor="ha-c">
        <Input id="ha-c" value={comment} onChange={(e) => setComment(e.target.value)} />
      </Field>
    </FormModal>
  );
}

function MoveDialog({ r, cmd, nodes, run, pending, onClose }: { r: HaResource; cmd: "migrate" | "relocate"; nodes: string[]; run: Runner; pending: boolean; onClose: () => void }) {
  const [node, setNode] = useState(nodes[0] ?? "");
  return (
    <FormModal
      title={cmd === "migrate" ? tr("p.proxmox.ha.live_verhuizen_f", { name: r.sid }) : tr("common.f.verplaatsen", { name: r.sid })}
      onClose={onClose}
      submitLabel={cmd === "migrate" ? tr("common.verhuizen") : tr("p.proxmox.ha.verplaatsen")}
      disabled={pending || !node}
      onSubmit={() => void run({ method: "create", path: `/cluster/ha/resources/${r.sid}/${cmd}`, params: { node } }).then((ok) => ok && onClose())}
    >
      <p className="text-sm">{cmd === "migrate" ? tr("p.proxmox.ha.de_gast_blijft_draaien_terwijl") : tr("p.proxmox.ha.de_gast_stopt_verhuist_en")}</p>
      <Field label={tr("common.naar")} htmlFor="ha-mv">
        <Select id="ha-mv" value={node} onChange={(e) => setNode(e.target.value)}>
          {nodes.map((n) => (
            <option key={n}>{n}</option>
          ))}
        </Select>
      </Field>
    </FormModal>
  );
}

// nodes "a:2,b" → [{node:a, prio:2}, {node:b, prio:""}]
function parseNodes(s?: string) {
  return (s ?? "")
    .split(",")
    .filter(Boolean)
    .map((x) => {
      const [node, prio] = x.split(":");
      return { node, prio: prio ?? "" };
    });
}

function NodesPicker({ nodes, value, onChange }: { nodes: string[]; value: Record<string, string | null>; onChange: (v: Record<string, string | null>) => void }) {
  return (
    <div className="grid gap-2 sm:grid-cols-2">
      {nodes.map((n) => (
        <div key={n} className="flex items-center gap-2 text-sm">
          <input type="checkbox" aria-label={n} checked={value[n] !== undefined && value[n] !== null} onChange={(e) => onChange({ ...value, [n]: e.target.checked ? "" : null })} />
          <span className="w-28 truncate">{n}</span>
          <Input
            aria-label={tr("p.proxmox.ha.voorkeur", { n })}
            inputMode="numeric"
            placeholder={tr("p.proxmox.ha.voorkeur_2")}
            className="w-24"
            disabled={value[n] === undefined || value[n] === null}
            value={value[n] ?? ""}
            onChange={(e) => onChange({ ...value, [n]: e.target.value.replace(/\D/g, "") })}
          />
        </div>
      ))}
    </div>
  );
}

const joinNodes = (v: Record<string, string | null>) =>
  Object.entries(v)
    .filter(([, p]) => p !== null && p !== undefined)
    .map(([n, p]) => (p ? `${n}:${p}` : n))
    .join(",");

function RulesCard({ rules, sids, nodes, isAdmin, run, pending, byID }: { rules: HaRule[]; sids: string[]; nodes: string[]; isAdmin: boolean; run: Runner; pending: boolean; byID: Map<string, PveResource> }) {
  const [edit, setEdit] = useState<HaRule | "new" | null>(null);
  const name = (sid: string) => byID.get(sid)?.name ?? sid;
  const remove = async (r: HaRule) => {
    if (await askConfirm(tr("p.proxmox.ha.regel_verwijderen", { rule: r.rule }))) void run({ method: "delete", path: `/cluster/ha/rules/${r.rule}` });
  };
  return (
    <Card
      title={
        <span className="flex items-center justify-between gap-2">
          <span>{tr("common.regels")}</span>
          {isAdmin && (
            <Button variant="secondary" disabled={pending || sids.length === 0} onClick={() => setEdit("new")}>
              {tr("common.regel_toevoegen")}</Button>
          )}
        </span>
      }
    >
      {rules.length === 0 ? (
        <Empty>{tr("p.proxmox.ha.geen_regels_ha_mag_elke")}</Empty>
      ) : (
        <ul className="divide-y divide-slate-100 dark:divide-slate-800">
          {rules.map((r) => (
            <li key={r.rule} className="flex items-start justify-between gap-3 py-2 text-sm">
              <div className="min-w-0">
                <span className="font-medium">{r.rule}</span> {r.disable ? <Badge tone="amber">{tr("common.uit")}</Badge> : null}{" "}
                {r.type === "node-affinity" ? (
                  <span>
                    {r.resources.split(",").map(name).join(", ")} {r.strict ? tr("p.proxmox.ha.alleen") : tr("p.proxmox.ha.liefst")} {" "}{tr("p.proxmox.ha.op_2", { v: parseNodes(r.nodes).map((n) => n.node + (n.prio ? ` (${n.prio})` : "")).join(", ") })}</span>
                ) : (
                  <span>
                    {r.resources.split(",").map(name).join(", ")} {r.affinity === "negative" ? tr("p.proxmox.ha.nooit_samen_op_een_host") : tr("p.proxmox.ha.altijd_samen")}
                  </span>
                )}
                {r.comment && <span className="block text-xs text-slate-500">{r.comment}</span>}
              </div>
              {isAdmin && (
                <ActionMenu
                  disabled={pending}
                  items={[
                    { label: tr("common.wijzigen"), onClick: () => setEdit(r) },
                    { label: tr("common.verwijderen"), onClick: () => void remove(r), danger: true },
                  ]}
                />
              )}
            </li>
          ))}
        </ul>
      )}
      {edit && <RuleDialog rule={edit === "new" ? null : edit} sids={sids} nodes={nodes} name={name} run={run} pending={pending} onClose={() => setEdit(null)} />}
    </Card>
  );
}

function RuleDialog({ rule, sids, nodes, name, run, pending, onClose }: { rule: HaRule | null; sids: string[]; nodes: string[]; name: (s: string) => string; run: Runner; pending: boolean; onClose: () => void }) {
  const [id, setId] = useState(rule?.rule ?? "");
  const [type, setType] = useState(rule?.type ?? "node-affinity");
  const [res, setRes] = useState<Set<string>>(new Set(rule?.resources.split(",").filter(Boolean) ?? []));
  const [nv, setNv] = useState<Record<string, string | null>>(() => Object.fromEntries(parseNodes(rule?.nodes).map((n) => [n.node, n.prio])));
  const [strict, setStrict] = useState(!!rule?.strict);
  const [affinity, setAffinity] = useState(rule?.affinity ?? "negative");
  const [comment, setComment] = useState(rule?.comment ?? "");
  const [enabled, setEnabled] = useState(!rule?.disable);
  const error = !/^[A-Za-z][A-Za-z0-9_-]{1,63}$/.test(id)
    ? tr("p.proxmox.ha.geef_de_regel_een_naam")
    : res.size === 0
      ? tr("p.proxmox.ha.kies_minstens_een_gast")
      : type === "node-affinity" && !joinNodes(nv)
        ? tr("p.proxmox.ha.kies_minstens_een_host")
        : type === "resource-affinity" && res.size < 2
          ? tr("p.proxmox.ha.kies_minstens_twee_gasten")
          : null;
  const submit = () => {
    const p: Record<string, string> = { resources: [...res].join(","), disable: enabled ? "0" : "1" };
    if (comment) p.comment = comment;
    if (type === "node-affinity") Object.assign(p, { nodes: joinNodes(nv), strict: strict ? "1" : "0" });
    else p.affinity = affinity;
    const call = rule ? { method: "set" as const, path: `/cluster/ha/rules/${rule.rule}`, params: { ...p, type } } : { method: "create" as const, path: "/cluster/ha/rules", params: { ...p, rule: id, type } };
    void run(call).then((ok) => ok && onClose());
  };
  return (
    <FormModal title={rule ? tr("p.proxmox.ha.regel", { rule: rule.rule }) : tr("p.proxmox.ha.nieuwe_ha_regel")} onClose={onClose} onSubmit={submit} submitLabel={tr("common.opslaan")} disabled={pending} error={error} wide>
      <div className="grid gap-3 sm:grid-cols-2">
        <Field label={tr("common.naam")} htmlFor="hr-id">
          <Input id="hr-id" value={id} onChange={(e) => setId(e.target.value)} disabled={!!rule} />
        </Field>
        <Field label={tr("common.soort")} htmlFor="hr-type">
          <Select id="hr-type" value={type} onChange={(e) => setType(e.target.value)} disabled={!!rule}>
            <option value="node-affinity">{tr("p.proxmox.ha.op_welke_hosts")}</option>
            <option value="resource-affinity">{tr("p.proxmox.ha.samen_of_apart")}</option>
          </Select>
        </Field>
      </div>
      <fieldset>
        <legend className="mb-1 text-sm font-medium">{tr("common.gasten")}</legend>
        <div className="grid max-h-40 gap-1 overflow-y-auto rounded border border-slate-200 p-2 text-sm sm:grid-cols-2 dark:border-slate-800">
          {sids.map((s) => (
            <label key={s} className="flex items-center gap-2">
              <input
                type="checkbox"
                checked={res.has(s)}
                onChange={() =>
                  setRes((x) => {
                    const n = new Set(x);
                    if (n.has(s)) n.delete(s);
                    else n.add(s);
                    return n;
                  })
                }
              />
              <span className="truncate">
                {s} {name(s) !== s ? name(s) : ""}
              </span>
            </label>
          ))}
        </div>
      </fieldset>
      {type === "node-affinity" ? (
        <>
          <fieldset>
            <legend className="mb-1 text-sm font-medium">{tr("p.proxmox.ha.hosts_hoger_getal_liever")}</legend>
            <NodesPicker nodes={nodes} value={nv} onChange={setNv} />
          </fieldset>
          <Check id="hr-strict" checked={strict} onChange={setStrict}>
            {tr("p.proxmox.ha.strikt_nooit_op_een_andere")}</Check>
        </>
      ) : (
        <Field label={tr("common.regel")} htmlFor="hr-aff">
          <Select id="hr-aff" value={affinity} onChange={(e) => setAffinity(e.target.value)}>
            <option value="negative">{tr("p.proxmox.ha.nooit_samen_op_een_host_2")}</option>
            <option value="positive">{tr("p.proxmox.ha.altijd_samen_op_een_host")}</option>
          </Select>
        </Field>
      )}
      <Field label={tr("common.opmerking")} htmlFor="hr-c">
        <Input id="hr-c" value={comment} onChange={(e) => setComment(e.target.value)} />
      </Field>
      <Check id="hr-en" checked={enabled} onChange={setEnabled}>
        {tr("common.aan")}</Check>
    </FormModal>
  );
}

function GroupsCard({ groups, nodes, isAdmin, run, pending }: { dc: Datacenter; groups: HaGroup[]; nodes: string[]; isAdmin: boolean; run: Runner; pending: boolean }) {
  const [edit, setEdit] = useState<HaGroup | "new" | null>(null);
  const remove = async (g: HaGroup) => {
    if (await askConfirm(tr("p.proxmox.ha.groep_verwijderen_gasten_in_deze", { group: g.group }))) void run({ method: "delete", path: `/cluster/ha/groups/${g.group}` });
  };
  return (
    <Card
      title={
        <span className="flex items-center justify-between gap-2">
          <span>{tr("p.proxmox.ha.ha_groepen")}</span>
          {isAdmin && (
            <Button variant="secondary" disabled={pending} onClick={() => setEdit("new")}>
              {tr("p.proxmox.ha.groep_toevoegen")}</Button>
          )}
        </span>
      }
    >
      {groups.length === 0 ? (
        <Empty>{tr("p.proxmox.ha.geen_groepen_ha_mag_elke")}</Empty>
      ) : (
        <ul className="divide-y divide-slate-100 dark:divide-slate-800">
          {groups.map((g) => (
            <li key={g.group} className="flex items-start justify-between gap-3 py-2 text-sm">
              <div>
                <span className="font-medium">{g.group}</span>: {parseNodes(g.nodes).map((n) => n.node + (n.prio ? ` (${n.prio})` : "")).join(", ")}{" "}
                {g.restricted ? <Badge>{tr("p.proxmox.ha.alleen_deze_hosts")}</Badge> : null} {g.nofailback ? <Badge>{tr("p.proxmox.ha.niet_terug")}</Badge> : null}
              </div>
              {isAdmin && (
                <ActionMenu
                  disabled={pending}
                  items={[
                    { label: tr("common.wijzigen"), onClick: () => setEdit(g) },
                    { label: tr("common.verwijderen"), onClick: () => void remove(g), danger: true },
                  ]}
                />
              )}
            </li>
          ))}
        </ul>
      )}
      {edit && <GroupDialog group={edit === "new" ? null : edit} nodes={nodes} run={run} pending={pending} onClose={() => setEdit(null)} />}
    </Card>
  );
}

function GroupDialog({ group, nodes, run, pending, onClose }: { group: HaGroup | null; nodes: string[]; run: Runner; pending: boolean; onClose: () => void }) {
  const [id, setId] = useState(group?.group ?? "");
  const [nv, setNv] = useState<Record<string, string | null>>(() => Object.fromEntries(parseNodes(group?.nodes).map((n) => [n.node, n.prio])));
  const [restricted, setRestricted] = useState(!!group?.restricted);
  const [nofailback, setNofailback] = useState(!!group?.nofailback);
  const error = !/^[A-Za-z][A-Za-z0-9_-]{1,63}$/.test(id) ? tr("p.proxmox.ha.geef_de_groep_een_naam") : !joinNodes(nv) ? tr("p.proxmox.ha.kies_minstens_een_host") : null;
  const submit = () => {
    const p = { nodes: joinNodes(nv), restricted: restricted ? "1" : "0", nofailback: nofailback ? "1" : "0" };
    const call = group ? { method: "set" as const, path: `/cluster/ha/groups/${group.group}`, params: p } : { method: "create" as const, path: "/cluster/ha/groups", params: { ...p, group: id } };
    void run(call).then((ok) => ok && onClose());
  };
  return (
    <FormModal title={group ? tr("p.proxmox.ha.groep", { group: group.group }) : tr("p.proxmox.ha.nieuwe_ha_groep")} onClose={onClose} onSubmit={submit} submitLabel={tr("common.opslaan")} disabled={pending} error={error}>
      <Field label={tr("common.naam")} htmlFor="hg-id">
        <Input id="hg-id" value={id} onChange={(e) => setId(e.target.value)} disabled={!!group} />
      </Field>
      <fieldset>
        <legend className="mb-1 text-sm font-medium">{tr("p.proxmox.ha.hosts_hoger_getal_liever")}</legend>
        <NodesPicker nodes={nodes} value={nv} onChange={setNv} />
      </fieldset>
      <Check id="hg-r" checked={restricted} onChange={setRestricted}>
        {tr("p.proxmox.ha.alleen_op_deze_hosts")}</Check>
      <Check id="hg-n" checked={nofailback} onChange={setNofailback}>
        {tr("p.proxmox.ha.niet_vanzelf_terug_naar_de")}</Check>
    </FormModal>
  );
}
