"use client";

import Link from "next/link";
import { useState } from "react";
import { CopyBlock, scriptCommand } from "@/components/inventory/InstallAgent";
import { Alert, Badge, Button, Card } from "@/components/ui";
import {
  upgradable,
  upgradeStates,
  useAgentUpgrades,
  useClearProdQueue,
  useSetAgentUpgradeAuto,
  useSetAgentUpgradeNightOnly,
  useSetAgentUpgradeProdAuto,
  useSetClusterAgentUpgradeAuto,
  useStartAgentUpgrades,
  type AgentUpgradeAgent,
  type AgentUpgradeOverview,
} from "@/lib/agentUpgrades";
import { useAgentEndpoints } from "@/lib/agentEndpoints";
import { useClusters } from "@/lib/inventory";
import { tr, fmtLocale } from "@/lib/tr";

function StateBadge({ a }: { a: AgentUpgradeAgent }) {
  const s = upgradeStates[a.state];
  return <Badge tone={s.tone}>{s.label}</Badge>;
}

function Started({
  result,
}: {
  result: {
    jobs: { id: string; title: string }[];
    skipped: string[];
    queued_prod: string[];
  };
}) {
  return (
    <Alert kind="success">
      {result.jobs.length > 0 && (
        <>
          {result.jobs.length === 1
            ? tr("c.inventory.agentupgrades.taak_gestart")
            : tr("c.inventory.agentupgrades.taken_gestart", { length: result.jobs.length })}
          {result.jobs.map((j, i) => (
            <span key={j.id}>
              {i > 0 && ", "}
              <Link href={`/taken/detail?id=${j.id}`} className="underline">
                {j.title}
              </Link>
            </span>
          ))}
          {tr("c.inventory.agentupgrades.per_cluster_een_node_tegelijk")}</>
      )}
      {result.queued_prod.length > 0 && (
        <span className="block">
          {tr("c.inventory.agentupgrades.productie_een_cluster_na_het", { queued_prod: result.queued_prod.join(", ") })}</span>
      )}
      {result.skipped.length > 0 && (
        <span className="block">{tr("common.overgeslagen_2", { skipped: result.skipped.join("; ") })}</span>
      )}
    </Alert>
  );
}

function StartError({ error }: { error: Error }) {
  return <Alert>{error.message}</Alert>;
}

// AutoSwitches zijn de schakelaars voor vanzelf bijwerken: alles, en ook
// productie. Zonder code (fase 30); per cluster staat bij Instellingen.
function AutoSwitches({ ov, isAdmin }: { ov: AgentUpgradeOverview; isAdmin: boolean }) {
  const setAuto = useSetAgentUpgradeAuto();
  const setProdAuto = useSetAgentUpgradeProdAuto();
  const setNight = useSetAgentUpgradeNightOnly();
  return (
    <div className="space-y-2">
      <label className="flex items-start gap-2">
        <input
          type="checkbox"
          className="mt-0.5"
          checked={ov.auto}
          disabled={!isAdmin || setAuto.isPending}
          onChange={(e) => setAuto.mutate(e.target.checked)}
        />
        <span>
          {tr("c.inventory.agentupgrades.agents_vanzelf_bijwerken")}<span className="block text-slate-500">
            {tr("c.inventory.agentupgrades.na_een_update_van_clusterforge")}</span>
        </span>
      </label>
      <label className="flex items-start gap-2">
        <input
          type="checkbox"
          className="mt-0.5"
          checked={ov.prod_auto}
          disabled={!isAdmin || !ov.auto || setProdAuto.isPending}
          onChange={(e) => setProdAuto.mutate({ enabled: e.target.checked })}
        />
        <span>
          {tr("c.inventory.agentupgrades.ook_productie_vanzelf_bijwerken")}<span className="block text-slate-500">
            {tr("c.inventory.agentupgrades.ook_de_agents_op_prodclusters")}</span>
        </span>
      </label>
      <label className="flex items-start gap-2">
        <input
          type="checkbox"
          className="mt-0.5"
          checked={ov.night_only ?? true}
          disabled={!isAdmin || !ov.auto || setNight.isPending}
          onChange={(e) => setNight.mutate({ enabled: e.target.checked })}
        />
        <span>
          {tr("c.inventory.agentupgrades.alleen_s_nachts_02_00")}<span className="block text-slate-500">
            {tr("c.inventory.agentupgrades.elke_agentupdate_verbreekt_even_de")}{ov.night_only && ov.next_window && new Date(ov.next_window) > new Date()
              ? tr("c.inventory.agentupgrades.volgende_keer", { v: new Date(ov.next_window).toLocaleString(fmtLocale(), { dateStyle: "short", timeStyle: "short" }) })
              : ""}
          </span>
        </span>
      </label>
      {(setAuto.isError || setProdAuto.isError || setNight.isError) && (
        <Alert>{(setAuto.error ?? setProdAuto.error ?? setNight.error)!.message}</Alert>
      )}
    </div>
  );
}

// ProdQueue toont de rij prodclusters van "ook productie" en of vanzelf
// bijwerken op prod stilstaat.
function ProdQueue({
  ov,
  isAdmin,
}: {
  ov: AgentUpgradeOverview;
  isAdmin: boolean;
}) {
  const clear = useClearProdQueue();
  return (
    <>
      {ov.prod_queue.length > 0 && (
        <Alert kind="info">
          <span className="block">
            {tr("c.inventory.agentupgrades.productie_een_cluster_na_het_2")}{" "}
            {ov.prod_queue.map((c, i) => (
              <span key={c.cluster_id}>
                {i > 0 && " → "}
                {c.job_id ? (
                  <Link
                    href={`/taken/detail?id=${c.job_id}`}
                    className="font-medium underline"
                  >
                    {tr("c.inventory.agentupgrades.bezig", { cluster_name: c.cluster_name })}</Link>
                ) : (
                  c.cluster_name
                )}
              </span>
            ))}
            {tr("c.inventory.agentupgrades.bij_een_fout_stopt_de")}</span>
          {isAdmin && (
            <Button
              variant="secondary"
              className="mt-2"
              disabled={clear.isPending}
              onClick={() => clear.mutate()}
            >
              {tr("c.inventory.agentupgrades.rest_van_de_rij_stoppen")}</Button>
          )}
        </Alert>
      )}
      {ov.prod_halted && (ov.prod_auto || ov.prod_queue.length === 0) && (
        <Alert>
          {tr("c.inventory.agentupgrades.op_prod_mislukte_het_bijwerken", { halted_by: ov.halted_by })}{" "}
          {ov.prod_auto
            ? tr("c.inventory.agentupgrades.vanzelf_bijwerken_op_prod_staat")
            : tr("c.inventory.agentupgrades.kijk_eerst_waarom_voor_je")}
        </Alert>
      )}
    </>
  );
}

// AgentUpgradeCard staat bij Nodes: welke agents verouderd zijn, met de knop
// om ze bij te werken. Hij verschijnt alleen als er iets te doen of te
// weten is.
export function AgentUpgradeCard({ isAdmin }: { isAdmin: boolean }) {
  const q = useAgentUpgrades();
  const start = useStartAgentUpgrades();
  const [withProd, setWithProd] = useState(false);
  const ov = q.data;
  if (!ov) return null;
  const open = ov.agents.filter(
    (a) => a.state !== "current" && a.state !== "unknown",
  );
  // Een beheerder ziet de kaart altijd, voor de schakelaars.
  if (
    !isAdmin &&
    open.length === 0 &&
    ov.running.length === 0 &&
    ov.prod_queue.length === 0
  )
    return null;

  const outside = ov.agents.filter(
    (a) => upgradable(a) && a.cluster_environment !== "prod",
  );
  const prodClusters = new Map<
    string,
    { id: string; name: string; slug: string; n: number }
  >();
  for (const a of ov.agents) {
    if (!upgradable(a) || a.cluster_environment !== "prod" || !a.cluster_id)
      continue;
    const c = prodClusters.get(a.cluster_id) ?? {
      id: a.cluster_id,
      name: a.cluster_name,
      slug: a.cluster_slug,
      n: 0,
    };
    c.n++;
    prodClusters.set(a.cluster_id, c);
  }
  const manual = open.some((a) => a.state === "manual");
  const prodNodes = [...prodClusters.values()].reduce((n, c) => n + c.n, 0);
  const total = outside.length + (withProd ? prodNodes : 0);

  return (
    <Card title={tr("c.inventory.agentupgrades.agents_bijwerken")}>
      <div className="space-y-4 text-sm">
        <p className="text-slate-600 dark:text-slate-400">
          {tr("c.inventory.agentupgrades.deze_server_biedt_agent_aan", { version: ov.version, protocol: ov.protocol })}{" "}
          {open.length === 0 && tr("c.inventory.agentupgrades.alle_agents_zijn_bij")}
        </p>
        <AutoSwitches ov={ov} isAdmin={isAdmin} />
        {ov.running.length > 0 && (
          <Alert kind="info">
            {tr("c.inventory.agentupgrades.bezig_2")}{" "}
            {ov.running.map((r, i) => (
              <span key={r.job_id}>
                {i > 0 && ", "}
                <Link
                  href={`/taken/detail?id=${r.job_id}`}
                  className="underline"
                >
                  {tr("c.inventory.agentupgrades.bekijk_de_taak")}</Link>
              </span>
            ))}
            .
          </Alert>
        )}
        <ProdQueue ov={ov} isAdmin={isAdmin} />
        {open.length > 0 && (
          <ul className="divide-y divide-slate-100 dark:divide-slate-800">
            {open.map((a) => (
              <li
                key={a.node_id}
                className="flex flex-wrap items-baseline gap-x-3 gap-y-1 py-2"
              >
                <Link
                  href={`/nodes/detail?id=${a.node_id}`}
                  className="min-w-32 font-medium text-brand-700 hover:underline dark:text-sky-300"
                >
                  {a.hostname}
                </Link>
                <span className="text-slate-500">
                  {a.cluster_name || tr("common.zonder_cluster")}
                </span>
                <span className="font-mono text-xs text-slate-600 dark:text-slate-400">
                  {tr("c.inventory.agentupgrades.protocol", { version: a.version || "?", protocol: a.protocol })}</span>
                <StateBadge a={a} />
                {!a.online && <Badge>{tr("c.inventory.agentupgrades.niet_verbonden")}</Badge>}
                {a.auto && (
                  <span className="text-xs text-slate-500">{tr("c.inventory.agentupgrades.gaat_vanzelf")}</span>
                )}
                {isAdmin && upgradable(a) && (
                  <Button
                    variant="secondary"
                    className="ml-auto px-2 py-1 text-xs"
                    disabled={
                      start.isPending ||
                      ov.running.some(
                        (r) => (r.cluster_id ?? null) === (a.cluster_id ?? null),
                      )
                    }
                    onClick={() => start.mutate({ node_ids: [a.node_id] })}
                  >
                    {start.isPending &&
                    start.variables?.node_ids?.[0] === a.node_id
                      ? tr("common.bezig_3")
                      : tr("c.inventory.agentupgrades.deze_bijwerken")}
                  </Button>
                )}
                {a.why && (
                  <span className="basis-full text-xs text-slate-500">
                    {a.why}
                  </span>
                )}
              </li>
            ))}
          </ul>
        )}
        {manual && (
          <div className="space-y-2">
            <p>
              {tr("c.inventory.agentupgrades.agents_onder_protocol_23_werk")}</p>
            <CopyBlock text={scriptCommand("--upgrade")} />
          </div>
        )}
        {start.data && <Started result={start.data} />}
        {start.isError && <StartError error={start.error} />}
        {isAdmin && (outside.length > 0 || prodClusters.size > 0) && (
          <div className="space-y-3">
            {prodClusters.size > 0 && (
              <label className="flex items-start gap-2">
                <input
                  type="checkbox"
                  className="mt-0.5"
                  checked={withProd}
                  onChange={(e) => setWithProd(e.target.checked)}
                />
                <span>
                  {tr("c.inventory.agentupgrades.ook_productie", { prodNodes })}{" "}
                  {prodNodes === 1 ? "node" : tr("common.nodes_2")} {" "}{tr("c.inventory.agentupgrades.in", { size: prodClusters.size })}{" "}
                  {prodClusters.size === 1 ? tr("common.cluster_2") : tr("common.clusters_2")})
                  <span className="block text-slate-500">
                    {tr("c.inventory.agentupgrades.de_prodclusters_gaan_een_na")}</span>
                </span>
              </label>
            )}
            <div className="flex flex-wrap gap-2">
              {total > 0 && (
                <Button
                  disabled={
                    start.isPending || (withProd && ov.prod_queue.length > 0)
                  }
                  onClick={() =>
                    start.mutate(
                      withProd && prodNodes > 0
                        ? { all: true, include_prod: true }
                        : { all: true },
                      { onSuccess: () => setWithProd(false) },
                    )
                  }
                >
                  {tr("c.inventory.agentupgrades.agents_bijwerken_2", { total })}</Button>
              )}
              {[...prodClusters.values()].map((c) => (
                <Button
                  key={c.id}
                  variant="secondary"
                  disabled={start.isPending}
                  onClick={() => start.mutate({ cluster_id: c.id })}
                >
                  {tr("c.inventory.agentupgrades.alleen_prod", { name: c.name, n: c.n })}</Button>
              ))}
            </div>
          </div>
        )}
      </div>
    </Card>
  );
}

// AgentUpgradeRow staat in de kaart Agent van een node.
export function AgentUpgradeRow({
  nodeId,
  isAdmin,
}: {
  nodeId: string;
  isAdmin: boolean;
}) {
  const q = useAgentUpgrades();
  const start = useStartAgentUpgrades();
  const a = q.data?.agents.find((x) => x.node_id === nodeId);
  if (!a) return null;
  const busy = q.data!.running.some(
    (r) => (r.cluster_id ?? null) === (a.cluster_id ?? null),
  );
  return (
    <div className="mt-4 space-y-2 text-sm">
      <div className="flex flex-wrap items-center gap-2">
        <StateBadge a={a} />
        {a.auto && (
          <span className="text-xs text-slate-500">
            {tr("c.inventory.agentupgrades.wordt_vanzelf_bijgewerkt")}</span>
        )}
        {busy && (
          <span className="text-xs text-slate-500">
            {tr("c.inventory.agentupgrades.er_loopt_een_taak_die")}</span>
        )}
      </div>
      {a.why && <p className="text-slate-600 dark:text-slate-400">{a.why}</p>}
      {a.state === "manual" && <CopyBlock text={scriptCommand("--upgrade")} />}
      {isAdmin && upgradable(a) && (
        <Button
          variant="secondary"
          disabled={start.isPending || busy}
          onClick={() => start.mutate({ node_ids: [a.node_id] })}
        >
          {tr("common.agent_bijwerken")}</Button>
      )}
      {start.data && <Started result={start.data} />}
      {start.isError && <StartError error={start.error} />}
    </div>
  );
}

// AgentUpgradeSettingsCard: vanzelf bijwerken, voor alles en per cluster.
export function AgentUpgradeSettingsCard({ isAdmin }: { isAdmin: boolean }) {
  const q = useAgentUpgrades();
  useAgentEndpoints();
  const clusters = useClusters();
  const setCluster = useSetClusterAgentUpgradeAuto();
  const ov = q.data;
  if (!ov) return null;
  return (
    <Card title={tr("c.inventory.agentupgrades.agents_bijwerken")}>
      <div className="space-y-4 text-sm">
        <AutoSwitches ov={ov} isAdmin={isAdmin} />
        {ov.prod_halted && ov.prod_auto && (
          <Alert>
            {tr("c.inventory.agentupgrades.staat_stil_bijwerken_op_mislukte", { halted_by: ov.halted_by })}</Alert>
        )}
        {(clusters.data?.length ?? 0) > 0 && (
          <div className="space-y-1">
            <p className="font-medium">{tr("c.inventory.agentupgrades.per_cluster")}</p>
            {!ov.auto && (
              <p className="text-slate-500">
                {tr("c.inventory.agentupgrades.geldt_zodra_vanzelf_bijwerken_aan")}</p>
            )}
            {clusters.data!.map((c) => {
              const prod = c.environment === "prod";
              return (
                <label key={c.id} className="flex items-center gap-2">
                  <input
                    type="checkbox"
                    checked={
                      (!prod || ov.prod_auto) &&
                      !ov.off_cluster_ids.includes(c.id)
                    }
                    disabled={
                      !isAdmin ||
                      (prod && !ov.prod_auto) ||
                      setCluster.isPending
                    }
                    onChange={(e) =>
                      setCluster.mutate({
                        clusterId: c.id,
                        enabled: e.target.checked,
                      })
                    }
                  />
                  <span>
                    {c.name}
                    {prod && (
                      <span className="text-slate-500">
                        {ov.prod_auto
                          ? " · prod"
                          : tr("c.inventory.agentupgrades.prod_alleen_vanzelf_met_ook")}
                      </span>
                    )}
                  </span>
                </label>
              );
            })}
          </div>
        )}
        {setCluster.isError && <Alert>{setCluster.error.message}</Alert>}
      </div>
    </Card>
  );
}
