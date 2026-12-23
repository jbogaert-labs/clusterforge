"use client";

import Link from "next/link";
import { useState, type ReactNode } from "react";
import { BaselineWizard, IgnoredList, IgnoreForm } from "@/components/drift/Baseline";
import { RemediateDialog } from "@/components/drift/Remediate";
import { actualText, expectedText } from "@/components/drift/text";
import { CopyBlock, scriptCommand } from "@/components/inventory/InstallAgent";
import { ago, QueryState } from "@/components/inventory/bits";
import { Alert, Badge, Button, Card } from "@/components/ui";
import {
  driftStatuses,
  useCheckDrift,
  useClusterDrift,
  useNodeDrift,
  type ClusterDriftSummary,
  type DriftFinding,
  type DriftNode,
  type DriftReport,
  type DriftSource,
} from "@/lib/drift";
import { tr, fmtLocale } from "@/lib/tr";

const timeFmt = new Intl.DateTimeFormat(fmtLocale(), { dateStyle: "medium", timeStyle: "short" });

// upgradeCommand werkt cf-agent bij zonder opnieuw aan te melden.
export function upgradeCommand() {
  return scriptCommand("--upgrade");
}

// DriftBadge staat in de lijsten naast de status: geel bij drift, grijs als
// de controle te oud of nog niet gedaan is. In orde geeft geen badge.
export function DriftBadge({ drift, href }: { drift: ClusterDriftSummary; href?: string }) {
  let badge;
  if (drift.status === "drift") {
    badge = (
      <Badge tone="amber">
        {tr("c.drift.drift.drift", { nodes_with_drift: drift.nodes_with_drift })}{" "}{drift.nodes_with_drift === 1 ? "node" : tr("c.drift.drift.nodes")}
      </Badge>
    );
  } else if (drift.status === "unknown") {
    badge = <Badge>{tr("c.drift.drift.drift_onbekend")}</Badge>;
  } else {
    return null;
  }
  const title =
    drift.status === "unknown"
      ? drift.checked_at
        ? tr("c.drift.drift.laatste_driftcontrole", { ago: ago(drift.checked_at) })
        : tr("c.drift.drift.nog_niet_op_drift_gecontroleerd")
      : tr("c.drift.drift.wijkt_af_van_de_gewenste");
  return href ? (
    <Link href={href} title={title}>
      {badge}
    </Link>
  ) : (
    <span title={title}>{badge}</span>
  );
}

// ClusterDriftCard toont de drift van alle nodes van een cluster.
export function ClusterDriftCard({ clusterId, isAdmin }: { clusterId: string; isAdmin: boolean }) {
  const q = useClusterDrift(clusterId);
  const check = useCheckDrift("cluster", clusterId);
  return (
    <DriftCard q={q} check={check} isAdmin={isAdmin} clusterId={clusterId} scope="cluster">
      {(r, recapture) =>
        r.nodes.length === 0 ? (
          <p className="text-sm text-slate-500">{tr("c.drift.drift.dit_cluster_heeft_nog_geen")}</p>
        ) : (
          <ul className="divide-y divide-slate-100 rounded-md border border-slate-200 dark:divide-slate-800 dark:border-slate-800">
            {r.nodes.map((n) => (
              <li key={n.node_id}>
                <details className="group" open={r.nodes.length === 1 || undefined}>
                  <summary className="flex cursor-pointer list-none flex-wrap items-center gap-x-3 gap-y-1 px-3 py-2.5 hover:bg-slate-50 dark:hover:bg-slate-800/50 [&::-webkit-details-marker]:hidden">
                    <span aria-hidden className="text-slate-500 dark:text-slate-400 transition group-open:rotate-90">
                      ›
                    </span>
                    <Link
                      href={`/nodes/detail?id=${n.node_id}`}
                      className="font-medium text-brand-700 hover:underline dark:text-sky-300"
                      onClick={(e) => e.stopPropagation()}
                    >
                      {n.hostname}
                    </Link>
                    <NodeSummary n={n} />
                  </summary>
                  <div className="px-3 pt-1 pb-4 sm:pl-8">
                    <NodeDetail n={n} source={r.source} clusterId={clusterId} isAdmin={isAdmin} recapture={recapture} />
                  </div>
                </details>
              </li>
            ))}
          </ul>
        )
      }
    </DriftCard>
  );
}

// NodeDriftCard is dezelfde kaart voor één node. Zonder gewenste staat
// toont hij niets.
export function NodeDriftCard({ nodeId, clusterId, isAdmin }: { nodeId: string; clusterId: string; isAdmin: boolean }) {
  const q = useNodeDrift(nodeId);
  const check = useCheckDrift("node", nodeId);
  if (!q.data?.source) return null;
  return (
    <DriftCard q={q} check={check} isAdmin={isAdmin} clusterId={clusterId} nodeId={nodeId} scope="node">
      {(r, recapture) =>
        r.nodes.map((n) => (
          <div key={n.node_id} className="space-y-3">
            <p className="flex flex-wrap items-center gap-x-3 gap-y-1">
              <NodeSummary n={n} />
            </p>
            <NodeDetail n={n} source={r.source} clusterId={clusterId} isAdmin={isAdmin} recapture={recapture} />
          </div>
        ))
      }
    </DriftCard>
  );
}

type Q = { data?: DriftReport; isLoading: boolean; isError: boolean; error: unknown };
type Check = { mutate: () => void; isPending: boolean; isError: boolean; error: unknown };

function DriftCard({
  q,
  check,
  isAdmin,
  clusterId,
  nodeId,
  scope,
  children,
}: {
  q: Q;
  check: Check;
  isAdmin: boolean;
  clusterId: string;
  nodeId?: string;
  scope: "cluster" | "node";
  children: (r: DriftReport, recapture: (nodeId: string) => void) => ReactNode;
}) {
  // De wizard: null is dicht, "" voor het hele cluster, anders één node.
  const [wizard, setWizard] = useState<string | null>(null);
  const r = q.data;
  const src = r?.source ?? null;
  const [remediate, setRemediate] = useState(false);
  // Herstellen kan alleen bij een template: van een baseline kent
  // ClusterForge bij bestanden alleen een vingerafdruk.
  const canRemediate = isAdmin && src?.kind === "template" && (r?.nodes.some((n) => n.findings.some((f) => !f.ignored)) ?? false);
  const last = r?.nodes.reduce<string | null>((acc, n) => (n.checked_at && (!acc || n.checked_at > acc) ? n.checked_at : acc), null);
  const lastText = ` · ${tr("c.drift.drift.laatste_controle")} ${last ? timeFmt.format(new Date(last)) : tr("c.drift.drift.nog_niet_gedaan")}`;
  return (
    <Card
      title={
        <span className="flex flex-wrap items-start justify-between gap-2">
          <span>
            {tr("c.drift.drift.drift_2")}{src && (
              <span className="mt-0.5 block text-sm font-normal text-slate-500">
                {src.kind === "baseline"
                  ? tr("c.drift.drift.baseline_van_revisie", { timeFmt: src.baseline_at ? timeFmt.format(new Date(src.baseline_at)) : tr("common.f.onbekende_datum"), spec_revision: src.spec_revision })
                  : src.kind === "component"
                    ? tr("c.drift.drift.de_database_van_clusterforge_revisie", { spec_revision: src.spec_revision })
                    : tr("c.drift.drift.template_spec_revisie", { template: src.template, template_version: src.template_version, spec_revision: src.spec_revision })}
                {lastText}
              </span>
            )}
          </span>
          {isAdmin && src && (
            <span className="flex flex-wrap gap-2">
              {src.kind !== "template" && scope === "cluster" && (
                <Button variant="secondary" onClick={() => setWizard("")}>
                  {tr("c.drift.drift.baseline_vastleggen")}</Button>
              )}
              {canRemediate && <Button onClick={() => setRemediate(true)}>{tr("c.drift.drift.herstellen")}</Button>}
              <Button variant="secondary" disabled={check.isPending} onClick={() => check.mutate()}>
                {check.isPending ? tr("c.drift.drift.controleren") : tr("common.nu_controleren")}
              </Button>
            </span>
          )}
        </span>
      }
    >
      <QueryState q={q}>
        {r && !src && (
          <div className="space-y-3 text-sm">
            <p className="text-slate-600 dark:text-slate-400">
              {tr("c.drift.drift.dit_cluster_komt_niet_uit")}</p>
            {isAdmin && <Button onClick={() => setWizard("")}>{tr("c.drift.drift.baseline_vastleggen")}</Button>}
          </div>
        )}
        {r && src && (
          <div className="space-y-4">
            {check.isError && (
              <Alert>{check.error instanceof Error ? check.error.message : tr("c.drift.drift.controleren_mislukt")}</Alert>
            )}
            {r.notes.length > 0 && (
              <ul className="space-y-1 rounded border border-amber-200 bg-amber-50 px-3 py-2 text-sm text-amber-900 dark:border-amber-900 dark:bg-amber-950 dark:text-amber-200">
                {r.notes.map((n) => (
                  <li key={n}>{n}</li>
                ))}
              </ul>
            )}
            {scope === "cluster" && (
              <p className="text-sm text-slate-600 dark:text-slate-400">
                {src.kind === "baseline" && src.items && <>{tr("c.drift.drift.vastgelegd")}{" "}{itemsText(src.items)}. </>}
                {tr("c.drift.drift.een_controle_kijkt_alleen_ze")}</p>
            )}
            {children(r, (id) => setWizard(id))}
            <IgnoredList clusterId={clusterId} nodeId={nodeId} isAdmin={isAdmin} />
          </div>
        )}
      </QueryState>
      {wizard !== null && (
        <BaselineWizard clusterId={clusterId} source={src} node={wizard || undefined} onClose={() => setWizard(null)} />
      )}
      {remediate && r && <RemediateDialog clusterId={clusterId} report={r} onClose={() => setRemediate(false)} />}
    </Card>
  );
}

function itemsText(it: NonNullable<DriftSource["items"]>) {
  const parts = [
    it.packages.length > 0 && tr(it.packages.length === 1 ? "common.f.one_package" : "common.f.n_packages", { n: it.packages.length }),
    it.services.length > 0 && `${it.services.length} ${it.services.length === 1 ? "service" : "services"}`,
    it.files.length > 0 && (it.files.length === 1 ? tr("c.drift.drift.een_bestand_map") : tr("c.drift.drift.n_bestanden_mappen", { count: it.files.length })),
  ].filter(Boolean);
  return parts.join(", ");
}

// NodeSummary is de regel per node: badge, aantal afwijkingen en wanneer.
function NodeSummary({ n }: { n: DriftNode }) {
  const skippedOnly = n.status === "unknown" && n.skipped !== "";
  const st = driftStatuses[n.status];
  const active = n.findings.filter((f) => !f.ignored).length;
  const ignored = n.findings.length - active;
  return (
    <>
      {skippedOnly ? <Badge>{tr("c.drift.drift.overgeslagen")}</Badge> : <Badge tone={st.tone}>{st.label}</Badge>}
      {active > 0 && (
        <span className="text-sm">
          {active} {active === 1 ? tr("c.drift.drift.afwijking") : tr("c.drift.drift.afwijkingen")}
          {n.drift_since && <span className="text-slate-500"> {" "}{tr("c.drift.drift.sinds")}{" "}{timeFmt.format(new Date(n.drift_since))}</span>}
        </span>
      )}
      {ignored > 0 && <span className="text-xs text-slate-500">{tr("c.drift.drift.genegeerd", { ignored })}</span>}
      <span className="text-xs text-slate-500">
        {n.checked_at ? tr("c.drift.drift.gecontroleerd", { v: ago(n.checked_at) }) : skippedOnly ? n.skipped : tr("c.drift.drift.nog_niet_gecontroleerd")}
      </span>
    </>
  );
}

// NodeDetail toont de afwijkingen per stap, wat niet te controleren was en
// waarom een node nu overgeslagen wordt.
function NodeDetail({
  n,
  source,
  clusterId,
  isAdmin,
  recapture,
}: {
  n: DriftNode;
  source: DriftSource | null;
  clusterId: string;
  isAdmin: boolean;
  recapture: (nodeId: string) => void;
}) {
  const [ignoring, setIgnoring] = useState<string | null>(null);
  const groups = groupBy(n.findings);
  const baseline = source?.kind === "baseline";
  const component = source?.kind === "component";
  const anyIgnored = n.findings.some((f) => f.ignored);
  return (
    <div className="space-y-3 text-sm">
      {n.agent_too_old && (
        <div className="space-y-2 rounded border border-amber-200 bg-amber-50 px-3 py-2 text-amber-900 dark:border-amber-900 dark:bg-amber-950 dark:text-amber-200">
          <p>
            <span className="font-medium">{tr("c.drift.drift.agent_te_oud_voor_driftcontrole")}</span> {" "}{tr("c.drift.drift.werk_cf_agent_bij_met")}</p>
          <CopyBlock text={upgradeCommand()} />
        </div>
      )}
      {n.skipped && !n.agent_too_old && n.checked_at && (
        <p className="text-slate-500">{tr("c.drift.drift.nu_overgeslagen_de_laatste_uitkomst", { skipped: n.skipped })}</p>
      )}
      {n.status === "error" && n.error && (
        <Alert>
          {tr("c.drift.drift.controle_mislukt", { error: n.error })}{n.findings.length > 0 && tr("c.drift.drift.hieronder_staan_de_afwijkingen_van")}
        </Alert>
      )}
      {n.status === "none" &&
        (baseline ? (
          <p className="text-slate-500">{tr("c.drift.drift.deze_node_heeft_nog_geen")}</p>
        ) : component ? (
          <p className="text-slate-500">{tr("c.drift.drift.deze_node_heeft_geen_database")}</p>
        ) : (
          <p className="text-slate-500">{tr("c.drift.drift.deze_node_staat_niet_in")}</p>
        ))}
      {n.status === "in_sync" && (
        <p className="text-slate-500">
          {tr("c.drift.drift.alles_op_deze_node_is")}{" "}
          {baseline ? tr("c.drift.drift.zoals_vastgelegd_in_de_baseline") : component ? tr("c.drift.drift.zoals_clusterforge_de_database_zette") : tr("c.drift.drift.zoals_de_template_het_wil")}
          {anyIgnored && tr("c.drift.drift.op_de_genegeerde_afwijkingen_na")}.
        </p>
      )}
      {baseline && isAdmin && (
        <div>
          <Button variant="secondary" className="px-2.5 py-1 text-xs" onClick={() => recapture(n.node_id)}>
            {n.status === "none" ? tr("c.drift.drift.baseline_vastleggen") : tr("c.drift.drift.opnieuw_vastleggen")}
          </Button>
        </div>
      )}

      {groups.length > 0 && (
        <ul className="space-y-3">
          {groups.map((g) => {
            const ignored = g.findings.every((f) => f.ignored);
            return (
              <li key={g.step}>
                <div className={ignored ? "opacity-60" : undefined}>
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="font-medium break-all">{g.title}</span>
                    {ignored && <Badge>{tr("c.drift.drift.genegeerd_2")}</Badge>}
                    {isAdmin && !ignored && ignoring !== g.step && (
                      <button
                        type="button"
                        className="text-xs text-brand-700 hover:underline dark:text-sky-300"
                        onClick={() => setIgnoring(g.step)}
                      >
                        {tr("c.drift.drift.negeren")}</button>
                    )}
                  </div>
                  <dl className="mt-1 grid grid-cols-[5.5rem_1fr] gap-x-3 gap-y-0.5">
                    <dt className="text-slate-500">{tr("c.drift.drift.verwacht")}</dt>
                    <dd className="break-words">{g.findings.map(expectedText).join(", ")}</dd>
                    <dt className="text-slate-500">{tr("c.drift.drift.werkelijk")}</dt>
                    <dd className="break-words">{g.findings.map(actualText).join(", ")}</dd>
                  </dl>
                </div>
                {ignoring === g.step && (
                  <IgnoreForm
                    clusterId={clusterId}
                    nodeId={n.node_id}
                    hostname={n.hostname}
                    step={g.step}
                    onDone={() => setIgnoring(null)}
                  />
                )}
              </li>
            );
          })}
        </ul>
      )}

      {n.unchecked.length > 0 && (
        <div className="text-xs text-slate-500">
          <div className="font-medium">{tr("c.drift.drift.niet_gecontroleerd")}</div>
          <ul className="mt-1 space-y-0.5">
            {n.unchecked.map((u) => (
              <li key={u.step + u.reason} className="break-words">
                {u.title}: {u.reason}
              </li>
            ))}
          </ul>
        </div>
      )}
    </div>
  );
}

function groupBy(findings: DriftFinding[]) {
  const out: { step: string; title: string; findings: DriftFinding[] }[] = [];
  for (const f of findings) {
    const g = out.find((x) => x.step === f.step);
    if (g) g.findings.push(f);
    else out.push({ step: f.step, title: f.title, findings: [f] });
  }
  return out;
}
