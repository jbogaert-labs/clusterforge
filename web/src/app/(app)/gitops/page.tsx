"use client";

import { askConfirm } from "@/components/Confirm";
import Link from "next/link";
import { useState } from "react";
import { ChangeStatusBadge, CommitLine, CommitLink, FileStateBadge } from "@/components/gitops/bits";
import { LinkButton } from "@/components/gitops/LinkButton";
import { RepoForm, TokenHelp } from "@/components/gitops/RepoForm";
import { ago, Empty, EnvBadge, QueryState, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { Alert, Button, Card, PageHeader } from "@/components/ui";
import {
  commitTitle,
  exportUrl,
  useDeleteGitRepo,
  useGitChanges,
  useGitFiles,
  useGitRepo,
  useSaveGitRepo,
  useSyncGit,
  type GitRepo,
} from "@/lib/gitops";
import { useClusters, useIsAdmin } from "@/lib/inventory";
import { tr } from "@/lib/tr";

export default function GitOpsPage() {
  const status = useGitRepo();
  const isAdmin = useIsAdmin();
  const repo = status.data?.repo ?? null;
  const enabled = status.data?.enabled ?? true;

  return (
    <div className="space-y-6">
      <PageHeader
        title="GitOps"
        description={tr("p.gitops.clusters_uit_een_template_beheren")}
      />
      {!enabled && (
        <Alert kind="info">
          {tr("p.gitops.de_server_heeft_nog_geen")}{" "}<code className="font-mono">CF_MASTER_KEY</code> {" "}{tr("p.gitops.in_de_omgeving_van_de")}{" "}<code className="font-mono">openssl rand -hex 32</code>{tr("p.gitops.en_herstart_hem")}</Alert>
      )}
      <QueryState q={status}>
        {status.data && enabled && <RepoCard repo={repo} isAdmin={isAdmin} interval={status.data.interval_seconds} />}
        {repo && (
          <>
            <FilesCard repo={repo} isAdmin={isAdmin} />
            <ChangesCard />
          </>
        )}
        {status.data && <NotInGitCard isAdmin={isAdmin} hasRepo={repo !== null} />}
      </QueryState>
    </div>
  );
}

function RepoCard({ repo, isAdmin, interval }: { repo: GitRepo | null; isAdmin: boolean; interval: number }) {
  const save = useSaveGitRepo();
  const remove = useDeleteGitRepo();
  const sync = useSyncGit();
  const [editing, setEditing] = useState(false);

  if (!repo || editing) {
    if (!isAdmin) return <Empty>{tr("p.gitops.er_is_nog_geen_git")}</Empty>;
    return (
      <Card title={repo ? tr("p.gitops.koppeling_wijzigen") : tr("p.gitops.repository_koppelen")}>
        <TokenHelp />
        <RepoForm
          initial={repo ?? undefined}
          onCancel={repo ? () => setEditing(false) : undefined}
          onSubmit={async (v) => {
            await save.mutateAsync(v);
            setEditing(false);
          }}
        />
      </Card>
    );
  }
  return (
    <Card
      title={
        <span className="flex flex-wrap items-center justify-between gap-2">
          <span>{tr("p.gitops.koppeling")}</span>
          {isAdmin && (
            <span className="flex flex-wrap gap-2">
              <Button variant="secondary" disabled={sync.isPending} onClick={() => sync.mutate()}>
                {sync.isPending ? tr("p.gitops.synchroniseren") : tr("p.gitops.nu_synchroniseren")}
              </Button>
              <Button variant="secondary" onClick={() => setEditing(true)}>
                {tr("common.bewerken")}</Button>
              <Button
                variant="ghost"
                disabled={remove.isPending}
                onClick={async () => {
                  if (
                    await askConfirm(
                      tr("p.gitops.koppeling_met_verwijderen_alle_clusters", { repository: repo.repository }),
                    )
                  )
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
          <a href={repo.web_url} target="_blank" rel="noreferrer" className="text-brand-700 hover:underline dark:text-sky-300">
            {repo.repository}
          </a>
        </dd>
        <dt className="text-slate-500">{tr("p.gitops.branch_en_map")}</dt>
        <dd>
          <code className="text-xs">{repo.branch}</code> · <code className="text-xs">{repo.path}/</code>
        </dd>
        <dt className="text-slate-500">{tr("p.gitops.adres_van_clusterforge")}</dt>
        <dd>
          {repo.server_url ? (
            <code className="text-xs break-all">{repo.server_url}</code>
          ) : (
            <span className="text-amber-700 dark:text-amber-300">
              {tr("p.gitops.niet_ingevuld_nodig_om_uit")}</span>
          )}
        </dd>
        <dt className="text-slate-500">{tr("p.gitops.laatste_commit")}</dt>
        <dd>{repo.head ? <CommitLine c={repo.head} /> : <span className="text-slate-500 dark:text-slate-400">{tr("p.gitops.nog_niet_gelezen")}</span>}</dd>
        <dt className="text-slate-500">{tr("p.gitops.gelezen")}</dt>
        <dd>
          {repo.last_sync_at ? ago(repo.last_sync_at) : tr("common.nog_niet")}{" "}
          <span className="text-slate-500">{tr("p.gitops.elke")}{" "}{interval >= 60 ? tr("common.f.n_minuut", { count: Math.round(interval / 60) }) : tr("common.f.n_seconden", { count: interval })}</span>
        </dd>
      </dl>
      {repo.last_error && (
        <div className="mt-4">
          <Alert>{tr("p.gitops.de_laatste_synchronisatie_mislukte_clust", { last_error: repo.last_error })}</Alert>
        </div>
      )}
      {sync.isError && (
        <div className="mt-4">
          <Alert>{sync.error.message}</Alert>
        </div>
      )}
    </Card>
  );
}

function FilesCard({ repo, isAdmin }: { repo: GitRepo; isAdmin: boolean }) {
  const files = useGitFiles();
  return (
    <Card title={tr("p.gitops.bestanden")}>
      <QueryState q={files}>
        {files.data?.length === 0 ? (
          <Empty>
            {tr("p.gitops.geen_clusterbestanden_onder")}{" "}<code className="font-mono">{repo.path}/</code>{tr("p.gitops.exporteer_hieronder_een_cluster_en")}{" "}
            <code className="font-mono">{repo.path}/&lt;slug&gt;/cluster.yaml</code>.
          </Empty>
        ) : (
          <div className="overflow-x-auto">
            <table className={tableClass}>
              <thead className="border-b border-slate-200 dark:border-slate-800">
                <tr>
                  <th className={thClass}>{tr("p.gitops.bestand")}</th>
                  <th className={thClass}>{tr("common.cluster")}</th>
                  <th className={thClass}>{tr("common.commit")}</th>
                  <th className={thClass}>{tr("p.gitops.toestand")}</th>
                  <th className={thClass} />
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                {files.data?.map((f) => (
                  <tr key={f.path}>
                    <td className={tdClass}>
                      <a href={f.url} target="_blank" rel="noreferrer" className="font-mono text-xs text-brand-700 hover:underline dark:text-sky-300">
                        {f.path}
                      </a>
                      {f.errors.length > 0 && (
                        <ul className="mt-2 space-y-1 text-xs text-red-700 dark:text-red-300">
                          {f.errors.map((e, i) => (
                            <li key={i}>
                              {e.line > 0 && <span className="font-medium">{tr("p.gitops.regel", { line: e.line })}</span>}
                              {e.line > 0 && " · "}
                              <code>{e.field}</code>: {e.message}
                            </li>
                          ))}
                        </ul>
                      )}
                      {f.secret && (
                        <p className="mt-1 text-xs text-slate-500">
                          {tr("p.gitops.er_staat_een_geheim_in")}</p>
                      )}
                    </td>
                    <td className={tdClass}>
                      {f.cluster_id ? (
                        <Link href={`/clusters/detail?id=${f.cluster_id}`} className="text-brand-700 hover:underline dark:text-sky-300">
                          {f.cluster_name}
                        </Link>
                      ) : (
                        <span className="text-slate-500 dark:text-slate-400">{f.slug}</span>
                      )}
                    </td>
                    <td className={tdClass}>
                      <CommitLink sha={f.commit} />
                    </td>
                    <td className={tdClass}>
                      <FileStateBadge state={f.state} />
                    </td>
                    <td className={`${tdClass} text-right whitespace-nowrap`}>
                      {f.change_id && (
                        <Link href={`/gitops/wijziging?id=${f.change_id}`} className="text-sm text-brand-700 hover:underline dark:text-sky-300">
                          {f.state === "pending" || f.state === "new" ? tr("p.gitops.plan_bekijken") : tr("p.gitops.wijziging_bekijken")}
                        </Link>
                      )}
                      {f.state === "unlinked" && isAdmin && f.cluster_id && <LinkButton clusterId={f.cluster_id} path={f.path} small />}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </QueryState>
    </Card>
  );
}

function ChangesCard() {
  const changes = useGitChanges({});
  return (
    <Card title={tr("p.gitops.wijzigingen")}>
      <QueryState q={changes}>
        {changes.data?.length === 0 ? (
          <Empty>{tr("p.gitops.nog_geen_wijzigingen_een_commit")}</Empty>
        ) : (
          <ul className="divide-y divide-slate-100 dark:divide-slate-800">
            {changes.data?.map((c) => (
              <li key={c.id} className="flex flex-wrap items-start justify-between gap-3 py-3 text-sm">
                <div className="min-w-0 space-y-1">
                  <div className="flex flex-wrap items-center gap-2">
                    <Link href={`/gitops/wijziging?id=${c.id}`} className="font-medium text-brand-700 hover:underline dark:text-sky-300">
                      {c.kind === "create" ? tr("p.gitops.nieuw_cluster", { cluster_name: c.cluster_name || c.slug }) : tr("p.gitops.wijziging_voor", { cluster_name: c.cluster_name || c.slug })}
                    </Link>
                    <EnvBadge env={c.cluster_environment} />
                    <ChangeStatusBadge status={c.status} />
                  </div>
                  <p className="text-slate-600 dark:text-slate-400">{c.summary}</p>
                  <p className="text-xs text-slate-500">
                    <CommitLink sha={c.commit.sha} url={c.commit.url} /> &ldquo;
                    {commitTitle(c.commit)}&rdquo; · {c.commit.author}
                    {c.revision !== null && tr("common.f.revisie_suffix", { v: c.revision })}
                    {c.reason && ` · ${c.reason}`}
                    {c.job_id && (
                      <>
                        {" · "}
                        <Link href={`/taken/detail?id=${c.job_id}`} className="text-brand-700 hover:underline dark:text-sky-300">
                          {tr("common.taak")}</Link>
                      </>
                    )}
                  </p>
                </div>
                <span className="text-xs text-slate-500">{ago(c.created_at)}</span>
              </li>
            ))}
          </ul>
        )}
      </QueryState>
    </Card>
  );
}

// NotInGitCard toont de clusters uit een template die nog niet in Git staan,
// met hun export.
function NotInGitCard({ isAdmin, hasRepo }: { isAdmin: boolean; hasRepo: boolean }) {
  const clusters = useClusters();
  const list = (clusters.data ?? []).filter((c) => c.template_name && !c.git_managed);
  if (list.length === 0) return null;
  return (
    <Card title={tr("p.gitops.clusters_nog_niet_in_git")}>
      <p className="mb-3 text-sm text-slate-600 dark:text-slate-400">
        {tr("p.gitops.exporteer_een_cluster_commit_het")}{hasRepo ? tr("p.gitops.en_koppel_het_daarna_bij") : ""}{tr("p.gitops.vanaf_dan_is_git_de")}</p>
      <ul className="divide-y divide-slate-100 dark:divide-slate-800">
        {list.map((c) => (
          <li key={c.id} className="flex flex-wrap items-center justify-between gap-3 py-2 text-sm">
            <span className="flex flex-wrap items-center gap-2">
              <Link href={`/clusters/detail?id=${c.id}`} className="font-medium text-brand-700 hover:underline dark:text-sky-300">
                {c.name}
              </Link>
              <EnvBadge env={c.environment} />
              <span className="text-slate-500">
                {c.template_name} {c.template_version}
              </span>
            </span>
            <a
              href={exportUrl(c.id)}
              download
              className="rounded-md border border-slate-300 bg-white px-3 py-1.5 text-xs font-medium text-slate-800 hover:bg-slate-50 dark:border-slate-700 dark:bg-slate-900 dark:text-slate-100"
            >
              {tr("p.gitops.exporteren")}</a>
          </li>
        ))}
      </ul>
      {!isAdmin && <p className="mt-3 text-xs text-slate-500">{tr("p.gitops.koppelen_kan_alleen_een_beheerder")}</p>}
    </Card>
  );
}
