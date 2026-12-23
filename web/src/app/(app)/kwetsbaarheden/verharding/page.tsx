"use client";

import Link from "next/link";
import { useRouter, useSearchParams } from "next/navigation";
import { Suspense, useMemo, useState } from "react";
import { Tabs } from "@/components/Tabs";
import { ago, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { Alert, Badge, Button, Card, PageHeader, cx } from "@/components/ui";
import { useIsAdmin } from "@/lib/inventory";
import {
  fixStatusLabel,
  fixTone,
  scoreTone,
  severities,
  severityTone,
  useApplyFixes,
  useFinishFix,
  useFixRuns,
  useHardening,
  useRefreshSecurity,
  type FixRun,
  type HardeningNode,
  type HardeningOverview,
  type HardeningRule,
  type Severity,
} from "@/lib/security";
import { tr, fmtLocale } from "@/lib/tr";

// Verharding (fase 27 M2): per node vaste regels op SSH, accounts, rechten,
// kernel, netwerk en diensten, met een score en wat je eraan doet. M6:
// veilige oplossingen met één klik; SSH wordt teruggedraaid tenzij je
// bevestigt dat je nog kan inloggen.

const tabs = [
  { key: "nodes", label: tr("common.per_node") },
  { key: "regels", label: tr("p.kwetsbaarheden.verharding.per_regel") },
  { key: "oplossingen", label: tr("p.kwetsbaarheden.verharding.oplossingen") },
] as const;
type Tab = (typeof tabs)[number]["key"];

export default function HardeningPage() {
  return (
    <Suspense>
      <Hardening />
    </Suspense>
  );
}

function Hardening() {
  const params = useSearchParams();
  const router = useRouter();
  const tab = (tabs.find((t) => t.key === params.get("tab"))?.key ?? "nodes") as Tab;
  const data = useHardening();
  const isAdmin = useIsAdmin();
  const refresh = useRefreshSecurity();
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("common.verharding")}
        description={tr("p.kwetsbaarheden.verharding.hoe_goed_elke_node_dichtgezet")}
        actions={
          isAdmin && (
            <Button variant="secondary" onClick={() => refresh.mutate({ nodes: true })} disabled={refresh.isPending}>
              {refresh.isSuccess ? tr("p.kwetsbaarheden.verharding.controle_loopt") : tr("common.nu_controleren")}
            </Button>
          )
        }
      />
      <Tabs tabs={tabs} value={tab} onChange={(t) => router.replace(`/kwetsbaarheden/verharding?tab=${t}`)} />
      {data.isError && <Alert>{tr("p.kwetsbaarheden.verharding.verharding_laden_mislukte")}</Alert>}
      <WaitingFixes isAdmin={isAdmin} />
      {data.data && <Summary o={data.data} />}
      {data.data && tab === "nodes" && <NodesTab o={data.data} isAdmin={isAdmin} />}
      {data.data && tab === "regels" && <RulesTab o={data.data} />}
      {data.data && tab === "oplossingen" && <FixHistory o={data.data} />}
    </div>
  );
}

function failsOf(o: HardeningOverview, n: HardeningNode) {
  const byId = new Map(o.rules.map((r) => [r.id, r]));
  return n.results.filter((x) => x.result === "fout").map((x) => ({ res: x, rule: byId.get(x.id)! }));
}

function Summary({ o }: { o: HardeningOverview }) {
  const checked = o.nodes.filter((n) => n.hardening_score !== null);
  const avg = checked.length ? Math.round(checked.reduce((s, n) => s + (n.hardening_score ?? 0), 0) / checked.length) : null;
  const count: Partial<Record<Severity, number>> = {};
  for (const n of checked) for (const f of failsOf(o, n)) count[f.rule.severity] = (count[f.rule.severity] ?? 0) + 1;
  const old = o.nodes.filter((n) => !n.audit_supported).length;
  const lynis = o.nodes.filter((n) => n.lynis).length;
  return (
    <>
      {old > 0 && (
        <Alert kind="info">
          {old} {old === 1 ? tr("common.f.node_heeft") : tr("common.nodes_hebben")} {" "}{tr("p.kwetsbaarheden.verharding.een_agent_ouder_dan_protocol", { protocol: o.protocol })}{" "}
          <Link href="/nodes" className="font-medium underline">
            {tr("common.nodes_agents_bijwerken")}</Link>
          .
        </Alert>
      )}
      <div className="grid grid-cols-2 gap-3 md:grid-cols-3 xl:grid-cols-6">
        <Tile label={tr("p.kwetsbaarheden.verharding.gemiddelde_score")} value={avg === null ? "–" : `${avg}%`} tone={avg === null ? undefined : toneClass(scoreTone(avg))} />
        <Tile label={tr("common.gecontroleerd")} value={`${checked.length}/${o.nodes.length}`} />
        <Tile label={tr("p.kwetsbaarheden.verharding.kritiek")} value={count.kritiek ?? 0} tone={(count.kritiek ?? 0) > 0 ? "red" : undefined} />
        <Tile label={tr("common.hoog")} value={count.hoog ?? 0} tone={(count.hoog ?? 0) > 0 ? "red" : undefined} />
        <Tile label={tr("p.kwetsbaarheden.verharding.middel_en_laag")} value={(count.middel ?? 0) + (count.laag ?? 0)} tone={(count.middel ?? 0) > 0 ? "amber" : undefined} />
        <Tile label={tr("p.kwetsbaarheden.verharding.lynis_rapporten")} value={lynis} hint={tr("p.kwetsbaarheden.verharding.nodes_met_var_log_lynis")} />
      </div>
    </>
  );
}

function toneClass(t: string): "red" | "amber" | "green" | undefined {
  return t === "red" ? "red" : t === "amber" ? "amber" : t === "green" ? "green" : undefined;
}

function Tile({ label, value, tone, hint }: { label: string; value: string | number; tone?: "red" | "amber" | "green"; hint?: string }) {
  return (
    <div className="rounded-lg border border-slate-200 bg-white p-4 dark:border-slate-800 dark:bg-slate-900" title={hint}>
      <div className="text-xs font-medium uppercase tracking-wide text-slate-500">{label}</div>
      <div
        className={cx(
          "mt-1 text-2xl font-semibold tabular-nums",
          tone === "red" && "text-red-600 dark:text-red-400",
          tone === "amber" && "text-amber-600 dark:text-amber-400",
          tone === "green" && "text-emerald-600 dark:text-emerald-400",
        )}
      >
        {value}
      </div>
    </div>
  );
}

function ScoreBar({ score }: { score: number | null }) {
  if (score === null) return <span className="text-slate-500 dark:text-slate-400">–</span>;
  const t = scoreTone(score);
  return (
    <div className="flex items-center gap-2">
      <div className="h-2 w-24 overflow-hidden rounded-full bg-slate-200 dark:bg-slate-700">
        <div
          className={cx("h-full", t === "green" && "bg-emerald-500", t === "amber" && "bg-amber-500", t === "red" && "bg-red-500")}
          style={{ width: `${score}%` }}
        />
      </div>
      <span className="tabular-nums">{score}%</span>
    </div>
  );
}

function NodesTab({ o, isAdmin }: { o: HardeningOverview; isAdmin: boolean }) {
  const [open, setOpen] = useState<string | null>(null);
  const refresh = useRefreshSecurity();
  const nodes = useMemo(() => [...o.nodes].sort((a, b) => (a.hardening_score ?? 101) - (b.hardening_score ?? 101)), [o.nodes]);
  return (
    <div className="space-y-2">
      {nodes.map((n) => {
        const fails = failsOf(o, n);
        const isOpen = open === n.node_id;
        return (
          <div key={n.node_id} className="rounded-lg border border-slate-200 bg-white dark:border-slate-800 dark:bg-slate-900">
            <button
              className="flex w-full flex-wrap items-center gap-x-4 gap-y-2 p-3 text-left"
              onClick={() => setOpen(isOpen ? null : n.node_id)}
              aria-expanded={isOpen}
            >
              <span className="min-w-40 flex-1">
                <span className="font-medium">{n.hostname}</span>
                <span className="block text-xs text-slate-500">
                  {n.cluster_name || tr("common.geen_cluster")}
                  {n.virtualization ? ` · ${n.virtualization}` : ""}
                  {n.audit_at && ` · ${ago(n.audit_at)}`}
                </span>
              </span>
              <ScoreBar score={n.hardening_score} />
              <span className="flex min-w-48 flex-wrap gap-1">
                {severities.map((s) => {
                  const c = fails.filter((f) => f.rule.severity === s).length;
                  return c > 0 ? (
                    <Badge key={s} tone={severityTone[s]}>
                      {c} {s}
                    </Badge>
                  ) : null;
                })}
                {n.hardening_score !== null && fails.length === 0 && <Badge tone="green">{tr("p.kwetsbaarheden.verharding.alles_in_orde")}</Badge>}
                {n.note && <span className="text-xs text-amber-700 dark:text-amber-400">{n.note}</span>}
              </span>
              <span className="text-xs text-slate-500">{isOpen ? "▲" : "▼"}</span>
            </button>
            {isOpen && (
              <div className="space-y-4 border-t border-slate-200 p-3 text-sm dark:border-slate-800">
                {n.results.length === 0 ? <p className="text-slate-500">{tr("p.kwetsbaarheden.verharding.nog_geen_controle")}</p> : <NodeChecks o={o} n={n} isAdmin={isAdmin} />}
                {n.lynis && <Lynis n={n} />}
                {isAdmin && n.audit_supported && n.online && (
                  <Button variant="secondary" onClick={() => refresh.mutate({ nodes: true, node_id: n.node_id })} disabled={refresh.isPending}>
                    {tr("p.kwetsbaarheden.verharding.deze_node_opnieuw_controleren")}</Button>
                )}
              </div>
            )}
          </div>
        );
      })}
    </div>
  );
}

function NodeChecks({ o, n, isAdmin }: { o: HardeningOverview; n: HardeningNode; isAdmin: boolean }) {
  const fixable = failsOf(o, n)
    .filter((f) => f.rule.auto)
    .map((f) => f.rule.id);
  const canFix = isAdmin && n.online && n.protocol >= o.fix_protocol;
  const [sel, setSel] = useState<string[]>([]);
  const [minutes, setMinutes] = useState(10);
  const apply = useApplyFixes();
  const chosen = sel.filter((id) => fixable.includes(id));
  const ssh = chosen.some((id) => id.startsWith("ssh-"));
  const toggle = (id: string) => setSel((s) => (s.includes(id) ? s.filter((x) => x !== id) : [...s, id]));
  return (
    <div className="space-y-3">
      {isAdmin && fixable.length > 0 && !canFix && (
        <p className="text-xs text-slate-500">
          {n.online
            ? tr("p.kwetsbaarheden.verharding.werk_de_agent_bij_naar", { fix_protocol: o.fix_protocol, count: fixable.length })
            : tr("p.kwetsbaarheden.verharding.de_node_is_offline_oplossen")}
        </p>
      )}
      {canFix && fixable.length > 0 && (
        <div className="flex flex-wrap items-center gap-3 rounded-md border border-sky-200 bg-sky-50 p-3 dark:border-sky-900 dark:bg-sky-950/30">
          <span className="flex-1 text-sm">
            {chosen.length === 0
              ? tr("p.kwetsbaarheden.verharding.clusterforge_zelf_oplossen_vink_aan", { count: fixable.length, v: fixable.length === 1 ? tr("p.kwetsbaarheden.verharding.punt_kan") : tr("p.kwetsbaarheden.verharding.punten_kunnen") })
              : tr("common.n_gekozen", { count: chosen.length })}
            {ssh && (
              <span className="mt-1 block text-xs text-slate-600 dark:text-slate-400">
                {tr("p.kwetsbaarheden.verharding.ssh_de_node_zet_de")}{" "}
                <select
                  className="rounded border border-slate-300 bg-white px-1 dark:border-slate-700 dark:bg-slate-900"
                  value={minutes}
                  onChange={(e) => setMinutes(Number(e.target.value))}
                  aria-label={tr("p.kwetsbaarheden.verharding.minuten_tot_terugdraaien")}
                >
                  {[5, 10, 15, 30].map((m) => (
                    <option key={m} value={m}>
                      {m}
                    </option>
                  ))}
                </select>{" "}
                {tr("p.kwetsbaarheden.verharding.minuten_terug_tenzij_je_bevestigt")}</span>
            )}
          </span>
          <Button variant="secondary" onClick={() => setSel(fixable)} disabled={chosen.length === fixable.length}>
            {tr("p.kwetsbaarheden.verharding.alles_aanvinken")}</Button>
          <Button
            onClick={() =>
              apply.mutate({ node_id: n.node_id, rules: chosen, rollback_minutes: ssh ? minutes : undefined }, { onSuccess: () => setSel([]) })
            }
            disabled={chosen.length === 0 || apply.isPending}
          >
            {apply.isPending ? tr("common.bezig_3") : tr("p.kwetsbaarheden.verharding.oplossen")}
          </Button>
        </div>
      )}
      {apply.isError && <Alert>{(apply.error as Error).message}</Alert>}
      {apply.data && <FixOutcomes run={apply.data} o={o} />}
      <Checks o={o} n={n} select={canFix ? { fixable, sel: chosen, toggle } : undefined} />
    </div>
  );
}

function FixOutcomes({ run, o }: { run: FixRun; o: HardeningOverview }) {
  const title = new Map(o.rules.map((r) => [r.id, r.title]));
  return (
    <div className="space-y-1 rounded-md border border-slate-200 p-3 text-sm dark:border-slate-800">
      {run.error && <p className="text-red-600">{run.error}</p>}
      {run.outcomes.map((x) => (
        <div key={x.rule} className="flex items-start gap-2">
          <span className={cx("w-4 shrink-0 text-center font-bold", x.ok ? "text-emerald-700 dark:text-emerald-400" : "text-red-600")}>{x.ok ? "✓" : "✗"}</span>
          <span>
            <span className="font-medium">{title.get(x.rule) ?? x.rule}</span>
            {x.changed && x.changed.length > 0 && <span className="block text-xs text-slate-500">{x.changed.join(" · ")}</span>}
            {x.error && <span className="block text-xs text-red-600">{x.error}</span>}
          </span>
        </div>
      ))}
    </div>
  );
}

/** WaitingFixes: SSH-wijzigingen die op bevestiging wachten, bovenaan. */
function WaitingFixes({ isAdmin }: { isAdmin: boolean }) {
  const runs = useFixRuns();
  const finish = useFinishFix();
  const waiting = (runs.data ?? []).filter((r) => fixStatusLabel(r.status) === tr("common.status.wacht_op_bevestiging"));
  if (waiting.length === 0) return null;
  return (
    <div className="space-y-2">
      {waiting.map((r) => (
        <div key={r.id} role="status" className="rounded-md bg-amber-50 px-3 py-2 text-sm text-amber-900 dark:bg-amber-950/40 dark:text-amber-100">
          <div className="flex flex-wrap items-center gap-3">
            <span className="flex-1">
              <span className="font-medium">{tr("p.kwetsbaarheden.verharding.ssh_wijziging_wacht_op_bevestiging", { hostname: r.hostname })}</span> {" "}{tr("p.kwetsbaarheden.verharding.kun_je_nog_inloggen_met")}{" "}{r.rollback_at ? new Date(r.rollback_at).toLocaleTimeString(fmtLocale(), { hour: "2-digit", minute: "2-digit" }) : "?"}{" "}
              {tr("p.kwetsbaarheden.verharding.vanzelf_de_oude_instellingen_terug")}</span>
            {isAdmin && (
              <>
                <Button onClick={() => finish.mutate({ id: r.id, keep: true })} disabled={finish.isPending}>
                  {tr("p.kwetsbaarheden.verharding.ik_kan_nog_inloggen_houden")}</Button>
                <Button variant="secondary" onClick={() => finish.mutate({ id: r.id, keep: false })} disabled={finish.isPending}>
                  {tr("p.kwetsbaarheden.verharding.nu_terugdraaien")}</Button>
              </>
            )}
          </div>
        </div>
      ))}
      {finish.isError && <Alert>{(finish.error as Error).message}</Alert>}
    </div>
  );
}

function FixHistory({ o }: { o: HardeningOverview }) {
  const runs = useFixRuns();
  const title = new Map(o.rules.map((r) => [r.id, r.title]));
  if (!runs.data) return null;
  if (runs.data.length === 0)
    return (
      <Card>
        <p className="text-sm text-slate-500">
          {tr("p.kwetsbaarheden.verharding.nog_niets_opgelost_open_een")}</p>
      </Card>
    );
  return (
    <Card>
      <div className="overflow-x-auto">
        <table className={tableClass}>
          <thead>
            <tr>
              <th className={thClass}>{tr("common.wanneer")}</th>
              <th className={thClass}>{tr("common.node")}</th>
              <th className={thClass}>{tr("common.wat")}</th>
              <th className={thClass}>{tr("common.stand")}</th>
              <th className={thClass}>{tr("common.door")}</th>
            </tr>
          </thead>
          <tbody>
            {runs.data.map((r) => (
              <tr key={r.id} className="border-t border-slate-100 align-top dark:border-slate-800">
                <td className={cx(tdClass, "whitespace-nowrap")}>{ago(r.created_at)}</td>
                <td className={tdClass}>{r.hostname}</td>
                <td className={tdClass}>
                  <ul className="space-y-0.5">
                    {r.rules.map((id) => {
                      const out = r.outcomes.find((x) => x.rule === id);
                      return (
                        <li key={id}>
                          <span className={cx(out?.ok ? "text-emerald-700 dark:text-emerald-400" : "text-red-600")}>{out?.ok ? "✓" : "✗"}</span> {title.get(id) ?? id}
                          {out?.error && <span className="block text-xs text-red-600">{out.error}</span>}
                        </li>
                      );
                    })}
                  </ul>
                  {r.error && <div className="text-xs text-red-600">{r.error}</div>}
                </td>
                <td className={tdClass}>
                  <Badge tone={fixTone(r.status)}>{fixStatusLabel(r.status)}</Badge>
                </td>
                <td className={tdClass}>{r.auto ? tr("p.kwetsbaarheden.verharding.baseline_automatisch") : r.created_by || "–"}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </Card>
  );
}

function Checks({
  o,
  n,
  select,
}: {
  o: HardeningOverview;
  n: HardeningNode;
  select?: { fixable: string[]; sel: string[]; toggle: (id: string) => void };
}) {
  const res = new Map(n.results.map((r) => [r.id, r]));
  const cats = [...new Set(o.rules.map((r) => r.category))];
  return (
    <div className="grid gap-4 lg:grid-cols-2">
      {cats.map((cat) => (
        <div key={cat}>
          <div className="mb-1 font-medium">{cat}</div>
          <ul className="space-y-1">
            {o.rules
              .filter((r) => r.category === cat)
              .map((r) => {
                const x = res.get(r.id);
                if (!x) return null;
                return (
                  <li key={r.id} className={cx("rounded-md p-2", x.result === "fout" && "bg-red-50 dark:bg-red-950/30")}>
                    <div className="flex items-start gap-2">
                      <span
                        className={cx(
                          "w-4 shrink-0 text-center font-bold",
                          x.result === "ok" && "text-emerald-700 dark:text-emerald-400",
                          x.result === "fout" && "text-red-600",
                          x.result === "nvt" && "text-slate-500 dark:text-slate-400",
                        )}
                        aria-label={x.result}
                      >
                        {x.result === "ok" ? "✓" : x.result === "fout" ? "✗" : "–"}
                      </span>
                      <span className="flex-1">
                        <span className={cx(x.result === "nvt" && "text-slate-500")}>{x.result === "ok" ? okTitle(r) : r.title}</span>
                        {x.result !== "ok" && (
                          <span className="block text-xs text-slate-500">
                            {x.result === "nvt" ? x.value : tr("p.kwetsbaarheden.verharding.nu_verwacht", { value: x.value, expected: x.expected })}
                          </span>
                        )}
                        {x.result === "fout" && <span className="mt-1 block text-xs text-slate-700 dark:text-slate-300">{r.fix}</span>}
                      </span>
                      {x.result === "fout" && <Badge tone={severityTone[r.severity]}>{r.severity}</Badge>}
                      {x.result === "fout" && select?.fixable.includes(r.id) && (
                        <label className="flex shrink-0 items-center gap-1 text-xs text-slate-600 dark:text-slate-300">
                          <input type="checkbox" checked={select.sel.includes(r.id)} onChange={() => select.toggle(r.id)} />
                          {tr("p.kwetsbaarheden.verharding.oplossen_2")}</label>
                      )}
                    </div>
                  </li>
                );
              })}
          </ul>
        </div>
      ))}
    </div>
  );
}

/** okTitle: de regel zonder het woord van de fout, zoals "root mag inloggen…" → toon de titel gedimd. */
function okTitle(r: HardeningRule) {
  return <span className="text-slate-600 dark:text-slate-400">{tr("p.kwetsbaarheden.verharding.in_orde", { v: r.title.replace(/^./, (c) => c.toUpperCase()) })}</span>;
}

function Lynis({ n }: { n: HardeningNode }) {
  const l = n.lynis!;
  return (
    <Card title={tr("p.kwetsbaarheden.verharding.lynis_hardening_index", { lynis_version: l.lynis_version, hardening_index: l.hardening_index })}>
      <p className="text-xs text-slate-500">
        {tr("p.kwetsbaarheden.verharding.rapport_van_tests_clusterforge_leest", { date: l.date || "?", tests_done: l.tests_done })}</p>
      {l.warnings.length > 0 && (
        <>
          <div className="mt-2 font-medium">{tr("common.waarschuwingen")}</div>
          <ul className="list-disc pl-5">
            {l.warnings.map((w) => (
              <li key={w}>{w}</li>
            ))}
          </ul>
        </>
      )}
      {l.suggestions.length > 0 && (
        <details className="mt-2">
          <summary className="cursor-pointer font-medium">{tr("p.kwetsbaarheden.verharding.suggesties", { count: l.suggestions.length })}</summary>
          <ul className="list-disc pl-5">
            {l.suggestions.map((w) => (
              <li key={w}>{w}</li>
            ))}
          </ul>
        </details>
      )}
    </Card>
  );
}

function RulesTab({ o }: { o: HardeningOverview }) {
  const rows = o.rules
    .map((r) => {
      const failing = o.nodes.filter((n) => n.results.some((x) => x.id === r.id && x.result === "fout"));
      const checked = o.nodes.filter((n) => n.results.some((x) => x.id === r.id && x.result !== "nvt")).length;
      return { r, failing, checked };
    })
    .sort((a, b) => b.failing.length - a.failing.length || severities.indexOf(a.r.severity) - severities.indexOf(b.r.severity));
  return (
    <Card>
      <div className="overflow-x-auto">
        <table className={tableClass}>
          <thead>
            <tr>
              <th className={thClass}>{tr("common.regel")}</th>
              <th className={thClass}>{tr("common.ernst")}</th>
              <th className={thClass}>{tr("p.kwetsbaarheden.verharding.faalt_op")}</th>
              <th className={thClass}>{tr("common.oplossing")}</th>
            </tr>
          </thead>
          <tbody>
            {rows.map(({ r, failing, checked }) => (
              <tr key={r.id} className="border-t border-slate-100 dark:border-slate-800">
                <td className={tdClass}>
                  <div className="font-medium">{r.title}</div>
                  <div className="text-xs text-slate-500">{r.category}</div>
                </td>
                <td className={tdClass}>
                  <Badge tone={severityTone[r.severity]}>{r.severity}</Badge>
                </td>
                <td className={tdClass}>
                  {failing.length === 0 ? (
                    <span className="text-emerald-700 dark:text-emerald-400">{checked > 0 ? tr("p.kwetsbaarheden.verharding.nergens") : "–"}</span>
                  ) : (
                    <span>
                      {failing.length}/{checked}: {failing.map((n) => n.hostname).join(", ")}
                    </span>
                  )}
                </td>
                <td className={cx(tdClass, "text-xs text-slate-600 dark:text-slate-400")}>{r.fix}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </Card>
  );
}
