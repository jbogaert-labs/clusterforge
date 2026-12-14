"use client";

import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { RunCommandAction } from "@/components/RunCommandAction";
import { Badge, Button, Card, Select } from "@/components/ui";
import { useMe } from "@/lib/auth";
import { call } from "@/lib/replace";
import { tr } from "@/lib/tr";

// Herstelknoppen in het draaiboek (backlog 1): elke stap toont eerst het
// script en de nodes, en draait pas na "Uitvoeren" in dat venster, als
// eenmalig commando met live uitvoer in de taak. Op prod vraagt het venster
// de slug en tweestapsverificatie.

type Step = {
  key: string;
  section: string;
  title: string;
  script: string;
  on: "" | "vip" | "all";
  read_only: boolean;
  node_ids: string[];
  note?: string;
};
type StepNode = { id: string; hostname: string; online: boolean; vip_holder: boolean };
type Steps = { cluster_id: string; slug: string; prod: boolean; steps: Step[]; nodes: StepNode[] };

export function RunbookSteps({ cluster }: { cluster: string }) {
  const admin = useMe().data?.user.role === "admin";
  const q = useQuery({
    queryKey: ["runbook-steps", cluster],
    queryFn: () => call<Steps>("GET", `/runbook-steps?cluster=${cluster}`),
  });
  const [pick, setPick] = useState<Record<string, string>>({});
  const [open, setOpen] = useState<{ title: string; script: string; nodeIds: string[] } | null>(null);
  const data = q.data;
  if (!admin || !data || data.steps.length === 0) return null;
  const online = data.nodes.filter((n) => n.online);
  const sections = [...new Set(data.steps.map((s) => s.section))];

  const targets = (s: Step) => {
    if (s.node_ids.length > 0) return s.node_ids;
    const chosen = pick[s.key] ?? online[0]?.id;
    return chosen ? [chosen] : [];
  };
  const hostnames = (ids: string[]) => ids.map((id) => data.nodes.find((n) => n.id === id)?.hostname ?? id).join(", ");

  return (
    <Card className="mb-6 print:hidden">
      <h3 className="text-sm font-semibold">{tr("c.docs.runbooksteps.herstelknoppen")}</h3>
      <p className="mt-1 text-xs text-slate-500">
        {tr("c.docs.runbooksteps.de_stappen_uit_dit_draaiboek")}</p>
      <div className="mt-3 space-y-4">
        {sections.map((sec) => (
          <div key={sec}>
            <p className="text-xs font-medium uppercase tracking-wide text-slate-500">{sec}</p>
            <ul className="mt-1 divide-y divide-slate-100 dark:divide-slate-800">
              {data.steps
                .filter((s) => s.section === sec)
                .map((s) => {
                  const ids = targets(s);
                  const choose = s.node_ids.length === 0 && s.on !== "all";
                  return (
                    <li key={s.key} className="flex flex-wrap items-center gap-2 py-2 text-sm">
                      <span className="min-w-0 flex-1">
                        {s.title}{" "}
                        {s.read_only ? <Badge tone="slate">{tr("c.docs.runbooksteps.alleen_lezen")}</Badge> : <Badge tone="amber">{tr("c.docs.runbooksteps.verandert_iets")}</Badge>}
                        <span className="block truncate font-mono text-xs text-slate-500" title={s.script}>
                          {s.script.split("\n")[0]}
                          {s.script.includes("\n") ? " …" : ""}
                        </span>
                        {s.note && <span className="block text-xs text-amber-700 dark:text-amber-300">{s.note}</span>}
                      </span>
                      {choose ? (
                        <Select
                          aria-label={tr("c.docs.runbooksteps.node_voor", { title: s.title })}
                          className="w-44"
                          value={pick[s.key] ?? online[0]?.id ?? ""}
                          onChange={(e) => setPick((p) => ({ ...p, [s.key]: e.target.value }))}
                        >
                          {online.map((n) => (
                            <option key={n.id} value={n.id}>
                              {n.hostname}
                              {n.vip_holder ? " (VIP)" : ""}
                            </option>
                          ))}
                        </Select>
                      ) : (
                        <span className="text-xs text-slate-500">{ids.length > 0 ? hostnames(ids) : tr("c.docs.runbooksteps.geen_node_verbonden")}</span>
                      )}
                      <Button
                        variant="secondary"
                        disabled={ids.length === 0}
                        onClick={() => setOpen({ title: tr("c.docs.runbooksteps.draaiboek", { title: s.title }), script: s.script, nodeIds: ids })}
                      >
                        {tr("c.docs.runbooksteps.uitvoeren")}</Button>
                    </li>
                  );
                })}
            </ul>
          </div>
        ))}
      </div>
      {open && <RunCommandAction title={open.title} script={open.script} nodeIds={open.nodeIds} onClose={() => setOpen(null)} />}
    </Card>
  );
}
