"use client";

import Link from "next/link";
import { useState } from "react";
import { askConfirm } from "@/components/Confirm";
import { toast } from "@/components/Toast";
import { Alert, Badge, Button, Card, Input, PageHeader } from "@/components/ui";
import { ApiError } from "@/lib/api/client";
import { useIsAdmin } from "@/lib/inventory";
import {
  useApplyResource,
  useResources,
  useResourceSettings,
  useSetResourceSettings,
  type ResourceProposal,
  type ResourceSettings,
  type ResourceThresholds,
} from "@/lib/resources";
import { tr } from "@/lib/tr";

// Testlijst 3, N27: ClusterForge ziet het probleem, stelt een oplossing voor
// en voert die alleen uit als jij klikt. Nooit krimpen of verwijderen.

function errText(e: unknown, fallback: string) {
  return e instanceof ApiError ? e.message : fallback;
}

const kindNames: Record<ResourceProposal["kind"], string> = {
  disk: tr("p.onderhoud.resources.schijf"),
  swap: tr("p.onderhoud.resources.swap"),
  memory: tr("p.onderhoud.resources.geheugen"),
  cpu: "CPU",
  restarts: tr("p.onderhoud.resources.herstartende_container"),
  dependency: tr("p.onderhoud.resources.database_afhankelijkheid"),
  tip: tr("p.onderhoud.resources.tip"),
};

const levelTone = { crit: "red", warn: "amber", info: "blue" } as const;
const levelName = { crit: tr("aidiag.sev.kritiek"), warn: tr("common.waarschuwing_2"), info: tr("p.soc.tip") };

const fields: { key: keyof ResourceThresholds; label: string; step?: string }[] = [
  { key: "disk_pct", label: tr("p.onderhoud.resources.schijf_vol_vanaf") },
  { key: "disk_days", label: tr("p.onderhoud.resources.of_vol_binnen_dagen") },
  { key: "swap_pct", label: tr("p.onderhoud.resources.swap_vanaf") },
  { key: "mem_pct", label: tr("p.onderhoud.resources.geheugen_p95_vanaf") },
  { key: "load_ratio", label: tr("p.onderhoud.resources.load15_per_kern_vanaf"), step: "0.1" },
];

export default function ResourcesPage() {
  const [fresh, setFresh] = useState(0);
  const data = useResources(fresh);
  const apply = useApplyResource();
  const admin = useIsAdmin();
  const [jobs, setJobs] = useState<Record<string, string>>({});

  async function run(p: ResourceProposal) {
    if (!p.fix) return;
    const ok = await askConfirm(p.title, { title: p.fix.label, confirmLabel: tr("common.uitvoeren_2"), undo: p.fix.undo });
    if (!ok) return;
    try {
      const r = await apply.mutateAsync(p.id);
      setJobs((j) => ({ ...j, [p.id]: r.job_id }));
      toast(tr("p.onderhoud.resources.taak_gestart"));
    } catch (e) {
      toast(errText(e, tr("p.onderhoud.resources.starten_mislukte")), "error");
    }
  }

  const items = data.data?.items ?? [];
  const envs = [...new Set(items.map((p) => p.environment || tr("p.onderhoud.resources.zonder_omgeving")))].sort();
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.onderhoud.resources.resources")}
        description={tr("p.onderhoud.resources.volle_schijven_swap_geheugen_load")}
      />
      <Alert kind="info">
        {tr("p.onderhoud.resources.clusterforge_voert_niets_automatisch_uit")}{" "}<Link href="/risico" className="underline">{tr("p.onderhoud.resources.risico")}</Link>.
      </Alert>
      <div className="flex items-center gap-3">
        <Button variant="secondary" onClick={() => setFresh((f) => f + 1)} disabled={data.isFetching}>
          {data.isFetching ? tr("common.bezig_3") : tr("p.onderhoud.resources.opnieuw_nakijken")}
        </Button>
        <span className="text-sm text-slate-500">{!data.data ? (data.isError ? "" : tr("p.onderhoud.resources.voorstellen_laden")) : items.length === 0 ? tr("p.onderhoud.resources.geen_voorstellen") : tr("common.f.n_voorstellen_haakje", { count: items.length })}</span>
      </div>
      {data.isError && <Alert>{errText(data.error, tr("p.onderhoud.resources.de_voorstellen_laden_mislukte"))}</Alert>}
      {envs.map((env) => (
        <Card key={env} title={env}>
          <ul className="divide-y divide-slate-200 dark:divide-slate-800">
            {items
              .filter((p) => (p.environment || tr("p.onderhoud.resources.zonder_omgeving")) === env)
              .map((p) => (
                <li key={p.id} className="flex flex-col gap-2 py-3 sm:flex-row sm:items-start sm:justify-between">
                  <div className="min-w-0 space-y-1">
                    <div className="flex flex-wrap items-center gap-2">
                      <Badge tone={levelTone[p.level] ?? "slate"}>{levelName[p.level] ?? p.level}</Badge>
                      <Badge>{kindNames[p.kind] ?? p.kind}</Badge>
                      <span className="font-medium">{p.title}</span>
                    </div>
                    {p.detail && <p className="whitespace-pre-line text-sm text-slate-600 dark:text-slate-400">{p.detail}</p>}
                    {p.fix && <p className="text-xs text-slate-500">{tr("p.onderhoud.resources.terugdraaien", { undo: p.fix.undo })}</p>}
                    {!p.fix && p.no_fix && <p className="text-xs text-slate-500">{p.no_fix}</p>}
                    <div className="flex gap-3 text-sm">
                      {p.href && (
                        <Link href={p.href} className="text-brand-700 hover:underline dark:text-sky-300">
                          {tr("common.bekijken_2")}</Link>
                      )}
                      {jobs[p.id] && (
                        <Link href={`/taken/detail?id=${jobs[p.id]}`} className="text-brand-700 hover:underline dark:text-sky-300">
                          {tr("p.onderhoud.resources.log_van_de_taak")}</Link>
                      )}
                    </div>
                  </div>
                  {p.fix && admin && (
                    <Button className="shrink-0" onClick={() => run(p)} disabled={apply.isPending}>
                      {p.fix.label}
                    </Button>
                  )}
                </li>
              ))}
          </ul>
        </Card>
      ))}
      <ThresholdsCard admin={admin} />
    </div>
  );
}

function ThresholdsCard({ admin }: { admin: boolean }) {
  const st = useResourceSettings();
  const save = useSetResourceSettings();
  const [edit, setEdit] = useState<ResourceSettings | null>(null);
  if (!st.data) return null;
  const cur = edit ?? st.data;
  const envs = Object.keys(cur).sort();
  return (
    <Card title={tr("p.onderhoud.resources.drempels_per_omgeving")}>
      <div className="overflow-x-auto">
        <table className="w-full text-sm">
          <thead>
            <tr className="text-left text-slate-500">
              <th className="py-1 pr-3">{tr("common.omgeving")}</th>
              {fields.map((f) => (
                <th key={f.key} className="py-1 pr-3 font-normal">
                  {f.label}
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {envs.map((env) => (
              <tr key={env}>
                <td className="py-1 pr-3 font-medium">{env}</td>
                {fields.map((f) => (
                  <td key={f.key} className="py-1 pr-3">
                    <Input
                      type="number"
                      aria-label={`${env}: ${f.label}`}
                      step={f.step ?? "1"}
                      disabled={!admin}
                      value={cur[env][f.key]}
                      onChange={(e) =>
                        setEdit({ ...cur, [env]: { ...cur[env], [f.key]: Number(e.target.value) } })
                      }
                      className="w-24"
                    />
                  </td>
                ))}
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      {admin && edit && (
        <div className="mt-3 flex gap-2">
          <Button
            onClick={async () => {
              try {
                await save.mutateAsync(edit);
                setEdit(null);
                toast(tr("p.onderhoud.resources.drempels_bewaard"));
              } catch (e) {
                toast(errText(e, tr("common.bewaren_mislukte_2")), "error");
              }
            }}
            disabled={save.isPending}
          >
            {tr("common.bewaren_2")}</Button>
          <Button variant="secondary" onClick={() => setEdit(null)}>
            {tr("common.annuleren")}</Button>
        </div>
      )}
    </Card>
  );
}
