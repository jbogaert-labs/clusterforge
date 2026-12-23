"use client";

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { toast } from "@/components/Toast";
import { Alert, Button, Card, Field, Select } from "@/components/ui";
import { api, ApiError, unwrap } from "@/lib/api/client";
import type { components } from "@/lib/api/schema";
import { fmtLocale, tr } from "@/lib/tr";

type Storage = components["schemas"]["Storage"];

const key = ["settings", "storage"];
const choices = [0, 30, 60, 90, 180, 365, 730];

function bytes(n: number) {
  const units = ["B", "KB", "MB", "GB", "TB"];
  let i = 0;
  let v = n;
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024;
    i++;
  }
  return `${new Intl.NumberFormat(fmtLocale(), { maximumFractionDigits: i > 1 ? 1 : 0 }).format(v)} ${units[i]}`;
}

/** Settings → Storage: database size and how long finished tasks are kept. */
export function StorageCard() {
  const q = useQuery({ queryKey: key, queryFn: async () => unwrap(await api.GET("/settings/storage")) });
  return (
    <Card title={tr("c.settings.storagecard.titel")}>
      <p className="mb-3 text-sm text-slate-600 dark:text-slate-400">{tr("c.settings.storagecard.uitleg")}</p>
      {q.isError && <Alert>{tr("common.kon_de_instellingen_niet_laden")}</Alert>}
      {q.data && <Body key={q.data.jobs.keep_days} s={q.data} />}
    </Card>
  );
}

function Body({ s }: { s: Storage }) {
  const qc = useQueryClient();
  const [days, setDays] = useState(String(s.jobs.keep_days));
  const save = useMutation({
    mutationFn: async (keep_days: number) => unwrap(await api.PUT("/settings/storage", { body: { keep_days } })),
    onSuccess: (data) => {
      qc.setQueryData(key, data);
      toast(tr("c.settings.storagecard.opgeslagen"));
    },
  });
  const num = new Intl.NumberFormat(fmtLocale());
  const date = new Intl.DateTimeFormat(fmtLocale(), { dateStyle: "long" });
  const [loadedAt] = useState(() => Date.now());
  const pending = s.jobs.keep_days > 0 && new Date(s.jobs.start_after).getTime() > loadedAt;
  const opts = choices.includes(s.jobs.keep_days) ? choices : [...choices, s.jobs.keep_days].sort((a, b) => a - b);
  return (
    <div className="space-y-4 text-sm">
      <p>
        <span className="text-slate-500">{tr("c.settings.storagecard.database")}</span>{" "}
        <span className="font-semibold">{bytes(s.database_bytes)}</span>
      </p>
      <ul className="space-y-1">
        {s.tables.map((t) => (
          <li key={t.name} className="flex flex-wrap justify-between gap-x-3 border-b border-slate-100 pb-1 dark:border-slate-800">
            <code className="min-w-0 break-all text-xs">{t.name}</code>
            <span className="text-xs text-slate-500">
              {bytes(t.bytes)} · {tr("c.settings.storagecard.rijen", { n: num.format(t.rows) })}
            </span>
          </li>
        ))}
      </ul>
      {pending && (
        <Alert kind="info">
          {tr("c.settings.storagecard.aangekondigd", {
            date: date.format(new Date(s.jobs.start_after)),
            days: s.jobs.keep_days,
            n: num.format(s.jobs.due),
          })}
        </Alert>
      )}
      <Field label={tr("c.settings.storagecard.taken_bewaren")} htmlFor="jobs-keep" hint={tr("c.settings.storagecard.taken_hint")}>
        <div className="flex flex-wrap gap-2">
          <Select id="jobs-keep" value={days} onChange={(e) => setDays(e.target.value)} className="w-auto">
            {opts.map((d) => (
              <option key={d} value={d}>
                {d === 0 ? tr("c.settings.storagecard.altijd") : tr("c.settings.storagecard.dagen", { n: d })}
              </option>
            ))}
          </Select>
          <Button disabled={save.isPending || Number(days) === s.jobs.keep_days} onClick={() => save.mutate(Number(days))}>
            {tr("common.opslaan")}
          </Button>
        </div>
      </Field>
      {!pending && s.jobs.keep_days > 0 && (
        <p className="text-xs text-slate-500">
          {s.jobs.last_run_at
            ? tr("c.settings.storagecard.laatste_ronde", {
                date: date.format(new Date(s.jobs.last_run_at)),
                n: num.format(s.jobs.last_removed),
              })
            : tr("c.settings.storagecard.nog_geen_ronde")}
        </p>
      )}
      {save.isError && <Alert>{save.error instanceof ApiError ? save.error.message : tr("common.er_ging_iets_mis")}</Alert>}
    </div>
  );
}
