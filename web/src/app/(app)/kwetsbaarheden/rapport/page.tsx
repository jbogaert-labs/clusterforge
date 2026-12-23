"use client";

import Link from "next/link";
import { useRouter, useSearchParams } from "next/navigation";
import { Suspense } from "react";
import { tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { Alert, Badge, Button, Card, Field, PageHeader, Select, cx } from "@/components/ui";
import { scoreTone, severities, severityTone, useSecurityReport, useSecurityScopes, type SecurityFinding, type SecurityReport } from "@/lib/security";
import { tr, fmtLocale } from "@/lib/tr";

// Rapport per scope (fase 27 M5): wat een pentest-rapport over je eigen
// netwerk zou zeggen, uit wat ClusterForge al weet. Af te drukken of als
// PDF te bewaren.

const kindLabel: Record<string, string> = { cve: tr("common.pakketten"), hardening: tr("common.verharding"), netwerk: tr("p.kwetsbaarheden.rapport.netwerk"), tools: tr("p.kwetsbaarheden.rapport.tools"), clustercontract: tr("p.kwetsbaarheden.rapport.clustercontract") };

export default function ReportPage() {
  return (
    <Suspense>
      <Report />
    </Suspense>
  );
}

function Report() {
  const params = useSearchParams();
  const router = useRouter();
  const scopes = useSecurityScopes();
  const scopeId = params.get("scope") ?? scopes.data?.items[0]?.id ?? "";
  const rep = useSecurityReport(scopeId);
  return (
    <div className="space-y-6">
      <div className="print:hidden">
        <PageHeader
          title={tr("p.kwetsbaarheden.rapport.rapport")}
          description={tr("p.kwetsbaarheden.rapport.per_eigen_scope_de_laatste")}
          actions={rep.data && <Button onClick={() => window.print()}>{tr("p.kwetsbaarheden.rapport.afdrukken_of_pdf")}</Button>}
        />
      </div>
      {scopes.data && scopes.data.items.length === 0 && (
        <Alert kind="info">
          {tr("p.kwetsbaarheden.rapport.nog_geen_eigen_scopes_maak")}{" "}
          <Link href="/kwetsbaarheden/scopes" className="font-medium underline">
            {tr("p.kwetsbaarheden.rapport.eigen_scopes")}</Link>
          .
        </Alert>
      )}
      {scopes.data && scopes.data.items.length > 1 && (
        <div className="max-w-sm print:hidden">
          <Field label={tr("p.kwetsbaarheden.rapport.scope")} htmlFor="rapport-scope">
            <Select id="rapport-scope" value={scopeId} onChange={(e) => router.replace(`/kwetsbaarheden/rapport?scope=${e.target.value}`)}>
              {scopes.data.items.map((s) => (
                <option key={s.id} value={s.id}>
                  {s.name}
                </option>
              ))}
            </Select>
          </Field>
        </div>
      )}
      {rep.isError && <Alert>{tr("p.kwetsbaarheden.rapport.rapport_maken_mislukte")}</Alert>}
      {rep.data && <ReportBody r={rep.data} />}
    </div>
  );
}

function ReportBody({ r }: { r: SecurityReport }) {
  const open = r.findings.filter((f) => f.status === "open");
  const accepted = r.findings.filter((f) => f.status === "aanvaard");
  const s = r.summary;
  return (
    <article className="space-y-6">
      <header>
        <h2 className="text-2xl font-semibold">{tr("p.kwetsbaarheden.rapport.beveiligingsrapport", { name: r.scope.name })}</h2>
        <p className="text-sm text-slate-500">
          {r.scope.cidrs.join(", ")}
          {r.scope.exclude.length > 0 && tr("p.kwetsbaarheden.rapport.zonder", { list: r.scope.exclude.join(", ") })} {" "}{tr("p.kwetsbaarheden.rapport.gemaakt")}{" "}{new Date(r.generated_at).toLocaleString(fmtLocale())}
        </p>
      </header>

      <Card title={tr("common.samenvatting")}>
        <dl className="grid grid-cols-2 gap-4 sm:grid-cols-4">
          <Stat label={tr("p.kwetsbaarheden.rapport.open_bevindingen")} value={s.open} tone={s.counts.kritiek || s.counts.hoog ? "red" : s.open ? "amber" : "green"} />
          <Stat label={tr("p.kwetsbaarheden.rapport.actief_misbruikt_kev")} value={s.kev} tone={s.kev ? "red" : "green"} />
          <Stat label={tr("p.kwetsbaarheden.rapport.gemiddelde_verharding")} value={s.hardening_avg === null ? "–" : `${s.hardening_avg}%`} tone={scoreTone(s.hardening_avg)} />
          <Stat label={tr("p.kwetsbaarheden.rapport.bereikbare_hosts")} value={r.last_run ? tr("p.kwetsbaarheden.rapport.onbekend", { hosts_up: s.hosts_up, unknown_hosts: s.unknown_hosts }) : tr("p.kwetsbaarheden.rapport.nog_niet_gescand")} />
        </dl>
        <div className="mt-4 flex flex-wrap gap-2">
          {severities
            .filter((sev) => s.counts[sev])
            .map((sev) => (
              <Badge key={sev} tone={severityTone[sev]}>
                {s.counts[sev]} {sev}
              </Badge>
            ))}
          {s.accepted > 0 && <Badge tone="slate">{tr("p.kwetsbaarheden.rapport.aanvaard", { accepted: s.accepted })}</Badge>}
        </div>
        <p className="mt-3 text-sm text-slate-600 dark:text-slate-400">
          {r.last_run
            ? tr("p.kwetsbaarheden.rapport.laatste_netwerkscan_door_open_poorten", { v: new Date(r.last_run.started_at).toLocaleString(fmtLocale()), scanner_name: r.last_run.scanner_name, open_ports: s.open_ports })
            : tr("p.kwetsbaarheden.rapport.er_is_nog_geen_netwerkscan")}{" "}
          {tr("p.kwetsbaarheden.rapport.alleen_vaststellen_niet_aanvallen_kwetsb")}</p>
      </Card>

      <Card title={tr("p.kwetsbaarheden.rapport.nodes_in_deze_scope", { count: r.nodes.length })}>
        {r.nodes.length === 0 ? (
          <p className="text-sm text-slate-500">{tr("p.kwetsbaarheden.rapport.geen_clusterforge_nodes_met_een")}</p>
        ) : (
          <div className="overflow-x-auto">
            <table className={tableClass}>
              <thead>
                <tr>
                  <th className={thClass}>{tr("common.node")}</th>
                  <th className={thClass}>{tr("common.adres")}</th>
                  <th className={thClass}>{tr("common.systeem_2")}</th>
                  <th className={thClass}>{tr("common.verharding")}</th>
                  <th className={thClass}>{tr("common.open")}</th>
                </tr>
              </thead>
              <tbody>
                {r.nodes.map((n) => (
                  <tr key={n.node_id} className="border-t border-slate-100 dark:border-slate-800">
                    <td className={tdClass}>
                      <div className="font-medium">{n.hostname}</div>
                      {n.cluster_name && <div className="text-xs text-slate-500">{n.cluster_name}</div>}
                    </td>
                    <td className={cx(tdClass, "font-mono text-xs")}>{n.address}</td>
                    <td className={tdClass}>{n.os || "–"}</td>
                    <td className={tdClass}>
                      {n.hardening_score === null ? "–" : <Badge tone={scoreTone(n.hardening_score)}>{n.hardening_score}%</Badge>}
                    </td>
                    <td className={tdClass}>
                      <div className="flex flex-wrap gap-1">
                        {n.kev > 0 && <Badge tone="red">{n.kev} KEV</Badge>}
                        {severities
                          .filter((sev) => n.counts[sev])
                          .map((sev) => (
                            <Badge key={sev} tone={severityTone[sev]}>
                              {n.counts[sev]} {sev}
                            </Badge>
                          ))}
                        {Object.keys(n.counts).length === 0 && <span className="text-slate-500">{tr("common.geen_2")}</span>}
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Card>

      {r.last_run?.result && r.last_run.result.hosts.some((h) => !h.node_id) && (
        <Card title={tr("p.kwetsbaarheden.rapport.toestellen_die_clusterforge_niet_kent")}>
          <ul className="space-y-1 text-sm">
            {r.last_run.result.hosts
              .filter((h) => !h.node_id)
              .map((h) => (
                <li key={h.addr}>
                  <span className="font-mono">{h.addr}</span>
                  {(h.vendor || h.hostname) && <span className="text-slate-500"> · {[h.hostname, h.vendor].filter(Boolean).join(" · ")}</span>}
                  {h.ports.length > 0 && <span className="text-slate-500"> {" "}{tr("p.kwetsbaarheden.rapport.poorten", { v: h.ports.map((p) => p.port).join(", ") })}</span>}
                </li>
              ))}
          </ul>
        </Card>
      )}

      <Card title={tr("p.kwetsbaarheden.rapport.open_bevindingen_2", { count: open.length })}>
        {open.length === 0 ? <p className="text-sm text-slate-500">{tr("p.kwetsbaarheden.rapport.geen_open_bevindingen")}</p> : <FindingList list={open} />}
      </Card>
      {accepted.length > 0 && (
        <Card title={tr("p.kwetsbaarheden.rapport.aanvaard_risico", { count: accepted.length })}>
          <FindingList list={accepted} />
        </Card>
      )}
    </article>
  );
}

function Stat({ label, value, tone }: { label: string; value: string | number; tone?: string }) {
  return (
    <div>
      <dt className="text-xs uppercase tracking-wide text-slate-500">{label}</dt>
      <dd
        className={cx(
          "mt-1 text-xl font-semibold tabular-nums",
          tone === "red" && "text-red-600",
          tone === "amber" && "text-amber-700 dark:text-amber-400",
          tone === "green" && "text-emerald-700 dark:text-emerald-400",
        )}
      >
        {value}
      </dd>
    </div>
  );
}

function FindingList({ list }: { list: SecurityFinding[] }) {
  return (
    <ol className="space-y-3">
      {list.map((f) => (
        <li key={f.id} className="break-inside-avoid border-t border-slate-100 pt-3 first:border-0 first:pt-0 dark:border-slate-800">
          <div className="flex flex-wrap items-center gap-2">
            <Badge tone={severityTone[f.severity]}>{f.severity}</Badge>
            <span className="text-xs uppercase tracking-wide text-slate-500">{kindLabel[f.kind] ?? f.kind}</span>
            <span className="font-medium">{f.title}</span>
          </div>
          <div className="mt-1 text-sm text-slate-600 dark:text-slate-400">
            {f.hostname || f.subject.replace(/^ip:/, "")}
            {f.cluster_name && ` · ${f.cluster_name}`} · {f.summary}
          </div>
          <div className="mt-1 text-sm">
            <span className="font-medium">{tr("p.kwetsbaarheden.rapport.oplossing")}</span> {f.fix}
          </div>
          {f.status === "aanvaard" && (
            <div className="mt-1 text-xs text-slate-500">
              {tr("p.kwetsbaarheden.rapport.aanvaard_door", { accepted_by: f.accepted_by || "?", accepted_note: f.accepted_note })}</div>
          )}
        </li>
      ))}
    </ol>
  );
}
