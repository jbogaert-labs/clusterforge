"use client";

import Link from "next/link";
import { useRouter } from "next/navigation";
import { useState } from "react";
import { Alert, Button, Card, Input } from "@/components/ui";
import { useCleanupFailedDeploy, useFailedDeploy } from "@/lib/deployFailed";
import type { Job } from "@/lib/proxmox";
import { tr } from "@/lib/tr";

// FailedDeploy staat bij een mislukte uitrol (fase 48, 4.2): opruimen wat
// de uitrol maakte, zodat slug en adressen weer vrij zijn, en dan opnieuw
// met dezelfde of andere instellingen.
export function FailedDeploy({ job }: { job: Job }) {
  const router = useRouter();
  const f = useFailedDeploy(job.id);
  const clean = useCleanupFailedDeploy();
  const [confirm, setConfirm] = useState("");
  const [guests, setGuests] = useState(true);
  const d = f.data;
  if (!d) return null;
  const wizard = `/clusters/uitrollen?van=${d.job_id}`;
  const guestCount = d.nodes.filter((n) => !n.gone && !n.existing && n.vmid).length;
  const existing = d.nodes.some((n) => n.existing);

  async function run(next: boolean) {
    const j = await clean.mutateAsync({ jobId: d!.job_id, confirm: confirm.trim(), guests });
    router.push(next ? `${wizard}&opruimen=${j.id}` : `/taken/detail?id=${j.id}`);
  }

  if (!d.can_clean) {
    if (d.cluster_exists) return d.why ? <Alert kind="info">{tr("c.jobs.faileddeploy.opruimen_kan_nu_niet", { why: d.why })}</Alert> : null;
    return (
      <Card title={tr("c.jobs.faileddeploy.opnieuw_uitrollen")}>
        <div className="space-y-2 text-sm">
          <p>
            {tr("c.jobs.faileddeploy.deze_mislukte_uitrol_is_opgeruimd")}{d.cleanup_job_id && (
              <>
                {" "}
                (
                <Link href={`/taken/detail?id=${d.cleanup_job_id}`} className="underline">
                  {tr("common.taak")}</Link>
                )
              </>
            )}
            {tr("c.jobs.faileddeploy.rol_opnieuw_uit_met_dezelfde")}</p>
          <Link href={wizard} className="font-medium text-brand-700 underline dark:text-sky-300">
            {tr("c.jobs.faileddeploy.naar_de_wizard_met_deze")}</Link>
        </div>
      </Card>
    );
  }

  return (
    <Card title={tr("c.jobs.faileddeploy.mislukte_uitrol")}>
      <div className="space-y-3 text-sm">
        <p>
          {tr("c.jobs.faileddeploy.opnieuw_proberen_gaat_verder_met")}{" "}{guestCount > 0 ? tr("c.jobs.faileddeploy.de_ct_s_en_vm") : ""}{tr("c.jobs.faileddeploy.de_nodes_het_vip_en")}{" "}<strong>{d.cluster_name}</strong>{" "}
          {tr("c.jobs.faileddeploy.weg_zodat_de_slug")}{" "}<code>{d.slug}</code> {" "}{tr("c.jobs.faileddeploy.en_de_adressen_weer_vrij")}</p>
        <ul className="list-disc pl-5 text-slate-600 dark:text-slate-400">
          {d.nodes
            .filter((n) => !n.gone)
            .map((n) => (
              <li key={n.id}>
                {n.hostname}
                {n.address && <> ({n.address})</>}
                {n.existing
                  ? tr("c.jobs.faileddeploy.bestond_al_gaat_alleen_uit")
                  : n.vmid
                    ? `: ${n.vmid} op ${n.host ?? "?"}`
                    : tr("c.jobs.faileddeploy.nog_geen_ct_of_vm")}
              </li>
            ))}
        </ul>
        {guestCount > 0 && (
          <label className="flex items-start gap-2">
            <input type="checkbox" className="mt-1" checked={guests} onChange={(e) => setGuests(e.target.checked)} />
            <span>
              {tr("c.jobs.faileddeploy.ook_de_ct_s_en", { guestCount })}</span>
          </label>
        )}
        {existing && (
          <p className="text-slate-600 dark:text-slate-400">
            {tr("c.jobs.faileddeploy.bestaande_nodes_blijven_bestaan_wat")}</p>
        )}
        <label className="block max-w-sm">
          <span className="text-slate-600 dark:text-slate-400">
            {tr("c.jobs.faileddeploy.tik")}{" "}<code>{d.slug}</code> {" "}{tr("c.jobs.faileddeploy.over_om_op_te_ruimen")}</span>
          <Input value={confirm} onChange={(e) => setConfirm(e.target.value)} placeholder={d.slug} />
        </label>
        <div className="flex flex-wrap gap-2">
          <Button disabled={clean.isPending || confirm.trim() !== d.slug} onClick={() => void run(true).catch(() => {})}>
            {tr("c.jobs.faileddeploy.opruimen_en_opnieuw_met_andere")}</Button>
          <Button variant="secondary" disabled={clean.isPending || confirm.trim() !== d.slug} onClick={() => void run(false).catch(() => {})}>
            {tr("c.jobs.faileddeploy.alleen_opruimen")}</Button>
        </div>
        {clean.error && <Alert>{clean.error.message}</Alert>}
      </div>
    </Card>
  );
}
