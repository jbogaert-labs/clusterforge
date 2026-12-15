"use client";

import Link from "next/link";
import { useState } from "react";
import { ago, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { Alert, Badge, Button, Field, Select, Textarea, cx } from "@/components/ui";
import { isCVEDetail, severityTone, urgencyLabel, useAcceptFinding, useReopenFinding, type CVEDetail, type SecurityFinding } from "@/lib/security";
import { tr, fmtLocale } from "@/lib/tr";

// Eén beveiligingsbevinding, open te klappen, met aanvaarden en heropenen.
// Kwetsbaarheden (pakketten) en Scans (netwerk) tonen ze allebei.

export function FindingRow({
  f,
  open: openProp,
  toggle: toggleProp,
  isAdmin,
  compact = false,
}: {
  f: SecurityFinding;
  open: boolean;
  toggle: () => void;
  isAdmin: boolean;
  compact?: boolean;
}) {
  // Binnen een samengevoegd pakket klapt elke node zelf open.
  const [own, setOwn] = useState(false);
  const open = compact ? own : openProp;
  const toggle = compact ? () => setOwn(!own) : toggleProp;
  const d = isCVEDetail(f.detail) ? f.detail : null;
  return (
    <div
      className={cx(
        "rounded-lg border bg-white dark:bg-slate-900",
        f.status === "open" ? "border-slate-200 dark:border-slate-800" : "border-dashed border-slate-300 opacity-80 dark:border-slate-700",
      )}
    >
      <button className="flex w-full flex-wrap items-start gap-x-3 gap-y-1 p-3 text-left" onClick={toggle} aria-expanded={open}>
        <Badge tone={severityTone[f.severity]}>{f.severity}</Badge>
        {d && d.kev > 0 && <Badge tone="red">{tr("c.security.findingrow.actief_misbruikt")}</Badge>}
        {f.status !== "open" && <Badge tone={f.status === "opgelost" ? "green" : "slate"}>{f.status}</Badge>}
        <span className="min-w-0 basis-full sm:basis-0 sm:flex-1">
          {compact ? (
            <span className="font-medium">
              {f.hostname || f.subject}
              {f.cluster_name && <span className="font-normal text-slate-500"> · {f.cluster_name}</span>}
            </span>
          ) : (
            <>
              <span className="font-medium">{f.title}</span>
              <span className="block text-sm text-slate-500">
                {f.hostname || f.subject}
                {f.cluster_name ? ` · ${f.cluster_name}` : ""} · {f.summary}
              </span>
            </>
          )}
        </span>
        <span className="text-xs text-slate-500">{open ? "▲" : "▼"}</span>
      </button>
      {open && (
        <div className="space-y-4 border-t border-slate-200 p-3 text-sm dark:border-slate-800">
          <div className={cx(compact && "hidden")}>
            <div className="font-medium">{tr("common.oplossing")}</div>
            <p className="text-slate-700 dark:text-slate-300">{f.fix}</p>
            {d && d.fixable > 0 && f.node_id && (
              <Link href={`/updates`} className="text-sm font-medium text-blue-600 hover:underline dark:text-blue-400">
                {tr("c.security.findingrow.naar_updates")}
              </Link>
            )}
          </div>
          {d && !compact && <CVETable d={d} />}
          <div className="text-xs text-slate-500">
            {tr("c.security.findingrow.eerst_gezien_laatst", { ago: ago(f.first_seen), ago2: ago(f.last_seen) })}
            {f.resolved_at && tr("c.security.finding.opgelost", { v: ago(f.resolved_at) })}
          </div>
          {f.status === "aanvaard" && (
            <Alert kind="info">
              {tr("c.security.findingrow.aanvaard_door", { accepted_by: f.accepted_by || "?", ago: ago(f.accepted_at), accepted_note: f.accepted_note })}
              {f.accepted_until && tr("common.f.tot_haakjes", { v: new Date(f.accepted_until).toLocaleDateString(fmtLocale()) })}
            </Alert>
          )}
          {isAdmin && <FindingActions f={f} />}
        </div>
      )}
    </div>
  );
}

function FindingActions({ f }: { f: SecurityFinding }) {
  const accept = useAcceptFinding();
  const reopen = useReopenFinding();
  const [note, setNote] = useState("");
  const [days, setDays] = useState("90");
  if (f.status === "opgelost") return null;
  if (f.status === "aanvaard") {
    return (
      <div>
        <Button variant="secondary" onClick={() => reopen.mutate(f.id)} disabled={reopen.isPending}>
          {tr("c.security.findingrow.heropenen")}
        </Button>
        {reopen.isError && <Alert>{String(reopen.error)}</Alert>}
      </div>
    );
  }
  return (
    <div className="space-y-2 rounded-md bg-slate-50 p-3 dark:bg-slate-800/50">
      <div className="font-medium">{tr("c.security.findingrow.aanvaarden")}</div>
      <p className="text-xs text-slate-500">{tr("c.security.findingrow.een_aanvaarde_bevinding_blijft_zichtbaar")}</p>
      <div className="grid gap-2 sm:grid-cols-[1fr_10rem_auto] sm:items-end">
        <Field label={tr("common.reden")} htmlFor={`note-${f.id}`}>
          <Textarea id={`note-${f.id}`} rows={2} value={note} onChange={(e) => setNote(e.target.value)} maxLength={500} />
        </Field>
        <Field label={tr("c.security.findingrow.weer_open_na")} htmlFor={`days-${f.id}`}>
          <Select id={`days-${f.id}`} value={days} onChange={(e) => setDays(e.target.value)}>
            <option value="30">{tr("common.n30_dagen")}</option>
            <option value="90">{tr("common.n90_dagen")}</option>
            <option value="365">{tr("c.security.findingrow.een_jaar")}</option>
            <option value="">{tr("common.nooit")}</option>
          </Select>
        </Field>
        <Button
          onClick={() =>
            accept.mutate({
              id: f.id,
              note,
              days: days ? Number(days) : undefined,
            })
          }
          disabled={accept.isPending || note.trim().length < 3}
        >
          {tr("c.security.findingrow.aanvaarden")}
        </Button>
      </div>
      {accept.isError && <Alert>{accept.error instanceof Error ? accept.error.message : String(accept.error)}</Alert>}
    </div>
  );
}

export function CVETable({ d }: { d: CVEDetail }) {
  return (
    <div className="overflow-x-auto">
      <table className={tableClass}>
        <thead>
          <tr>
            <th className={thClass}>CVE</th>
            <th className={thClass}>{tr("common.ernst")}</th>
            <th className={thClass}>{tr("c.security.findingrow.debian")}</th>
            <th className={thClass}>{tr("c.security.findingrow.opgelost_in")}</th>
            <th className={thClass}>{tr("common.omschrijving")}</th>
          </tr>
        </thead>
        <tbody>
          {d.cves.map((c) => (
            <tr key={c.cve} className="border-t border-slate-100 dark:border-slate-800">
              <td className={cx(tdClass, "whitespace-nowrap")}>
                <a
                  href={`https://security-tracker.debian.org/tracker/${c.cve}`}
                  target="_blank"
                  rel="noreferrer"
                  className="font-mono text-blue-600 hover:underline dark:text-blue-400"
                >
                  {c.cve}
                </a>
                {c.kev && (
                  <div className="mt-1">
                    <Badge tone="red">KEV{c.ransomware ? " · ransomware" : ""}</Badge>
                  </div>
                )}
              </td>
              <td className={tdClass}>
                <Badge tone={severityTone[c.severity]}>{c.severity}</Badge>
              </td>
              <td className={cx(tdClass, "whitespace-nowrap")}>
                {urgencyLabel[c.urgency] ?? c.urgency}
                {c.scope === "remote" && <div className="text-xs text-slate-500">{tr("c.security.findingrow.van_op_afstand")}</div>}
              </td>
              <td className={cx(tdClass, "whitespace-nowrap font-mono text-xs")}>{c.fixable ? c.fixed_version : tr("c.security.findingrow.nog_geen_fix")}</td>
              <td className={cx(tdClass, "text-slate-600 dark:text-slate-400")}>{c.description}</td>
            </tr>
          ))}
        </tbody>
      </table>
      <p className="mt-2 text-xs text-slate-500">
        {tr("c.security.findingrow.geinstalleerd_binaire_pakketten", {
          package: d.package,
          version: d.version,
          release: d.release,
          binaries: d.binaries.join(", "),
        })}
      </p>
    </div>
  );
}
