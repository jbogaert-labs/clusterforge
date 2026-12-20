"use client";

import { askConfirm } from "@/components/Confirm";
import { useState, type FormEvent } from "react";
import { CommitLink } from "@/components/gitops/bits";
import { ago } from "@/components/inventory/bits";
import { Alert, Badge, Button, Card, Field, Input } from "@/components/ui";
import {
  formatWhen,
  useDeleteDocsTarget,
  useDocsTarget,
  usePublishDocs,
  useSaveDocsTarget,
  useTestDocsTarget,
  type DocsPublishResult,
  type DocsTarget,
  type DocsTargetInput,
} from "@/lib/docs";
import { tr } from "@/lib/tr";

const title = tr("c.docs.docstargetcard.documentatie_naar_github");

// DocsTargetCard koppelt een eigen GitHub-repository waar ClusterForge de
// documentatie in schrijft, en toont de laatste commit. Het token komt nooit
// terug uit de server.
export function DocsTargetCard({ isAdmin }: { isAdmin: boolean }) {
  const q = useDocsTarget();
  const [editing, setEditing] = useState(false);
  const s = q.data;
  if (!s) return null;
  const t = s.target;
  if (!s.enabled) {
    return (
      <Card title={title}>
        <p className="text-sm text-slate-600 dark:text-slate-400">
          {tr("c.docs.docstargetcard.zet")}{" "}<code className="font-mono">CF_MASTER_KEY</code> {" "}{tr("c.docs.docstargetcard.om_de_documentatie_naar_een")}</p>
      </Card>
    );
  }
  if (!t || editing) {
    if (!isAdmin) {
      return (
        <Card title={title}>
          <p className="text-sm text-slate-600 dark:text-slate-400">
            {tr("c.docs.docstargetcard.nog_niet_gekoppeld_een_beheerder")}</p>
        </Card>
      );
    }
    return (
      <Card title={t ? tr("c.docs.docstargetcard.documentatie_naar_github_koppeling_wijzi") : title}>
        <div className="space-y-4">
          {!t && (
            <p className="text-sm text-slate-600 dark:text-slate-400">
              {tr("c.docs.docstargetcard.clusterforge_schrijft_de_documentatie_ti")}</p>
          )}
          <TokenHelp />
          <TargetForm
            initial={t ?? undefined}
            onDone={() => setEditing(false)}
            onCancel={t ? () => setEditing(false) : undefined}
          />
        </div>
      </Card>
    );
  }
  return <TargetStatus t={t} pending={s.pending} isAdmin={isAdmin} onEdit={() => setEditing(true)} />;
}

function TargetStatus({
  t,
  pending,
  isAdmin,
  onEdit,
}: {
  t: DocsTarget;
  pending: boolean;
  isAdmin: boolean;
  onEdit: () => void;
}) {
  const publish = usePublishDocs();
  const save = useSaveDocsTarget();
  const remove = useDeleteDocsTarget();
  const [result, setResult] = useState<DocsPublishResult | null>(null);
  const commit = t.last_commit;
  return (
    <Card
      title={
        <span className="flex flex-wrap items-center justify-between gap-2">
          <span>{title}</span>
          {isAdmin && (
            <span className="flex flex-wrap gap-2">
              <Button
                disabled={publish.isPending}
                onClick={() => {
                  setResult(null);
                  publish.mutate(undefined, { onSuccess: setResult });
                }}
              >
                {publish.isPending ? tr("c.docs.docstargetcard.publiceren") : tr("c.docs.docstargetcard.nu_publiceren")}
              </Button>
              <Button variant="secondary" onClick={onEdit}>
                {tr("common.bewerken")}</Button>
              <Button
                variant="secondary"
                disabled={save.isPending}
                onClick={() =>
                  save.mutate({
                    repository: t.repository,
                    api_url: t.api_url,
                    branch: t.branch,
                    path: t.path,
                    enabled: !t.enabled,
                  })
                }
              >
                {t.enabled ? tr("c.docs.docstargetcard.pauzeren") : tr("common.weer_aanzetten")}
              </Button>
              <Button
                variant="ghost"
                disabled={remove.isPending}
                onClick={async () => {
                  if (await askConfirm(tr("c.docs.docstargetcard.koppeling_met_verwijderen_wat_al", { repository: t.repository })))
                    remove.mutate();
                }}
              >
                {tr("common.verwijderen")}</Button>
            </span>
          )}
        </span>
      }
    >
      <dl className="grid gap-x-6 gap-y-2 text-sm sm:grid-cols-[10rem_1fr]">
        <dt className="text-slate-500">{tr("common.repository")}</dt>
        <dd>
          <a href={t.web_url} target="_blank" rel="noreferrer" className="text-brand-700 hover:underline dark:text-sky-300">
            {t.repository}
          </a>
        </dd>
        <dt className="text-slate-500">{tr("c.docs.docstargetcard.branch_en_map")}</dt>
        <dd>
          <a href={t.folder_url} target="_blank" rel="noreferrer" className="hover:underline">
            <code className="text-xs">{t.branch}</code> · <code className="text-xs">{t.path ? `${t.path}/` : "hoofdmap"}</code>
          </a>
        </dd>
        <dt className="text-slate-500">{tr("c.docs.docstargetcard.publiceren_2")}</dt>
        <dd>
          {t.enabled ? (
            tr("c.docs.docstargetcard.tien_minuten_na_een_wijziging")
          ) : (
            <span className="inline-flex flex-wrap items-center gap-2">
              <Badge tone="amber">{tr("c.docs.docstargetcard.gepauzeerd")}</Badge> {" "}{tr("c.docs.docstargetcard.clusterforge_publiceert_alleen_met_nu")}</span>
          )}
        </dd>
        <dt className="text-slate-500">{tr("c.docs.docstargetcard.laatste_commit")}</dt>
        <dd>
          {commit ? (
            <span className="inline-flex flex-wrap items-center gap-x-2">
              <CommitLink sha={commit.sha} url={commit.url} />
              <span className="text-slate-500">
                {commit.files === 1 ? tr("common.f.een_bestand") : tr("common.f.n_bestanden", { count: commit.files })} · {formatWhen(commit.at)}
              </span>
            </span>
          ) : (
            <span className="text-slate-500 dark:text-slate-400">{tr("c.docs.docstargetcard.nog_geen")}</span>
          )}
        </dd>
        <dt className="text-slate-500">{tr("c.docs.docstargetcard.gecontroleerd")}</dt>
        <dd>
          {t.last_checked_at ? ago(t.last_checked_at) : tr("c.docs.docstargetcard.nog_niet_gecontroleerd")}
          {pending && !t.last_error && <span className="text-slate-500"> {" "}{tr("c.docs.docstargetcard.er_wacht_een_publicatie")}</span>}
        </dd>
      </dl>
      {t.last_error && (
        <div className="mt-4">
          <Alert>
            {tr("c.docs.docstargetcard.de_laatste_poging_mislukte_clusterforge", { last_error: t.last_error })}</Alert>
        </div>
      )}
      {result && (
        <div className="mt-4">
          <Alert kind="success">
            {result.commit ? (
              <>
                {tr("common.commit")}{" "}<CommitLink sha={result.commit.sha} url={result.commit.url} /> {" "}{tr("c.docs.docstargetcard.met")}{" "}
                {result.files.length === 1 ? tr("common.f.een_bestand") : tr("common.f.n_bestanden", { count: result.files.length })}.
              </>
            ) : (
              tr("c.docs.docstargetcard.alles_stond_al_in_github")
            )}
          </Alert>
        </div>
      )}
      {[publish, save, remove].map(
        (m, i) =>
          m.isError && (
            <div key={i} className="mt-4">
              <Alert>{m.error.message}</Alert>
            </div>
          ),
      )}
    </Card>
  );
}

function TargetForm({ initial, onDone, onCancel }: { initial?: DocsTarget; onDone: () => void; onCancel?: () => void }) {
  const save = useSaveDocsTarget();
  const test = useTestDocsTarget();
  const [repository, setRepository] = useState(initial?.repository ?? "");
  const [branch, setBranch] = useState(initial?.branch ?? "main");
  const [path, setPath] = useState(initial?.path ?? "docs");
  const [token, setToken] = useState("");
  const [apiUrl, setApiUrl] = useState(initial?.api_url ?? "");
  const [enabled, setEnabled] = useState(initial?.enabled ?? true);
  const input = (): DocsTargetInput => ({ repository, branch, path: path.trim(), token, api_url: apiUrl, enabled });

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    try {
      await save.mutateAsync(input());
      onDone();
    } catch {
      // De melding staat onder het formulier.
    }
  };

  return (
    <form onSubmit={submit} className="space-y-4">
      <div className="grid gap-4 sm:grid-cols-2">
        <Field label={tr("common.repository")} htmlFor="docs-repo" hint={tr("c.docs.docstargetcard.eigenaar_naam_of_de_link")}>
          <Input
            id="docs-repo"
            value={repository}
            onChange={(e) => setRepository(e.target.value)}
            required
            placeholder={tr("c.docs.docstargetcard.jonasz1996_clusterforge_docs")}
          />
        </Field>
        <Field
          label={tr("c.docs.docstargetcard.token")}
          htmlFor="docs-token"
          hint={initial ? tr("c.docs.docstargetcard.leeg_laten_om_het_huidige") : tr("c.docs.docstargetcard.een_fine_grained_token_met")}
        >
          <Input
            id="docs-token"
            type="password"
            autoComplete="off"
            value={token}
            onChange={(e) => setToken(e.target.value)}
            required={!initial}
            className="font-mono"
          />
        </Field>
        <Field
          label={tr("c.docs.docstargetcard.branch")}
          htmlFor="docs-branch"
          hint={tr("c.docs.docstargetcard.bestaat_ze_nog_niet_dan")}
        >
          <Input id="docs-branch" value={branch} onChange={(e) => setBranch(e.target.value)} placeholder={tr("c.docs.docstargetcard.main")} />
        </Field>
        <Field
          label={tr("c.docs.docstargetcard.map")}
          htmlFor="docs-path"
          hint={tr("c.docs.docstargetcard.leeg_is_de_hoofdmap_van")}
        >
          <Input id="docs-path" value={path} onChange={(e) => setPath(e.target.value)} placeholder={tr("c.docs.docstargetcard.docs")} />
        </Field>
      </div>
      <label className="flex items-start gap-2 text-sm">
        <input type="checkbox" className="mt-0.5" checked={enabled} onChange={(e) => setEnabled(e.target.checked)} />
        <span>
          {tr("c.docs.docstargetcard.automatisch_publiceren")}<span className="block text-xs text-slate-500">
            {tr("c.docs.docstargetcard.tien_minuten_na_een_wijziging_2")}</span>
        </span>
      </label>
      <details className="text-sm">
        <summary className="cursor-pointer text-slate-600 dark:text-slate-400">{tr("c.docs.docstargetcard.github_enterprise")}</summary>
        <div className="mt-3 max-w-md">
          <Field label={tr("c.docs.docstargetcard.api_adres")} htmlFor="docs-api" hint={tr("c.docs.docstargetcard.leeg_voor_github_com_bij")}>
            <Input
              id="docs-api"
              value={apiUrl}
              onChange={(e) => setApiUrl(e.target.value)}
              placeholder="https://api.github.com"
            />
          </Field>
        </div>
      </details>
      {test.isError && <Alert>{test.error.message}</Alert>}
      {save.isError && <Alert>{save.error.message}</Alert>}
      {test.data && (
        <Alert kind="success">
          {tr("c.docs.docstargetcard.de_verbinding_werkt_en_het")}{" "}
          {test.data.branch_exists
            ? `${tr("c.docs.target.branch_bestaat", { branch: branch || "main" })} ${test.data.files === 0 ? tr("c.docs.docstargetcard.er_staan_nog_geen_documenten") : tr("c.docs.target.er_staan_al", { count: test.data.files })} ${tr("c.docs.target.in")} ${path.trim() ? `${path.trim()}/` : tr("c.docs.docstargetcard.de_hoofdmap")}.`
            : tr("c.docs.docstargetcard.branch_bestaat_nog_niet_clusterforge", { branch })}
        </Alert>
      )}
      <div className="flex flex-wrap justify-end gap-2">
        {onCancel && (
          <Button type="button" variant="secondary" onClick={onCancel}>
            {tr("common.annuleren")}</Button>
        )}
        <Button
          type="button"
          variant="secondary"
          disabled={repository.trim() === "" || test.isPending}
          onClick={() => test.mutate(input())}
        >
          {test.isPending ? tr("common.testen") : tr("c.docs.docstargetcard.testen")}
        </Button>
        <Button type="submit" disabled={save.isPending}>
          {save.isPending ? tr("common.verbinding_testen") : tr("common.opslaan")}
        </Button>
      </div>
    </form>
  );
}

// TokenHelp legt uit hoe je de repository en het token op GitHub maakt.
function TokenHelp() {
  return (
    <details className="rounded-md bg-slate-50 p-3 text-sm dark:bg-slate-800/50">
      <summary className="cursor-pointer font-medium">{tr("c.docs.docstargetcard.zo_maak_je_de_repository")}</summary>
      <ol className="mt-2 list-decimal space-y-1 pl-5 text-slate-600 dark:text-slate-400">
        <li>
          {tr("c.docs.docstargetcard.maak_een_private_repository_bijvoorbeeld")}{" "}<code className="font-mono">clusterforge-docs</code>{tr("c.docs.docstargetcard.en_vink_add_a_readme")}</li>
        <li>{tr("c.docs.docstargetcard.ga_naar_settings_developer_settings")}</li>
        <li>{tr("c.docs.docstargetcard.kies_bij_repository_access_only")}</li>
        <li>{tr("c.docs.docstargetcard.zet_bij_permissions_alleen_contents")}</li>
        <li>{tr("c.docs.docstargetcard.kopieer_het_token_en_plak")}</li>
      </ol>
      <p className="mt-2 text-slate-600 dark:text-slate-400">
        {tr("c.docs.docstargetcard.clusterforge_schrijft_alleen_in_de")}</p>
    </details>
  );
}
