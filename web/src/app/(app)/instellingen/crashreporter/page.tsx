"use client";

import { useState } from "react";
import { askConfirm } from "@/components/Confirm";
import { toast } from "@/components/Toast";
import { Alert, Badge, Button, Card, Field, Input, PageHeader, Select } from "@/components/ui";
import { useAbout } from "@/lib/about";
import { copyText } from "@/lib/clipboard";
import {
  githubRepo,
  issueURL,
  redact,
  useClearCrashReports,
  useCrashReports,
  useExportCrashReports,
  useSaveCrashSettings,
  useTestCrashReport,
  type CrashEntry,
  type CrashSettings,
  type CrashStatus,
} from "@/lib/crashreport";
import { useLocale, useT } from "@/lib/i18n";
import { useIsAdmin } from "@/lib/inventory";
import { fmtLocale } from "@/lib/tr";

// Instellingen → Crashreporter (Jonas 19/12): fouten, panics en harde
// crashes van de server bekijken, de reporter opzetten, een rapport
// exporteren en een bug melden op GitHub. Er gaat niets vanzelf naar
// buiten; de beheerder kijkt alles na op GitHub voor hij verstuurt.
export default function CrashReporterPage() {
  const t = useT();
  const isAdmin = useIsAdmin();
  const q = useCrashReports();
  return (
    <div className="space-y-6">
      <PageHeader title={t("crash.title")} description={t("crash.description")} />
      {!isAdmin && <Alert kind="info">{t("crash.adminOnly")}</Alert>}
      {isAdmin && q.isLoading && <p className="text-sm text-slate-500">{t("shell.loading")}</p>}
      {isAdmin && q.isError && <Alert>{q.error.message}</Alert>}
      {isAdmin && q.data && <Body d={q.data} />}
    </div>
  );
}

function useWhen() {
  useLocale();
  return (iso?: string | null) => {
    if (!iso) return "";
    const v = new Date(iso);
    return Number.isNaN(v.getTime()) ? iso : v.toLocaleString(fmtLocale());
  };
}

function Body({ d }: { d: CrashStatus }) {
  const about = useAbout().data;
  const repo = githubRepo(about?.settings.release_url);
  const version = about?.build.version || d.version;
  const managed = !!about?.managed;
  const counts = { fatal: 0, panic: 0, error: 0, warn: 0 };
  for (const e of d.entries) counts[e.level] += 1;
  return (
    <div className="grid gap-6 lg:grid-cols-2">
      <StatusCard d={d} counts={counts} repo={repo} version={version} managed={managed} />
      <SettingsCard key={d.settings.updated_at ?? "default"} s={d.settings} />
      <div className="lg:col-span-2">
        <EntriesCard d={d} repo={repo} version={version} managed={managed} />
      </div>
    </div>
  );
}

function StatusCard({
  d,
  counts,
  repo,
  version,
  managed,
}: {
  d: CrashStatus;
  counts: Record<CrashEntry["level"], number>;
  repo: string;
  version: string;
  managed: boolean;
}) {
  const t = useT();
  const when = useWhen();
  const exp = useExportCrashReports();
  const test = useTestCrashReport();
  const clear = useClearCrashReports();
  return (
    <Card title={t("crash.status.title")}>
      <div className="space-y-4 text-sm">
        <div className="flex flex-wrap items-center gap-2">
          {d.settings.enabled ? <Badge tone="green">{t("crash.status.on")}</Badge> : <Badge tone="amber">{t("crash.status.off")}</Badge>}
          {d.fatal_capture ? <Badge tone="blue">{t("crash.status.fatalOn")}</Badge> : <Badge>{t("crash.status.fatalOff")}</Badge>}
          {d.from_memory && <Badge tone="amber">{t("crash.status.memory")}</Badge>}
        </div>
        <dl className="grid gap-x-4 gap-y-1 sm:grid-cols-[10rem_1fr]">
          <dt className="text-slate-500">{t("crash.status.entries")}</dt>
          <dd>
            {t("crash.status.counts", { fatal: counts.fatal, panic: counts.panic, error: counts.error, warn: counts.warn })}
          </dd>
          <dt className="text-slate-500">{t("crash.status.server")}</dt>
          <dd className="font-mono">{d.host || "-"}</dd>
          <dt className="text-slate-500">{t("crash.status.version")}</dt>
          <dd className="font-mono">{d.version || "-"}</dd>
          <dt className="text-slate-500">{t("crash.status.started")}</dt>
          <dd>{when(d.started_at)}</dd>
        </dl>
        <div className="flex flex-wrap gap-2">
          <Button disabled={exp.isPending} onClick={() => exp.mutate("md")}>
            ⬇ {t("crash.export.md")}
          </Button>
          <Button variant="secondary" disabled={exp.isPending} onClick={() => exp.mutate("json")}>
            ⬇ {t("crash.export.json")}
          </Button>
          <a
            href={issueURL({ repo, version, managed, redactAddresses: d.settings.redact_addresses })}
            target="_blank"
            rel="noopener noreferrer"
            className="inline-flex items-center rounded-md border border-slate-300 bg-white px-3.5 py-2 text-sm font-medium text-slate-800 hover:bg-slate-50 dark:border-slate-700 dark:bg-slate-900 dark:text-slate-100 dark:hover:bg-slate-800"
          >
            🐞 {t("crash.github.report")} ↗
          </a>
        </div>
        <p className="text-xs text-slate-500">{t("crash.github.how", { repo })}</p>
        {exp.isError && <Alert>{exp.error.message}</Alert>}
        <div className="flex flex-wrap gap-2 border-t border-slate-200 pt-4 dark:border-slate-800">
          <Button variant="secondary" disabled={test.isPending} onClick={() => test.mutate(undefined, { onSuccess: () => toast(t("crash.test.done")) })}>
            {t("crash.test.button")}
          </Button>
          <Button
            variant="secondary-danger"
            disabled={clear.isPending || d.entries.length === 0}
            onClick={async () => {
              if (
                await askConfirm(t("crash.clear.question", { n: d.entries.length }), {
                  title: t("crash.clear.title"),
                  confirmLabel: t("crash.clear.confirm"),
                  cancelLabel: t("crash.clear.cancel"),
                  danger: true,
                })
              )
                clear.mutate();
            }}
          >
            {t("crash.clear.button")}
          </Button>
        </div>
        {test.isError && <Alert>{test.error.message}</Alert>}
        {clear.isError && <Alert>{clear.error.message}</Alert>}
      </div>
    </Card>
  );
}

function SettingsCard({ s }: { s: CrashSettings }) {
  const t = useT();
  const save = useSaveCrashSettings();
  const [f, setF] = useState<CrashSettings>(s);
  return (
    <Card title={t("crash.settings.title")}>
      <form
        className="space-y-4 text-sm"
        onSubmit={(e) => {
          e.preventDefault();
          save.mutate(f);
        }}
      >
        <p className="text-slate-600 dark:text-slate-400">{t("crash.settings.intro")}</p>
        <label className="flex items-center gap-2">
          <input type="checkbox" checked={f.enabled} onChange={(e) => setF({ ...f, enabled: e.target.checked })} />
          {t("crash.settings.enabled")}
        </label>
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label={t("crash.settings.level")} htmlFor="crash-level" hint={t("crash.settings.levelHint")}>
            <Select id="crash-level" value={f.min_level} onChange={(e) => setF({ ...f, min_level: e.target.value as CrashSettings["min_level"] })}>
              <option value="error">{t("crash.settings.levelError")}</option>
              <option value="warn">{t("crash.settings.levelWarn")}</option>
            </Select>
          </Field>
          <Field label={t("crash.settings.keep")} htmlFor="crash-keep" hint={t("crash.settings.keepHint")}>
            <Input
              id="crash-keep"
              type="number"
              min={20}
              max={2000}
              value={f.keep}
              onChange={(e) => setF({ ...f, keep: Number(e.target.value) })}
            />
          </Field>
        </div>
        <label className="flex items-start gap-2">
          <input
            type="checkbox"
            className="mt-1"
            checked={f.redact_addresses}
            onChange={(e) => setF({ ...f, redact_addresses: e.target.checked })}
          />
          <span>
            {t("crash.settings.redact")}
            <span className="block text-xs text-slate-500">{t("crash.settings.redactHint")}</span>
          </span>
        </label>
        <p className="text-xs text-slate-500">{t("crash.settings.privacy")}</p>
        <div className="flex items-center gap-3">
          <Button type="submit" disabled={save.isPending}>
            {t("crash.settings.save")}
          </Button>
          {save.isSuccess && <span className="text-green-700 dark:text-green-300">{t("crash.settings.saved")}</span>}
        </div>
        {save.isError && <Alert>{save.error.message}</Alert>}
      </form>
    </Card>
  );
}

const levelTone: Record<CrashEntry["level"], "red" | "amber" | "slate"> = { fatal: "red", panic: "red", error: "amber", warn: "slate" };
type Filter = "all" | "crash" | "error" | "warn";

function EntriesCard({ d, repo, version, managed }: { d: CrashStatus; repo: string; version: string; managed: boolean }) {
  const t = useT();
  const [filter, setFilter] = useState<Filter>("all");
  const [search, setSearch] = useState("");
  const s = search.trim().toLowerCase();
  const list = d.entries.filter((e) => {
    if (filter === "crash" && e.level !== "fatal" && e.level !== "panic") return false;
    if (filter === "error" && e.level !== "error") return false;
    if (filter === "warn" && e.level !== "warn") return false;
    return !s || `${e.message} ${e.source} ${e.detail}`.toLowerCase().includes(s);
  });
  return (
    <Card title={`${t("crash.entries.title")} (${d.entries.length})`}>
      <div className="space-y-3 text-sm">
        <div className="flex flex-wrap items-center gap-2">
          <Select aria-label={t("crash.entries.filter")} value={filter} onChange={(e) => setFilter(e.target.value as Filter)} className="w-auto">
            <option value="all">{t("crash.entries.all")}</option>
            <option value="crash">{t("crash.entries.crashes")}</option>
            <option value="error">{t("crash.entries.errors")}</option>
            <option value="warn">{t("crash.entries.warnings")}</option>
          </Select>
          <Input
            aria-label={t("crash.entries.search")}
            placeholder={t("crash.entries.search")}
            value={search}
            onChange={(e) => setSearch(e.target.value)}
            className="max-w-xs"
          />
        </div>
        {d.entries.length === 0 ? (
          <Alert kind="success">{t("crash.entries.none")}</Alert>
        ) : list.length === 0 ? (
          <p className="text-slate-500">{t("crash.entries.noMatch")}</p>
        ) : (
          <ul className="divide-y divide-slate-200 rounded-md border border-slate-200 dark:divide-slate-800 dark:border-slate-800">
            {list.map((e) => (
              <EntryRow key={e.fingerprint} e={e} repo={repo} version={version} managed={managed} redactAddresses={d.settings.redact_addresses} />
            ))}
          </ul>
        )}
      </div>
    </Card>
  );
}

function EntryRow({ e, repo, version, managed, redactAddresses }: { e: CrashEntry; repo: string; version: string; managed: boolean; redactAddresses: boolean }) {
  const t = useT();
  const when = useWhen();
  const message = e.source === "test" ? t("crash.test.message") : e.message;
  const text = [`[${e.level}] ${e.message}`, `source: ${e.source}`, `count: ${e.count}`, `last: ${e.last_seen}`, e.detail, e.stack].filter(Boolean).join("\n");
  return (
    <li>
      <details>
        <summary className="flex cursor-pointer flex-wrap items-center gap-x-3 gap-y-1 px-3 py-2.5 hover:bg-slate-50 dark:hover:bg-slate-800/50">
          <Badge tone={levelTone[e.level]}>{t(`crash.level.${e.level}`)}</Badge>
          <span className="min-w-0 flex-1 truncate font-medium">{message}</span>
          {e.count > 1 && <span className="text-xs text-slate-500">{t("crash.entries.times", { n: e.count })}</span>}
          <span className="text-xs text-slate-500">{when(e.last_seen)}</span>
        </summary>
        <div className="space-y-3 px-3 pb-4">
          <dl className="grid gap-x-4 gap-y-1 text-xs sm:grid-cols-[8rem_1fr]">
            <dt className="text-slate-500">{t("crash.entries.source")}</dt>
            <dd className="break-all font-mono">{e.source}</dd>
            <dt className="text-slate-500">{t("crash.entries.server")}</dt>
            <dd className="font-mono">{e.host || "-"}</dd>
            <dt className="text-slate-500">{t("crash.entries.version")}</dt>
            <dd className="font-mono">{e.version || "-"}</dd>
            <dt className="text-slate-500">{t("crash.entries.firstSeen")}</dt>
            <dd>{when(e.first_seen)}</dd>
            <dt className="text-slate-500">{t("crash.entries.lastSeen")}</dt>
            <dd>{when(e.last_seen)}</dd>
          </dl>
          {e.detail && <pre className="max-h-48 overflow-auto rounded bg-slate-100 p-2 font-mono text-xs dark:bg-slate-800">{e.detail}</pre>}
          {e.stack && (
            <details>
              <summary className="cursor-pointer text-xs text-slate-600 dark:text-slate-400">{t("crash.entries.stack")}</summary>
              <pre className="mt-2 max-h-96 overflow-auto rounded bg-slate-900 p-3 font-mono text-xs leading-relaxed text-slate-100">{e.stack}</pre>
            </details>
          )}
          <div className="flex flex-wrap gap-2">
            <Button
              variant="secondary"
              onClick={async () => {
                await copyText(redactAddresses ? redact(text) : text, t("crash.entries.copied"));
              }}
            >
              {t("crash.entries.copy")}
            </Button>
            <a
              href={issueURL({ repo, version, managed, entry: e, redactAddresses })}
              target="_blank"
              rel="noopener noreferrer"
              className="inline-flex items-center rounded-md border border-slate-300 bg-white px-3.5 py-2 text-sm font-medium text-slate-800 hover:bg-slate-50 dark:border-slate-700 dark:bg-slate-900 dark:text-slate-100 dark:hover:bg-slate-800"
            >
              🐞 {t("crash.github.reportThis")} ↗
            </a>
          </div>
        </div>
      </details>
    </li>
  );
}
