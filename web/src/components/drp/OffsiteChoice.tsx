"use client";

import Link from "next/link";
import { useState } from "react";
import { Empty, EnvBadge, formatBytes, QueryState } from "@/components/inventory/bits";
import { toast } from "@/components/Toast";
import { Badge, Button, Card, cx, Input } from "@/components/ui";
import {
  type DrpOffsite,
  type DrpOffsiteApp,
  durationText,
  speedText,
  systemLabel,
  tierLabel,
  tierTone,
  useDrpOffsite,
  useSetDrpOffsiteApp,
  useSetDrpOffsiteSettings,
} from "@/lib/drp";
import { parseSpeed, speedDigits } from "@/lib/drpSpan";
import { fmtDec, tr } from "@/lib/tr";

// What goes along to the copy off-site. A backup server elsewhere fetches
// the backups from a backup server here, so before anything is copied an
// administrator chooses which apps go along and sees how large the copy is
// and how long the first time takes. Everything goes along until an app is
// left out. Choosing copies nothing and changes no backup, storage or job.
//
// Only an encrypted backup goes off-site. Proxmox encrypts a backup on the
// host when the storage has a key, and says per backup whether it did. The
// card names what is not encrypted, because that would stay behind.

const linkClass = "font-medium text-brand-700 hover:underline dark:text-sky-300";
const plainClass = "text-amber-700 dark:text-amber-300";

function errorText(e: unknown): string {
  return e instanceof Error ? e.message : tr("common.bewaren_mislukte");
}

// sourceText says why nodes have nothing to send along.
function sourceText(source: string): string {
  switch (source) {
    case "none":
      return tr("p.rampenplan.mee_bron_none");
    case "files":
      return tr("p.rampenplan.mee_bron_files");
    case "offsite":
      return tr("p.rampenplan.mee_bron_offsite");
    default:
      return tr("p.rampenplan.mee_bron_unread");
  }
}

// Amount is the size of what goes along with the time sending it takes. The
// time is only there once someone gave a speed.
function Amount({ bytes, minutes, muted }: { bytes: number; minutes: number; muted: boolean }) {
  return (
    <span className={cx("whitespace-nowrap tabular-nums", muted && "text-slate-500")}>
      <span className={muted ? undefined : "font-medium"}>{formatBytes(bytes)}</span>
      {minutes > 0 && <span className="ml-2 text-slate-500">{durationText(minutes)}</span>}
    </span>
  );
}

// Choice is the answer for one row: a checkbox for an administrator, and the
// answer in a word for everyone else.
function Choice({ on, label, admin, busy, onChange }: { on: boolean; label: string; admin: boolean; busy: boolean; onChange: (on: boolean) => void }) {
  if (!admin) return <Badge tone={on ? "green" : "slate"}>{on ? tr("p.rampenplan.mee_gaat_mee") : tr("p.rampenplan.mee_gaat_niet_mee")}</Badge>;
  return <input type="checkbox" className="mt-1" aria-label={label} checked={on} disabled={busy} onChange={(e) => onChange(e.target.checked)} />;
}

// AppRow is one app. Its nodes that have nothing to send are named with the
// reason: a copy that goes along without them is not the whole app. So are
// the nodes whose backup is not encrypted, unless nothing is: then the card
// says it once, above the list (quiet).
function AppRow({ a, admin, quiet }: { a: DrpOffsiteApp; admin: boolean; quiet: boolean }) {
  const set = useSetDrpOffsiteApp();
  const system = systemLabel(a.system);
  const choose = (included: boolean) =>
    set.mutate(
      { kind: a.kind, id: a.id, included },
      { onSuccess: () => toast(tr(included ? "p.rampenplan.mee_bewaard_mee" : "p.rampenplan.mee_bewaard_niet", { name: a.name })) },
    );
  const missing = ["unread", "none", "files", "offsite"]
    .map((source) => ({ source, nodes: a.nodes.filter((n) => n.source === source).map((n) => n.hostname) }))
    .filter((m) => m.nodes.length > 0);
  // The nodes whose backup would go along and is not encrypted. null is a
  // backup Proxmox was not asked about yet: that is not called plain.
  const plain = quiet ? [] : a.nodes.filter((n) => n.encrypted === false).map((n) => n.hostname);
  return (
    <li className="flex flex-wrap items-start justify-between gap-x-4 gap-y-1 py-2.5 text-sm">
      <div className="flex min-w-0 flex-1 basis-64 items-start gap-2.5">
        <Choice on={a.included} label={tr("p.rampenplan.mee_van", { name: a.name })} admin={admin} busy={set.isPending} onChange={choose} />
        <div className="min-w-0">
          <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
            <Link href={a.kind === "cluster" ? `/clusters/detail?id=${a.id}` : `/nodes/detail?id=${a.id}`} className={linkClass}>
              {a.name}
            </Link>
            <Badge tone={tierTone(a.tier)}>{tierLabel(a.tier)}</Badge>
            {a.kind === "cluster" ? <EnvBadge env={a.environment} /> : <span className="text-xs text-slate-500">{tr("p.rampenplan.losse_node")}</span>}
            {system && <Badge tone="blue">{system}</Badge>}
          </div>
          {missing.map((m) => (
            <p key={m.source} className="mt-0.5 break-words text-xs text-slate-500">
              {sourceText(m.source)}
              {a.kind === "cluster" && `: ${m.nodes.join(", ")}`}
            </p>
          ))}
          {plain.length > 0 && (
            <p className={cx("mt-0.5 break-words text-xs", plainClass)}>
              {tr("p.rampenplan.mee_plain")}
              {a.kind === "cluster" && `: ${plain.join(", ")}`}
            </p>
          )}
          {set.error && <p className="mt-0.5 text-xs text-red-700 dark:text-red-300">{errorText(set.error)}</p>}
        </div>
      </div>
      <Amount bytes={a.bytes} minutes={a.minutes} muted={!a.included} />
    </li>
  );
}

// Speed is how fast backups leave this site. The plan does not guess it: the
// times are only there once someone gave it. An empty field takes it away.
function Speed({ v, admin }: { v: DrpOffsite; admin: boolean }) {
  const set = useSetDrpOffsiteSettings();
  // null follows what the server has; a draft is what is being typed.
  const [draft, setDraft] = useState<string | null>(null);
  const kbit = draft === null ? v.upload_kbit : parseSpeed(draft, v.min_upload_kbit, v.max_upload_kbit);
  const save = () => {
    if (kbit === null) return;
    set.mutate(
      { upload_kbit: kbit, others: v.others.included },
      {
        onSuccess: () => {
          toast(kbit > 0 ? tr("p.rampenplan.mee_snelheid_bewaard", { speed: speedText(kbit) }) : tr("p.rampenplan.mee_snelheid_gewist"));
          setDraft(null);
        },
      },
    );
  };
  const edit = () => {
    set.reset();
    setDraft(v.upload_kbit > 0 ? fmtDec(v.upload_kbit / 1000, speedDigits(v.upload_kbit)) : "");
  };
  return (
    <div className="rounded-lg border border-slate-200 px-3 py-2.5 text-sm dark:border-slate-800">
      <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2">
        <div className="min-w-0 flex-1 basis-64">
          <span className="font-medium">{tr("p.rampenplan.mee_snelheid")}</span>
          <span className="mt-0.5 block text-xs text-slate-500">{tr("p.rampenplan.mee_snelheid_uitleg")}</span>
        </div>
        <div className="flex flex-wrap items-center justify-end gap-x-3 gap-y-2">
          {draft === null ? (
            <span className={cx("whitespace-nowrap tabular-nums", v.upload_kbit > 0 ? "font-medium" : "text-slate-500")}>
              {v.upload_kbit > 0 ? speedText(v.upload_kbit) : tr("p.rampenplan.mee_snelheid_geen")}
            </span>
          ) : (
            <span className="flex items-center gap-1.5">
              {/* The field fills what it is given, so its width is that of this box. */}
              <span className="block w-24 shrink-0">
                <Input
                  aria-label={tr("p.rampenplan.mee_snelheid_label")}
                  aria-invalid={kbit === null}
                  inputMode="decimal"
                  className={kbit === null ? "border-red-500 dark:border-red-500" : undefined}
                  value={draft}
                  onChange={(e) => setDraft(e.target.value)}
                />
              </span>
              <span className="text-slate-500">Mbit/s</span>
            </span>
          )}
          {admin &&
            (draft === null ? (
              <Button variant="secondary" aria-label={tr("p.rampenplan.mee_snelheid_aanpassen")} disabled={set.isPending} onClick={edit}>
                {v.upload_kbit > 0 ? tr("p.rampenplan.aanpassen") : tr("p.rampenplan.mee_snelheid_invullen")}
              </Button>
            ) : (
              <span className="flex flex-wrap items-center gap-2">
                <Button disabled={set.isPending || kbit === null} onClick={save}>
                  {tr("p.rampenplan.bewaren")}
                </Button>
                <Button variant="secondary" disabled={set.isPending} onClick={() => setDraft(null)}>
                  {tr("p.rampenplan.annuleren")}
                </Button>
              </span>
            ))}
        </div>
      </div>
      {draft !== null && kbit === null && (
        <p className="mt-1.5 text-xs text-red-700 dark:text-red-300">
          {tr("p.rampenplan.mee_snelheid_ongeldig", {
            min: fmtDec(v.min_upload_kbit / 1000, speedDigits(v.min_upload_kbit)),
            max: fmtDec(v.max_upload_kbit / 1000, 0),
          })}
        </p>
      )}
      {set.error && <p className="mt-1.5 text-xs text-red-700 dark:text-red-300">{errorText(set.error)}</p>}
    </div>
  );
}

// Encryption says how many of the backups that go along are not encrypted.
// Those stay behind, so the card says it before anything else. It also
// says when Proxmox was not asked yet, and when every backup is encrypted.
function Encryption({ v }: { v: DrpOffsite }) {
  if (v.backups === 0) return null;
  if (v.plain > 0) {
    return (
      <div role="status" className="space-y-1 rounded-md bg-amber-50 px-3 py-2 text-sm text-amber-900 dark:bg-amber-950 dark:text-amber-200">
        <p className="font-medium">
          {v.backups === 1
            ? tr("p.rampenplan.mee_plain_enige")
            : v.plain === v.backups
              ? tr("p.rampenplan.mee_plain_alle", { total: v.backups })
              : v.plain === 1
                ? tr("p.rampenplan.mee_plain_een", { total: v.backups })
                : tr("p.rampenplan.mee_plain_aantal", { count: v.plain, total: v.backups })}
        </p>
        <p>{tr("p.rampenplan.mee_plain_uitleg")}</p>
        <p>{tr("p.rampenplan.mee_plain_doen")}</p>
      </div>
    );
  }
  if (v.encryption_unknown > 0) {
    return <p className="text-sm text-slate-500">{tr("p.rampenplan.mee_versleuteling_onbekend")}</p>;
  }
  return (
    <p className="text-sm text-emerald-700 dark:text-emerald-300">
      {v.backups === 1 ? tr("p.rampenplan.mee_versleuteld_enige") : tr("p.rampenplan.mee_versleuteld_alle", { total: v.backups })}
    </p>
  );
}

// Others are the backups of guests that are no node of an app. They go
// along or stay as one.
function OthersRow({ v, admin, quiet }: { v: DrpOffsite; admin: boolean; quiet: boolean }) {
  const set = useSetDrpOffsiteSettings();
  const o = v.others;
  const choose = (included: boolean) =>
    set.mutate(
      { upload_kbit: v.upload_kbit, others: included },
      { onSuccess: () => toast(tr(included ? "p.rampenplan.mee_anderen_bewaard_mee" : "p.rampenplan.mee_anderen_bewaard_niet")) },
    );
  return (
    <li className="flex flex-wrap items-start justify-between gap-x-4 gap-y-1 py-2.5 text-sm">
      <div className="flex min-w-0 flex-1 basis-64 items-start gap-2.5">
        <Choice on={o.included} label={tr("p.rampenplan.mee_anderen_van")} admin={admin} busy={set.isPending} onChange={choose} />
        <div className="min-w-0">
          <span className="font-medium">{tr("p.rampenplan.mee_anderen")}</span>
          <p className="mt-0.5 text-xs text-slate-500">
            {o.guests === 1 ? tr("p.rampenplan.mee_anderen_een") : tr("p.rampenplan.mee_anderen_aantal", { count: o.guests })}
          </p>
          {o.plain > 0 && !quiet && (
            <p className={cx("mt-0.5 text-xs", plainClass)}>
              {o.plain === o.guests ? tr("p.rampenplan.mee_plain") : tr("p.rampenplan.mee_plain_van", { count: o.plain, total: o.guests })}
            </p>
          )}
          {set.error && <p className="mt-0.5 text-xs text-red-700 dark:text-red-300">{errorText(set.error)}</p>}
        </div>
      </div>
      <Amount bytes={o.bytes} minutes={o.minutes} muted={!o.included} />
    </li>
  );
}

function View({ v, admin }: { v: DrpOffsite; admin: boolean }) {
  if (v.apps.length === 0 && v.others.guests === 0) return <Empty>{tr("p.rampenplan.geen_apps")}</Empty>;
  // When nothing that goes along is encrypted, the rows do not repeat it.
  const quiet = v.backups > 0 && v.plain === v.backups;
  return (
    <div className="space-y-3">
      <Encryption v={v} />
      <Speed v={v} admin={admin} />
      <ul className="divide-y divide-slate-100 dark:divide-slate-800">
        {v.apps.map((a) => (
          <AppRow key={a.key} a={a} admin={admin} quiet={quiet} />
        ))}
        {v.others.guests > 0 && <OthersRow v={v} admin={admin} quiet={quiet} />}
      </ul>
      <div className="flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1 border-t border-slate-200 pt-3 text-sm dark:border-slate-800">
        <div className="min-w-0 flex-1 basis-64">
          <span className="font-semibold">{tr("p.rampenplan.mee_totaal", { count: v.included, total: v.apps.length })}</span>
          {v.upload_kbit === 0 && admin && <span className="mt-0.5 block text-xs text-slate-500">{tr("p.rampenplan.mee_totaal_geen_snelheid")}</span>}
        </div>
        <span className="whitespace-nowrap tabular-nums">
          <span className="font-semibold">{formatBytes(v.bytes)}</span>
          {v.minutes > 0 && <span className="ml-2">{tr("p.rampenplan.mee_totaal_tijd", { time: durationText(v.minutes) })}</span>}
        </span>
      </div>
    </div>
  );
}

export function OffsiteChoice({ admin }: { admin: boolean }) {
  const q = useDrpOffsite();
  return (
    <div id="drp-meegaan" className="scroll-mt-20">
      <Card title={tr("p.rampenplan.mee_titel")}>
        <p className="mb-3 max-w-4xl text-sm text-slate-600 dark:text-slate-400">
          {tr("p.rampenplan.mee_uitleg")} {!admin && tr("p.rampenplan.mee_alleen_beheerder")}
        </p>
        <QueryState q={q}>{q.data && <View v={q.data} admin={admin} />}</QueryState>
      </Card>
    </div>
  );
}
