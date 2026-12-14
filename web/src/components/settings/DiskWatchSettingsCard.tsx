"use client";

import { useState, type FormEvent } from "react";
import { toast } from "@/components/Toast";
import { Alert, Button, Card, Field, Input } from "@/components/ui";
import { ApiError } from "@/lib/api/client";
import { useDiskSettings, useSetDiskSettings, type DiskWatchSettings } from "@/lib/disk";
import { tr } from "@/lib/tr";

/** Instellingen → Schijfbewaking (fase 41). */
export function DiskWatchSettingsCard({ isAdmin }: { isAdmin: boolean }) {
  const q = useDiskSettings();
  return (
    <Card title={tr("c.settings.diskwatchsettingscard.schijfbewaking")}>
      <p className="mb-3 text-sm text-slate-600 dark:text-slate-400">
        {tr("c.settings.diskwatchsettingscard.elke_agent_meldt_hoe_vol")}</p>
      {q.isError && <Alert>{tr("common.kon_de_instellingen_niet_laden")}</Alert>}
      {q.data && <Form key={JSON.stringify(q.data)} initial={q.data} isAdmin={isAdmin} />}
    </Card>
  );
}

function Form({ initial, isAdmin }: { initial: DiskWatchSettings; isAdmin: boolean }) {
  const save = useSetDiskSettings();
  const [warn, setWarn] = useState(String(initial.warn_pct));
  const [crit, setCrit] = useState(String(initial.crit_pct));
  const [ignore, setIgnore] = useState(initial.ignore_mounts.join(", "));
  const submit = (e: FormEvent) => {
    e.preventDefault();
    save.mutate(
      { warn_pct: Number(warn), crit_pct: Number(crit), ignore_mounts: ignore.split(/[\s,]+/).filter(Boolean) },
      { onSuccess: () => toast(tr("c.settings.diskwatchsettingscard.drempels_opgeslagen")) },
    );
  };
  return (
    <form onSubmit={submit} className="space-y-3">
      <div className="grid grid-cols-2 gap-3">
        <Field label={tr("c.settings.diskwatchsettingscard.let_op_vanaf")} htmlFor="disk-warn" hint={tr("c.settings.diskwatchsettingscard.oranje_melding_tijd_om_op")}>
          <Input id="disk-warn" type="number" min={50} max={99} value={warn} onChange={(e) => setWarn(e.target.value)} disabled={!isAdmin} />
        </Field>
        <Field label={tr("c.settings.diskwatchsettingscard.ernstig_vanaf")} htmlFor="disk-crit" hint={tr("c.settings.diskwatchsettingscard.rode_melding_nu_ingrijpen")}>
          <Input id="disk-crit" type="number" min={51} max={100} value={crit} onChange={(e) => setCrit(e.target.value)} disabled={!isAdmin} />
        </Field>
      </div>
      <Field label={tr("c.settings.diskwatchsettingscard.niet_bewaken")} htmlFor="disk-ignore" hint={tr("c.settings.diskwatchsettingscard.mounts_die_vol_mogen_staan")}>
        <Input id="disk-ignore" value={ignore} onChange={(e) => setIgnore(e.target.value)} disabled={!isAdmin} placeholder="/mnt/backup" />
      </Field>
      {save.isError && <Alert>{save.error instanceof ApiError ? save.error.message : tr("c.settings.diskwatchsettingscard.opslaan_mislukte")}</Alert>}
      {isAdmin && (
        <Button type="submit" disabled={save.isPending}>
          {tr("common.opslaan")}</Button>
      )}
    </form>
  );
}
