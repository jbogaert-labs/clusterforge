"use client";

import { useState } from "react";
import { GroupCard } from "@/components/cron/Cron";
import { ManagedCard } from "@/components/cron/Managed";
import { upgradeCommand } from "@/components/drift/Drift";
import { Empty, QueryState } from "@/components/inventory/bits";
import { CopyBlock } from "@/components/inventory/InstallAgent";
import { Button, Card, PageHeader, Select } from "@/components/ui";
import { useCronjobs, useRefreshCronjobs } from "@/lib/cronjobs";
import { tr } from "@/lib/tr";

export default function CronjobsPage() {
  const groups = useCronjobs();
  const refresh = useRefreshCronjobs();
  const [cluster, setCluster] = useState("");
  const [showSystem, setShowSystem] = useState(false);
  const oldAgents = [
    ...new Set((groups.data ?? []).flatMap((g) => g.nodes.filter((n) => n.error_kind === "old_agent").map((n) => n.hostname))),
  ];
  const shown = (groups.data ?? []).filter((g) => cluster === "" || g.key === cluster);

  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.cronjobs.cronjobs")}
        description={tr("p.cronjobs.beheerde_cronjobs_van_clusterforge_en")}
        actions={
          <Button variant="secondary" onClick={() => refresh.mutate()} disabled={refresh.isPending}>
            {refresh.isPending || refresh.isSuccess ? tr("p.cronjobs.wordt_gelezen") : tr("p.cronjobs.nu_opnieuw_lezen")}
          </Button>
        }
      />

      {oldAgents.length > 0 && (
        <Card title={tr("p.cronjobs.agent_bijwerken")}>
          <p className="mb-3 text-sm text-slate-600 dark:text-slate-400">
            {tr("p.cronjobs.op_draait_een_agent_die", { oldAgents: oldAgents.join(", ") })}</p>
          <CopyBlock text={upgradeCommand()} />
        </Card>
      )}

      <div className="flex flex-wrap items-center gap-4 text-sm">
        <label className="flex items-center gap-2">
          {tr("common.cluster")}<Select value={cluster} onChange={(e) => setCluster(e.target.value)} className="w-auto">
            <option value="">{tr("p.cronjobs.alle")}</option>
            {(groups.data ?? []).map((g) => (
              <option key={g.key} value={g.key}>
                {g.cluster_id ? g.cluster_name : tr("p.cronjobs.nodes_zonder_cluster")}
              </option>
            ))}
          </Select>
        </label>
        <label className="flex items-center gap-2">
          <input type="checkbox" checked={showSystem} onChange={(e) => setShowSystem(e.target.checked)} />
          {tr("p.cronjobs.ook_de_jobs_van_debian")}</label>
      </div>

      <ManagedCard cluster={cluster} />

      <h2 className="text-lg font-semibold">{tr("p.cronjobs.gevonden_op_de_nodes")}</h2>
      <QueryState q={groups}>
        {shown.length === 0 ? (
          <Empty>
            {tr("p.cronjobs.nog_geen_cronjobs_gelezen_clusterforge")}</Empty>
        ) : (
          <div className="space-y-6">
            {shown.map((g) => (
              <GroupCard key={g.key} g={g} showSystem={showSystem} />
            ))}
          </div>
        )}
      </QueryState>
    </div>
  );
}
