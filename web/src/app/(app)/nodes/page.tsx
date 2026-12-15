"use client";

import { askConfirm } from "@/components/Confirm";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { useSearchParams } from "next/navigation";
import { Suspense, useMemo, useState } from "react";
import { useOpenFlag } from "@/lib/openFlag";
import { BackupBadge } from "@/components/backups/Backups";
import { AgentUpgradeCard } from "@/components/inventory/AgentUpgrades";
import { InstallAgent } from "@/components/inventory/InstallAgent";
import { NodeForm } from "@/components/inventory/NodeForm";
import { AgentBadge, Empty, LifecycleBadge, QueryState, StatusBadge, Tags } from "@/components/inventory/bits";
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

type Group = { key: string; title: string; href?: string; nodes: Node[] };

export default function NodesPage() {
  return (
    <Suspense>
      <NodesInner />
    </Suspense>
  );
}

function NodesInner() {
  // ?zoek= vult het zoekveld, zoals vanuit Aandacht ("ufw draait niet op
  // 25 nodes"); de status van een node telt ook mee (fase 47).
  const initial = useSearchParams().get("zoek") ?? "";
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
  const [search, setSearch] = useState(initial);
  const [lifecycle, setLifecycle] = useState("");
  useOpenFlag("agent", isAdmin, () => setInstalling(true));

  // Nodes gegroepeerd per cluster, als boom; losse nodes onderaan.
  const groups = useMemo(() => {
    const s = search.trim().toLowerCase();
    const match = (n: Node) =>
      (lifecycle === "" || n.lifecycle === lifecycle) &&
      (s === "" ||
        n.hostname.toLowerCase().includes(s) ||
        (n.primary_ip ?? "").includes(s) ||
        n.role.toLowerCase().includes(s) ||
        n.tags.some((t) => t.includes(s)) ||
        (n.cluster_name ?? "").toLowerCase().includes(s) ||
        n.status_reason.toLowerCase().includes(s));
    const byCluster = new Map<string, Group>();
    const loose: Group = { key: "", title: tr("common.zonder_cluster_2"), nodes: [] };
    for (const n of nodes.data ?? []) {
      if (!match(n)) continue;
      if (n.cluster_id === null) {
        loose.nodes.push(n);
        continue;
      }
      let g = byCluster.get(n.cluster_id);
      if (!g) {
        g = { key: n.cluster_id, title: n.cluster_name ?? "", href: `/clusters/detail?id=${n.cluster_id}`, nodes: [] };
        byCluster.set(n.cluster_id, g);
      }
      g.nodes.push(n);
    }
    const out = [...byCluster.values()].sort((a, b) => a.title.localeCompare(b.title, "nl"));
    if (loose.nodes.length) out.push(loose);
    return out;
  }, [nodes.data, search, lifecycle]);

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
            <div className="flex flex-wrap gap-2">
              <Input
                className="max-w-xs"
                placeholder={tr("p.nodes.zoeken_op_hostname_ip_rol")}
                aria-label={tr("common.zoeken")}
                value={search}
                onChange={(e) => setSearch(e.target.value)}
              />
              <Select className="w-auto" aria-label={tr("common.lifecycle")} value={lifecycle} onChange={(e) => setLifecycle(e.target.value)}>
                <option value="">{tr("p.nodes.elke_lifecycle")}</option>
                {lifecycles.map((l) => (
                  <option key={l.value} value={l.value}>
                    {l.label}
                  </option>
                ))}
              </Select>
            </div>
            {groups.length === 0 && <p className="text-sm text-slate-500">{tr("p.nodes.geen_nodes_gevonden_met_dit")}</p>}
            <div className="space-y-4">
              {groups.map((g) => (
                <section key={g.key} className="rounded-lg border border-slate-200 bg-white dark:border-slate-800 dark:bg-slate-900">
                  <h2 className="flex items-center justify-between border-b border-slate-200 px-4 py-2.5 text-sm font-semibold dark:border-slate-800">
                    {g.href ? (
                      <Link href={g.href} className="hover:underline">
                        {g.title}
                      </Link>
                    ) : (
                      <span className="text-slate-500">{g.title}</span>
                    )}
                    <span className="text-xs font-normal text-slate-500">
                      {g.nodes.length} {g.nodes.length === 1 ? "node" : tr("common.nodes_2")}
                    </span>
                  </h2>
                  <ul className="divide-y divide-slate-100 dark:divide-slate-800">
                    {g.nodes.map((n) => (
                      <li key={n.id} className="flex flex-wrap items-center gap-x-4 gap-y-1 px-4 py-2.5 text-sm">
                        <span className="text-slate-300 dark:text-slate-600" aria-hidden>
                          └
                        </span>
                        <Link
                          href={`/nodes/detail?id=${n.id}`}
                          className="min-w-40 font-medium text-brand-700 hover:underline dark:text-sky-300"
                        >
                          {n.hostname}
                        </Link>
                        <span className="min-w-28 font-mono text-xs text-slate-600 dark:text-slate-400">{n.primary_ip ?? "–"}</span>
                        {n.role && <span className="text-slate-600 dark:text-slate-400">{n.role}</span>}
                        {n.agent ? <StatusBadge status={n.status} reason={n.status_reason} /> : <AgentBadge agent={null} />}
                        {n.lifecycle !== "active" && <LifecycleBadge lifecycle={n.lifecycle} />}
                        {n.drift_status === "drift" && (
                          <span title={tr("p.nodes.wijkt_af_van_de_gewenste")}>
                            <Badge tone="amber">{tr("common.drift")}</Badge>
                          </span>
                        )}
                        <BackupBadge freshness={backupOf.get(n.id)} />
                        <Tags tags={n.tags} />
                      </li>
                    ))}
                  </ul>
                </section>
              ))}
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
