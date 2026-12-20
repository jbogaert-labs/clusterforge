"use client";

import { Tabs } from "@/components/Tabs";
import Link from "next/link";
import { useRouter, useSearchParams } from "next/navigation";
import { Suspense, useState } from "react";
import { NodeActions, PlanView, errText, hourFmt, timeFmt } from "@/components/firewall/FirewallNodeView";
import { Modal } from "@/components/Modal";
import { ago, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { Alert, Badge, Button, Card, Field, Input, PageHeader, Select, Textarea, cx } from "@/components/ui";
import {
  classLabel,
  firewallState,
  useAddFirewallRule,
  useDeleteFirewallRule,
  useFirewall,
  useFirewallSettings,
  useFirewallTraffic,
  useSetFirewallNodes,
  type FirewallCell,
  type FirewallCluster,
  type FirewallNode,
  type FirewallOverview,
  type HourCount,
} from "@/lib/firewall";
import { useIsAdmin } from "@/lib/inventory";
import { tr, fmtLocale } from "@/lib/tr";

const tabs = [
  { key: "overzicht", label: tr("common.overzicht") },
  { key: "verkeer", label: tr("p.firewall.verkeer_naar_dichte_poorten") },
  { key: "nodes", label: tr("common.nodes") },
  { key: "regels", label: tr("p.firewall.eigen_regels") },
  { key: "catalogus", label: tr("p.firewall.catalogus") },
  { key: "instellingen", label: tr("common.instellingen") },
] as const;
type Tab = (typeof tabs)[number]["key"];

export default function FirewallPage() {
  return (
    <Suspense>
      <Firewall />
    </Suspense>
  );
}

function Firewall() {
  const params = useSearchParams();
  const router = useRouter();
  const tab = (tabs.find((t) => t.key === params.get("tab"))?.key ?? "overzicht") as Tab;
  const data = useFirewall();
  const isAdmin = useIsAdmin();
  const setTab = (t: Tab) => router.replace(`/firewall?tab=${t}`);

  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("common.firewall")}
        description={tr("p.firewall.clusterforge_beheert_ufw_op_de")}
      />
      <Tabs tabs={tabs} value={tab} onChange={setTab} />
      {data.isPending && <p className="text-sm text-slate-500">{tr("p.firewall.firewall_van_de_nodes_laden")}</p>}
      {data.isError && (
        <Alert>
          {tr("p.firewall.firewall_laden_mislukte", { v: data.error instanceof Error && data.error.message ? `: ${data.error.message}` : "" })}{" "}
          <button type="button" className="underline" onClick={() => data.refetch()}>
            {tr("common.opnieuw")}</button>
        </Alert>
      )}
      {data.data && tab === "overzicht" && <OverviewTab o={data.data} isAdmin={isAdmin} goNodes={() => setTab("nodes")} />}
      {data.data && tab === "verkeer" && <TrafficTab o={data.data} isAdmin={isAdmin} />}
      {data.data && tab === "nodes" && <NodesTab o={data.data} isAdmin={isAdmin} />}
      {data.data && tab === "regels" && <RulesTab o={data.data} isAdmin={isAdmin} />}
      {data.data && tab === "catalogus" && <CatalogTab o={data.data} />}
      {data.data && tab === "instellingen" && <SettingsTab o={data.data} isAdmin={isAdmin} />}
    </div>
  );
}

function Tile({ label, value, tone, hint }: { label: string; value: string | number; tone?: "red" | "amber" | "green"; hint?: string }) {
  return (
    <div className="rounded-lg border border-slate-200 bg-white p-4 dark:border-slate-800 dark:bg-slate-900" title={hint}>
      <div className="text-xs font-medium uppercase tracking-wide text-slate-500">{label}</div>
      <div
        className={cx(
          "mt-1 text-2xl font-semibold tabular-nums",
          tone === "red" && "text-red-600 dark:text-red-400",
          tone === "amber" && "text-amber-600 dark:text-amber-400",
          tone === "green" && "text-emerald-600 dark:text-emerald-400",
        )}
      >
        {value}
      </div>
    </div>
  );
}

function Bars({ hourly, label }: { hourly: HourCount[]; label: string }) {
  const max = Math.max(1, ...hourly.map((h) => h.count));
  return (
    <>
      <div className="flex h-32 gap-1" role="img" aria-label={label}>
        {hourly.map((h) => (
          <div key={h.hour} className="flex h-full flex-1 flex-col justify-end" title={`${hourFmt.format(new Date(h.hour))}: ${h.count}`}>
            <div className="w-full rounded-t bg-red-500/70" style={{ height: `${(h.count / max) * 100}%`, minHeight: h.count > 0 ? 2 : 0 }} />
          </div>
        ))}
      </div>
      <div className="mt-1 flex justify-between text-xs text-slate-500">
        <span>{hourly[0] && hourFmt.format(new Date(hourly[0].hour))}</span>
        <span>{tr("common.nu_2")}</span>
      </div>
    </>
  );
}

function OverviewTab({ o, isAdmin, goNodes }: { o: FirewallOverview; isAdmin: boolean; goNodes: () => void }) {
  const s = o.stats;
  const enabled = s.managed + s.preview;
  return (
    <div className="space-y-6">
      {enabled === 0 && (
        <Alert kind="info">
          {tr("p.firewall.de_firewall_wordt_nog_op")}{" "}
          {isAdmin ? (
            <button className="font-medium underline" onClick={goNodes}>
              {tr("p.firewall.zet_nodes_op_voorbeeld_bij")}</button>
          ) : (
            tr("p.firewall.een_beheerder_zet_nodes_aan")
          )}
          {tr("p.firewall.je_ziet_dan_eerst_wat")}</Alert>
      )}
      <div className="grid grid-cols-2 gap-3 md:grid-cols-3 xl:grid-cols-6">
        <Tile label={tr("p.firewall.beheerd")} value={s.managed} hint={tr("p.firewall.nodes_waarop_clusterforge_de_regels")} />
        <Tile label={tr("common.voorbeeld_2")} value={s.preview} hint={tr("p.firewall.nodes_waarvan_je_het_plan")} />
        <Tile label={tr("p.firewall.ufw_aan")} value={`${s.active}/${enabled}`} tone={s.managed > 0 && s.active < s.managed ? "red" : undefined} />
        <Tile label={tr("p.firewall.open_poorten")} value={s.open_ports} hint={tr("p.firewall.over_alle_nodes_samen")} />
        <Tile label={tr("p.firewall.pogingen_24_u")} value={s.blocked_24h.toLocaleString(fmtLocale())} tone={s.blocked_24h > 0 ? "amber" : undefined} hint={tr("p.firewall.nieuwe_verbindingen_naar_dichte_poorten")} />
        <Tile label={tr("p.firewall.bronnen_24_u")} value={s.sources_24h} hint={tr("p.firewall.verschillende_afzenders")} />
      </div>
      {o.warnings.length > 0 && (
        <Card title={tr("common.waarschuwingen")}>
          <ul className="space-y-1 text-sm">
            {o.warnings.map((w, i) => (
              <li key={i}>
                <Link href={`/nodes/detail?id=${w.node_id}`} className="font-medium hover:underline">
                  {w.hostname}
                </Link>
                : {w.text}
              </li>
            ))}
          </ul>
        </Card>
      )}
      <Card title={tr("p.firewall.pogingen_naar_dichte_poorten_per")}>
        <Bars hourly={o.hourly} label={tr("p.firewall.pogingen_per_uur")} />
      </Card>
      {o.clusters.map((c) => (
        <ClusterMatrix key={c.id ?? "none"} c={c} nodes={o.nodes} />
      ))}
    </div>
  );
}

function Cell({ c, n }: { c: FirewallCell | undefined; n: FirewallNode | undefined }) {
  if (!c) return <span className="text-slate-500 dark:text-slate-400">—</span>;
  const managed = n?.mode === "managed";
  return (
    <span className="flex flex-col items-start gap-0.5">
      {c.state === "open" ? (
        <span title={c.from.join(", ")}>
          <Badge tone={c.class === "any" ? "amber" : "green"}>
            {classLabel[c.class] ?? c.class}
            {!c.applied && (managed ? tr("p.firewall.nog_niet") : " · plan")}
          </Badge>
        </span>
      ) : c.state === "docker" ? (
        <Badge tone="blue">{tr("common.docker")}</Badge>
      ) : (
        <Badge>{tr("common.dicht")}</Badge>
      )}
      {c.blocked_24h > 0 && (
        <Link href={`/firewall?tab=verkeer&node_id=${n?.node_id ?? ""}`} className="text-xs font-medium text-red-600 hover:underline dark:text-red-400">
          {c.blocked_24h.toLocaleString(fmtLocale())} {" "}{tr("common.geblokkeerd")}</Link>
      )}
    </span>
  );
}

function ClusterMatrix({ c, nodes }: { c: FirewallCluster; nodes: FirewallNode[] }) {
  const byId = new Map(nodes.map((n) => [n.node_id, n]));
  return (
    <Card
      title={
        <span className="flex flex-wrap items-center justify-between gap-2">
          <span>
            {c.id ? (
              <Link href={`/clusters/detail?id=${c.id}`} className="hover:underline">
                {c.name}
              </Link>
            ) : (
              c.name
            )}{" "}
            <span className="text-xs font-normal text-slate-500">{tr("p.firewall.wat_er_open_en_dicht")}</span>
          </span>
          {c.id && (
            <Link href={`/firewall?tab=verkeer&cluster_id=${c.id}`} className="text-sm font-normal text-brand-700 hover:underline dark:text-sky-300">
              {tr("p.firewall.verkeer_van_dit_cluster")}</Link>
          )}
        </span>
      }
    >
      <div className="overflow-x-auto">
        <table className={tableClass}>
          <thead>
            <tr>
              <th className={thClass}>{tr("common.poort")}</th>
              <th className={thClass}>{tr("common.software")}</th>
              {c.nodes.map((n) => {
                const fn = byId.get(n.id);
                const st = fn ? firewallState(fn) : null;
                return (
                  <th key={n.id} className={thClass}>
                    <Link href={`/nodes/detail?id=${n.id}`} className="hover:underline">
                      {n.hostname}
                    </Link>
                    {st && (
                      <div className="mt-0.5 font-normal normal-case">
                        <Badge tone={st.tone}>{st.label}</Badge>
                      </div>
                    )}
                  </th>
                );
              })}
            </tr>
          </thead>
          <tbody>
            {c.ports.map((p) => (
              <tr key={`${p.proto}/${p.port}`}>
                <td className={cx(tdClass, "font-mono text-xs")}>{p.port ? `${p.port}/${p.proto}` : p.proto}</td>
                <td className={tdClass}>
                  {p.software || <span className="text-slate-500">{tr("common.onbekend_2")}</span>}
                  {p.label && <span className="text-slate-500"> · {p.label}</span>}
                </td>
                {c.nodes.map((n) => (
                  <td key={n.id} className={tdClass}>
                    <Cell c={p.cells[n.id]} n={byId.get(n.id)} />
                  </td>
                ))}
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      <p className="mt-2 text-xs text-slate-500">
        {tr("p.firewall.alle_andere_poorten_zijn_dicht")}</p>
    </Card>
  );
}

function TrafficTab({ o, isAdmin }: { o: FirewallOverview; isAdmin: boolean }) {
  const params = useSearchParams();
  const [clusterId, setClusterId] = useState(params.get("cluster_id") ?? "");
  const [nodeId, setNodeId] = useState(params.get("node_id") ?? "");
  const [hours, setHours] = useState(24);
  const q = useFirewallTraffic({ cluster_id: clusterId || undefined, node_id: nodeId || undefined, hours, limit: 500 });
  const add = useAddFirewallRule();
  const [msg, setMsg] = useState<string | null>(null);
  const clusters = o.clusters.filter((c) => c.id);
  const items = q.data?.items ?? [];
  return (
    <div className="space-y-4">
      <p className="text-sm text-slate-600 dark:text-slate-400">
        {tr("p.firewall.nieuwe_verbindingen_die_ufw_weggooide")}{" "}<Badge tone="amber">{tr("p.firewall.clusterlid")}</Badge> {" "}{tr("p.firewall.dat_op_een_dichte_poort")}</p>
      <div className="flex flex-wrap gap-2">
        <Select aria-label={tr("common.cluster")} value={clusterId} onChange={(e) => setClusterId(e.target.value)} className="w-auto">
          <option value="">{tr("common.alle_clusters")}</option>
          {clusters.map((c) => (
            <option key={c.id} value={c.id ?? ""}>
              {c.name}
            </option>
          ))}
        </Select>
        <Select aria-label={tr("common.node")} value={nodeId} onChange={(e) => setNodeId(e.target.value)} className="w-auto">
          <option value="">{tr("common.alle_nodes")}</option>
          {o.nodes
            .filter((n) => n.mode !== "off")
            .map((n) => (
              <option key={n.node_id} value={n.node_id}>
                {n.hostname}
              </option>
            ))}
        </Select>
        <Select aria-label={tr("common.periode")} value={hours} onChange={(e) => setHours(Number(e.target.value))} className="w-auto">
          <option value={24}>{tr("common.n24_uur")}</option>
          <option value={168}>{tr("common.n7_dagen")}</option>
          <option value={720}>{tr("common.n30_dagen")}</option>
        </Select>
      </div>
      {msg && <Alert kind="info">{msg}</Alert>}
      {q.data && (
        <Card title={tr("p.firewall.per_uur_24_u")}>
          <Bars hourly={q.data.hourly} label={tr("p.firewall.pogingen_per_uur")} />
        </Card>
      )}
      <div className="overflow-x-auto">
        <table className={tableClass}>
          <thead>
            <tr>
              <th className={thClass}>{tr("common.laatst")}</th>
              <th className={thClass}>{tr("common.naar")}</th>
              <th className={thClass}>{tr("common.poort")}</th>
              <th className={thClass}>{tr("common.van_2")}</th>
              <th className={cx(thClass, "text-right")}>{tr("common.pakketten")}</th>
              {isAdmin && <th className={thClass} />}
            </tr>
          </thead>
          <tbody>
            {items.length === 0 && (
              <tr>
                <td className={tdClass} colSpan={6}>
                  <span className="text-slate-500">{q.isLoading ? tr("common.laden") : tr("p.firewall.geen_verkeer_naar_dichte_poorten")}</span>
                </td>
              </tr>
            )}
            {items.map((t) => (
              <tr key={`${t.node_id}/${t.src}/${t.proto}/${t.port}`}>
                <td className={cx(tdClass, "whitespace-nowrap text-xs")} title={timeFmt.format(new Date(t.last))}>
                  {ago(t.last)}
                </td>
                <td className={tdClass}>
                  <Link href={`/nodes/detail?id=${t.node_id}`} className="hover:underline">
                    {t.hostname}
                  </Link>
                  {t.cluster_name && <span className="text-xs text-slate-500"> · {t.cluster_name}</span>}
                </td>
                <td className={tdClass}>
                  <span className="font-mono text-xs">{t.port ? `${t.port}/${t.proto}` : t.proto}</span>
                  {t.software && <span className="text-xs text-slate-500"> · {t.software}</span>}
                </td>
                <td className={tdClass}>
                  <span className="font-mono text-xs">{t.src}</span>
                  {t.src_node && (
                    <span className="ml-1">
                      <Badge tone={t.same_cluster ? "amber" : "slate"}>{t.same_cluster ? tr("p.firewall.clusterlid_f", { v: t.src_node }) : t.src_node}</Badge>
                    </span>
                  )}
                </td>
                <td className={cx(tdClass, "text-right tabular-nums")}>{t.count.toLocaleString(fmtLocale())}</td>
                {isAdmin && (
                  <td className={tdClass}>
                    {t.same_cluster && t.cluster_id && t.port > 0 && (t.proto === "tcp" || t.proto === "udp") && (
                      <Button
                        variant="secondary"
                        disabled={add.isPending}
                        onClick={() =>
                          add.mutate(
                            { action: "open", proto: t.proto as "tcp" | "udp", port: String(t.port), source: "cluster", cluster_id: t.cluster_id ?? undefined, comment: "na geblokkeerd verkeer" },
                            { onSuccess: () => setMsg(tr("p.firewall.staat_in_het_plan_open", { port: t.port, proto: t.proto, cluster_name: t.cluster_name })), onError: (e) => setMsg(errText(e)) },
                          )
                        }
                      >
                        {tr("p.firewall.openzetten_voor_het_cluster")}</Button>
                    )}
                  </td>
                )}
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </div>
  );
}

function NodesTab({ o, isAdmin }: { o: FirewallOverview; isAdmin: boolean }) {
  const set = useSetFirewallNodes();
  const [msg, setMsg] = useState<string | null>(null);
  const [show, setShow] = useState<FirewallNode | null>(null);
  const shown = show ? (o.nodes.find((n) => n.node_id === show.node_id) ?? show) : null;
  return (
    <div className="space-y-4">
      {isAdmin && (
        <div className="flex flex-wrap items-center gap-2">
          <Button
            variant="secondary"
            disabled={set.isPending}
            onClick={() =>
              set.mutate(
                { all: true, mode: "preview" },
                { onSuccess: (r) => setMsg((r as { skipped: string[] }).skipped.join("; ") || tr("p.firewall.alle_nodes_staan_op_voorbeeld")), onError: (e) => setMsg(errText(e)) },
              )
            }
          >
            {tr("p.firewall.voorbeeld_op_alle_nodes")}</Button>
          <span className="text-sm text-slate-500">{tr("p.firewall.voorbeeld_verandert_niets_op_de")}</span>
        </div>
      )}
      {msg && <Alert kind="info">{msg}</Alert>}
      <div className="overflow-x-auto">
        <table className={tableClass}>
          <thead>
            <tr>
              <th className={thClass}>{tr("common.node")}</th>
              <th className={thClass}>{tr("common.cluster")}</th>
              <th className={thClass}>{tr("common.stand")}</th>
              <th className={thClass}>{tr("p.firewall.plan")}</th>
              <th className={thClass}>{tr("common.verschil")}</th>
              <th className={thClass}>{tr("p.firewall.geblokkeerd_24_u")}</th>
              <th className={thClass}>{tr("common.toegepast")}</th>
              {isAdmin && <th className={thClass}>{tr("common.acties")}</th>}
            </tr>
          </thead>
          <tbody>
            {o.nodes.map((n) => {
              const st = firewallState(n);
              const open = n.plan?.entries.filter((e) => e.state === "open").length ?? 0;
              const d = n.diff;
              return (
                <tr key={n.node_id}>
                  <td className={tdClass}>
                    <Link href={`/nodes/detail?id=${n.node_id}`} className="font-medium hover:underline">
                      {n.hostname}
                    </Link>
                  </td>
                  <td className={tdClass}>{n.cluster_name || <span className="text-slate-500">—</span>}</td>
                  <td className={tdClass}>
                    <Badge tone={st.tone}>{st.label}</Badge>
                    {n.apply_error && <div className="mt-1 max-w-xs text-xs text-red-600 dark:text-red-400">{n.apply_error}</div>}
                  </td>
                  <td className={tdClass}>
                    {n.plan ? (
                      <button className="text-brand-700 hover:underline dark:text-sky-300" onClick={() => setShow(n)}>
                        {tr("p.firewall.open", { open })}</button>
                    ) : (
                      <span className="text-slate-500">—</span>
                    )}
                  </td>
                  <td className={cx(tdClass, "whitespace-nowrap font-mono text-xs")}>
                    {d ? (
                      d.add.length + d.adopt.length + d.remove.length === 0 ? (
                        <span className="text-slate-500">{tr("p.firewall.gelijk")}</span>
                      ) : (
                        <button onClick={() => setShow(n)} className="hover:underline">
                          <span className="text-emerald-700 dark:text-emerald-400">+{d.add.length}</span>{" "}
                          {d.adopt.length > 0 && <span className="text-sky-700 dark:text-sky-300">~{d.adopt.length} </span>}
                          <span className="text-red-700 dark:text-red-400">−{d.remove.length}</span>
                        </button>
                      )
                    ) : (
                      "—"
                    )}
                  </td>
                  <td className={cx(tdClass, "tabular-nums")}>{n.mode === "off" ? "—" : n.blocked_24h.toLocaleString(fmtLocale())}</td>
                  <td className={cx(tdClass, "text-xs")}>{n.applied_at ? ago(n.applied_at) : "—"}</td>
                  {isAdmin && (
                    <td className={tdClass}>
                      <NodeActions n={n} onMsg={setMsg} compact />
                    </td>
                  )}
                </tr>
              );
            })}
          </tbody>
        </table>
      </div>
      {shown && (
        <Modal title={tr("p.firewall.firewall_van", { hostname: shown.hostname })} onClose={() => setShow(null)} wide>
          <div className="space-y-4">
            {isAdmin && <NodeActions n={shown} onMsg={setMsg} />}
            <PlanView n={shown} />
          </div>
        </Modal>
      )}
    </div>
  );
}

function RulesTab({ o, isAdmin }: { o: FirewallOverview; isAdmin: boolean }) {
  const add = useAddFirewallRule();
  const del = useDeleteFirewallRule();
  const [form, setForm] = useState({ action: "open", proto: "tcp", port: "", source: "lan", scope: "", comment: "" });
  const [msg, setMsg] = useState<string | null>(null);
  const scopes = [
    ...o.clusters.filter((c) => c.id).map((c) => ({ value: `c:${c.id}`, label: `cluster ${c.name}` })),
    ...o.nodes.filter((n) => n.mode !== "off").map((n) => ({ value: `n:${n.node_id}`, label: `node ${n.hostname}` })),
  ];
  const submit = () => {
    const [kind, id] = form.scope.split(":");
    add.mutate(
      {
        action: form.action as "open" | "close",
        proto: form.proto as "tcp" | "udp",
        port: form.port.trim(),
        source: form.action === "open" ? form.source.trim() : undefined,
        comment: form.comment.trim() || undefined,
        cluster_id: kind === "c" ? id : undefined,
        node_id: kind === "n" ? id : undefined,
      },
      {
        onSuccess: () => {
          setMsg(tr("p.firewall.regel_bewaard_de_plannen_worden"));
          setForm({ ...form, port: "", comment: "" });
        },
        onError: (e) => setMsg(errText(e)),
      },
    );
  };
  return (
    <div className="space-y-4">
      <p className="text-sm text-slate-600 dark:text-slate-400">
        {tr("p.firewall.wat_de_herkenning_niet_weet")}{" "}<strong>{tr("common.open")}</strong> {" "}{tr("p.firewall.zet_een_poort_open_voor")}{" "}<strong>{tr("common.dicht")}</strong> {" "}{tr("p.firewall.houdt_een_poort_dicht_ook")}</p>
      <div className="overflow-x-auto">
        <table className={tableClass}>
          <thead>
            <tr>
              <th className={thClass}>{tr("p.firewall.geldt_voor")}</th>
              <th className={thClass}>{tr("common.actie")}</th>
              <th className={thClass}>{tr("common.poort")}</th>
              <th className={thClass}>{tr("common.bron")}</th>
              <th className={thClass}>{tr("p.firewall.commentaar")}</th>
              {isAdmin && <th className={thClass} />}
            </tr>
          </thead>
          <tbody>
            {o.rules.length === 0 && (
              <tr>
                <td className={tdClass} colSpan={6}>
                  <span className="text-slate-500">{tr("p.firewall.nog_geen_eigen_regels")}</span>
                </td>
              </tr>
            )}
            {o.rules.map((r) => (
              <tr key={r.id}>
                <td className={tdClass}>{r.hostname ? `node ${r.hostname}` : r.cluster_name ? `cluster ${r.cluster_name}` : tr("p.firewall.alle_nodes")}</td>
                <td className={tdClass}>{r.action === "open" ? <Badge tone="green">{tr("p.firewall.open_2")}</Badge> : <Badge>{tr("common.dicht")}</Badge>}</td>
                <td className={cx(tdClass, "font-mono text-xs")}>
                  {r.port}/{r.proto}
                </td>
                <td className={tdClass}>{r.action === "open" ? (classLabel[r.source] ?? r.source) : "—"}</td>
                <td className={tdClass}>{r.comment}</td>
                {isAdmin && (
                  <td className={tdClass}>
                    <Button variant="secondary-danger" disabled={del.isPending} onClick={() => del.mutate(r.id, { onError: (e) => setMsg(errText(e)) })}>
                      {tr("common.verwijderen")}</Button>
                  </td>
                )}
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      {isAdmin && (
        <Card title={tr("common.regel_toevoegen")}>
          <div className="grid gap-3 md:grid-cols-3">
            <Field label={tr("p.firewall.geldt_voor")} htmlFor="fw-scope">
              <Select id="fw-scope" value={form.scope} onChange={(e) => setForm({ ...form, scope: e.target.value })}>
                <option value="">{tr("p.firewall.alle_nodes")}</option>
                {scopes.map((s) => (
                  <option key={s.value} value={s.value}>
                    {s.label}
                  </option>
                ))}
              </Select>
            </Field>
            <Field label={tr("common.actie")} htmlFor="fw-action">
              <Select id="fw-action" value={form.action} onChange={(e) => setForm({ ...form, action: e.target.value })}>
                <option value="open">{tr("p.firewall.open_2")}</option>
                <option value="close">{tr("common.dicht")}</option>
              </Select>
            </Field>
            <Field label={tr("common.poort")} htmlFor="fw-port" hint={tr("p.firewall.zoals_8443_of_2379_2380")}>
              <div className="flex gap-2">
                <Input id="fw-port" value={form.port} onChange={(e) => setForm({ ...form, port: e.target.value })} placeholder="8443" />
                <Select aria-label={tr("common.protocol")} value={form.proto} onChange={(e) => setForm({ ...form, proto: e.target.value })} className="w-24">
                  <option value="tcp">{tr("p.firewall.tcp")}</option>
                  <option value="udp">{tr("p.firewall.udp")}</option>
                </Select>
              </div>
            </Field>
            {form.action === "open" && (
              <Field label={tr("common.bron")} htmlFor="fw-source" hint={tr("p.firewall.lan_cluster_admin_any_containers")}>
                <Input id="fw-source" list="fw-classes" value={form.source} onChange={(e) => setForm({ ...form, source: e.target.value })} />
                <datalist id="fw-classes">
                  {o.classes.map((c) => (
                    <option key={c} value={c}>
                      {classLabel[c]}
                    </option>
                  ))}
                </datalist>
              </Field>
            )}
            <Field label={tr("p.firewall.commentaar")} htmlFor="fw-comment">
              <Input id="fw-comment" maxLength={60} value={form.comment} onChange={(e) => setForm({ ...form, comment: e.target.value })} />
            </Field>
          </div>
          {msg && (
            <div className="mt-3">
              <Alert kind="info">{msg}</Alert>
            </div>
          )}
          <div className="mt-3">
            <Button disabled={add.isPending || !form.port.trim()} onClick={submit}>
              {tr("common.toevoegen")}</Button>
          </div>
        </Card>
      )}
    </div>
  );
}

function CatalogTab({ o }: { o: FirewallOverview }) {
  return (
    <div className="space-y-3">
      <p className="text-sm text-slate-600 dark:text-slate-400">
        {tr("p.firewall.software_die_clusterforge_herkent_aan")}</p>
      <div className="overflow-x-auto">
        <table className={tableClass}>
          <thead>
            <tr>
              <th className={thClass}>{tr("common.software")}</th>
              <th className={thClass}>{tr("p.firewall.herkend_aan")}</th>
              <th className={thClass}>{tr("common.poorten")}</th>
              <th className={thClass}>{tr("p.firewall.andere_poorten")}</th>
            </tr>
          </thead>
          <tbody>
            {o.catalog.map((s) => (
              <tr key={s.key}>
                <td className={tdClass}>
                  {s.name}
                  {s.fixed && (
                    <div className="text-xs text-slate-500" title={tr("p.firewall.de_poorten_gaan_open_zodra")}>
                      {tr("p.firewall.ook_als_de_dienst_stilstaat")}</div>
                  )}
                </td>
                <td className={cx(tdClass, "font-mono text-xs")}>{[...(s.procs ?? []), ...(s.units ?? []).map((u) => u + ".service"), ...(s.images ?? [])].join(", ")}</td>
                <td className={tdClass}>
                  {s.vrrp && <div className="text-xs">{tr("p.firewall.vrrp_clusterleden")}</div>}
                  {s.ports.map((p) => (
                    <div key={`${p.proto}/${p.port}`} className="text-xs">
                      <span className="font-mono">
                        {p.port}/{p.proto}
                      </span>{" "}
                      · {classLabel[p.class] ?? p.class}
                      {p.label && <span className="text-slate-500"> ({p.label})</span>}
                    </div>
                  ))}
                </td>
                <td className={cx(tdClass, "text-xs")}>{s.default === "ignore" ? tr("common.f.ufw_laat_toe") : s.default ? classLabel[s.default] : tr("p.firewall.instelling")}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </div>
  );
}

function SettingsTab({ o, isAdmin }: { o: FirewallOverview; isAdmin: boolean }) {
  const save = useFirewallSettings();
  const s = o.settings;
  const [form, setForm] = useState({ ...s, lanText: s.lan.join("\n"), adminText: s.admin.join("\n") });
  const [msg, setMsg] = useState<{ ok: boolean; text: string } | null>(null);
  const lines = (t: string) =>
    t
      .split(/[\n,]/)
      .map((x) => x.trim())
      .filter(Boolean);
  const submit = () =>
    save.mutate(
      {
        auto_apply: form.auto_apply,
        lan: lines(form.lanText),
        admin: lines(form.adminText),
        ssh_from: form.ssh_from,
        unknown_ports: form.unknown_ports,
        strict: form.strict,
        confirm_seconds: Number(form.confirm_seconds),
        grace_hours: Number(form.grace_hours),
        monitor: form.monitor,
      },
      { onSuccess: () => setMsg({ ok: true, text: tr("p.firewall.bewaard_de_plannen_worden_opnieuw") }), onError: (e) => setMsg({ ok: false, text: errText(e) }) },
    );
  const check = (k: "auto_apply" | "strict" | "monitor", label: string, hint: string) => (
    <label className="flex items-start gap-2 text-sm">
      <input type="checkbox" className="mt-1" disabled={!isAdmin} checked={form[k]} onChange={(e) => setForm({ ...form, [k]: e.target.checked })} />
      <span>
        <span className="font-medium">{label}</span>
        <span className="block text-slate-500">{hint}</span>
      </span>
    </label>
  );
  return (
    <Card title={tr("common.instellingen")}>
      <div className="grid gap-4 md:grid-cols-2">
        <Field label={tr("p.firewall.eigen_netwerken_lan")} htmlFor="fw-lan" hint={tr("p.firewall.een_netwerk_per_regel_bron")}>
          <Textarea id="fw-lan" rows={4} disabled={!isAdmin} value={form.lanText} onChange={(e) => setForm({ ...form, lanText: e.target.value })} />
        </Field>
        <Field label={tr("p.firewall.beheernetwerken_admin")} htmlFor="fw-admin" hint={tr("p.firewall.bv_192_168_90_0")}>
          <Textarea id="fw-admin" rows={4} disabled={!isAdmin} value={form.adminText} onChange={(e) => setForm({ ...form, adminText: e.target.value })} />
        </Field>
        <Field label={tr("p.firewall.ssh_vanaf")} htmlFor="fw-ssh" hint={tr("p.firewall.ssh_gaat_nooit_dicht_dit")}>
          <Select id="fw-ssh" disabled={!isAdmin} value={form.ssh_from} onChange={(e) => setForm({ ...form, ssh_from: e.target.value as "lan" | "admin" | "any" })}>
            <option value="lan">{tr("p.firewall.eigen_netwerken")}</option>
            <option value="admin">{tr("p.firewall.beheernetwerken")}</option>
            <option value="any">{tr("common.iedereen")}</option>
          </Select>
        </Field>
        <Field label={tr("p.firewall.onbekende_poorten")} htmlFor="fw-unknown" hint={tr("p.firewall.software_die_de_catalogus_niet")}>
          <Select id="fw-unknown" disabled={!isAdmin} value={form.unknown_ports} onChange={(e) => setForm({ ...form, unknown_ports: e.target.value as "lan" | "closed" })}>
            <option value="lan">{tr("p.firewall.open_voor_de_eigen_netwerken")}</option>
            <option value="closed">{tr("common.dicht")}</option>
          </Select>
        </Field>
        <Field label={tr("p.firewall.wachttijd_bevestigen_seconden")} htmlFor="fw-confirm" hint={tr("p.firewall.zonder_bevestiging_zet_de_node")}>
          <Input id="fw-confirm" type="number" min={30} max={900} disabled={!isAdmin} value={form.confirm_seconds} onChange={(e) => setForm({ ...form, confirm_seconds: Number(e.target.value) })} />
        </Field>
        <Field label={tr("p.firewall.poorten_onthouden_uren")} htmlFor="fw-grace" hint={tr("p.firewall.zo_lang_blijft_een_poort")}>
          <Input id="fw-grace" type="number" min={0} max={720} disabled={!isAdmin} value={form.grace_hours} onChange={(e) => setForm({ ...form, grace_hours: Number(e.target.value) })} />
        </Field>
      </div>
      <div className="mt-4 space-y-3">
        {check("auto_apply", tr("p.firewall.automatisch_toepassen"), tr("p.firewall.op_beheerde_nodes_een_gewijzigd"))}
        {check("strict", tr("p.firewall.strikt"), tr("p.firewall.regels_die_niet_van_clusterforge"))}
        {check("monitor", tr("p.firewall.verkeer_naar_dichte_poorten_tellen"), tr("p.firewall.een_nflog_regel_in_ufw"))}
      </div>
      {msg && (
        <div className="mt-3">
          <Alert kind={msg.ok ? "success" : "error"}>{msg.text}</Alert>
        </div>
      )}
      {isAdmin && (
        <div className="mt-4">
          <Button disabled={save.isPending} onClick={submit}>
            {tr("common.bewaren_2")}</Button>
        </div>
      )}
      {!isAdmin && <p className="mt-3 text-sm text-slate-500">{tr("p.firewall.alleen_een_beheerder_kan_dit")}</p>}
    </Card>
  );
}
