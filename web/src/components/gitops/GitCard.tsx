"use client";

import { askConfirm } from "@/components/Confirm";
import Link from "next/link";
import { useState } from "react";
import { Badge, Button, Card } from "@/components/ui";
import { exportUrl, useGitChanges, useGitFiles, useGitRepo, useUnlinkCluster } from "@/lib/gitops";
import type { ClusterDetail } from "@/lib/inventory";
import { CommitLink, FileStateBadge } from "./bits";
import { ReapplyDialog } from "./Decide";
import { LinkButton } from "./LinkButton";
import { tr } from "@/lib/tr";

// GitCard toont bij een cluster uit een template of het in Git staat, met
// de toestand van zijn bestand, een wachtend plan, de gewenste en de
// toegepaste revisie, en export, koppelen, ontkoppelen of opnieuw toepassen.
export function GitCard({ c, isAdmin }: { c: ClusterDetail; isAdmin: boolean }) {
  const repo = useGitRepo();
  const hasRepo = !!repo.data?.repo;
  const files = useGitFiles(hasRepo);
  const pending = useGitChanges({ cluster_id: c.id, status: "pending" }, hasRepo);
  const applying = useGitChanges({ cluster_id: c.id, status: "applying" }, hasRepo);
  const unlink = useUnlinkCluster();
  const [reapply, setReapply] = useState(false);
  const file = files.data?.find((f) => f.cluster_id === c.id);
  const change = pending.data?.[0];
  const running = applying.data?.[0];
  const behind = c.applied_revision < c.spec_revision;
  const shown = file?.state === "applying" || file?.state === "not_applied";

  return (
    <Card
      title={
        <span className="flex flex-wrap items-center justify-between gap-2">
          <span>{tr("c.gitops.gitcard.git")}</span>
          <span className="flex flex-wrap gap-2">
            <a
              href={exportUrl(c.id)}
              download
              className="rounded-md border border-slate-300 bg-white px-3.5 py-2 text-sm font-medium text-slate-800 hover:bg-slate-50 dark:border-slate-700 dark:bg-slate-900 dark:text-slate-100"
            >
              {tr("c.gitops.gitcard.exporteren")}</a>
            {isAdmin && !c.git_managed && file?.state === "unlinked" && <LinkButton clusterId={c.id} path={file.path} />}
            {isAdmin && c.git_managed && (
              <Button
                variant="secondary"
                disabled={unlink.isPending}
                onClick={async () => {
                  if (
                    await askConfirm(
                      tr("c.gitops.gitcard.van_git_ontkoppelen_clusterforge_negeert", { name: c.name }),
                    )
                  )
                    unlink.mutate(c.id);
                }}
              >
                {tr("c.gitops.gitcard.ontkoppelen")}</Button>
            )}
          </span>
        </span>
      }
    >
      <div className="space-y-2 text-sm">
        {c.spec_revision > 0 && (
          <p className="flex flex-wrap items-center gap-2">
            {running ? (
              <>
                <Badge tone="blue">{tr("c.gitops.gitcard.wordt_toegepast")}</Badge>
                <span>
                  {tr("c.gitops.gitcard.revisie")}{" "}{running.revision} {" "}{tr("c.gitops.gitcard.uit_commit")}{" "}<CommitLink sha={running.commit.sha} url={running.commit.url} />
                  {running.job_id && (
                    <>
                      {" · "}
                      <Link href={`/taken/detail?id=${running.job_id}`} className="text-brand-700 hover:underline dark:text-sky-300">
                        {tr("c.gitops.gitcard.naar_de_taak")}</Link>
                    </>
                  )}
                </span>
              </>
            ) : behind ? (
              <>
                <Badge tone="red">{tr("c.gitops.gitcard.niet_toegepast")}</Badge>
                <span>
                  {tr("c.gitops.gitcard.gewenste_revisie_toegepast", { spec_revision: c.spec_revision })}{" "}{c.applied_revision > 0 ? tr("common.f.revisie", { v: c.applied_revision }) : tr("c.gitops.gitcard.nog_niets")}
                </span>
                {isAdmin && (
                  <Button variant="secondary" onClick={() => setReapply(true)}>
                    {tr("c.gitops.gitcard.opnieuw_toepassen")}</Button>
                )}
              </>
            ) : (
              <span className="text-slate-600 dark:text-slate-400">{tr("c.gitops.gitcard.revisie_staat_op_alle_nodes", { spec_revision: c.spec_revision })}</span>
            )}
          </p>
        )}
        {c.git_managed ? (
          <>
            <p>
              {tr("c.gitops.gitcard.dit_cluster_komt_uit")}{" "}
              <a
                href={c.git_repo_url}
                target="_blank"
                rel="noreferrer"
                className="font-mono text-xs text-brand-700 hover:underline dark:text-sky-300"
              >
                {file?.path ?? c.git_repo_url}
              </a>
              {tr("c.gitops.gitcard.naam_omgeving_tags_nodes_en")}</p>
            {file && (
              <p className="flex flex-wrap items-center gap-2">
                {/* Toepassen en niet toegepast staan al bij de revisie hierboven. */}
                {!shown && <FileStateBadge state={file.state} />}
                <span className="text-slate-500">
                  {shown ? tr("common.commit") : tr("c.gitops.gitcard.commit")} <CommitLink sha={file.commit} />
                </span>
              </p>
            )}
            {file?.errors.length ? (
              <ul className="space-y-1 text-xs text-red-700 dark:text-red-300">
                {file.errors.map((e, i) => (
                  <li key={i}>
                    {e.line > 0 && tr("c.gitops.regel_punt", { n: e.line })}
                    <code>{e.field}</code>: {e.message}
                  </li>
                ))}
              </ul>
            ) : null}
            {change && (
              <p>
                <Link href={`/gitops/wijziging?id=${change.id}`} className="font-medium text-brand-700 hover:underline dark:text-sky-300">
                  {tr("c.gitops.gitcard.plan_uit_commit_bekijken", { v: change.commit.sha.slice(0, 7) })}</Link>
                <span className="text-slate-500"> · {change.summary}</span>
              </p>
            )}
          </>
        ) : (
          <p className="text-slate-600 dark:text-slate-400">
            {!hasRepo ? (
              <>
                {tr("c.gitops.gitcard.dit_cluster_staat_niet_in")}{" "}
                <Link href="/gitops" className="text-brand-700 hover:underline dark:text-sky-300">
                  {tr("c.gitops.gitcard.gitops")}</Link>
                .
              </>
            ) : file ? (
              <>
                <span className="font-mono text-xs">{file.path}</span> {" "}{tr("c.gitops.gitcard.staat_in_git_maar_is")}{file.state === "invalid" ? tr("c.gitops.gitcard.en_heeft_fouten_zie_gitops") : tr("c.gitops.gitcard.koppelen_lukt_als_het_bestand")}
              </>
            ) : (
              <>
                {tr("c.gitops.gitcard.dit_cluster_staat_niet_in_2")}{" "}
                <code className="font-mono text-xs">
                  {repo.data?.repo?.path}/{c.slug}/cluster.yaml
                </code>{" "}
                {tr("c.gitops.gitcard.en_koppel_het_daarna")}</>
            )}
          </p>
        )}
      </div>
      {reapply && (
        <ReapplyDialog
          clusterId={c.id}
          name={c.name}
          slug={c.slug}
          prod={c.environment === "prod"}
          revision={c.spec_revision}
          gitManaged={c.git_managed}
          onClose={() => setReapply(false)}
        />
      )}
    </Card>
  );
}
