"use client";

import Link from "next/link";
import { useState } from "react";
import { Modal } from "@/components/Modal";
import { ago, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { Alert, Badge, Button, Card, Select, cx } from "@/components/ui";
import { ApiError } from "@/lib/api/client";
import {
  classLabel,
  firewallState,
  modeLabel,
  originLabel,
  ruleText,
  useApplyFirewallNode,
  useDisableFirewallNode,
  useFirewallNode,
  useRefreshFirewallNode,
  useRollbackFirewallNode,
  useSetFirewallNodes,
  type FirewallEntry,
  type FirewallNode,
} from "@/lib/firewall";
import { tr, fmtLocale } from "@/lib/tr";

export const timeFmt = new Intl.DateTimeFormat(fmtLocale(), { dateStyle: "short", timeStyle: "short" });
export const hourFmt = new Intl.DateTimeFormat(fmtLocale(), { hour: "2-digit", minute: "2-digit" });

export function errText(e: unknown) {
  return e instanceof ApiError ? e.message : tr("common.er_ging_iets_mis");
}

function fromText(e: FirewallEntry) {
  if (e.state === "docker") return tr("c.firewall.firewallnodeview.docker_zet_ze_zelf_open");
  if (e.state !== "open") return e.note || "dicht";
  if (e.from.length === 1 && e.from[0] === "any") return "iedereen";
  return e.from.join(", ");
}

export function EntryState({ e }: { e: FirewallEntry }) {
  switch (e.state) {
    case "open":
      return <Badge tone={e.class === "any" ? "amber" : "green"}>{tr("c.firewall.firewallnodeview.open", { v: classLabel[e.class] ?? e.class })}</Badge>;
    case "docker":
      return <Badge tone="blue">{tr("c.firewall.firewallnodeview.via_docker")}</Badge>;
    case "ignored":
      return <Badge>{tr("common.f.ufw_laat_toe")}</Badge>;
  }
  return <Badge>{tr("c.firewall.firewallnodeview.dicht")}</Badge>;
}

/** De poorten van het plan en het verschil met de node. */
export function PlanView({ n }: { n: FirewallNode }) {
  const p = n.plan;
  if (!p) return <p className="text-sm text-slate-500">{tr("c.firewall.firewallnodeview.nog_geen_plan_de_stand")}</p>;
  const d = n.diff;
  return (
    <div className="space-y-4">
      {p.warnings.length > 0 && (
        <Alert kind="info">
          <ul className="list-disc pl-4">
            {p.warnings.map((w) => (
              <li key={w}>{w}</li>
            ))}
          </ul>
        </Alert>
      )}
      <div className="overflow-x-auto">
        <table className={tableClass}>
          <thead>
            <tr>
              <th className={thClass}>{tr("common.poort")}</th>
              <th className={thClass}>{tr("c.firewall.firewallnodeview.software")}</th>
              <th className={thClass}>{tr("common.stand")}</th>
              <th className={thClass}>{tr("c.firewall.firewallnodeview.voor_wie")}</th>
              <th className={thClass}>{tr("c.firewall.firewallnodeview.waarom")}</th>
            </tr>
          </thead>
          <tbody>
            {p.entries
              .filter((e) => e.state !== "ignored")
              .map((e) => (
                <tr key={`${e.proto}/${e.port}/${e.class}`}>
                  <td className={cx(tdClass, "font-mono text-xs")}>{e.port ? `${e.port}/${e.proto}` : e.proto}</td>
                  <td className={tdClass}>
                    {e.software || <span className="text-slate-500">{e.process || "?"}</span>}
                    {e.label && <span className="text-slate-500"> · {e.label}</span>}
                    {e.unknown && (
                      <span className="ml-1">
                        <Badge tone="amber">{tr("common.onbekend_2")}</Badge>
                      </span>
                    )}
                  </td>
                  <td className={tdClass}>
                    <EntryState e={e} />
                  </td>
                  <td className={cx(tdClass, "max-w-xs break-words font-mono text-xs")}>{fromText(e)}</td>
                  <td className={cx(tdClass, "text-xs text-slate-500")}>
                    {originLabel[e.origin] ?? e.origin}
                    {e.note && e.state === "open" ? ` · ${e.note}` : ""}
                  </td>
                </tr>
              ))}
          </tbody>
        </table>
      </div>
      {d && (
        <div>
          <h3 className="mb-1 text-sm font-semibold">{tr("c.firewall.firewallnodeview.verschil_met_de_node")}</h3>
          {d.add.length + d.adopt.length + d.remove.length === 0 ? (
            <p className="text-sm text-slate-500">
              {tr("c.firewall.firewallnodeview.de_regels_op_de_node")}{n.status?.active ? "" : tr("c.firewall.firewallnodeview.maar_ufw_staat_uit")}{tr("c.firewall.firewallnodeview.regels_van_clusterforge", { count: d.keep.length })}{d.foreign.length > 0 && tr("c.firewall.node.andere_blijven", { count: d.foreign.length })}.
            </p>
          ) : (
            <ul className="space-y-0.5 font-mono text-xs">
              {d.add.map((r) => (
                <li key={"a" + ruleText(r)} className="text-emerald-700 dark:text-emerald-400">
                  + {ruleText(r)}
                </li>
              ))}
              {d.adopt.map((r) => (
                <li key={"o" + ruleText(r)} className="text-sky-700 dark:text-sky-300">
                  ~ {ruleText(r)} {" "}{tr("c.firewall.firewallnodeview.overnemen")}</li>
              ))}
              {d.remove.map((r) => (
                <li key={"r" + ruleText(r)} className="text-red-700 dark:text-red-400">
                  − {ruleText(r)}
                  {!r.comment?.startsWith("cf:") && tr("c.firewall.firewallnodeview.niet_van_clusterforge_strikt_staat")}
                </li>
              ))}
            </ul>
          )}
          {n.status && !n.status.active && (
            <p className="mt-1 text-xs text-slate-500">
              {tr("c.firewall.firewallnodeview.bij_toepassen_gaat_ufw_aan")}{!n.status.installed && tr("c.firewall.firewallnodeview.ufw_wordt_eerst_geinstalleerd")}
            </p>
          )}
          {d.foreign.length > 0 && (
            <p className="mt-1 text-xs text-slate-500">{tr("c.firewall.firewallnodeview.blijven_staan_niet_van_clusterforge", { v: d.foreign.map(ruleText).join("; ") })}</p>
          )}
        </div>
      )}
    </div>
  );
}

/** Knoppen voor een node; gedeeld door de pagina en de kaart. */
export function NodeActions({ n, onMsg, compact }: { n: FirewallNode; onMsg: (m: string) => void; compact?: boolean }) {
  const set = useSetFirewallNodes();
  const refresh = useRefreshFirewallNode();
  const apply = useApplyFirewallNode();
  const rollback = useRollbackFirewallNode();
  const disable = useDisableFirewallNode();
  const [confirmDisable, setConfirmDisable] = useState(false);
  const onErr = (e: unknown) => onMsg(errText(e));
  const busy = !n.online || n.apply_running;
  return (
    <span className="flex flex-wrap items-center gap-2">
      <Select
        aria-label={tr("common.stand")}
        value={n.mode}
        disabled={!n.supported || set.isPending}
        onChange={(e) =>
          set.mutate(
            { node_ids: [n.node_id], mode: e.target.value as "off" | "preview" | "managed" },
            {
              onSuccess: (r) =>
                onMsg(
                  (r as { skipped: string[] }).skipped.join("; ") ||
                    (e.target.value === "managed" ? tr("c.firewall.firewallnodeview.beheerd_het_plan_wordt_zo") : tr("c.firewall.firewallnodeview.stand_gewijzigd")),
                ),
              onError: onErr,
            },
          )
        }
        className="w-auto"
      >
        <option value="off">{tr("common.uit")}</option>
        <option value="preview">{tr("c.firewall.firewallnodeview.voorbeeld")}</option>
        <option value="managed">{tr("c.firewall.firewallnodeview.beheerd")}</option>
      </Select>
      {n.mode !== "off" && (
        <>
          <Button variant="secondary" disabled={refresh.isPending || busy} onClick={() => refresh.mutate(n.node_id, { onError: onErr })}>
            {refresh.isPending ? tr("c.firewall.firewallnodeview.ophalen") : tr("c.firewall.firewallnodeview.voorbeeld_vernieuwen")}
          </Button>
          <Button
            disabled={apply.isPending || busy || !n.plan}
            onClick={() => apply.mutate(n.node_id, { onSuccess: () => onMsg(tr("c.firewall.firewallnodeview.toepassen_gestart_volg_het_in")), onError: onErr })}
          >
            {tr("c.firewall.firewallnodeview.toepassen")}</Button>
          {n.status?.pending && (
            <Button variant="danger" disabled={rollback.isPending} onClick={() => rollback.mutate(n.node_id, { onSuccess: () => onMsg(tr("c.firewall.firewallnodeview.rolled_back")), onError: onErr })}>
              {tr("c.firewall.firewallnodeview.terugdraaien")}</Button>
          )}
          {!compact && n.status?.active && (
            <Button variant="secondary" disabled={disable.isPending || busy} onClick={() => setConfirmDisable(true)}>
              {tr("c.firewall.node.ufw_uitschakelen")}
            </Button>
          )}
        </>
      )}
      {n.apply_job_id && (
        <Link href={`/taken/detail?id=${n.apply_job_id}`} className="text-sm text-brand-700 hover:underline dark:text-sky-300">
          {tr("c.firewall.firewallnodeview.laatste_taak")}</Link>
      )}
      {confirmDisable && (
        <Modal title={tr("c.firewall.firewallnodeview.ufw_uitschakelen_op", { hostname: n.hostname })} onClose={() => setConfirmDisable(false)}>
          <p className="text-sm">
            {tr("c.firewall.firewallnodeview.alle_poorten_staan_dan_open")}</p>
          <div className="mt-4 flex justify-end gap-2">
            <Button variant="secondary" onClick={() => setConfirmDisable(false)}>
              {tr("common.annuleren")}</Button>
            <Button
              variant="danger"
              onClick={() =>
                disable.mutate(n.node_id, {
                  onSuccess: () => {
                    setConfirmDisable(false);
                    onMsg(tr("c.firewall.firewallnodeview.ufw_is_uitgeschakeld"));
                  },
                  onError: (e) => {
                    setConfirmDisable(false);
                    onErr(e);
                  },
                })
              }
            >
              {tr("c.firewall.firewallnodeview.uitschakelen")}</Button>
          </div>
        </Modal>
      )}
    </span>
  );
}

/** Kaart Firewall op de pagina van een node (fase 16). */
export function FirewallNodeCard({ nodeId, isAdmin }: { nodeId: string; isAdmin: boolean }) {
  const d = useFirewallNode(nodeId);
  const [msg, setMsg] = useState<string | null>(null);
  const [show, setShow] = useState(false);
  if (!d.data) return null;
  const n = d.data.node;
  const st = firewallState(n);
  const open = n.plan?.entries.filter((e) => e.state === "open") ?? [];
  const blocked = d.data.traffic;
  return (
    <Card
      title={
        <span className="flex flex-wrap items-center justify-between gap-2">
          <span className="flex items-center gap-2">
            {tr("c.firewall.firewallnodeview.firewall")}{" "}<Badge tone={st.tone}>{st.label}</Badge>
            {n.status?.version && <span className="text-xs font-normal text-slate-500">{tr("c.firewall.firewallnodeview.ufw", { version: n.status.version })}</span>}
          </span>
          <span className="flex flex-wrap items-center gap-2">
            {isAdmin && <NodeActions n={n} onMsg={setMsg} compact />}
            <Link href={`/firewall?tab=verkeer&node_id=${n.node_id}`} className="text-sm text-brand-700 hover:underline dark:text-sky-300">
              {tr("c.firewall.firewallnodeview.verkeer")}</Link>
          </span>
        </span>
      }
    >
      <div className="space-y-3 text-sm">
        {msg && <Alert kind="info">{msg}</Alert>}
        {n.mode === "off" ? (
          <p className="text-slate-500">{tr("c.firewall.firewallnodeview.clusterforge_beheert_de_firewall_van")}</p>
        ) : (
          <>
            <p>
              <span className="font-medium">{open.length}</span> {" "}{tr("c.firewall.firewallnodeview.poorten_open")}{n.plan && (
                <>
                  : <span className="font-mono text-xs">{open.map((e) => (e.port ? `${e.port}/${e.proto}` : e.proto)).join(", ")}</span>
                </>
              )}
              {tr("c.firewall.firewallnodeview.stand", { v: modeLabel[n.mode] })}{n.applied_at && tr("c.firewall.firewallnodeview.laatst_toegepast", { v: ago(n.applied_at) })}.
            </p>
            {n.apply_error && <Alert>{n.apply_error}</Alert>}
            {n.diff && n.diff.add.length + n.diff.adopt.length + n.diff.remove.length > 0 && (
              <p className="text-amber-700 dark:text-amber-400">
                {tr("c.firewall.firewallnodeview.verschil_met_de_node_erbij", { count: n.diff.add.length, count2: n.diff.remove.length })}{n.diff.adopt.length > 0 && tr("c.firewall.firewallnodeview.over_te_nemen", { count: n.diff.adopt.length })}.
              </p>
            )}
            <p>
              {tr("c.firewall.firewallnodeview.pogingen_naar_dichte_poorten_24")}{" "}<span className="font-medium tabular-nums">{n.blocked_24h}</span>
              {blocked.length > 0 &&
                ` — ${tr("c.firewall.node.meest")} ${blocked
                  .slice(0, 3)
                  .map((t) => `${t.src} → ${t.port || t.proto}`)
                  .join(", ")}`}
            </p>
            <button className="text-brand-700 hover:underline dark:text-sky-300" onClick={() => setShow(true)}>
              {tr("c.firewall.firewallnodeview.plan_en_verschil_bekijken")}</button>
          </>
        )}
      </div>
      {show && (
        <Modal title={tr("c.firewall.firewallnodeview.firewall_van", { hostname: n.hostname })} onClose={() => setShow(false)} wide>
          <PlanView n={n} />
        </Modal>
      )}
    </Card>
  );
}
