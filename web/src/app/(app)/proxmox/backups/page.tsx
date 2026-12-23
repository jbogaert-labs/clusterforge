"use client";

import Link from "next/link";
import { Suspense, useState } from "react";
import { Empty, QueryState, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { BackupJobs } from "@/components/pve/BackupJobs";
import { BackupList } from "@/components/pve/Backups";
import { DatacenterGate } from "@/components/pve/bits";
import { Tabs } from "@/components/Tabs";
import { Badge, Card, PageHeader } from "@/components/ui";
import { usePveGet, type Datacenter, type PveResource } from "@/lib/pve";
import { jobStatuses, useJobs } from "@/lib/proxmox";
import { tr, fmtLocale } from "@/lib/tr";

export default function BackupsPage() {
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("common.back_ups")}
        description={tr("p.proxmox.backups.alle_back_ups_van_je")}
      />
      <Suspense>
        <DatacenterGate>{(dc) => <BackupsView key={dc.id} dc={dc} />}</DatacenterGate>
      </Suspense>
    </div>
  );
}

type Tab = "list" | "jobs" | "tests";

function BackupsView({ dc }: { dc: Datacenter }) {
  const res = usePveGet<PveResource[]>(dc.id, "/cluster/resources", { refetch: 30_000 });
  const [tab, setTab] = useState<Tab>("list");
  return (
    <QueryState q={res}>
      <div className="space-y-4">
        <Tabs
          value={tab}
          onChange={setTab}
          label={tr("common.back_ups")}
          tabs={[
            { key: "list", label: tr("common.back_ups") },
            { key: "jobs", label: tr("common.jobs") },
            { key: "tests", label: tr("p.proxmox.backups.terugzettests") },
          ]}
        />
        {tab === "list" && <BackupList dc={dc} res={res.data ?? []} />}
        {tab === "jobs" && <BackupJobs dc={dc} res={res.data ?? []} />}
        {tab === "tests" && <RestoreTests />}
      </div>
    </QueryState>
  );
}

function RestoreTests() {
  const jobs = useJobs({ limit: 200 });
  const tests = (jobs.data ?? []).filter((j) => /^(Terugzettest|Restore test) /.test(j.title));
  return (
    <Card title={tr("p.proxmox.backups.terugzettests")}>
      <p className="mb-3 text-sm text-slate-500">
        {tr("p.proxmox.backups.start_een_test_bij_een")}</p>
      <QueryState q={jobs}>
        {tests.length === 0 ? (
          <Empty>{tr("p.proxmox.backups.nog_geen_terugzettests")}</Empty>
        ) : (
          <div className="relative -mx-4 overflow-x-auto sm:mx-0">
            <table className={tableClass}>
              <thead>
                <tr>
                  <th className={thClass}>{tr("common.test")}</th>
                  <th className={thClass}>{tr("common.wanneer")}</th>
                  <th className={thClass}>{tr("common.uitkomst")}</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                {tests.map((j) => (
                  <tr key={j.id}>
                    <td className={tdClass}>
                      <Link href={`/taken/detail?id=${j.id}`} className="hover:underline">
                        {j.title.replace(/^Terugzettest van /, "")}
                      </Link>
                      {j.error && <span className="block text-xs text-red-700 dark:text-red-300">{j.error}</span>}
                    </td>
                    <td className={tdClass + " whitespace-nowrap"}>{new Date(j.created_at).toLocaleString(fmtLocale(), { dateStyle: "short", timeStyle: "short" })}</td>
                    <td className={tdClass}>
                      <Badge tone={jobStatuses[j.status].tone}>{j.status === "succeeded" ? tr("p.proxmox.backups.terug_te_zetten") : jobStatuses[j.status].label}</Badge>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </QueryState>
    </Card>
  );
}
