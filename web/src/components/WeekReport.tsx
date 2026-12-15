"use client";

import { useQuery } from "@tanstack/react-query";
import Link from "next/link";
import { useSyncExternalStore } from "react";
import { Alert, Badge, Card } from "@/components/ui";
import { call } from "@/lib/replace";
import { tr, fmtLocale } from "@/lib/tr";

// "Deze week" (fase 50): voor de maandagronde op één plek de updates,
// back-ups, drift en alarmen van de laatste zeven dagen, met wat nog
// openstaat bovenaan. Per blok kun je afvinken dat je het bekeken hebt;
// dat onthoudt alleen deze browser, per week.

type WeekLine = {
  tone: "red" | "amber" | "green" | "grey";
  title: string;
  detail?: string;
  href?: string;
  at?: string;
};

type WeekSection = {
  key: "updates" | "backups" | "drift" | "alarms";
  title: string;
  open: number;
  items: WeekLine[];
};

type WeekReportData = { since: string; generated_at: string; sections: WeekSection[] };

const empty: Record<WeekSection["key"], string> = {
  updates: tr("c.weekreport.geen_updates_klaar_en_niets"),
  backups: tr("c.weekreport.alle_back_ups_vers_en"),
  drift: tr("c.weekreport.alle_nodes_volgen_de_gewenste"),
  alarms: tr("c.weekreport.geen_open_alarmen_of_incidenten"),
};

const dot: Record<WeekLine["tone"], string> = {
  red: "bg-red-500",
  amber: "bg-amber-500",
  green: "bg-emerald-500",
  grey: "bg-slate-400",
};

function fmt(at: string) {
  return new Date(at).toLocaleString(fmtLocale(), { weekday: "short", day: "2-digit", month: "2-digit", hour: "2-digit", minute: "2-digit" });
}

// weekKey is het jaar en het ISO-weeknummer, zodat het afvinken elke
// maandag opnieuw begint.
function weekKey(d = new Date()) {
  const t = new Date(Date.UTC(d.getFullYear(), d.getMonth(), d.getDate()));
  const day = t.getUTCDay() || 7;
  t.setUTCDate(t.getUTCDate() + 4 - day);
  const start = new Date(Date.UTC(t.getUTCFullYear(), 0, 1));
  const week = Math.ceil(((t.getTime() - start.getTime()) / 86_400_000 + 1) / 7);
  return `cf-week-${t.getUTCFullYear()}-${week}`;
}

const seenListeners = new Set<() => void>();

function readSeen(key: string): string {
  try {
    return localStorage.getItem(key) ?? "{}";
  } catch {
    return "{}";
  }
}

function useSeen() {
  const key = weekKey();
  const raw = useSyncExternalStore(
    (cb) => {
      seenListeners.add(cb);
      return () => seenListeners.delete(cb);
    },
    () => readSeen(key),
    () => "{}",
  );
  let seen: Record<string, boolean> = {};
  try {
    seen = JSON.parse(raw);
  } catch {
    /* kapotte waarde: niets afgevinkt */
  }
  const toggle = (k: string) => {
    try {
      localStorage.setItem(key, JSON.stringify({ ...seen, [k]: !seen[k] }));
    } catch {
      /* geen opslag: dan onthoudt de browser het niet */
    }
    seenListeners.forEach((cb) => cb());
  };
  return { seen, toggle };
}

export function WeekReport() {
  const q = useQuery({
    queryKey: ["week"],
    queryFn: () => call<WeekReportData>("GET", "/week"),
    refetchInterval: 120_000,
  });
  const { seen, toggle } = useSeen();

  if (q.isLoading) return <p className="text-sm text-slate-500">{tr("common.laden")}</p>;
  if (q.isError || !q.data) return <Alert>{tr("c.weekreport.de_weekronde_kon_niet_geladen")}</Alert>;

  const sections = q.data.sections;
  const done = sections.filter((s) => seen[s.key]).length;

  return (
    <div className="space-y-4">
      <p className="text-sm text-slate-500">
        {tr("common.sinds")}{" "}{fmt(q.data.since)}{tr("c.weekreport.rood_moet_je_doen_oranje", { done, count: sections.length })}{" "}
        <Link href="/rapporten/week" className="text-brand-600 hover:underline dark:text-sky-300">
          {tr("c.weekreport.weekrapport_in_cijfers")}</Link>
      </p>
      <div className="grid grid-cols-2 gap-3 sm:gap-4 lg:grid-cols-4">
        {sections.map((s) => (
          <a
            key={s.key}
            href={`#week-${s.key}`}
            className="rounded-lg border border-slate-200 bg-white px-4 py-3 dark:border-slate-800 dark:bg-slate-900"
          >
            <div className="text-xs font-medium uppercase tracking-wide text-slate-500">{s.title}</div>
            <div className="mt-1 flex items-center gap-2 text-lg font-semibold">
              {s.open === 0 ? tr("common.in_orde") : `${s.open} open`}
              {seen[s.key] && <Badge tone="green">{tr("c.weekreport.bekeken")}</Badge>}
            </div>
          </a>
        ))}
      </div>
      {sections.map((s) => (
        <div key={s.key} id={`week-${s.key}`} className="scroll-mt-20">
          <Card
            title={
              <span className="flex flex-wrap items-center justify-between gap-2">
                <span>
                  {s.title}
                  {s.open > 0 && <span className="ml-2 text-sm font-normal text-slate-500">{tr("c.weekreport.open", { open: s.open })}</span>}
                </span>
                <label className="flex items-center gap-1.5 text-sm font-normal text-slate-600 dark:text-slate-300">
                  <input type="checkbox" checked={!!seen[s.key]} onChange={() => toggle(s.key)} />
                  {tr("c.weekreport.bekeken_2")}</label>
              </span>
            }
          >
            {s.items.length === 0 ? (
              <p className="text-sm text-slate-500">{empty[s.key]}</p>
            ) : (
              <ul className="divide-y divide-slate-100 text-sm dark:divide-slate-800">
                {s.items.map((l, i) => (
                  <li key={i} className="flex items-start gap-2 py-1.5">
                    <span className={`mt-1.5 h-2 w-2 shrink-0 rounded-full ${dot[l.tone]}`} aria-hidden />
                    <span className="min-w-0 flex-1">
                      {l.href ? (
                        <Link href={l.href} className="hover:underline">
                          {l.title}
                        </Link>
                      ) : (
                        l.title
                      )}
                      {l.detail && <span className="block break-words text-xs text-slate-500">{l.detail}</span>}
                    </span>
                    {l.at && <span className="shrink-0 text-xs text-slate-500">{fmt(l.at)}</span>}
                  </li>
                ))}
              </ul>
            )}
          </Card>
        </div>
      ))}
    </div>
  );
}
