"use client";

import { useSearchParams } from "next/navigation";
import { Suspense, useState } from "react";
import { QueryState } from "@/components/inventory/bits";
import { DatacenterGate } from "@/components/pve/bits";
import { CleanupView } from "@/components/pve/Cleanup";
import { DiskView } from "@/components/pve/Disks";
import { MediaView } from "@/components/pve/Media";
import { StorageList } from "@/components/pve/Storage";
import { Tabs } from "@/components/Tabs";
import { PageHeader } from "@/components/ui";
import { usePveGet, type Datacenter, type PveResource } from "@/lib/pve";
import { tr } from "@/lib/tr";

export default function StoragePage() {
  return (
    <div className="space-y-6">
      <PageHeader title={tr("common.opslag")} description={tr("p.proxmox.opslag.opslag_van_het_datacenter_de")} />
      <Suspense>
        <DatacenterGate>{(dc) => <StorageView key={dc.id} dc={dc} />}</DatacenterGate>
      </Suspense>
    </div>
  );
}

type Tab = "storage" | "disks" | "media" | "cleanup";

function StorageView({ dc }: { dc: Datacenter }) {
  const res = usePveGet<PveResource[]>(dc.id, "/cluster/resources", {
    refetch: 30_000,
  });
  const t = useSearchParams().get("tab");
  const [tab, setTab] = useState<Tab>(t === "disks" || t === "media" || t === "cleanup" ? t : "storage");
  return (
    <QueryState q={res}>
      <div className="space-y-4">
        <Tabs
          value={tab}
          onChange={setTab}
          label={tr("common.opslag")}
          tabs={[
            { key: "storage", label: tr("common.opslag") },
            { key: "disks", label: tr("common.schijven") },
            { key: "media", label: tr("p.proxmox.opslag.iso_s_en_templates") },
            { key: "cleanup", label: tr("common.opruimen") },
          ]}
        />
        {tab === "storage" && <StorageList dc={dc} res={res.data ?? []} />}
        {tab === "disks" && <DiskView dc={dc} />}
        {tab === "media" && <MediaView dc={dc} res={res.data ?? []} />}
        {tab === "cleanup" && <CleanupView dc={dc} res={res.data ?? []} />}
      </div>
    </QueryState>
  );
}
