"use client";

import { Tabs } from "@/components/Tabs";
import dynamic from "next/dynamic";
import Link from "next/link";
import { useSearchParams } from "next/navigation";
import { Suspense, useMemo, useState, useSyncExternalStore } from "react";
import { ServiceDialog } from "@/components/deps/Dialogs";
import { ImpactList } from "@/components/deps/ImpactList";
import { ServicePanel, ServiceStatusText, StatusDot } from "@/components/deps/Panel";
import { Empty, EnvBadge, QueryState, StatusBadge, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { Alert, Button, cx, PageHeader, Select } from "@/components/ui";
import {
  indexGraph,
  instancesText,
  kindLabel,
  label,
  sources,
  strengthLabel,
  useDepGraph,
  useImpact,
  timesSeen,
  useUpdateDependency,
  useUpdateService,
  visibleEdges,
  type DepEdge,
  type DepGraph,
  type DepGroup,
  type DepService,
  type GraphFilter,
  type ImpactQuery,
  type Index,
} from "@/lib/deps";
import { environments, useIsAdmin, type Environment } from "@/lib/inventory";
import { tr } from "@/lib/tr";

// React Flow en dagre laden alleen op deze pagina en alleen in de browser,
// zodat de rest van de static export niet groeit.
const DepGraphView = dynamic(() => import("@/components/deps/Graph"), {
  ssr: false,
  loading: () => <div className="flex h-full items-center justify-center text-sm text-slate-500">{tr("p.afhankelijkheden.graaf_laden")}</div>,
});

export default function DependenciesPage() {
  return (
    <Suspense>
      <DependenciesInner />
    </Suspense>
  );
}

// useWide volgt de breekpunt sm (640 px): daaronder een lijst in plaats van
// de graaf.
function useWide() {
  return useSyncExternalStore(
    (cb) => {
      const m = window.matchMedia("(min-width: 640px)");
      m.addEventListener("change", cb);
      return () => m.removeEventListener("change", cb);
    },
    () => window.matchMedia("(min-width: 640px)").matches,
    () => true,
  );
}

function DependenciesInner() {
  const params = useSearchParams();
  const clusterId = params.get("cluster_id") ?? "";
  const isAdmin = useIsAdmin();
  const wide = useWide();
  const [tab, setTab] = useState<"graaf" | "voorstellen">("graaf");
  const [environment, setEnvironment] = useState<Environment | "">("");
  const [onlyClusters, setOnlyClusters] = useState(false);
  const [internal, setInternal] = useState(true);
  const [showSuggested, setShowSuggested] = useState(false);
  // Vanuit clusterdetail opent ?dienst= meteen het zijpaneel.
  const [selected, setSelected] = useState<string | null>(params.get("dienst"));
  const [impactOn, setImpactOn] = useState(false);
  const [adding, setAdding] = useState(false);

  const level = onlyClusters && wide ? "cluster" : "service";
  const filter: GraphFilter = {
    ...(clusterId ? { cluster_id: clusterId } : {}),
    ...(environment ? { environment } : {}),
    include_suggested: showSuggested,
    level,
  };
  const graph = useDepGraph(filter);
  const idx = useMemo(() => indexGraph(graph.data), [graph.data]);

  const selService = selected ? idx.services.get(selected) : undefined;
  const selGroup = selected && level === "cluster" ? idx.groups.get(selected) : undefined;
  const impactQuery: ImpactQuery | null = !impactOn
    ? null
    : selService
      ? { service_id: selService.id }
      : selGroup?.cluster_id
        ? { cluster_id: selGroup.cluster_id }
        : selGroup?.node_id
          ? { node_id: selGroup.node_id }
          : null;
  const impact = useImpact(impactQuery);
  const impactActive = impactQuery !== null;
  const highlight = useMemo(() => {
    if (!impactActive || !impact.data || !selected) return null;
    const ids = new Set<string>([selected]);
    if (level === "cluster") for (const g of impact.data.groups) ids.add(g.group_id);
    else for (const it of impact.data.items) ids.add(it.service_id);
    return ids;
  }, [impactActive, impact.data, selected, level]);

  const select = (id: string | null) => {
    if (id !== selected) setImpactOn(false);
    setSelected(id);
  };
  const clusterName = clusterId ? graph.data?.groups.find((g) => g.cluster_id === clusterId)?.name : undefined;
  const suggestionCount = (graph.data?.suggestions ?? 0) + (graph.data?.suggested_dependencies ?? 0);

  return (
    <div className="space-y-5">
      <PageHeader
        title={tr("p.afhankelijkheden.afhankelijkheden")}
        description={
          clusterId ? (
            <span>
              {clusterName ?? tr("p.afhankelijkheden.dit_cluster")} {" "}{tr("p.afhankelijkheden.met_zijn_directe_buren")}{" "}
              <Link href="/afhankelijkheden" className="text-brand-700 hover:underline dark:text-sky-300">
                {tr("p.afhankelijkheden.alles_tonen")}</Link>
            </span>
          ) : (
            tr("p.afhankelijkheden.welke_dienst_van_welke_andere")
          )
        }
        actions={isAdmin && <Button onClick={() => setAdding(true)}>{tr("common.dienst_toevoegen")}</Button>}
      />

      <div className="flex flex-wrap items-center gap-x-5 gap-y-2 text-sm">
        <Select
          aria-label={tr("p.afhankelijkheden.omgeving")}
          className="w-auto"
          value={environment}
          onChange={(e) => setEnvironment(e.target.value as Environment | "")}
        >
          <option value="">{tr("p.afhankelijkheden.alle_omgevingen")}</option>
          {environments.map((e) => (
            <option key={e.value} value={e.value}>
              {e.label}
            </option>
          ))}
        </Select>
        <Toggle label={tr("p.afhankelijkheden.alleen_clusters")} checked={onlyClusters} onChange={(v) => {
            setOnlyClusters(v);
            select(null);
          }} className="hidden sm:inline-flex" />
        <Toggle label={tr("p.afhankelijkheden.interne_afhankelijkheden")} checked={internal} onChange={setInternal} className="hidden sm:inline-flex" />
        <Toggle label={tr("p.afhankelijkheden.voorstellen_tonen")} checked={showSuggested} onChange={setShowSuggested} />
        {suggestionCount > 0 && (
          <button type="button" className="text-brand-700 hover:underline dark:text-sky-300" onClick={() => setTab("voorstellen")}>
            {suggestionCount === 1 ? tr("common.f.een_voorstel") : tr("common.f.n_voorstellen", { count: suggestionCount })}
          </button>
        )}
      </div>

      <Tabs
        tabs={[
          { key: "graaf", label: wide ? tr("p.afhankelijkheden.graaf") : tr("p.afhankelijkheden.lijst") },
          { key: "voorstellen", label: tr("p.afhankelijkheden.voorstellen") },
        ]}
        value={tab}
        onChange={setTab}
      />

      {tab === "voorstellen" ? (
        <Suggestions environment={environment} clusterId={clusterId} isAdmin={isAdmin} />
      ) : (
        <QueryState q={graph}>
          {graph.data && graph.data.groups.length === 0 ? (
            <Empty>
              {tr("p.afhankelijkheden.nog_geen_diensten_een_uitrol")}</Empty>
          ) : (
            graph.data &&
            (wide ? (
              <div className="flex gap-4">
                <div className="h-[70vh] min-h-[420px] min-w-0 flex-1 overflow-hidden rounded-lg border border-slate-200 bg-white dark:border-slate-800 dark:bg-slate-950">
                  <DepGraphView
                    graph={graph.data}
                    internal={internal}
                    selected={selected}
                    highlight={highlight}
                    onSelect={select}
                    fitKey={selService || selGroup ? "paneel" : ""}
                  />
                </div>
                {(selService || selGroup) && (
                  <div className="max-h-[70vh] w-80 shrink-0 overflow-y-auto rounded-lg border border-slate-200 bg-white p-4 dark:border-slate-800 dark:bg-slate-900">
                    {selService ? (
                      <ServicePanel
                        s={selService}
                        idx={idx}
                        isAdmin={isAdmin}
                        impactOn={impactOn}
                        onImpact={setImpactOn}
                        onClose={() => select(null)}
                      />
                    ) : (
                      <GroupPanel g={selGroup!} impactOn={impactOn} onImpact={setImpactOn} onClose={() => select(null)} impact={impact.data} />
                    )}
                  </div>
                )}
              </div>
            ) : (
              <ListView graph={graph.data} idx={idx} isAdmin={isAdmin} selected={selected} onSelect={select} impactOn={impactOn} onImpact={setImpactOn} />
            ))
          )}
          {graph.data && wide && <Legend />}
        </QueryState>
      )}

      {adding && <ServiceDialog scope={clusterId ? { cluster_id: clusterId } : undefined} onClose={() => setAdding(false)} onSaved={(s) => select(s.id)} />}
    </div>
  );
}

function Toggle({ label, checked, onChange, className }: { label: string; checked: boolean; onChange: (v: boolean) => void; className?: string }) {
  return (
    <label className={cx("cursor-pointer items-center gap-2", className ?? "inline-flex")}>
      <input type="checkbox" className="size-4 rounded border-slate-300" checked={checked} onChange={(e) => onChange(e.target.checked)} />
      {label}
    </label>
  );
}

function Legend() {
  const line = (style: React.CSSProperties) => <span className="inline-block w-6 border-t-2 align-middle" style={style} aria-hidden />;
  return (
    <div className="mt-3 flex flex-wrap items-center gap-x-5 gap-y-1.5 text-xs text-slate-500">
      <span className="inline-flex items-center gap-1.5">
        <StatusDot status="healthy" /> {" "}{tr("p.afhankelijkheden.gezond")}</span>
      <span className="inline-flex items-center gap-1.5">
        <StatusDot status="degraded" /> {" "}{tr("p.afhankelijkheden.verminderd")}</span>
      <span className="inline-flex items-center gap-1.5">
        <StatusDot status="down" /> {" "}{tr("p.afhankelijkheden.down")}</span>
      <span className="inline-flex items-center gap-1.5">
        <StatusDot status="unknown" /> {" "}{tr("common.onbekend_2")}</span>
      <span className="inline-flex items-center gap-1.5">
        <span className="inline-block h-3 w-5 rounded-sm border-2 border-red-500" aria-hidden /> {" "}{tr("p.afhankelijkheden.down_door_afhankelijkheid")}</span>
      <span className="inline-flex items-center gap-1.5">
        <span className="inline-block h-3 w-5 rounded-sm border-2 border-amber-500" aria-hidden /> {" "}{tr("p.afhankelijkheden.verminderd_door_afhankelijkheid")}</span>
      <span className="inline-flex items-center gap-1.5">{line({ borderColor: "#475569" })} {" "}{tr("p.afhankelijkheden.hard")}</span>
      <span className="inline-flex items-center gap-1.5">{line({ borderColor: "#94a3b8", borderTopWidth: 1 })} {" "}{tr("p.afhankelijkheden.zacht")}</span>
      <span className="inline-flex items-center gap-1.5">{line({ borderColor: "#475569", borderTopStyle: "dashed" })} {" "}{tr("common.voorstel")}</span>
      <span>{tr("p.afhankelijkheden.een_pijl_loopt_van_afnemer")}</span>
    </div>
  );
}

// GroupPanel is het zijpaneel in de ingeklapte weergave.
function GroupPanel({
  g,
  impactOn,
  onImpact,
  onClose,
  impact,
}: {
  g: DepGroup;
  impactOn: boolean;
  onImpact: (v: boolean) => void;
  onClose: () => void;
  impact: Parameters<typeof ImpactList>[0]["impact"] | undefined;
}) {
  return (
    <aside className="space-y-4 text-sm" aria-label={g.name}>
      <div className="flex items-start justify-between gap-2">
        <div className="min-w-0">
          <h2 className="text-base font-semibold break-words">{g.name}</h2>
          <div className="mt-1 flex flex-wrap items-center gap-1.5">
            {g.kind !== "external" && <StatusBadge status={g.status} reason={g.status_reason} />}
            {g.environment && <EnvBadge env={g.environment} />}
            <span className="text-slate-500">{g.kind === "cluster" ? "cluster" : g.kind === "node" ? tr("p.afhankelijkheden.losse_node") : tr("p.afhankelijkheden.extern")}</span>
          </div>
        </div>
        <Button variant="ghost" className="px-2 py-1" onClick={onClose} aria-label={tr("common.sluiten")}>
          ✕
        </Button>
      </div>
      {g.impacted_by.length > 0 && <Alert>{tr("p.afhankelijkheden.geraakt_door", { impacted_by: g.impacted_by.join(", ") })}</Alert>}
      {g.cluster_id && (
        <div className="flex flex-wrap gap-2">
          <Link
            href={`/afhankelijkheden?cluster_id=${g.cluster_id}`}
            className="text-brand-700 hover:underline dark:text-sky-300"
            onClick={onClose}
          >
            {tr("p.afhankelijkheden.diensten_tonen")}</Link>
          <Link href={`/clusters/detail?id=${g.cluster_id}`} className="text-brand-700 hover:underline dark:text-sky-300">
            {tr("p.afhankelijkheden.naar_het_cluster")}</Link>
        </div>
      )}
      {g.kind !== "external" && (
        <div>
          <Button variant={impactOn ? "primary" : "secondary"} onClick={() => onImpact(!impactOn)} aria-pressed={impactOn}>
            {impactOn ? tr("p.afhankelijkheden.impact_verbergen") : tr("p.afhankelijkheden.wat_raakt_uitval")}
          </Button>
        </div>
      )}
      {impactOn && impact && <ImpactList impact={impact} />}
    </aside>
  );
}

// ListView is de weergave onder 640 px: per groep de diensten met Hangt af
// van en Gebruikt door.
function ListView({
  graph,
  idx,
  isAdmin,
  selected,
  onSelect,
  impactOn,
  onImpact,
}: {
  graph: DepGraph;
  idx: Index;
  isAdmin: boolean;
  selected: string | null;
  onSelect: (id: string | null) => void;
  impactOn: boolean;
  onImpact: (v: boolean) => void;
}) {
  const edges = visibleEdges(graph, true);
  const sel = selected ? idx.services.get(selected) : undefined;
  return (
    <div className="space-y-4">
      {graph.groups.map((g) => {
        const items = graph.services.filter((s) => s.group_id === g.id);
        if (items.length === 0) return null;
        return (
          <section key={g.id} className="rounded-lg border border-slate-200 bg-white dark:border-slate-800 dark:bg-slate-900">
            <div className="flex flex-wrap items-center gap-2 border-b border-slate-100 px-4 py-2.5 dark:border-slate-800">
              <h2 className="font-semibold">{g.name}</h2>
              {g.environment && <EnvBadge env={g.environment} />}
              {g.kind !== "external" && <StatusBadge status={g.status} reason={g.status_reason} />}
            </div>
            <ul className="divide-y divide-slate-100 dark:divide-slate-800">
              {items.map((s) => {
                const uses = edges.filter((e) => e.from === s.id);
                const usedBy = edges.filter((e) => e.to === s.id);
                return (
                  <li key={s.id} className="px-4 py-3 text-sm">
                    <button type="button" className="w-full text-left" onClick={() => onSelect(selected === s.id ? null : s.id)}>
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <span className={cx("font-medium", s.state === "suggested" && "italic")}>
                          {s.name}
                          <span className="font-normal text-slate-500"> · {kindLabel(s.kind)}</span>
                        </span>
                        <ServiceStatusText s={s} />
                      </div>
                      {uses.length > 0 && (
                        <p className="mt-1 text-xs text-slate-500">
                          {tr("p.afhankelijkheden.hangt_af_van", { uses: uses.map((e) => `${label(idx, e.to, g.id)} (${strengthLabel(e.strength)})`).join(", ") })}</p>
                      )}
                      {usedBy.length > 0 && (
                        <p className="mt-0.5 text-xs text-slate-500">{tr("p.afhankelijkheden.gebruikt_door", { usedBy: usedBy.map((e) => label(idx, e.from, g.id)).join(", ") })}</p>
                      )}
                    </button>
                    {sel?.id === s.id && (
                      <div className="mt-3 rounded-md border border-slate-200 p-3 dark:border-slate-800">
                        <ServicePanel s={sel} idx={idx} isAdmin={isAdmin} impactOn={impactOn} onImpact={onImpact} onClose={() => onSelect(null)} />
                      </div>
                    )}
                  </li>
                );
              })}
            </ul>
          </section>
        );
      })}
    </div>
  );
}

// Suggestions is de tab Voorstellen: wat de agents zagen en nog niet
// bevestigd is, en wat genegeerd werd. Diensten komen uit de units die
// draaien, afhankelijkheden uit de verbindingen tussen diensten.
function Suggestions({ environment, clusterId, isAdmin }: { environment: Environment | ""; clusterId: string; isAdmin: boolean }) {
  const graph = useDepGraph({
    ...(clusterId ? { cluster_id: clusterId } : {}),
    ...(environment ? { environment } : {}),
    include_suggested: true,
    include_ignored: true,
    include_connections: true,
  });
  const idx = useMemo(() => indexGraph(graph.data), [graph.data]);
  const update = useUpdateService();
  const updateDep = useUpdateDependency();
  const failed = update.error ?? updateDep.error;
  const err = failed instanceof Error ? failed.message : null;
  const busy = update.isPending || updateDep.isPending;
  const all = graph.data?.services ?? [];
  const suggested = all.filter((s) => s.state === "suggested" && (!clusterId || s.cluster_id === clusterId));
  const ignored = all.filter((s) => s.state === "ignored" && (!clusterId || s.cluster_id === clusterId));
  const edges = graph.data?.edges ?? [];
  const suggestedDeps = edges.filter((e) => e.state === "suggested");
  const ignoredDeps = edges.filter((e) => e.state === "ignored");
  const groupName = (s: DepService) => idx.groups.get(s.group_id)?.name ?? "";
  const arrow = (e: DepEdge) => `${label(idx, e.from)} → ${label(idx, e.to)}`;

  return (
    <QueryState q={graph}>
      <div className="space-y-6">
        {err && <Alert>{err}</Alert>}
        <p className="text-sm text-slate-600 dark:text-slate-400">
          {tr("p.afhankelijkheden.clusterforge_stelt_een_dienst_voor")}</p>
        <section>
          <h2 className="mb-2 font-semibold">{tr("common.diensten")}</h2>
          {suggested.length === 0 ? (
            <Empty>{tr("p.afhankelijkheden.geen_voorgestelde_diensten")}</Empty>
          ) : (
            <div className="overflow-x-auto rounded-lg border border-slate-200 bg-white dark:border-slate-800 dark:bg-slate-900">
              <table className={tableClass}>
                <thead>
                  <tr className="border-b border-slate-200 dark:border-slate-800">
                    <th className={thClass}>{tr("common.dienst")}</th>
                    <th className={thClass}>{tr("common.soort")}</th>
                    <th className={thClass}>{tr("common.cluster")}</th>
                    <th className={thClass}>{tr("common.gezien")}</th>
                    {isAdmin && <th className={thClass} />}
                  </tr>
                </thead>
                <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                  {suggested.map((s) => (
                    <tr key={s.id}>
                      <td className={cx(tdClass, "font-medium")}>{s.name}</td>
                      <td className={tdClass}>{kindLabel(s.kind)}</td>
                      <td className={tdClass}>{groupName(s)}</td>
                      <td className={cx(tdClass, "text-slate-500")}>
                        {s.address ? tr("p.afhankelijkheden.door", { consumersOf: consumersOf(idx, s.id) }) : instancesText(s) || tr("p.afhankelijkheden.nu_niet")}
                      </td>
                      {isAdmin && (
                        <td className={cx(tdClass, "text-right whitespace-nowrap")}>
                          <Button
                            className="px-2.5 py-1"
                            disabled={busy}
                            onClick={() => update.mutate({ id: s.id, body: { state: "confirmed" } })}
                          >
                            {tr("common.bevestigen")}</Button>{" "}
                          <Button
                            variant="secondary"
                            className="px-2.5 py-1"
                            disabled={busy}
                            onClick={() => update.mutate({ id: s.id, body: { state: "ignored" } })}
                          >
                            {tr("common.negeren")}</Button>
                        </td>
                      )}
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </section>
        <section>
          <h2 className="mb-2 font-semibold">{tr("p.afhankelijkheden.afhankelijkheden")}</h2>
          {suggestedDeps.length === 0 ? (
            <Empty>{tr("p.afhankelijkheden.geen_voorgestelde_afhankelijkheden")}</Empty>
          ) : (
            <ul className="divide-y divide-slate-100 rounded-lg border border-slate-200 bg-white text-sm dark:divide-slate-800 dark:border-slate-800 dark:bg-slate-900">
              {suggestedDeps.map((e) => (
                <DepSuggestion
                  key={e.id}
                  e={e}
                  idx={idx}
                  arrow={arrow(e)}
                  isAdmin={isAdmin}
                  busy={busy}
                  onState={(state) => updateDep.mutate({ id: e.id, body: { state } })}
                />
              ))}
            </ul>
          )}
        </section>
        {(ignored.length > 0 || ignoredDeps.length > 0) && (
          <section>
            <h2 className="mb-2 font-semibold">{tr("p.afhankelijkheden.genegeerd")}</h2>
            <p className="mb-3 text-sm text-slate-600 dark:text-slate-400">{tr("p.afhankelijkheden.deze_diensten_en_afhankelijkheden_tellen")}</p>
            <ul className="divide-y divide-slate-100 rounded-lg border border-slate-200 bg-white text-sm dark:divide-slate-800 dark:border-slate-800 dark:bg-slate-900">
              {ignored.map((s) => (
                <li key={s.id} className="flex flex-wrap items-center justify-between gap-2 px-3 py-2">
                  <span>
                    <span className="font-medium">{s.name}</span>
                    <span className="text-slate-500">
                      {" "}
                      · {kindLabel(s.kind)} · {groupName(s)} · {sources[s.source]}
                    </span>
                  </span>
                  {isAdmin && (
                    <Button
                      variant="secondary"
                      className="px-2.5 py-1"
                      disabled={busy}
                      onClick={() => update.mutate({ id: s.id, body: { state: s.source === "discovered" ? "suggested" : "confirmed" } })}
                    >
                      {tr("common.terugzetten")}</Button>
                  )}
                </li>
              ))}
              {ignoredDeps.map((e) => (
                <li key={e.id} className="flex flex-wrap items-center justify-between gap-2 px-3 py-2">
                  <span>
                    <span className="font-medium">{arrow(e)}</span>
                    <span className="text-slate-500"> {" "}{tr("p.afhankelijkheden.afhankelijkheid", { v: sources[e.source] })}</span>
                  </span>
                  {isAdmin && (
                    <Button
                      variant="secondary"
                      className="px-2.5 py-1"
                      disabled={busy}
                      onClick={() => updateDep.mutate({ id: e.id, body: { state: e.source === "discovered" ? "suggested" : "confirmed" } })}
                    >
                      {tr("common.terugzetten")}</Button>
                  )}
                </li>
              ))}
            </ul>
          </section>
        )}
      </div>
    </QueryState>
  );
}

// consumersOf noemt wie een externe dienst gebruikt, voor een voorgestelde
// externe dienst die uit verbindingen kwam.
function consumersOf(idx: Index, id: string) {
  const names = (idx.consumers.get(id) ?? []).map((e) => label(idx, e.from));
  return names.length ? names.join(", ") : tr("p.afhankelijkheden.niemand_meer");
}

// DepSuggestion is één voorgestelde afhankelijkheid met het bewijs: wat de
// agents de afgelopen 24 uur zagen, per node en adres.
function DepSuggestion({
  e,
  idx,
  arrow,
  isAdmin,
  busy,
  onState,
}: {
  e: DepEdge;
  idx: Index;
  arrow: string;
  isAdmin: boolean;
  busy: boolean;
  onState: (state: "confirmed" | "ignored") => void;
}) {
  const ends = [e.from, e.to].map((id) => idx.services.get(id)).filter((s) => s?.state === "suggested");
  const ignoredEnd = [e.from, e.to].map((id) => idx.services.get(id)).find((s) => s?.state === "ignored");
  const obs = e.observed;
  return (
    <li className="space-y-1.5 px-3 py-2.5">
      <div className="flex flex-wrap items-start justify-between gap-2">
        <span className="font-medium">{arrow}</span>
        {isAdmin && (
          <span className="flex shrink-0 gap-2">
            <Button className="px-2.5 py-1" disabled={busy || !!ignoredEnd} onClick={() => onState("confirmed")}>
              {tr("common.bevestigen")}</Button>
            <Button variant="secondary" className="px-2.5 py-1" disabled={busy} onClick={() => onState("ignored")}>
              {tr("common.negeren")}</Button>
          </span>
        )}
      </div>
      <p className="text-slate-600 dark:text-slate-400">
        {obs ? obs.text : tr("p.afhankelijkheden.de_agents_zagen_deze_verbinding")}
      </p>
      {obs && obs.lines.length > 1 && (
        <ul className="space-y-0.5 text-xs text-slate-500">
          {obs.lines.map((l) => (
            <li key={`${l.node_id}-${l.unit}-${l.addr}-${l.port}`}>
              {tr("p.afhankelijkheden.op_naar", { unit: l.unit, hostname: l.hostname, v: l.addr.includes(":") ? `[${l.addr}]` : l.addr, port: l.port, timesSeen: timesSeen(l.count) })}</li>
          ))}
        </ul>
      )}
      {ignoredEnd ? (
        <p className="text-xs text-amber-700 dark:text-amber-300">{tr("p.afhankelijkheden.is_genegeerd_zet_die_dienst", { name: ignoredEnd.name })}</p>
      ) : (
        ends.length > 0 && (
          <p className="text-xs text-slate-500">
            {tr("p.afhankelijkheden.bevestigen_bevestigt_ook")}{" "}{ends.map((s) => s!.name).join(tr("p.afhankelijkheden.en"))}{tr("p.afhankelijkheden.want")}{" "}{ends.length === 1 ? tr("p.afhankelijkheden.die_is") : tr("p.afhankelijkheden.die_zijn")} {" "}{tr("p.afhankelijkheden.nog_een_voorstel")}</p>
        )
      )}
    </li>
  );
}
