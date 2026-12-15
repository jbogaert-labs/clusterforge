"use client";

import Link from "next/link";
import { useState } from "react";
import { Markdown } from "@/components/Markdown";
import { ConfirmCode, useConfirmBody } from "@/components/settings/ConfirmCode";
import { Alert, Badge, Button, Card, Field, Input, PageHeader } from "@/components/ui";
import { externalHref, useAbout, useCheckReleases, useSaveAbout, useUpdateToRelease, type AboutRelease, type AboutSettings, type AboutStatus } from "@/lib/about";
import { useOidcSession } from "@/lib/auth";
import { useLocale, useT, tr } from "@/lib/i18n";
import { useIsAdmin } from "@/lib/inventory";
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
  return (
    <div className="space-y-6">
      <PageHeader title={t("about.title")} description={t("about.description")} />
      {q.isLoading && <p className="text-sm text-slate-500">{t("shell.loading")}</p>}
      {q.isError && <Alert>{q.error.message}</Alert>}
      {d && (
        <div className="grid gap-6 lg:grid-cols-2">
          <VersionCard d={d} />
          <LinksCard s={d.settings} />
          <div className="lg:col-span-2">
            <UpdatesCard d={d} isAdmin={isAdmin} />
          </div>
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

function LinksCard({ s }: { s: AboutSettings }) {
  const t = useT();
  const docs = externalHref(s.docs_url);
  // Steunen (14/12): vaste knoppen; een eigen koffielink in de instellingen wint.
  const coffee = externalHref(s.coffee_url) ?? COFFEE_URL;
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
          <div className="flex flex-wrap gap-2">
            <a href={SPONSOR_URL} target="_blank" rel="noopener noreferrer" className={supportButton}>
              💖 {t("about.links.sponsor")}
            </a>
            <a href={coffee} target="_blank" rel="noopener noreferrer" className={supportButton}>
              ☕ {t("about.links.coffee")}
            </a>
          </div>
        </div>
      </div>
    </Card>
  );
}

function UpdatesCard({ d, isAdmin }: { d: AboutStatus; isAdmin: boolean }) {
  const t = useT();
  const when = useWhen();
  const check = useCheckReleases();
  const latest = d.latest;
  return (
    <Card title={t("about.updates.title")}>
      <div className="space-y-4 text-sm">
        {!d.settings.release_url ? (
          <Alert kind="info">{t("about.updates.noSource")}</Alert>
        ) : (
          <div className="flex flex-wrap items-center gap-3">
            <span className="text-slate-600 dark:text-slate-400">
              {d.checked_at ? t("about.updates.checked", { when: when(d.checked_at) }) : t("about.updates.never")}
            </span>
            {isAdmin && (
              <Button variant="secondary" disabled={check.isPending} onClick={() => check.mutate()}>
                {t("about.updates.checkNow")}
              </Button>
            )}
          </div>
        )}
        {d.check_error && <Alert>{t("about.updates.checkFailed", { error: d.check_error })}</Alert>}
        {check.isError && <Alert>{check.error.message}</Alert>}
        {d.settings.release_url && d.checked_at && !latest && !d.check_error && <p className="text-slate-500">{t("about.updates.none")}</p>}
        {latest && !d.update && <Alert kind="success">{t("about.updates.upToDate", { tag: latest.tag })}</Alert>}
        {latest && d.update && (
          <div className="space-y-3 rounded-md border border-brand-200 bg-brand-50/50 p-4 dark:border-sky-900 dark:bg-sky-950/30">
            <p className="text-base font-medium">{t("about.updates.available", { tag: latest.tag })}</p>
            <ReleaseMeta r={latest} />
            <Notes r={latest} />
            {d.managed ? <ManagedSteps d={d} r={latest} /> : <UpdateButton d={d} r={latest} isAdmin={isAdmin} />}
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

function UpdateButton({ d, r, isAdmin }: { d: AboutStatus; r: AboutRelease; isAdmin: boolean }) {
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
          {t("about.update.started")}{" "}
          <Link href={`/taken/detail?id=${upd.data.id}`} className="underline">
            {t("about.update.openJob")}
          </Link>
        </Alert>
      ) : (
        <>
          <ConfirmCode value={code} onChange={setCode} id="about-confirm" />
          <Button
            disabled={upd.isPending || (!viaOidc && code === "")}
            onClick={() => upd.mutate({ tag: r.tag, ...body(code) }, { onSuccess: () => setCode("") })}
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
            <Input id="about-release" value={f.release_url} disabled={!isAdmin} onChange={set("release_url")} placeholder="https://github.com/org/clusterforge" />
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
