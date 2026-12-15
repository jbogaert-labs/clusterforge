"use client";

import Link from "next/link";
import { useSearchParams } from "next/navigation";
import { Suspense, useState } from "react";
import { QueryState } from "@/components/inventory/bits";
import { Alert, Card, PageHeader, Select } from "@/components/ui";
import { ClassFilter, TimelineList } from "@/components/whatbroke/WhatBroke";
import { useCluster, useNode } from "@/lib/inventory";
import { timelinePeriods, useTimeline, type TimelineClass } from "@/lib/timeline";
import { tr } from "@/lib/tr";

export default function TimelinePage() {
  return (
    <Suspense>
      <TimelineInner />
    </Suspense>
  );
}

function TimelineInner() {
  const params = useSearchParams();
  const nodeId = params.get("node") ?? "";
  const clusterId = params.get("cluster") ?? "";
  if (nodeId === "" && clusterId === "") return <Alert>{tr("p.tijdlijn.geen_cluster_of_node_opgegeven")}</Alert>;
  return nodeId !== "" ? <NodeTimeline id={nodeId} /> : <ClusterTimeline id={clusterId} />;
}

function NodeTimeline({ id }: { id: string }) {
  const node = useNode(id);
  return (
    <TimelineView
      kind="node"
      id={id}
      name={node.data?.hostname ?? ""}
      back={{ href: `/nodes/detail?id=${id}`, label: node.data?.hostname ?? tr("common.node") }}
    />
  );
}

function ClusterTimeline({ id }: { id: string }) {
  const cluster = useCluster(id);
  return (
    <TimelineView
      kind="cluster"
      id={id}
      name={cluster.data?.name ?? ""}
      back={{ href: `/clusters/detail?id=${id}`, label: cluster.data?.name ?? tr("common.cluster") }}
    />
  );
}

function TimelineView({
  kind,
  id,
  name,
  back,
}: {
  kind: "node" | "cluster";
  id: string;
  name: string;
  back: { href: string; label: string };
}) {
  const [period, setPeriod] = useState("24h");
  const [shown, setShown] = useState<TimelineClass[]>(["change", "symptom", "info"]);
  const hours = timelinePeriods.find((p) => p.value === period)?.hours ?? 24;
  const q = useTimeline(kind, id, { hours, classes: shown, limit: 500 });
  return (
    <div className="space-y-6">
      <div className="text-sm">
        <Link href={back.href} className="text-slate-500 hover:underline">
          ← {back.label}
        </Link>
      </div>
      <PageHeader
        title={tr("p.tijdlijn.titel") + `${name ? tr("p.tijdlijn.van", { name }) : ""}`}
        description={
          kind === "cluster"
            ? tr("p.tijdlijn.alles_wat_er_met_het")
            : tr("p.tijdlijn.alles_wat_er_met_de")
        }
      />
      <div className="flex flex-wrap items-center gap-3">
        <Select aria-label={tr("common.periode")} className="w-32" value={period} onChange={(e) => setPeriod(e.target.value)}>
          {timelinePeriods.map((p) => (
            <option key={p.value} value={p.value}>
              {p.label}
            </option>
          ))}
        </Select>
        <ClassFilter value={shown} onChange={setShown} />
      </div>
      <Card>
        {shown.length === 0 ? (
          <p className="text-sm text-slate-500">{tr("p.tijdlijn.kies_minstens_een_klasse")}</p>
        ) : (
          <QueryState q={q}>
            {q.data && (
              <>
                <TimelineList entries={q.data.entries} newestFirst empty={tr("p.tijdlijn.niets_in_deze_periode")} />
                {q.data.has_more && (
                  <p className="mt-3 text-sm text-slate-500">
                    {tr("p.tijdlijn.alleen_de_laatste_500_regels")}</p>
                )}
              </>
            )}
          </QueryState>
        )}
      </Card>
    </div>
  );
}
