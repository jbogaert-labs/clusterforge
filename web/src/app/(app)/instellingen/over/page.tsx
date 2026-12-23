"use client";

import { useQuery, useQueryClient } from "@tanstack/react-query";
import Link from "next/link";
import { useEffect, useRef, useState } from "react";
import { JobStatusBadge } from "@/components/jobs/JobList";
import { Markdown } from "@/components/Markdown";
import { ConfirmCode, useConfirmBody } from "@/components/settings/ConfirmCode";
import { Alert, Badge, Button, Card, Field, Input, PageHeader } from "@/components/ui";
import { externalHref, useAbout, useCheckReleases, useSaveAbout, useUpdateToRelease, type AboutRelease, type AboutSettings, type AboutStatus } from "@/lib/about";
import { useOidcSession } from "@/lib/auth";
import { useLocale, useT, tr } from "@/lib/i18n";
import { api, unwrap } from "@/lib/api/client";
import { useIsAdmin } from "@/lib/inventory";
import { jobActive, useJobs, type JobDetail } from "@/lib/proxmox";
import { fmtLocale } from "@/lib/tr";

// Instellingen → Over & updates (plugin over-updates, Jonas 13/12): de
// versie, nieuwe releases met notes, bijwerken met één klik (back-up,
// healthcheck, terugdraaien via de zelfupdate van fase 45), documentatie
// en een bescheiden koffielink. Beheerd door ClusterForge (clustermodus):
// geen knop, wel de exacte stappen.
export default function AboutPage() {
  const t = useT();
  const q = useAbout();
  const isAdmin = useIsAdmin();
  const d = q.data;
  // De taak die deze pagina startte; anders de laatste update.
  const [startedJob, setStartedJob] = useState<string>();
  return (
    <div className="space-y-6">
      <PageHeader title={t("about.title")} description={t("about.description")} />
      {q.isLoading && <p className="text-sm text-slate-500">{t("shell.loading")}</p>}
      {q.isError && <Alert>{q.error.message}</Alert>}
      {d && (
        <div className="grid gap-6 lg:grid-cols-2">
          <div className="lg:col-span-2">
            <HeroCard d={d} isAdmin={isAdmin} />
          </div>
          {d.update && (
            <div className="lg:col-span-2">
              <SafeUpdateCard d={d} />
            </div>
          )}
          <div className="lg:col-span-2">
            <UpdatesCard d={d} isAdmin={isAdmin} onStarted={setStartedJob} />
          </div>
          {!d.update && (
            <div className="lg:col-span-2">
              <SafeUpdateCard d={d} />
            </div>
          )}
          <div className="lg:col-span-2">
            <LiveLogCard startedId={startedJob} />
          </div>
          <VersionCard d={d} />
          <LinksCard s={d.settings} />
          <div className="lg:col-span-2">
            <SettingsCard key={d.settings.updated_at ?? "default"} d={d} isAdmin={isAdmin} />
          </div>
        </div>
      )}
    </div>
  );
}

function useWhen() {
  const locale = useLocale();
  return (iso?: string) => {
    if (!iso) return "";
    const v = new Date(iso);
    return Number.isNaN(v.getTime()) ? iso : v.toLocaleString(locale === "nl" ? fmtLocale() : tr("common.en_gb"));
  };
}

// HeroCard: de huidige en de nieuwste versie naast elkaar, met de
// sponsorknoppen (Jonas 19/12: self-update pagina).
function HeroCard({ d, isAdmin }: { d: AboutStatus; isAdmin: boolean }) {
  const t = useT();
  const when = useWhen();
  const check = useCheckReleases();
  const latest = d.latest;
  const current = d.build.version || t("about.version.unknown");
  return (
    <section className="rounded-lg border border-slate-200 bg-white p-5 shadow-xs dark:border-slate-800 dark:bg-slate-900">
      <div className="flex flex-wrap items-stretch gap-4">
        <div className="min-w-[12rem] flex-1 rounded-md bg-slate-50 p-4 dark:bg-slate-800/60">
          <p className="text-xs uppercase tracking-wide text-slate-500">{t("about.hero.current")}</p>
          <p className="mt-1 font-mono text-2xl font-semibold">{current}</p>
          <p className="mt-1 text-xs text-slate-500">{d.managed ? t("about.mode.cluster") : t("about.mode.compose")}</p>
        </div>
        <div className="flex items-center text-2xl text-slate-500 dark:text-slate-400" aria-hidden>
          →
        </div>
        <div
          className={
            "min-w-[12rem] flex-1 rounded-md p-4 " +
            (d.update ? "bg-brand-50 ring-1 ring-brand-200 dark:bg-sky-950/40 dark:ring-sky-900" : "bg-slate-50 dark:bg-slate-800/60")
          }
        >
          <p className="text-xs uppercase tracking-wide text-slate-500">{t("about.hero.latest")}</p>
          <p className="mt-1 font-mono text-2xl font-semibold">{latest?.tag ?? "—"}</p>
          <p className="mt-1 flex flex-wrap items-center gap-2 text-xs text-slate-500">
            {latest ? (
              d.update ? (
                <Badge tone="blue">{t("about.hero.available")}</Badge>
              ) : (
                <Badge tone="green">{t("about.hero.upToDate")}</Badge>
              )
            ) : (
              <span>{d.settings.release_url ? t("about.hero.unknown") : t("about.hero.noSource")}</span>
            )}
            {latest && <span>{t("about.updates.published", { when: when(latest.published_at) })}</span>}
          </p>
        </div>
      </div>
      <div className="mt-4 flex flex-wrap items-center justify-between gap-3">
        <div className="flex flex-wrap items-center gap-3 text-sm">
          {d.settings.release_url && (
            <span className="text-slate-600 dark:text-slate-400">
              {d.checked_at ? t("about.updates.checked", { when: when(d.checked_at) }) : t("about.updates.never")}
            </span>
          )}
          {isAdmin && d.settings.release_url && (
            <Button variant="secondary" disabled={check.isPending} onClick={() => check.mutate()}>
              {check.isPending ? t("about.hero.checking") : t("about.updates.checkNow")}
            </Button>
          )}
        </div>
        <SupportButtons s={d.settings} />
      </div>
      {check.isError && (
        <div className="mt-3">
          <Alert>{check.error.message}</Alert>
        </div>
      )}
    </section>
  );
}

// SafeUpdateCard: hoe je bijwerkt zonder je cluster te beschadigen.
function SafeUpdateCard({ d }: { d: AboutStatus }) {
  const t = useT();
  const steps = d.managed
    ? (["c1", "c2", "c3", "c4", "c5", "c6", "c7"] as const)
    : (["s1", "s2", "s3", "s4", "s5"] as const);
  return (
    <section className="rounded-lg border border-amber-300 bg-amber-50 p-5 text-sm dark:border-amber-800 dark:bg-amber-950/30">
      <h2 className="mb-2 text-base font-semibold text-amber-900 dark:text-amber-200">⚠ {t("about.safe.title")}</h2>
      <p className="mb-3 text-amber-900 dark:text-amber-100">{d.managed ? t("about.safe.introCluster") : t("about.safe.introCompose")}</p>
      <ol className="list-decimal space-y-1.5 pl-5 text-amber-950 dark:text-amber-50">
        {steps.map((k) => (
          <li key={k}>{t(`about.safe.${k}`)}</li>
        ))}
      </ol>
      <p className="mt-3 font-medium text-amber-900 dark:text-amber-200">{t("about.safe.never")}</p>
      <ul className="mt-1 list-disc space-y-1 pl-5 text-amber-950 dark:text-amber-50">
        {(["n1", "n2", "n3"] as const).map((k) => (
          <li key={k}>{t(`about.safe.${k}`)}</li>
        ))}
      </ul>
      <p className="mt-3 text-amber-900 dark:text-amber-100">
        {t("about.safe.wrong")}{" "}
        <Link href="/instellingen/crashreporter" className="underline">
          {t("about.safe.crashLink")}
        </Link>
      </p>
    </section>
  );
}

const UPDATE_KIND = "clusterforge.update";

// useUpdateJob volgt de laatste update (of de net gestarte). Tijdens de
// herstart antwoordt de server even niet: dan blijft de pagina proberen.
function useUpdateJob(startedId?: string) {
  const jobs = useJobs({ kind: UPDATE_KIND, limit: 1 });
  const id = startedId ?? jobs.data?.[0]?.id ?? "";
  const job = useQuery({
    queryKey: ["jobs", "detail", id],
    queryFn: async () => unwrap(await api.GET("/jobs/{jobId}", { params: { path: { jobId: id } } })),
    enabled: id !== "",
    retry: false,
    refetchInterval: (q) => {
      if (q.state.status === "error") return 3_000;
      return q.state.data && jobActive(q.state.data.status) ? 1_500 : false;
    },
  });
  return { id, job, listLoading: jobs.isLoading };
}

// LiveLogCard: de uitvoer van de update, live (Jonas 19/12).
function LiveLogCard({ startedId }: { startedId?: string }) {
  const t = useT();
  const when = useWhen();
  const { id, job } = useUpdateJob(startedId);
  const about = useAbout();
  const j = job.data;
  const active = !!j && jobActive(j.status);
  const lost = job.isError && !!j;
  // Na de update draait een nieuwe versie: de pagina opnieuw laden.
  const qc = useQueryClient();
  // De versie toen de pagina opende (de kaart staat er pas als Over geladen is).
  const [seen] = useState(() => qc.getQueryData<AboutStatus>(["about"])?.build.version);
  const version = about.data?.build.version;
  const newVersion = !!version && !!seen && version !== seen;
  const status = j?.status;
  const refetchAbout = about.refetch;
  useEffect(() => {
    if (status && !jobActive(status)) void refetchAbout();
  }, [status, refetchAbout]);
  return (
    <Card title={t("about.log.title")}>
      <div className="space-y-3 text-sm">
        {id === "" ? (
          <p className="text-slate-500">{t("about.log.none")}</p>
        ) : !j ? (
          job.isError ? <Alert>{job.error.message}</Alert> : <p className="text-slate-500">{t("shell.loading")}</p>
        ) : (
          <>
            <div className="flex flex-wrap items-center gap-3">
              <span className="font-medium">{j.title}</span>
              <JobStatusBadge status={j.status} />
              {active && (
                <span className="inline-flex items-center gap-1.5 text-xs text-brand-700 dark:text-sky-300">
                  <span className="h-2 w-2 animate-pulse rounded-full bg-brand-600 dark:bg-sky-400" />
                  {t("about.log.live")}
                </span>
              )}
              <span className="text-xs text-slate-500">{t("about.log.started", { when: when(j.started_at ?? j.created_at) })}</span>
              <Link href={`/taken/detail?id=${j.id}`} className="text-xs underline">
                {t("about.update.openJob")}
              </Link>
            </div>
            {lost && <Alert kind="info">{t("about.log.reconnecting")}</Alert>}
            {newVersion && (
              <Alert kind="success">
                {t("about.log.newVersion", { version: version ?? "" })}{" "}
                <button type="button" className="underline" onClick={() => window.location.reload()}>
                  {t("about.log.reload")}
                </button>
              </Alert>
            )}
            {j.status === "failed" && j.error && <Alert>{j.error}</Alert>}
            <UpdateLog job={j} follow={active} />
          </>
        )}
      </div>
    </Card>
  );
}

// UpdateLog: alle stappen in één terminalvenster dat meescrolt.
function UpdateLog({ job, follow }: { job: JobDetail; follow: boolean }) {
  const t = useT();
  const ref = useRef<HTMLPreElement>(null);
  const lines: { text: string; kind: "step" | "err" | "line" }[] = [];
  for (const s of job.steps) {
    const mark = s.status === "succeeded" ? "✓" : s.status === "failed" ? "✗" : s.status === "running" ? "▶" : "•";
    lines.push({ text: `${mark} ${s.seq + 1}. ${s.name}`, kind: "step" });
    for (const l of s.log) lines.push({ text: "  " + l, kind: "line" });
    if (s.error) lines.push({ text: "  " + s.error, kind: "err" });
  }
  const n = lines.length;
  useEffect(() => {
    if (follow && ref.current) ref.current.scrollTop = ref.current.scrollHeight;
  }, [n, follow]);
  if (n === 0) return <p className="text-slate-500">{job.status === "queued" ? t("about.log.queued") : t("about.log.empty")}</p>;
  return (
    <pre
      ref={ref}
      aria-live="polite"
      className="max-h-[28rem] overflow-auto rounded-md bg-slate-950 p-3 font-mono text-xs leading-relaxed text-slate-100"
    >
      {lines.map((l, i) => (
        <div key={i} className={l.kind === "step" ? "mt-1 font-semibold text-sky-300 first:mt-0" : l.kind === "err" ? "text-red-300" : undefined}>
          {l.text}
        </div>
      ))}
    </pre>
  );
}

function VersionCard({ d }: { d: AboutStatus }) {
  const t = useT();
  const when = useWhen();
  const unknown = <span className="text-slate-500">{t("about.version.unknown")}</span>;
  return (
    <Card title={t("about.version.title")}>
      <dl className="grid gap-x-4 gap-y-1 text-sm sm:grid-cols-[9rem_1fr]">
        <dt className="text-slate-500">{t("about.version.version")}</dt>
        <dd className="font-mono">{d.build.version || unknown}</dd>
        <dt className="text-slate-500">{t("about.version.commit")}</dt>
        <dd className="break-all font-mono">{d.build.commit || unknown}</dd>
        <dt className="text-slate-500">{t("about.version.buildDate")}</dt>
        <dd>{d.build.build_date ? when(d.build.build_date) : unknown}</dd>
        <dt className="text-slate-500">{t("about.version.image")}</dt>
        <dd className="break-all font-mono">{d.build.image || unknown}</dd>
        <dt className="text-slate-500">{t("about.version.runsAs")}</dt>
        <dd>{d.managed ? t("about.mode.cluster") : t("about.mode.compose")}</dd>
      </dl>
    </Card>
  );
}

const SPONSOR_URL = "https://github.com/sponsors/Jonasz1996";
const COFFEE_URL = "https://buymeacoffee.com/jbogaertlabs";
const supportButton =
  "inline-flex items-center rounded-md border border-slate-300 bg-white px-3 py-1.5 text-sm font-medium text-slate-800 shadow-sm hover:bg-slate-50 dark:border-slate-600 dark:bg-slate-800 dark:text-slate-100 dark:hover:bg-slate-700";

// SupportButtons: de twee sponsorknoppen (14/12); een eigen koffielink in
// de instellingen wint.
function SupportButtons({ s }: { s: AboutSettings }) {
  const t = useT();
  const coffee = externalHref(s.coffee_url) ?? COFFEE_URL;
  return (
    <div className="flex flex-wrap gap-2">
      <a href={SPONSOR_URL} target="_blank" rel="noopener noreferrer" className={supportButton}>
        💖 {t("about.links.sponsor")}
      </a>
      <a href={coffee} target="_blank" rel="noopener noreferrer" className={supportButton}>
        ☕ {t("about.links.coffee")}
      </a>
    </div>
  );
}

function LinksCard({ s }: { s: AboutSettings }) {
  const t = useT();
  const docs = externalHref(s.docs_url);
  return (
    <Card title={t("about.links.title")}>
      <div className="space-y-4 text-sm">
        {docs ? (
          <p>
            <a href={docs} target="_blank" rel="noopener noreferrer" className="text-brand-700 underline dark:text-sky-300">
              {t("about.links.docs")} ↗
            </a>
          </p>
        ) : (
          <p className="text-slate-500">{t("about.links.noDocs")}</p>
        )}
        <div className="space-y-2">
          <p className="text-slate-600 dark:text-slate-400">{t("about.links.coffeeText")}</p>
          <SupportButtons s={s} />
        </div>
      </div>
    </Card>
  );
}

function UpdatesCard({ d, isAdmin, onStarted }: { d: AboutStatus; isAdmin: boolean; onStarted: (id: string) => void }) {
  const t = useT();
  const latest = d.latest;
  // Changelog: alle releases die nieuwer zijn dan deze versie, nieuwste eerst.
  const newer = d.releases.filter((r) => r.newer);
  return (
    <Card title={t("about.updates.title")}>
      <div className="space-y-4 text-sm">
        {!d.settings.release_url && <Alert kind="info">{t("about.updates.noSource")}</Alert>}
        {d.check_error && <Alert>{t("about.updates.checkFailed", { error: d.check_error })}</Alert>}
        {d.settings.release_url && d.checked_at && !latest && !d.check_error && <p className="text-slate-500">{t("about.updates.none")}</p>}
        {latest && !d.update && <Alert kind="success">{t("about.updates.upToDate", { tag: latest.tag })}</Alert>}
        {latest && d.update && (
          <div className="space-y-3 rounded-md border border-brand-200 bg-brand-50/50 p-4 dark:border-sky-900 dark:bg-sky-950/30">
            <p className="text-base font-medium">{t("about.updates.available", { tag: latest.tag })}</p>
            <div>
              <p className="mb-2 font-medium">{t("about.changelog.title", { from: d.build.version || "?", n: newer.length || 1 })}</p>
              <div className="max-h-[32rem] space-y-4 overflow-y-auto rounded-md border border-slate-200 bg-white p-3 dark:border-slate-800 dark:bg-slate-900">
                {(newer.length > 0 ? newer : [latest]).map((r) => (
                  <article key={r.tag} className="space-y-1">
                    <h3 className="flex flex-wrap items-center gap-2 font-semibold">
                      <span className="font-mono">{r.tag}</span>
                      {r.name && r.name !== r.tag && <span className="font-normal">{r.name}</span>}
                      {r.prerelease && <Badge tone="amber">{t("about.updates.prerelease")}</Badge>}
                    </h3>
                    <ReleaseMeta r={r} />
                    <Notes r={r} />
                  </article>
                ))}
              </div>
            </div>
            {d.managed ? <ManagedSteps d={d} r={latest} /> : <UpdateButton d={d} r={latest} isAdmin={isAdmin} onStarted={onStarted} />}
          </div>
        )}
        {d.releases.length > 0 && (
          <details className="rounded-md border border-slate-200 dark:border-slate-800">
            <summary className="cursor-pointer px-3 py-2 font-medium">
              {t("about.updates.older")} ({d.releases.length})
            </summary>
            <ul className="divide-y divide-slate-200 dark:divide-slate-800">
              {d.releases.map((r) => (
                <li key={r.tag} className="space-y-2 px-3 py-3">
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="font-mono font-medium">{r.tag}</span>
                    {r.name && r.name !== r.tag && <span>{r.name}</span>}
                    {r.prerelease && <Badge tone="amber">{t("about.updates.prerelease")}</Badge>}
                    {r.newer && <Badge tone="blue">{t("about.updates.newer")}</Badge>}
                  </div>
                  <ReleaseMeta r={r} />
                  <details>
                    <summary className="cursor-pointer text-slate-600 dark:text-slate-400">{t("about.updates.notes")}</summary>
                    <div className="mt-2">
                      <Notes r={r} />
                    </div>
                  </details>
                </li>
              ))}
            </ul>
          </details>
        )}
      </div>
    </Card>
  );
}

function ReleaseMeta({ r }: { r: AboutRelease }) {
  const t = useT();
  const when = useWhen();
  const href = externalHref(r.url);
  return (
    <p className="flex flex-wrap gap-x-3 text-xs text-slate-500">
      <span>{t("about.updates.published", { when: when(r.published_at) })}</span>
      {href && (
        <a href={href} target="_blank" rel="noopener noreferrer" className="underline">
          {t("about.updates.onGitHub")} ↗
        </a>
      )}
    </p>
  );
}

function Notes({ r }: { r: AboutRelease }) {
  const t = useT();
  if (!r.notes.trim()) return <p className="text-slate-500">{t("about.updates.noNotes")}</p>;
  return (
    <div className="max-h-96 overflow-y-auto">
      <Markdown text={r.notes} />
    </div>
  );
}

function ManagedSteps({ d, r }: { d: AboutStatus; r: AboutRelease }) {
  const t = useT();
  const vars = { tag: r.tag, branch: r.branch || "main", image: d.target_image || r.tag };
  return (
    <div className="space-y-2">
      <Alert>{t("about.managed.warning")}</Alert>
      <p className="text-slate-600 dark:text-slate-400">{t("about.managed.why")}</p>
      <p className="font-medium">{t("about.managed.steps")}</p>
      <ol className="list-decimal space-y-1 pl-5">
        {(["step1", "step2", "step3", "step4", "step5"] as const).map((s) => (
          <li key={s}>{t(`about.managed.${s}`, vars)}</li>
        ))}
      </ol>
      <Link
        href={`/instellingen?tag=${encodeURIComponent(r.tag)}#clusterforge-zelf`}
        className="inline-block rounded-md bg-brand-600 px-3 py-1.5 text-white hover:bg-brand-700"
      >
        {t("about.managed.open", { tag: r.tag })}
      </Link>
    </div>
  );
}

function UpdateButton({ d, r, isAdmin, onStarted }: { d: AboutStatus; r: AboutRelease; isAdmin: boolean; onStarted: (id: string) => void }) {
  const t = useT();
  const upd = useUpdateToRelease();
  const body = useConfirmBody();
  const viaOidc = useOidcSession();
  const [code, setCode] = useState("");
  if (!d.can_update) {
    return d.blocked ? <Alert kind="info">{t(`about.blocked.${d.blocked}`)}</Alert> : null;
  }
  if (!isAdmin) return <p className="text-slate-500">{t("about.settings.adminOnly")}</p>;
  return (
    <div className="space-y-3">
      <p className="text-slate-600 dark:text-slate-400">{t("about.update.how")}</p>
      {upd.data ? (
        <Alert kind="success">
          {t("about.update.started")}
        </Alert>
      ) : (
        <>
          <ConfirmCode value={code} onChange={setCode} id="about-confirm" />
          <Button
            disabled={upd.isPending || (!viaOidc && code === "")}
            onClick={() =>
              upd.mutate(
                { tag: r.tag, ...body(code) },
                {
                  onSuccess: (j) => {
                    setCode("");
                    onStarted(j.id);
                  },
                },
              )
            }
          >
            {t("about.update.button", { tag: r.tag })}
          </Button>
        </>
      )}
      {upd.isError && <Alert>{upd.error.message}</Alert>}
    </div>
  );
}

function SettingsCard({ d, isAdmin }: { d: AboutStatus; isAdmin: boolean }) {
  const t = useT();
  const save = useSaveAbout();
  const [f, setF] = useState<AboutSettings>(d.settings);
  const set = (k: keyof AboutSettings) => (e: React.ChangeEvent<HTMLInputElement>) =>
    setF({ ...f, [k]: e.target.type === "checkbox" ? e.target.checked : e.target.value });
  const repo = d.build.image ? d.build.image.replace(/:[^:/]+$/, "") : "-";
  return (
    <Card title={t("about.settings.title")}>
      <form
        className="space-y-4 text-sm"
        onSubmit={(e) => {
          e.preventDefault();
          save.mutate(f);
        }}
      >
        <p className="text-slate-600 dark:text-slate-400">{t("about.settings.privacy")}</p>
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label={t("about.settings.releaseUrl")} htmlFor="about-release" hint={t("about.settings.releaseUrlHint")}>
            <Input id="about-release" value={f.release_url} disabled={!isAdmin} onChange={set("release_url")} placeholder="https://github.com/jbogaert-labs/clusterforge" />
          </Field>
          <Field label={t("about.settings.imageRepo")} htmlFor="about-image" hint={t("about.settings.imageRepoHint", { repo })}>
            <Input id="about-image" className="font-mono" value={f.image_repo} disabled={!isAdmin} onChange={set("image_repo")} />
          </Field>
          <Field label={t("about.settings.docsUrl")} htmlFor="about-docs" hint="https://…">
            <Input id="about-docs" value={f.docs_url} disabled={!isAdmin} onChange={set("docs_url")} />
          </Field>
          <Field label={t("about.settings.coffeeUrl")} htmlFor="about-coffee" hint={t("about.settings.coffeeHint")}>
            <Input id="about-coffee" value={f.coffee_url} disabled={!isAdmin} onChange={set("coffee_url")} />
          </Field>
        </div>
        <label className="flex items-center gap-2">
          <input type="checkbox" checked={f.prereleases} disabled={!isAdmin} onChange={set("prereleases")} />
          {t("about.settings.prereleases")}
        </label>
        {isAdmin ? (
          <div className="flex items-center gap-3">
            <Button type="submit" disabled={save.isPending}>
              {t("about.settings.save")}
            </Button>
            {save.isSuccess && <span className="text-green-700 dark:text-green-300">{t("about.settings.saved")}</span>}
          </div>
        ) : (
          <p className="text-slate-500">{t("about.settings.adminOnly")}</p>
        )}
        {save.isError && <Alert>{save.error.message}</Alert>}
      </form>
    </Card>
  );
}
