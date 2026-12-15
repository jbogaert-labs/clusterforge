"use client";

import Link from "next/link";
import { useSearchParams } from "next/navigation";
import { Suspense, useState } from "react";
import { ChangeStatusBadge, CommitLine } from "@/components/gitops/bits";
import { PlanFields, PlanNewNodes, PlanOrder } from "@/components/gitops/Plan";
import { ApproveDialog, RejectDialog } from "@/components/gitops/Decide";
import { EnvBadge, QueryState } from "@/components/inventory/bits";
import { Alert, Button, Card, PageHeader } from "@/components/ui";
import { useGitChange, type GitChangeDetail, type GitPlan } from "@/lib/gitops";
import { useIsAdmin } from "@/lib/inventory";
import { tr, fmtLocale } from "@/lib/tr";

export default function GitChangePage() {
  return (
    <Suspense>
      <GitChangeInner />
    </Suspense>
  );
}

function GitChangeInner() {
  const id = useSearchParams().get("id") ?? "";
  const change = useGitChange(id);
  if (id === "") return <Alert>{tr("p.gitops.wijziging.geen_wijziging_opgegeven")}</Alert>;
  return <QueryState q={change}>{change.data && <ChangeView c={change.data} />}</QueryState>;
}

const timeFmt = new Intl.DateTimeFormat(fmtLocale(), { dateStyle: "medium", timeStyle: "short" });

function ChangeView({ c }: { c: GitChangeDetail }) {
  const p = c.plan;
  const name = c.cluster_name || c.slug;
  const isAdmin = useIsAdmin();
  const [dialog, setDialog] = useState<"approve" | "reject" | null>(null);
  return (
    <div className="space-y-6">
      <div className="text-sm">
        <Link href="/gitops" className="text-slate-500 hover:underline">
          {tr("p.gitops.wijziging.gitops")}</Link>
      </div>
      <PageHeader
        title={c.kind === "create" ? tr("p.gitops.wijziging.nieuw_cluster", { name }) : tr("p.gitops.wijziging.wijziging_voor", { name })}
        description={
          <span className="inline-flex flex-wrap items-center gap-2">
            <ChangeStatusBadge status={c.status} />
            <EnvBadge env={c.cluster_environment} />
            {c.cluster_id && (
              <Link href={`/clusters/detail?id=${c.cluster_id}`} className="text-brand-700 hover:underline dark:text-sky-300">
                {tr("p.gitops.wijziging.naar_het_cluster")}</Link>
            )}
            {c.file_url && (
              <a href={c.file_url} target="_blank" rel="noreferrer" className="font-mono text-xs text-brand-700 hover:underline dark:text-sky-300">
                {c.path}
              </a>
            )}
          </span>
        }
      />
      {c.status === "pending" && (
        <Card>
          <div className="space-y-3 text-sm">
            <p>
              {tr("p.gitops.wijziging.dit_is_een_plan_er")}{" "}
              {isAdmin ? tr("p.gitops.wijziging.lees_het_na_en_keur") : tr("p.gitops.wijziging.een_beheerder_keurt_het_goed")}
            </p>
            {c.blocked && (
              <Alert>
                {c.blocked}
                {c.blocked_code === "no_server_url" && (
                  <>
                    {" "}
                    <Link href="/gitops" className="font-medium underline">
                      {tr("p.gitops.wijziging.naar_de_koppeling")}</Link>
                    .
                  </>
                )}
              </Alert>
            )}
            {c.kind === "create" && !c.blocked && (
              <Alert kind="info">
                {tr("p.gitops.wijziging.goedkeuren_maakt_het_cluster_met")}</Alert>
            )}
            {c.full_apply && !c.blocked && (
              <Alert kind="info">
                {tr("p.gitops.wijziging.een_eerdere_revisie_staat_nog")}</Alert>
            )}
            {isAdmin && (
              <div className="flex flex-wrap gap-2">
                <Button type="button" disabled={!!c.blocked} onClick={() => setDialog("approve")}>
                  {c.kind === "create" ? tr("p.gitops.wijziging.goedkeuren_en_uitrollen") : tr("p.gitops.wijziging.goedkeuren_en_toepassen")}
                </Button>
                <Button type="button" variant="secondary-danger" onClick={() => setDialog("reject")}>
                  {tr("p.gitops.wijziging.afwijzen")}</Button>
              </div>
            )}
          </div>
        </Card>
      )}
      {c.status !== "pending" && c.status !== "superseded" && c.decided_at && (
        <Alert kind={c.status === "failed" ? "error" : c.status === "applied" ? "success" : "info"}>
          {decision(c)}
          {c.job_id && (
            <>
              {" "}
              <Link href={`/taken/detail?id=${c.job_id}`} className="font-medium underline">
                {tr("p.gitops.wijziging.naar_de_taak")}</Link>
              .
            </>
          )}
          {c.status === "failed" && c.kind === "create" && (
            <> {" "}{tr("p.gitops.wijziging.open_de_taak_en_kies")}</>
          )}
          {c.status === "failed" && c.kind !== "create" && (
            <>
              {" "}
              {tr("p.gitops.wijziging.breng_de_nodes_bij_met")}{" "}
              <Link href={`/clusters/detail?id=${c.cluster_id}`} className="font-medium underline">
                {tr("p.gitops.wijziging.de_clusterpagina")}</Link>
              {tr("p.gitops.wijziging.of_draai_de_commit_terug")}</>
          )}
        </Alert>
      )}
      {c.status === "superseded" && c.reason && <Alert kind="info">{tr("p.gitops.wijziging.dit_plan_vervalt", { reason: c.reason })}</Alert>}
      {dialog === "approve" && <ApproveDialog c={c} onClose={() => setDialog(null)} />}
      {dialog === "reject" && <RejectDialog c={c} onClose={() => setDialog(null)} />}

      <Card>
        <dl className="grid gap-x-6 gap-y-3 text-sm sm:grid-cols-[8rem_1fr]">
          <dt className="text-slate-500">{tr("common.commit")}</dt>
          <dd>
            <CommitLine c={c.commit} />
          </dd>
          <dt className="text-slate-500">{tr("p.gitops.wijziging.basis")}</dt>
          <dd>{basis(p)}</dd>
          {p.warnings.length > 0 && (
            <>
              <dt className="text-slate-500">{tr("p.gitops.wijziging.waarschuwingen")}</dt>
              <dd>
                <ul className="list-disc space-y-1 pl-5 text-amber-800 dark:text-amber-300">
                  {p.warnings.map((w, i) => (
                    <li key={i}>{w}</li>
                  ))}
                </ul>
              </dd>
            </>
          )}
        </dl>
      </Card>

      <PlanFields plan={p} />
      <PlanNewNodes plan={p} kind={c.kind} />
      {c.kind === "update" && <PlanOrder plan={p} local={c.local} />}
    </div>
  );
}

// decision zegt wie besliste en wat er daarna gebeurde.
function decision(c: GitChangeDetail) {
  const by = tr("p.gitops.wijziging.op", { decided_by: c.decided_by ?? tr("common.een_verwijderde_gebruiker"), timeFmt: timeFmt.format(new Date(c.decided_at!)) });
  switch (c.status) {
    case "rejected":
      return tr("p.gitops.wijziging.afgewezen_door", { by, reason: c.reason });
    case "applying":
      if (c.kind === "create") return tr("p.gitops.wijziging.goedgekeurd_door_de_uitrol_loopt", { by });
      return tr("p.gitops.wijziging.goedgekeurd_door_als_revisie_de", { by, revision: c.revision });
    case "applied":
      if (c.kind === "create") return tr("p.gitops.wijziging.goedgekeurd_door_en_uitgerold_als", { by, revision: c.revision });
      return tr("p.gitops.wijziging.goedgekeurd_door_en_toegepast_als", { by, revision: c.revision, v: c.job_id ? "" : tr("p.gitops.wijziging.niets_veranderd") });
    case "failed":
      if (c.kind === "create") return tr("p.gitops.wijziging.goedgekeurd_door_maar_de_uitrol", { by, reason: c.reason });
      return tr("p.gitops.wijziging.goedgekeurd_door_als_revisie_maar", { by, revision: c.revision, reason: c.reason });
  }
  return "";
}

// basis zegt waartegen het plan rekent: de revisie, de template en het
// aantal nodes erbij.
function basis(p: GitPlan) {
  const parts: string[] = [];
  if (p.kind === "update") parts.push(tr("p.gitops.wijziging.spec_revisie", { v: p.base_revision }));
  const t = p.template;
  parts.push(
    !t.from
      ? `template ${t.name} ${t.to}`
      : t.from === t.to
        ? tr("p.gitops.wijziging.template_ongewijzigd", { name: t.name, to: t.to })
        : tr("p.gitops.wijziging.template_van_naar", { name: t.name, from: t.from, to: t.to }),
  );
  if (p.kind === "update") {
    parts.push(p.new_nodes.length === 0 ? tr("p.gitops.wijziging.geen_nodes_erbij") : p.new_nodes.length === 1 ? tr("p.gitops.wijziging.een_node_erbij") : tr("p.gitops.wijziging.n_nodes_erbij", { count: p.new_nodes.length }));
  }
  return parts.join(" · ");
}
