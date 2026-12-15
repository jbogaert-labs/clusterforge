"use client";

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { Modal } from "@/components/Modal";
import { Alert, Badge, Button } from "@/components/ui";
import { copyText } from "@/lib/clipboard";
import { formatWhen } from "@/lib/docs";
import { call } from "@/lib/replace";
import { tr, fmtLocale } from "@/lib/tr";

// Backlog 75: de hashketen over het logboek. Elke regel krijgt na een halve
// minuut een zegel; de server kijkt de keten elke dag na.

type Problem = {
  event_id: number;
  seq: number;
  kind: "changed" | "deleted" | "chain" | "archive_changed" | "archive_missing";
  action?: string;
  month?: string;
};
type Result = {
  checked_at: string;
  sealed: number;
  archived: number;
  archive_verified: number;
  unsealed: number;
  head: string;
  head_seq: number;
  problems: Problem[];
  more: number;
};
type Out = { last: Result | null };

const key = ["audit", "integrity"] as const;

const kindText: Record<Problem["kind"], string> = {
  changed: tr("common.gewijzigd"),
  deleted: tr("c.audit.integritybutton.verwijderd"),
  chain: tr("c.audit.integritybutton.zegel_aangepast"),
  archive_changed: tr("c.audit.integritybutton.gewijzigd_in_het_archief"),
  archive_missing: tr("c.audit.integritybutton.ontbreekt_in_het_archief"),
};

export function IntegrityButton() {
  const [open, setOpen] = useState(false);
  return (
    <>
      <Button variant="secondary" onClick={() => setOpen(true)}>
        {tr("c.audit.integritybutton.echtheid")}</Button>
      {open && <IntegrityModal onClose={() => setOpen(false)} />}
    </>
  );
}

function IntegrityModal({ onClose }: { onClose: () => void }) {
  const qc = useQueryClient();
  const q = useQuery({
    queryKey: key,
    queryFn: () => call<Out>("GET", "/audit/integrity"),
  });
  const check = useMutation({
    mutationFn: () => call<Out>("POST", "/audit/integrity"),
    onSuccess: (d) => {
      qc.setQueryData(key, d);
      void qc.invalidateQueries({ queryKey: ["attention"] });
    },
  });
  const r = q.data?.last;
  const bad = r ? r.problems.length + r.more : 0;
  return (
    <Modal title={tr("c.audit.integritybutton.echtheid_van_het_logboek")} onClose={onClose} wide>
      <div className="space-y-4 text-sm">
        <p className="text-slate-600 dark:text-slate-400">
          {tr("c.audit.integritybutton.elke_regel_in_het_logboek")}</p>
        {q.error && <Alert>{String(q.error)}</Alert>}
        {check.error && <Alert>{String(check.error)}</Alert>}
        {r ? (
          <>
            <p className="flex flex-wrap items-center gap-2">
              {bad === 0 ? (
                <Badge tone="green">{tr("c.audit.integritybutton.klopt")}</Badge>
              ) : (
                <Badge tone="red">
                  {bad === 1 ? tr("common.f.een_probleem") : tr("common.f.n_problemen", { count: bad })}
                </Badge>
              )}
              <span>
                {tr("c.audit.integritybutton.nagekeken", { formatWhen: formatWhen(r.checked_at) })}{" "}
                {r.sealed.toLocaleString(fmtLocale())} {" "}{tr("c.audit.integritybutton.gezegelde_regels")}{r.archived > 0 &&
                  tr("c.audit.integritybutton.waarvan_in_het_archief_nagekeken", { archived: r.archived.toLocaleString(fmtLocale()), archive_verified: r.archive_verified.toLocaleString(fmtLocale()) })}
                .
              </span>
            </p>
            {r.unsealed > 0 && (
              <p className="text-amber-700 dark:text-amber-300">
                {r.unsealed.toLocaleString(fmtLocale())} {" "}{tr("c.audit.integritybutton.regels_ouder_dan_vijf_minuten")}</p>
            )}
            {r.problems.length > 0 && (
              <ul className="space-y-1">
                {r.problems.map((p) => (
                  <li key={`${p.seq}-${p.kind}`}>
                    <Badge tone="red">{kindText[p.kind]}</Badge> {" "}{tr("c.audit.integritybutton.regel")}{" "}
                    {p.event_id}
                    {p.action && (
                      <span className="text-slate-500"> ({p.action})</span>
                    )}
                    {p.month && (
                      <span className="text-slate-500">
                        {tr("c.audit.integritybutton.archief", { month: p.month })}</span>
                    )}
                  </li>
                ))}
                {r.more > 0 && <li>{tr("c.audit.integritybutton.en_nog", { more: r.more })}</li>}
              </ul>
            )}
            {r.head && (
              <div>
                <p className="text-xs text-slate-500">
                  {tr("c.audit.integritybutton.kop_van_de_keten_zegel", { head_seq: r.head_seq })}</p>
                <p className="mt-1 flex flex-wrap items-center gap-2">
                  <code className="break-all font-mono text-xs">{r.head}</code>
                  <Button
                    variant="secondary"
                    onClick={() => void copyText(r.head)}
                  >
                    {tr("common.kopieren")}</Button>
                </p>
              </div>
            )}
          </>
        ) : (
          q.data && (
            <p className="text-slate-500">
              {tr("c.audit.integritybutton.nog_niet_nagekeken_sinds_de")}</p>
          )
        )}
        <div className="flex flex-wrap items-center gap-2">
          <Button disabled={check.isPending} onClick={() => check.mutate()}>
            {check.isPending ? tr("c.audit.integritybutton.nakijken") : tr("c.audit.integritybutton.nu_nakijken")}
          </Button>
          <a
            href="/api/v1/audit/integrity/seals"
            download
            className="text-brand-600 text-sm underline"
            title={tr("c.audit.integritybutton.alle_zegels_als_csv_elke")}
          >
            {tr("c.audit.integritybutton.zegels_als_csv")}</a>
        </div>
      </div>
    </Modal>
  );
}
