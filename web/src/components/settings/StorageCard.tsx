"use client";

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import Link from "next/link";
import { useState } from "react";
import { toast } from "@/components/Toast";
import { Alert, Button, Card, Field, Select } from "@/components/ui";
import { api, ApiError, unwrap } from "@/lib/api/client";
import type { components } from "@/lib/api/schema";
import { fmtLocale, tr } from "@/lib/tr";

type Storage = components["schemas"]["Storage"];
type Retention = components["schemas"]["StorageRetention"];
type Input = components["schemas"]["StorageInput"];

const key = ["settings", "storage"];
const jobChoices = [0, 30, 60, 90, 180, 365, 730];
const historyChoices = [0, 90, 180, 365, 730, 1095];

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

/** Settings → Storage: database size and how long finished tasks and history are kept. */
export function StorageCard() {
  const q = useQuery({ queryKey: key, queryFn: async () => unwrap(await api.GET("/settings/storage")) });
  return (
    <Card title={tr("c.settings.storagecard.titel")}>
      <p className="mb-3 text-sm text-slate-600 dark:text-slate-400">{tr("c.settings.storagecard.uitleg")}</p>
      {q.isError && <Alert>{tr("common.kon_de_instellingen_niet_laden")}</Alert>}
      {q.data && <Body s={q.data} />}
    </Card>
  );
}

function Body({ s }: { s: Storage }) {
  const num = new Intl.NumberFormat(fmtLocale());
  const [loadedAt] = useState(() => Date.now());
  const soon = (r: Retention) => r.keep_days > 0 && new Date(r.start_after).getTime() > loadedAt;
  const first = (r: Retention) => ({
    date: new Intl.DateTimeFormat(fmtLocale(), { dateStyle: "long" }).format(new Date(r.start_after)),
    days: r.keep_days,
    n: num.format(r.due),
  });
  return (
    <div className="space-y-4 text-sm">
      {/* On top: the tile folds, and this has to be read before the first cleanup. */}
      {soon(s.jobs) && <Alert kind="info">{tr("c.settings.storagecard.aangekondigd", first(s.jobs))}</Alert>}
      {soon(s.history) && <Alert kind="info">{tr("c.settings.storagecard.geschiedenis_aangekondigd", first(s.history))}</Alert>}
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
      <Keep
        key={`jobs-${s.jobs.keep_days}`}
        id="jobs-keep"
        r={s.jobs}
        pending={soon(s.jobs)}
        choices={jobChoices}
        input={(keep_days) => ({ keep_days })}
        label={tr("c.settings.storagecard.taken_bewaren")}
        hint={tr("c.settings.storagecard.taken_hint")}
        last={(v) => tr("c.settings.storagecard.laatste_ronde", v)}
      />
      <Keep
        key={`history-${s.history.keep_days}`}
        id="history-keep"
        r={s.history}
        pending={soon(s.history)}
        choices={historyChoices}
        input={(history_keep_days) => ({ history_keep_days })}
        label={tr("c.settings.storagecard.geschiedenis_bewaren")}
        hint={tr("c.settings.storagecard.geschiedenis_hint")}
        last={(v) => tr("c.settings.storagecard.geschiedenis_laatste", v)}
      />
      {s.audit_keep_months === 0 && (
        <Alert kind="info">
          {tr("c.settings.storagecard.logboek_tip")}{" "}
          <Link href="/logboek" className="underline">
            {tr("c.settings.storagecard.logboek_link")}
          </Link>
        </Alert>
      )}
    </div>
  );
}

/** One retention: the choice and the last cleanup. */
function Keep({
  id,
  r,
  pending,
  choices,
  input,
  label,
  hint,
  last,
}: {
  id: string;
  r: Retention;
  pending: boolean;
  choices: number[];
  input: (days: number) => Input;
  label: string;
  hint: string;
  last: (v: { date: string; n: string }) => string;
}) {
  const qc = useQueryClient();
  const [days, setDays] = useState(String(r.keep_days));
  const save = useMutation({
    mutationFn: async (d: number) => unwrap(await api.PUT("/settings/storage", { body: input(d) })),
    onSuccess: (data) => {
      qc.setQueryData(key, data);
      toast(tr("c.settings.storagecard.opgeslagen"));
    },
  });
  const num = new Intl.NumberFormat(fmtLocale());
  const date = new Intl.DateTimeFormat(fmtLocale(), { dateStyle: "long" });
  const opts = choices.includes(r.keep_days) ? choices : [...choices, r.keep_days].sort((a, b) => a - b);
  return (
    <div className="space-y-2">
      <Field label={label} htmlFor={id} hint={hint}>
        <div className="flex flex-wrap gap-2">
          <Select id={id} value={days} onChange={(e) => setDays(e.target.value)} className="w-auto">
            {opts.map((d) => (
              <option key={d} value={d}>
                {d === 0 ? tr("c.settings.storagecard.altijd") : tr("c.settings.storagecard.dagen", { n: d })}
              </option>
            ))}
          </Select>
          <Button disabled={save.isPending || Number(days) === r.keep_days} onClick={() => save.mutate(Number(days))}>
            {tr("common.opslaan")}
          </Button>
        </div>
      </Field>
      {!pending && r.keep_days > 0 && (
        <p className="text-xs text-slate-500">
          {r.last_run_at
            ? last({ date: date.format(new Date(r.last_run_at)), n: num.format(r.last_removed) })
            : tr("c.settings.storagecard.nog_geen_ronde")}
        </p>
      )}
      {save.isError && <Alert>{save.error instanceof ApiError ? save.error.message : tr("common.er_ging_iets_mis")}</Alert>}
    </div>
  );
}
