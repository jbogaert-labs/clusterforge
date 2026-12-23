"use client";

import { askConfirm } from "@/components/Confirm";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { Fragment, Suspense, useMemo, useState } from "react";
import { useOpenFlag } from "@/lib/openFlag";
import { useUrlFilter } from "@/lib/urlFilter";
import { BackupBadge } from "@/components/backups/Backups";
import { AgentUpgradeCard } from "@/components/inventory/AgentUpgrades";
import { InstallAgent } from "@/components/inventory/InstallAgent";
import { NodeForm } from "@/components/inventory/NodeForm";
import { AgentBadge, Empty, LifecycleBadge, QueryState, StatusBadge, Tags, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { useNodeMenu } from "@/components/inventory/rowMenus";
import { RowMenu } from "@/components/list/RowMenu";
import { StatTile, StatTiles } from "@/components/list/StatTiles";
import { Badge, Button, Card, Input, PageHeader, Select } from "@/components/ui";
import { useBackups } from "@/lib/backups";
import {
  lifecycles,
  useCreateNode,
  useDeleteEnrollmentToken,
  useEnrollmentTokens,
  useIsAdmin,
  useNodes,
  type Node,
} from "@/lib/inventory";
import { tr, fmtLocale } from "@/lib/tr";

const nodeCount = (count: number) => (count === 1 ? tr("p.nodes.een_node") : tr("p.nodes.aantal_nodes", { count }));

export default function NodesPage() {
  return (
    <Suspense>
      <NodesInner />
    </Suspense>
  );
}

function NodesInner() {
  // De filters staan in het adres: ?zoek= vult het zoekveld, zoals vanuit
  // Aandacht ("ufw draait niet op 25 nodes"; de status van een node telt
  // ook mee, fase 47), ?cluster= toont alleen de nodes van dat cluster
  // (doorklikmenu van een cluster), ?lifecycle= en ?aandacht=1.
  const nodes = useNodes(true);
  const backups = useBackups();
  const backupOf = useMemo(
    () => new Map((backups.data?.items ?? []).filter((it) => it.node).map((it) => [it.node!.id, it.freshness])),
    [backups.data],
  );
  const isAdmin = useIsAdmin();
  const create = useCreateNode();
  const router = useRouter();
  const [adding, setAdding] = useState(false);
  const [installing, setInstalling] = useState(false);
  const [search, setSearch] = useUrlFilter("zoek");
  const [lifecycle, setLifecycle] = useUrlFilter("lifecycle");
  const [cluster, setCluster] = useUrlFilter("cluster");
  const [attentionParam, setAttentionParam] = useUrlFilter("aandacht");
  const onlyAttention = attentionParam === "1";
  const setOnlyAttention = (on: boolean) => setAttentionParam(on ? "1" : "");
  const nodeMenu = useNodeMenu();
  useOpenFlag("agent", isAdmin, () => setInstalling(true));

  // Aandacht is alles wat afwijkt; wat in orde is, toont de lijst niet
  // apart (groen is stil).
  const attentionOf = (n: Node) => ({
    drift: n.drift_status === "drift",
    backup: backupOf.get(n.id),
    badBackup: !!backupOf.get(n.id) && backupOf.get(n.id) !== "ok",
    lifecycle: n.lifecycle !== "active",
  });
  // Drift en een oude back-up staan in de kolom Aandacht, maar tellen niet
  // mee (beoordeling GUI v2, 20/12): bijna elke node had drift, waardoor
  // "aandacht" niets meer zei. Een node uit dienst vraagt nooit aandacht.
  const retired = (n: Node) => n.lifecycle === "decommissioned";
  const needsAttention = (n: Node) => !retired(n) && (!n.agent || (n.status !== "healthy" && n.status !== "unknown"));

  // De clusters met hun aantal nodes, voor de filter en de kopregels.
  const clusters = useMemo(() => {
    const m = new Map<string, { name: string; count: number }>();
    for (const n of nodes.data ?? []) {
      if (!n.cluster_id) continue;
      const c = m.get(n.cluster_id) ?? { name: n.cluster_name ?? "", count: 0 };
      c.count++;
      m.set(n.cluster_id, c);
    }
    return [...m.entries()].sort((a, b) => a[1].name.localeCompare(b[1].name, fmtLocale()));
  }, [nodes.data]);
  const looseCount = (nodes.data ?? []).filter((n) => !n.cluster_id).length;

  // Eén tabel, gesorteerd op cluster en naam; nodes zonder cluster onderaan.
  const rows = useMemo(() => {
    const s = search.trim().toLowerCase();
    const match = (n: Node) =>
      (lifecycle === "" || n.lifecycle === lifecycle) &&
      (cluster === "" || (cluster === "-" ? n.cluster_id === null : n.cluster_id === cluster)) &&
      (s === "" ||
        n.hostname.toLowerCase().includes(s) ||
        (n.primary_ip ?? "").includes(s) ||
        n.role.toLowerCase().includes(s) ||
        n.tags.some((t) => t.includes(s)) ||
        (n.cluster_name ?? "").toLowerCase().includes(s) ||
        n.status_reason.toLowerCase().includes(s));
    const key = (n: Node) => (n.cluster_id ? `0${n.cluster_name ?? ""}` : "1");
    return (nodes.data ?? [])
      // Uit dienst alleen als je daarop filtert.
      .filter((n) => lifecycle !== "" || !retired(n))
      .filter(match)
      .sort((a, b) => key(a).localeCompare(key(b), fmtLocale()) || a.hostname.localeCompare(b.hostname, fmtLocale(), { numeric: true }));
  }, [nodes.data, search, lifecycle, cluster]);
  const visible = onlyAttention ? rows.filter(needsAttention) : rows;

  // De tegels tellen nodes uit dienst niet mee.
  const all = (nodes.data ?? []).filter((n) => !retired(n));
  const retiredCount = (nodes.data ?? []).length - all.length;
  const healthy = all.filter((n) => n.agent && n.status === "healthy").length;
  const attention = all.filter(needsAttention).length;
  const noAgent = all.filter((n) => !n.agent).length;

  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("common.nodes")}
        description={tr("p.nodes.alle_servers_per_cluster")}
        actions={
          isAdmin &&
          !adding &&
          !installing && (
            <>
              <Button variant="secondary" onClick={() => setAdding(true)}>
                {tr("common.nieuwe_node")}</Button>
              <Button onClick={() => setInstalling(true)}>{tr("common.agent_installeren")}</Button>
            </>
          )
        }
      />

      {installing && (
        <Card title={tr("common.agent_installeren")}>
          <InstallAgent onClose={() => setInstalling(false)} />
        </Card>
      )}

      {adding && (
        <Card title={tr("common.nieuwe_node")}>
          <NodeForm
            submitLabel={tr("common.aanmaken")}
            onCancel={() => setAdding(false)}
            onSubmit={async (v) => {
              const n = await create.mutateAsync(v);
              router.push(`/nodes/detail?id=${n.id}`);
            }}
          />
        </Card>
      )}

      <QueryState q={nodes}>
        {nodes.data?.length === 0 ? (
          <Empty>
            {tr("p.nodes.nog_geen_nodes")}{" "}
            {isAdmin
              ? tr("p.nodes.installeer_de_agent_op_een")
              : tr("p.nodes.een_beheerder_kan_ze_toevoegen")}
          </Empty>
        ) : (
          <>
            <StatTiles>
              <StatTile label={tr("common.nodes")} value={all.length} hint={tr("p.nodes.in_clusters", { count: clusters.length })} />
              <StatTile label={tr("common.gezond")} value={healthy} tone={healthy === all.length ? "green" : undefined} />
              <StatTile label={tr("c.list.aandacht")} value={attention} tone={attention > 0 ? "amber" : "green"} />
              <StatTile label={tr("common.geen_agent")} value={noAgent} tone={noAgent > 0 ? "amber" : undefined} />
            </StatTiles>
            <div className="flex flex-wrap items-center gap-2">
              <Input
                className="max-w-xs"
                placeholder={tr("p.nodes.zoeken_op_hostname_ip_rol")}
                aria-label={tr("common.zoeken")}
                value={search}
                onChange={(e) => setSearch(e.target.value)}
              />
              <Select className="w-auto" aria-label={tr("common.cluster")} value={cluster} onChange={(e) => setCluster(e.target.value)}>
                <option value="">{tr("p.nodes.elk_cluster")}</option>
                {clusters.map(([id, c]) => (
                  <option key={id} value={id}>
                    {c.name} ({c.count})
                  </option>
                ))}
                {looseCount > 0 && (
                  <option value="-">
                    {tr("common.zonder_cluster_2")} ({looseCount})
                  </option>
                )}
              </Select>
              <Select className="w-auto" aria-label={tr("common.lifecycle")} value={lifecycle} onChange={(e) => setLifecycle(e.target.value)}>
                <option value="">{tr("p.nodes.elke_lifecycle")}</option>
                {lifecycles.map((l) => (
                  <option key={l.value} value={l.value}>
                    {l.label}
                  </option>
                ))}
              </Select>
              <label className="flex items-center gap-2 rounded-md border border-slate-300 px-3 py-1.5 text-sm dark:border-slate-700">
                <input type="checkbox" checked={onlyAttention} onChange={(e) => setOnlyAttention(e.target.checked)} />
                {tr("c.list.alleen_met_aandacht")}
              </label>
              {visible.length !== all.length && (
                <span className="text-sm text-slate-500" aria-live="polite">
                  {tr("c.list.getoond", { shown: visible.length, total: all.length })}
                </span>
              )}
              {lifecycle === "" && retiredCount > 0 && (
                <button type="button" className="text-sm text-sky-700 underline dark:text-sky-400" onClick={() => setLifecycle("decommissioned")}>
                  {tr("p.nodes.uit_dienst_verborgen", { count: retiredCount })}
                </button>
              )}
            </div>
            <div className="overflow-x-auto rounded-lg border border-slate-200 bg-white dark:border-slate-800 dark:bg-slate-900">
              <table className={tableClass}>
                <thead className="border-b border-slate-200 dark:border-slate-800">
                  <tr>
                    <th className={thClass}>{tr("common.node")}</th>
                    <th className={thClass}>{tr("common.rol")}</th>
                    <th className={thClass}>{tr("common.ip_adres")}</th>
                    <th className={thClass}>{tr("common.status")}</th>
                    <th className={thClass}>{tr("c.list.aandacht")}</th>
                    <th className={thClass}>{tr("common.tags")}</th>
                    <th className={`${thClass} relative`}>
                      <span className="sr-only">{tr("c.list.acties")}</span>
                    </th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                  {visible.map((n, idx) => {
                    const a = attentionOf(n);
                    // Een kopregel per cluster, zoals de boom van vroeger:
                    // naam, aantal nodes en een link naar het cluster. Met
                    // de filter op één cluster is die overbodig. Daarom geen
                    // kolom Cluster: de kop (of de filter) zegt het al.
                    const head = cluster === "" && (idx === 0 || visible[idx - 1].cluster_id !== n.cluster_id);
                    const c = n.cluster_id ? clusters.find(([id]) => id === n.cluster_id)?.[1] : undefined;
                    const any = a.drift || a.badBackup || a.lifecycle;
                    return (
                      <Fragment key={n.id}>
                      {head && (
                        <tr className="bg-slate-50 dark:bg-slate-800/40">
                          <th colSpan={7} scope="colgroup" className="px-3 py-1.5 text-left text-xs font-semibold text-slate-600 dark:text-slate-300">
                            {n.cluster_id ? (
                              <Link href={`/clusters/detail?id=${n.cluster_id}`} className="hover:underline">
                                {n.cluster_name}
                              </Link>
                            ) : (
                              tr("common.zonder_cluster_2")
                            )}
                            <span className="ml-2 font-normal text-slate-500">
                              {nodeCount(n.cluster_id ? (c?.count ?? 0) : looseCount)}
                            </span>
                          </th>
                        </tr>
                      )}
                      <tr className="hover:bg-slate-50 dark:hover:bg-slate-800/50">
                        <td className={tdClass}>
                          <Link href={`/nodes/detail?id=${n.id}`} className="font-medium whitespace-nowrap text-brand-700 hover:underline dark:text-sky-300">
                            {n.hostname}
                          </Link>
                        </td>
                        <td className={`${tdClass} text-slate-600 dark:text-slate-400`}>{n.role || <span className="text-slate-500">–</span>}</td>
                        <td className={`${tdClass} font-mono text-xs text-slate-600 dark:text-slate-400`}>{n.primary_ip ?? "–"}</td>
                        <td className={tdClass}>{n.agent ? <StatusBadge status={n.status} reason={n.status_reason} /> : <AgentBadge agent={null} />}</td>
                        <td className={tdClass}>
                          {any ? (
                            <span className="flex flex-wrap gap-1">
                              {a.drift && (
                                <span title={tr("p.nodes.wijkt_af_van_de_gewenste")}>
                                  <Badge tone="amber">{tr("common.drift")}</Badge>
                                </span>
                              )}
                              {a.badBackup && <BackupBadge freshness={a.backup} />}
                              {a.lifecycle && <LifecycleBadge lifecycle={n.lifecycle} />}
                            </span>
                          ) : (
                            <span className="text-slate-500 dark:text-slate-400">–</span>
                          )}
                        </td>
                        <td className={tdClass}>
                          <Tags tags={n.tags} />
                        </td>
                        <td className={`${tdClass} w-10 text-right`}>
                          <RowMenu label={n.hostname} items={nodeMenu(n, isAdmin)} />
                        </td>
                      </tr>
                      </Fragment>
                    );
                  })}
                  {visible.length === 0 && (
                    <tr>
                      <td colSpan={7} className="px-3 py-6 text-center text-sm text-slate-500">
                        {tr("p.nodes.geen_nodes_gevonden_met_dit")}
                      </td>
                    </tr>
                  )}
                </tbody>
              </table>
            </div>
          </>
        )}
      </QueryState>

      <AgentUpgradeCard isAdmin={isAdmin} />

      {isAdmin && <ActiveTokens />}
    </div>
  );
}

function ActiveTokens() {
  const tokens = useEnrollmentTokens(true);
  const remove = useDeleteEnrollmentToken();
  if (!tokens.data?.length) return null;
  const fmt = new Intl.DateTimeFormat(fmtLocale(), { dateStyle: "short", timeStyle: "short" });
  return (
    <Card title={tr("p.nodes.bruikbare_enrollmenttokens")}>
      <ul className="divide-y divide-slate-100 text-sm dark:divide-slate-800">
        {tokens.data.map((t) => (
          <li key={t.id} className="flex flex-wrap items-center justify-between gap-2 py-2">
            <span>
              {t.description || (t.node_hostname ? tr("p.nodes.voor", { node_hostname: t.node_hostname }) : tr("p.nodes.zonder_omschrijving"))}
              <span className="text-slate-500">
                {" "}
                {tr("p.nodes.van_gebruikt_geldig_tot", { uses: t.uses, max_uses: t.max_uses })}{" "}{fmt.format(new Date(t.expires_at))}
                {t.cluster_name && tr("p.nodes.naar", { cluster_name: t.cluster_name })}
              </span>
            </span>
            <Button
              variant="ghost"
              className="px-2 py-1 text-xs text-red-600!"
              onClick={async () => {
                if (await askConfirm(tr("p.nodes.dit_token_intrekken_servers_die")))
                  void remove.mutateAsync(t.id);
              }}
            >
              {tr("common.intrekken")}</Button>
          </li>
        ))}
      </ul>
    </Card>
  );
}
