"use client";

import { useState, type FormEvent } from "react";
import { Alert, Button, Field, Input } from "@/components/ui";
import { useProbeGitRepo, type GitRepo, type GitRepoInput } from "@/lib/gitops";
import { CommitLine } from "./bits";
import { agentServerURL } from "@/lib/agentEndpoints";
import { tr } from "@/lib/tr";

// RepoForm koppelt een repository of wijzigt de koppeling. Een leeg token
// laat het opgeslagen token staan; het komt nooit terug uit de server.
export function RepoForm({
  initial,
  onSubmit,
  onCancel,
}: {
  initial?: GitRepo;
  onSubmit: (v: GitRepoInput) => Promise<void>;
  onCancel?: () => void;
}) {
  const [repository, setRepository] = useState(initial?.repository ?? "");
  const [branch, setBranch] = useState(initial?.branch ?? "main");
  const [path, setPath] = useState(initial?.path ?? "clusters");
  const [token, setToken] = useState("");
  const [apiUrl, setApiUrl] = useState(initial?.api_url ?? "");
  // Het adres van deze pagina is meestal ook wat nieuwe nodes bereiken.
  const [serverUrl, setServerUrl] = useState(
    initial?.server_url || (typeof window === "undefined" ? "" : agentServerURL()),
  );
  const [error, setError] = useState<string | null>(null);
  const [pending, setPending] = useState(false);
  const probe = useProbeGitRepo();
  const input = (): GitRepoInput => ({
    repository,
    branch,
    path,
    token,
    api_url: apiUrl,
    server_url: serverUrl.trim(),
  });

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    setError(null);
    setPending(true);
    try {
      await onSubmit(input());
    } catch (err) {
      setError(err instanceof Error ? err.message : tr("common.opslaan_mislukt"));
    } finally {
      setPending(false);
    }
  };

  return (
    <form onSubmit={submit} className="space-y-4">
      {error && <Alert>{error}</Alert>}
      <div className="grid gap-4 sm:grid-cols-2">
        <Field label={tr("common.repository")} htmlFor="git-repo" hint={tr("c.gitops.repoform.eigenaar_naam_of_de_link")}>
          <Input
            id="git-repo"
            value={repository}
            onChange={(e) => setRepository(e.target.value)}
            required
            placeholder={tr("c.gitops.repoform.jonasz1996_clusterforge_config")}
          />
        </Field>
        <Field
          label={tr("c.gitops.repoform.token")}
          htmlFor="git-token"
          hint={initial ? tr("c.gitops.repoform.leeg_laten_om_het_huidige") : tr("c.gitops.repoform.een_fine_grained_token_met")}
        >
          <Input
            id="git-token"
            type="password"
            autoComplete="off"
            value={token}
            onChange={(e) => setToken(e.target.value)}
            required={!initial}
            className="font-mono"
          />
        </Field>
        <Field label={tr("c.gitops.repoform.branch")} htmlFor="git-branch">
          <Input id="git-branch" value={branch} onChange={(e) => setBranch(e.target.value)} placeholder={tr("c.gitops.repoform.main")} />
        </Field>
        <Field label={tr("c.gitops.repoform.map")} htmlFor="git-path" hint={tr("c.gitops.repoform.per_cluster_een_map_met")}>
          <Input id="git-path" value={path} onChange={(e) => setPath(e.target.value)} placeholder={tr("c.gitops.repoform.clusters")} />
        </Field>
        <Field
          label={tr("c.gitops.repoform.adres_van_clusterforge")}
          htmlFor="git-server"
          hint={tr("c.gitops.repoform.hiermee_melden_nieuwe_nodes_uit")}
        >
          <Input
            id="git-server"
            value={serverUrl}
            onChange={(e) => setServerUrl(e.target.value)}
            placeholder="https://clusterforge.lan"
          />
        </Field>
      </div>
      <details className="text-sm">
        <summary className="cursor-pointer text-slate-600 dark:text-slate-400">{tr("c.gitops.repoform.github_enterprise")}</summary>
        <div className="mt-3 max-w-md">
          <Field label={tr("c.gitops.repoform.api_adres")} htmlFor="git-api" hint={tr("c.gitops.repoform.leeg_voor_github_com_bij")}>
            <Input id="git-api" value={apiUrl} onChange={(e) => setApiUrl(e.target.value)} placeholder="https://api.github.com" />
          </Field>
        </div>
      </details>
      {probe.isError && <Alert>{probe.error.message}</Alert>}
      {probe.data && (
        <div className="space-y-2 rounded-md border border-slate-200 p-3 text-sm dark:border-slate-700">
          <p>
            {tr("c.gitops.repoform.de_verbinding_werkt_laatste_commit")}{" "}{branch || tr("c.gitops.repoform.main")}: <CommitLine c={probe.data.head} />
          </p>
          <p className="text-slate-600 dark:text-slate-400">
            {probe.data.files.length === 0
              ? tr("c.gitops.repoform.nog_geen_clusterbestanden_onder", { path: path || "clusters" })
              : tr(probe.data.files.length === 1 ? "c.gitops.repoform.one_file" : "c.gitops.repoform.n_files", { n: probe.data.files.length, files: probe.data.files.join(", ") })}
          </p>
        </div>
      )}
      <div className="flex flex-wrap justify-end gap-2">
        {onCancel && (
          <Button type="button" variant="secondary" onClick={onCancel}>
            {tr("common.annuleren")}</Button>
        )}
        <Button type="button" variant="secondary" disabled={repository.trim() === "" || probe.isPending} onClick={() => probe.mutate(input())}>
          {probe.isPending ? tr("common.testen") : tr("c.gitops.repoform.testen")}
        </Button>
        <Button type="submit" disabled={pending}>
          {pending ? tr("common.verbinding_testen") : tr("common.opslaan")}
        </Button>
      </div>
    </form>
  );
}

// TokenHelp legt uit hoe je het token op GitHub maakt.
export function TokenHelp() {
  return (
    <details className="mb-4 rounded-md bg-slate-50 p-3 text-sm dark:bg-slate-800/50">
      <summary className="cursor-pointer font-medium">{tr("c.gitops.repoform.zo_maak_je_het_token")}</summary>
      <ol className="mt-2 list-decimal space-y-1 pl-5 text-slate-600 dark:text-slate-400">
        <li>{tr("c.gitops.repoform.ga_naar_settings_developer_settings")}</li>
        <li>{tr("c.gitops.repoform.kies_bij_repository_access_only")}</li>
        <li>
          {tr("c.gitops.repoform.zet_bij_permissions_alleen_contents")}</li>
        <li>{tr("c.gitops.repoform.kopieer_het_token_en_plak")}</li>
      </ol>
      <p className="mt-2 text-slate-600 dark:text-slate-400">
        {tr("c.gitops.repoform.de_server_moet")}{" "}<code className="font-mono">api.github.com</code> {" "}{tr("c.gitops.repoform.op_poort_443_kunnen_bereiken")}</p>
    </details>
  );
}
