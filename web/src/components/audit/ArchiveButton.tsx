"use client";

import { useState } from "react";
import { Modal } from "@/components/Modal";
import { Alert, Button, Field, Select } from "@/components/ui";
import { archiveUrl, useAuditArchive, useSetAuditArchive } from "@/lib/audit";
import { tr, fmtLocale } from "@/lib/tr";

const choices = [0, 12, 24, 36, 60, 120];

const label = (m: number) =>
  m === 0
    ? tr("c.audit.archivebutton.alles_in_het_logboek_houden")
    : tr("c.audit.archivebutton.maanden_in_het_logboek_ouder", { m });

const size = (b: number) =>
  b > 1_000_000
    ? `${(b / 1_000_000).toFixed(1)} MB`
    : `${Math.max(1, Math.round(b / 1000))} kB`;

// ArchiveButton opent de bewaartermijn van het logboek en de gearchiveerde
// maanden. Alleen voor beheerders.
export function ArchiveButton() {
  const [open, setOpen] = useState(false);
  return (
    <>
      <Button variant="secondary" onClick={() => setOpen(true)}>
        {tr("c.audit.archivebutton.archief")}</Button>
      {open && <ArchiveModal onClose={() => setOpen(false)} />}
    </>
  );
}

function ArchiveModal({ onClose }: { onClose: () => void }) {
  const archive = useAuditArchive();
  const save = useSetAuditArchive();
  const [keep, setKeep] = useState<number | null>(null);
  const a = archive.data;
  const value = keep ?? a?.keep_months ?? 0;
  return (
    <Modal title={tr("c.audit.archivebutton.archief_van_het_logboek")} onClose={onClose} wide>
      <div className="space-y-4 text-sm">
        <p className="text-slate-600 dark:text-slate-400">
          {tr("c.audit.archivebutton.oude_maanden_gaan_gecomprimeerd_naar")}</p>
        {archive.error && <Alert>{String(archive.error)}</Alert>}
        {a && (
          <>
            <p>
              {tr("c.audit.archivebutton.nu_in_het_logboek")}{" "}
              <strong>{a.events.toLocaleString(fmtLocale())}</strong> {" "}{tr("c.audit.archivebutton.regels")}{a.oldest && (
                <> {" "}{tr("c.audit.archivebutton.sinds")}{" "}{new Date(a.oldest).toLocaleDateString(fmtLocale())}</>
              )}
              .
            </p>
            <Field
              label={tr("c.audit.archivebutton.bewaartermijn")}
              htmlFor="archief-termijn"
              hint={tr("c.audit.archivebutton.minstens_maanden_de_database_houdt", { min_months: a.min_months })}
            >
              <Select
                id="archief-termijn"
                value={value}
                onChange={(e) => setKeep(Number(e.target.value))}
              >
                {choices.map((m) => (
                  <option key={m} value={m}>
                    {label(m)}
                  </option>
                ))}
              </Select>
            </Field>
            {save.error && <Alert>{String(save.error)}</Alert>}
            {save.isSuccess && keep === null && (
              <Alert kind="success">
                {tr("c.audit.archivebutton.bewaard_het_archiveren_loopt_binnen")}</Alert>
            )}
            <div className="flex justify-end gap-2">
              <Button variant="secondary" onClick={onClose}>
                {tr("common.sluiten")}</Button>
              <Button
                disabled={save.isPending || value === a.keep_months}
                onClick={() =>
                  save.mutate(value, { onSuccess: () => setKeep(null) })
                }
              >
                {tr("common.bewaren_2")}</Button>
            </div>
            <div>
              <h3 className="mb-2 font-semibold">{tr("c.audit.archivebutton.gearchiveerde_maanden")}</h3>
              {a.months.length === 0 ? (
                <p className="text-slate-500">{tr("c.audit.archivebutton.nog_niets_gearchiveerd")}</p>
              ) : (
                <table className="w-full text-left">
                  <thead className="text-xs text-slate-500">
                    <tr>
                      <th className="py-1">{tr("c.audit.archivebutton.maand")}</th>
                      <th>{tr("c.audit.archivebutton.regels_2")}</th>
                      <th>{tr("c.audit.archivebutton.grootte")}</th>
                      <th>{tr("c.audit.archivebutton.controle_sha256")}</th>
                      <th />
                    </tr>
                  </thead>
                  <tbody>
                    {a.months.map((m) => (
                      <tr
                        key={m.month}
                        className="border-t border-slate-200 dark:border-slate-800"
                      >
                        <td className="py-1">{m.month}</td>
                        <td>{m.rows.toLocaleString(fmtLocale())}</td>
                        <td>{size(m.bytes)}</td>
                        <td className="font-mono text-xs" title={m.sha256}>
                          {m.sha256.slice(0, 12)}…
                        </td>
                        <td className="text-right">
                          <a
                            className="text-brand-700 hover:underline dark:text-brand-400"
                            href={archiveUrl(m.month)}
                          >
                            {tr("common.downloaden")}</a>
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              )}
            </div>
          </>
        )}
      </div>
    </Modal>
  );
}
